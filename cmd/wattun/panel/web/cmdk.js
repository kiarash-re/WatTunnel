// Global command palette (Cmd+K / Ctrl+K): fuzzy jump across entries, tunnels and quick actions.
import {h,sv,ico,modal,toast,rateStr} from './ui.js';
import {S,entryID,fleetScope,switchEntry,fleetRows,act,tunnels,khOf,exitLabel,cityOf,placeOf,hereName,statusOf,newer,loadOverview} from './store.js';
import {newTunnel} from './wizard.js';
import {go} from './app.js';

/* fuzzy matcher: scores exact / prefix / word-boundary / subsequence matches and returns matched indices in title */
function fuzzyMatch(query,text){
  const q=query.toLowerCase(),t=String(text||'').toLowerCase();
  if(!q)return{score:1,idx:[]};
  if(t===q)return{score:140,idx:Array.from({length:t.length},(_,i)=>i)};
  const pos=t.indexOf(q);
  if(pos>=0){
    const boundary=pos===0||/[\s\-_.:/]/.test(t[pos-1]);
    const score=(pos===0?110:boundary?92:74)-Math.min(20,pos)+(q.length/Math.max(1,t.length))*15;
    return{score,idx:Array.from({length:q.length},(_,i)=>pos+i)};
  }
  let qi=0,score=0,prev=-2;
  const idx=[];
  for(let ti=0;ti<t.length&&qi<q.length;ti++){
    if(t[ti]===q[qi]){
      idx.push(ti);
      let s=10;
      if(ti===prev+1)s+=9;
      if(ti===0||/[\s\-_.:/]/.test(t[ti-1]))s+=11;
      score+=s;
      prev=ti;
      qi++;
    }
  }
  if(qi<q.length)return null;
  const spread=idx[idx.length-1]-idx[0]+1;
  score+=Math.max(0,18-(spread-q.length));
  return{score,idx};
}

function scoreItem(rawQuery,item){
  const tokens=rawQuery.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if(!tokens.length)return{score:1,idx:[]};
  let total=0;
  const hitSet=new Set();
  for(const tok of tokens){
    const mTitle=fuzzyMatch(tok,item.title);
    const mSub=fuzzyMatch(tok,item.sub||'');
    const mKey=fuzzyMatch(tok,item.keys||'');
    const best=Math.max(mTitle?mTitle.score*1.35:0,mSub?mSub.score*0.85:0,mKey?mKey.score*0.7:0);
    if(best<=0)return null;
    total+=best;
    if(mTitle)mTitle.idx.forEach(i=>hitSet.add(i));
  }
  return{score:total,idx:[...hitSet].sort((a,b)=>a-b)};
}

function highlight(text,idx){
  if(!idx||!idx.length)return[text];
  const out=[],set=new Set(idx);
  let buf='',on=false;
  for(let i=0;i<text.length;i++){
    const hNow=set.has(i);
    if(hNow!==on){
      if(buf)out.push(on?h('mark.wt-cmdk-hl',null,buf):buf);
      buf='';on=hNow;
    }
    buf+=text[i];
  }
  if(buf)out.push(on?h('mark.wt-cmdk-hl',null,buf):buf);
  return out;
}

function entryStatus(e,t,r){
  if(!e.online)return['off','Offline'];
  if(!t.active)return t.enabled?['down','Down']:['off','Stopped'];
  if(!r)return['off','Checking'];
  if(r.metrics&&!r.alive)return['down','No link'];
  for(const k of e.kharej||[])if(k.blocked&&k.blocked[t.name])return['slow','Ports refused'];
  if(r.loss>=5)return['slow','Lossy'];
  return['up','Up'];
}

function entryPlace(e,t){
  const a=e.kharej||[];
  const k=a.find(x=>(x.via||[]).includes(t.name))||a.find(x=>t.peer&&(x.host===t.peer||t.peer.startsWith(x.host+':')));
  const host=k?k.host:t.peer;
  return exitLabel(host)||e.geo?.[host]?.city||cityOf(host)||host||'';
}

async function checkUpdates(){
  if(S.rawOv?.entries){
    const r=await act('entries/update-check');
    if(!r)return;
    await loadOverview();
    toast('Latest known fleet version is '+r.latest+'.');
    return;
  }
  const r=await act('update-check');
  if(!r)return;
  toast(newer(r.latest,r.here)?'Version '+r.latest+' is out':'Version '+r.latest+' is the newest, nothing to do');
  loadOverview();
}

const PAGES=new Set(['overview','tunnels','servers','traffic','jobs','activity','settings']);
function scopePageForSwitch(){
  let raw='';
  try{raw=decodeURIComponent((location.hash||'').replace(/^#/,'').split('/')[0])}catch(e){}
  const p={kharej:'servers',system:'servers'}[raw]||raw;
  return PAGES.has(p)?p:'overview';
}

function buildItems(){
  const items=[];
  const entries=S.rawOv?.entries;
  const multi=!!(entries&&entries.length>1);

  // 1. Entry servers (switch scope)
  if(multi){
    const totalT=entries.reduce((n,e)=>n+(e.tunnels?.length||0),0);
    items.push({
      group:'Entry servers',
      title:'All servers',
      sub:entries.length+' entries · '+totalT+(totalT===1?' tunnel':' tunnels'),
      keys:'all fleet entries scope',
      icon:'stack',
      badge:fleetScope?['up','Active']:null,
      run:()=>{if(!fleetScope)switchEntry('all',scopePageForSwitch())}
    });
    for(const e of entries){
      const count=(e.tunnels||[]).length;
      const ip=e.host?.ip||e.host?.ip6||'';
      const active=!fleetScope&&entryID===e.id;
      items.push({
        group:'Entry servers',
        title:e.label||e.host?.name||(e.id||'Primary'),
        sub:[ip,count+(count===1?' tunnel':' tunnels'),e.online?'Online':'Unreachable'].filter(Boolean).join(' · '),
        keys:[e.id||'primary',e.host?.name||'',ip,'entry server'].join(' '),
        dot:e.online?'var(--green)':'var(--red)',
        badge:active?['up','Active']:(!e.online?['down','Offline']:null),
        run:()=>{if(!active)switchEntry(e.id,scopePageForSwitch())}
      });
    }
  }else if(S.ov?.host){
    const nm=hereName(),ip=S.ov.host.ip||S.ov.host.ip6||'';
    items.push({
      group:'Entry servers',
      title:nm,
      sub:[ip,tunnels().length+(tunnels().length===1?' tunnel':' tunnels'),'Current server'].filter(Boolean).join(' · '),
      keys:[S.ov.host.name||'',ip,'entry primary server'].join(' '),
      dot:'var(--green)',
      badge:['up','Active'],
      run:()=>go('servers')
    });
  }

  // 2. All Tunnels (open tunnel)
  if(entries&&entries.length){
    for(const e of entries){
      const rows=e.online?fleetRows(e):[];
      for(const t of e.tunnels||[]){
        const r=rows.find(x=>x.name===t.name);
        const [cls,txt]=entryStatus(e,t,r);
        const ok=!!(e.online&&r&&(!r.metrics||r.alive)&&t.active);
        const place=entryPlace(e,t);
        const ports=(t.ports||[]).map(p=>String(p).trim());
        const car=(t.carrier||'–').replace(/\+/g,' + ')+(t.reverse?', rev':'');
        items.push({
          group:'Tunnels',
          title:t.name,
          sub:[multi?e.label:null,car,place,ports.length?ports.slice(0,3).join(', ')+(ports.length>3?' +'+String(ports.length-3):''):null].filter(Boolean).join(' · '),
          keys:[t.name,t.carrier||'',t.peer||'',place,e.label||'',ports.join(' ')].join(' '),
          dot:cls==='up'?'var(--green)':cls==='slow'?'var(--orange)':cls==='down'?'var(--red)':'var(--dim)',
          meta:ok?rateStr(r.down):null,
          badge:!ok?[cls,txt]:null,
          run:()=>{
            if(!fleetScope&&entryID===e.id)go('tunnels/'+t.name);
            else switchEntry(e.id,'tunnels/'+t.name);
          }
        });
      }
    }
  }else{
    for(const t of tunnels()){
      const l=S.live[t.name];
      const [cls,txt]=statusOf(t);
      const ok=!!(l&&(!l.metrics||l.alive)&&t.active);
      const place=placeOf(t);
      const ports=(t.ports||[]).map(p=>String(p).trim());
      const car=(t.carrier||'–').replace(/\+/g,' + ')+(t.reverse?', rev':'');
      items.push({
        group:'Tunnels',
        title:t.name,
        sub:[car,place,ports.length?ports.slice(0,3).join(', ')+(ports.length>3?' +'+String(ports.length-3):''):null].filter(Boolean).join(' · '),
        keys:[t.name,t.carrier||'',t.peer||'',(khOf(t)||{}).host||'',place,ports.join(' ')].join(' '),
        dot:cls==='up'?'var(--green)':cls==='slow'?'var(--orange)':cls==='down'?'var(--red)':'var(--dim)',
        meta:ok?rateStr(l.down):null,
        badge:!ok?[cls,txt]:null,
        run:()=>go('tunnels/'+t.name)
      });
    }
  }

  // 3. Quick actions
  items.push(
    {group:'Quick actions',title:'New tunnel',sub:'Create a new tunnel to an exit server',keys:'create add tunnel wizard',icon:'plus',run:()=>newTunnel()},
    {group:'Quick actions',title:'Overview',sub:'Live speed, health and summary',keys:'home dashboard main',icon:'grid',run:()=>go('overview')},
    {group:'Quick actions',title:'Tunnels',sub:'Manage tunnels and ports',keys:'list cards routes',icon:'route',run:()=>go('tunnels')},
    {group:'Quick actions',title:'Servers',sub:'Entries, exit servers, backups and updates',keys:'nodes hosts exits entries kharej',icon:'server',run:()=>go('servers')},
    {group:'Quick actions',title:'Settings',sub:'Account, panel address, TLS, alerts and look',keys:'config preferences theme units 2fa telegram',icon:'gear',run:()=>go('settings')},
    {group:'Quick actions',title:'Check for updates',sub:'Check for newer releases across servers',keys:'version upgrade release update',icon:'restart',run:()=>checkUpdates()}
  );

  return items;
}

let activeDlg=null;
export function closeCmdk(){
  if(activeDlg){
    const d=activeDlg;
    activeDlg=null;
    if(d.open)d.close();
  }
}

export function openCmdk(){
  if(!S.me||!S.ov||typeof document==='undefined')return;
  if(activeDlg){closeCmdk();return}
  const prevFocus=document.activeElement;
  const all=buildItems();
  let shown=[],sel=0,query='';
  const listId='wt-cmdk-list';

  const searchSvg=sv('svg',{viewBox:'0 0 24 24','aria-hidden':'true'},sv('circle',{cx:'11',cy:'11',r:'7'}),sv('path',{d:'M20 20l-3.5-3.5'}));
  const inp=h('input.wt-cmdk-in',{
    type:'text',
    role:'combobox',
    'aria-expanded':'true',
    'aria-controls':listId,
    'aria-autocomplete':'list',
    placeholder:'Jump to entry, tunnel, or action…',
    'aria-label':'Command palette',
    autocomplete:'off',
    spellcheck:'false'
  });
  const list=h('div.wt-cmdk-list',{id:listId,role:'listbox','aria-label':'Commands'});
  const isMac=typeof navigator!=='undefined'&&/Mac|iPhone|iPad/i.test(navigator.platform||navigator.userAgent||'');
  const foot=h('div.wt-cmdk-foot',null,
    h('span',null,h('kbd.wt-cmdk-kbd',null,'↑↓'),'navigate'),
    h('span',null,h('kbd.wt-cmdk-kbd',null,'↵'),'select'),
    h('span',null,h('kbd.wt-cmdk-kbd',null,'esc'),'close'),
    h('span',{css:{'margin-left':'auto'}},h('kbd.wt-cmdk-kbd',null,isMac?'⌘K':'Ctrl+K'),'toggle')
  );

  const d=h('dialog.wt-cmdk',{
    'aria-label':'Command palette',
    onpointerdown:e=>{if(e.target===d)closeCmdk()},
    onclose:()=>{
      if(activeDlg===d)activeDlg=null;
      d.remove();
      dispatchEvent(new Event('dialogclosed'));
      if(prevFocus&&prevFocus.isConnected&&typeof prevFocus.focus==='function')prevFocus.focus({preventScroll:true});
    }
  },
    h('div.wt-cmdk-top',null,searchSvg,inp,h('kbd.wt-cmdk-kbd',null,'ESC')),
    list,
    foot
  );

  const runSelected=()=>{
    const hit=shown[sel];
    if(!hit)return;
    closeCmdk();
    hit.item.run();
  };

  const syncActive=scroll=>{
    const btns=list.querySelectorAll('.wt-cmdk-it');
    btns.forEach((b,i)=>{
      const on=i===sel;
      b.classList.toggle('on',on);
      b.setAttribute('aria-selected',String(on));
      if(on&&scroll&&typeof b.scrollIntoView==='function')b.scrollIntoView({block:'nearest'});
    });
    if(shown.length)inp.setAttribute('aria-activedescendant','wt-cmdk-opt-'+sel);
    else inp.removeAttribute('aria-activedescendant');
  };

  const paint=()=>{
    const q=query.trim();
    if(!q){
      shown=all.map((item,i)=>({item,score:1,idx:[],i}));
    }else{
      shown=[];
      all.forEach((item,i)=>{
        const m=scoreItem(q,item);
        if(m)shown.push({item,score:m.score,idx:m.idx,i});
      });
      shown.sort((a,b)=>b.score-a.score||a.i-b.i);
    }
    if(sel>=shown.length)sel=Math.max(0,shown.length-1);

    if(!shown.length){
      inp.removeAttribute('aria-activedescendant');
      list.replaceChildren(h('div.wt-cmdk-empty',null,'No matches for “'+q+'”.'));
      return;
    }

    const nodes=[];
    let lastGroup='';
    // When empty query, group by section; when searching, preserve relevance order without noisy duplicate headers
    shown.forEach((entry,idx)=>{
      const {item}=entry;
      if(!q&&item.group!==lastGroup){
        lastGroup=item.group;
        nodes.push(h('div.wt-cmdk-grp',null,item.group));
      }
      const ic=item.icon
        ?h('span.wt-cmdk-ic',null,ico(item.icon))
        :h('span.wt-cmdk-ic',null,h('i.d',{css:{color:item.dot||'var(--dim)'}}));
      const row=h('button.wt-cmdk-it'+(idx===sel?'.on':''),{
        id:'wt-cmdk-opt-'+idx,
        type:'button',
        role:'option',
        'aria-selected':idx===sel,
        onpointerenter:()=>{if(sel!==idx){sel=idx;syncActive(false)}},
        onclick:()=>{sel=idx;runSelected()}
      },
        ic,
        h('span.wt-cmdk-tx',null,
          h('span.wt-cmdk-t',null,...highlight(item.title,entry.idx)),
          item.sub&&h('span.wt-cmdk-s',null,q?item.group+' · '+item.sub:item.sub)
        ),
        (item.meta||item.badge)&&h('span.wt-cmdk-meta.n',null,
          item.meta&&h('span',null,item.meta),
          item.badge&&h('span.wt-cmdk-badge.'+item.badge[0],null,item.badge[1])
        )
      );
      nodes.push(row);
    });
    list.replaceChildren(...nodes);
    inp.setAttribute('aria-activedescendant','wt-cmdk-opt-'+sel);
  };

  inp.addEventListener('input',()=>{query=inp.value;sel=0;paint()});
  d.addEventListener('keydown',e=>{
    if(e.key==='ArrowDown'||(e.ctrlKey&&e.key.toLowerCase()==='n')){
      e.preventDefault();
      if(shown.length){sel=(sel+1)%shown.length;syncActive(true)}
    }else if(e.key==='ArrowUp'||(e.ctrlKey&&e.key.toLowerCase()==='p')){
      e.preventDefault();
      if(shown.length){sel=(sel-1+shown.length)%shown.length;syncActive(true)}
    }else if(e.key==='Enter'){
      e.preventDefault();
      runSelected();
    }else if(e.key==='Escape'){
      e.preventDefault();
      closeCmdk();
    }
  });

  activeDlg=d;
  document.body.append(d);
  paint();
  d.showModal();
  inp.focus();
}

function isTypingTarget(el){
  if(!el)return false;
  const tag=el.tagName;
  return tag==='INPUT'||tag==='TEXTAREA'||tag==='SELECT'||!!el.isContentEditable;
}

/* auto-register global Cmd+K / Ctrl+K listener on load (capture phase) */
if(!globalThis.__wtCmdkInit){
  globalThis.__wtCmdkInit=true;
  globalThis.addEventListener?.('keydown',e=>{
    if(!(e.metaKey||e.ctrlKey)||e.altKey||e.shiftKey||e.key?.toLowerCase()!=='k')return;
    if(!S.me||!S.ov)return;
    if(activeDlg){
      e.preventDefault();
      e.stopImmediatePropagation?.();
      e.stopPropagation?.();
      closeCmdk();
      return;
    }
    if(modal())return;
    // Always open on Cmd+K; on Ctrl+K open when not typing in an input
    if(!e.metaKey&&isTypingTarget(e.target))return;
    e.preventDefault();
    e.stopImmediatePropagation?.();
    e.stopPropagation?.();
    openCmdk();
  },true);
}
