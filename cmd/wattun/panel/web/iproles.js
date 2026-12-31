// Per-server IP role assignment: User (user configs & ports only), Tunnel (Iran <-> Exit only), or Both (default).
import {h,ico,btn,ib,tip,dlg,fx,toast} from './ui.js';
import {api,loadOverview,toastErr} from './store.js';

const ROLES=[
  {id:'user',label:'User',color:'var(--violet)',tip:'User configs only — user ports bind here'},
  {id:'tunnel',label:'Tunnel',color:'var(--green)',tip:'Iran ⇄ Exit only — user ports never bind here'},
  {id:'both',label:'Both',color:'var(--dim)',tip:'Default — accepts user ports and tunnel traffic'}
];

function roleCounts(roles){
  let user=0,tunnel=0;
  if(roles&&typeof roles==='object'){
    for(const v of Object.values(roles)){
      if(v==='user')user++;
      else if(v==='tunnel')tunnel++;
    }
  }
  return {user,tunnel};
}

export function ipRoleSummary(roles){
  const {user,tunnel}=roleCounts(roles);
  const out=[];
  if(user)out.push(user+' User');
  if(tunnel)out.push(tunnel+' Tunnel');
  return out.join(' · ');
}

export function ipRolePill(roles,onClick){
  const text=ipRoleSummary(roles);
  if(!text)return null;
  const {user,tunnel}=roleCounts(roles);
  const cls='ipr-pill'+(user&&!tunnel?'.u-only':!user&&tunnel?'.t-only':'');
  const dots=h('span.ipr-dots',{'aria-hidden':'true'},user&&h('i.u'),tunnel&&h('i.t'));
  if(onClick)return h('button.'+cls,{type:'button',onclick:onClick,'aria-label':'IP roles: '+text},dots,text);
  return h('span.'+cls,null,dots,text);
}

function sameDraft(a,b){
  const keys=new Set([...Object.keys(a),...Object.keys(b)]);
  for(const k of keys){
    if((a[k]||'both')!==(b[k]||'both'))return false;
  }
  return true;
}

export function openIPRoles(entryId,serverLabel){
  const apiOpt=entryId!==undefined?{entry:entryId}:{};
  const body=h('div.ipr-body',null,h('div.sk',null,h('i'),h('i'),h('i')));
  const warn=h('div.note.warn.ipr-warn',{hidden:true,role:'alert'},
    ico('warn'),
    h('div',null,
      h('b',null,'No user-facing IP left'),
      h('p',null,'All detected IPs are set to Tunnel-only, so user ports will have no IP to bind to. Keep at least one IP as User or Both.')));
  const stats=h('div.ipr-stats');
  const resetBtn=h('button.lk',{type:'button',hidden:true,onclick:resetAll},'Reset all to Both');
  const foot=h('div.ipr-foot',{hidden:true},stats,resetBtn);
  const dirtyNote=h('span.ipr-dirty',{hidden:true},'Unsaved changes');
  let items=[],initial={},draft={},loaded=false;
  const placers=[];

  const saveBtn=btn('Save','pri',save,'check');
  saveBtn.disabled=true;

  const legend=h('div.ipr-leg',null,
    h('div.ipr-li',{'data-r':'user'},h('i'),h('div',null,h('b',null,'User'),'User configs only; user ports bind here')),
    h('div.ipr-li',{'data-r':'tunnel'},h('i'),h('div',null,h('b',null,'Tunnel'),'Iran ⇄ Exit only; user ports never bind here')),
    h('div.ipr-li',{'data-r':'both'},h('i'),h('div',null,h('b',null,'Both'),'Default for user ports and tunnels')));

  const d=dlg('ipr-dlg',
    h('div.ipr-hd',null,
      h('h2',null,'IP roles',serverLabel&&h('span.ipr-srv',{dir:'auto'},serverLabel)),
      ib('x','Close',()=>d.close())),
    h('p.ipr-sub',null,'Assign each server interface IP for user traffic, Iran ⇄ Exit tunnel links, or both.'),
    legend,
    body,
    warn,
    foot,
    fx(dirtyNote,btn('Cancel','',()=>d.close()),saveBtn));

  function updateSummary(){
    if(!loaded)return;
    let userOnly=0,tunnelOnly=0,bothCount=0;
    const nicItems=items.filter(x=>!x.stale);
    for(const x of nicItems){
      const r=draft[x.ip]||'both';
      if(r==='user')userOnly++;
      else if(r==='tunnel')tunnelOnly++;
      else bothCount++;
    }
    const userFacing=userOnly+bothCount;
    const detail=userOnly&&bothCount?' ('+userOnly+' User, '+bothCount+' Both)':userOnly&&!bothCount?' (User only)':bothCount&&!userOnly&&!tunnelOnly?' (all default)':'';
    stats.replaceChildren(
      h('span.ipr-stat',null,h('i',{css:{background:'var(--violet)'}}),h('b.n',null,String(userFacing)),' user-facing',detail&&h('small',null,detail)),
      h('span.ipr-stat',null,h('i',{css:{background:'var(--green)'}}),h('b.n',null,String(tunnelOnly)),' tunnel-only'));
    const noUserIP=nicItems.length>0&&userFacing===0;
    warn.hidden=!noUserIP;
    const hasCustom=items.some(x=>(draft[x.ip]||'both')!=='both');
    resetBtn.hidden=!hasCustom;
    dirtyNote.hidden=sameDraft(initial,draft);
    foot.hidden=items.length===0;
    saveBtn.disabled=!items.length||noUserIP;
  }

  function resetAll(){
    for(const x of items)draft[x.ip]='both';
    for(const p of placers)p.sync();
    updateSummary();
  }

  function buildRow(item){
    const ip=item.ip;
    const rowEl=h('div.ipr-row',{'data-role':draft[ip]||'both'});
    const fam=(item.family||(ip.includes(':')?'ipv6':'ipv4')).toLowerCase();
    const famText=fam==='ipv6'?'IPv6':'IPv4';
    const meta=h('div.ipr-meta',null,
      h('span.ipr-ip',null,ip),
      h('div.ipr-tags',null,
        item.iface&&h('span.ipr-tag.ipr-if',null,item.iface),
        h('span.ipr-tag.ipr-fam',{'data-fam':fam},famText),
        item.stale&&h('span.ipr-tag.ipr-stale',null,'not on NIC')));

    const thumb=h('i.ipr-thumb',{'aria-hidden':'true'});
    const group=h('div.ipr-seg',{role:'radiogroup','aria-label':'Role for '+ip,'data-role':draft[ip]||'both'},thumb);
    const btns=[];

    function placeThumb(instant){
      const active=btns.find(b=>b.getAttribute('aria-checked')==='true');
      if(!active||!active.offsetWidth)return;
      if(instant)thumb.style.transition='none';
      thumb.style.width=active.offsetWidth+'px';
      thumb.style.transform='translateX('+active.offsetLeft+'px)';
      thumb.style.opacity='1';
      if(instant){void thumb.offsetWidth;thumb.style.transition=''}
    }

    function syncBtns(roleId){
      rowEl.dataset.role=roleId;
      group.dataset.role=roleId;
      btns.forEach(b=>{
        const on=b.dataset.r===roleId;
        b.setAttribute('aria-checked',String(on));
        b.tabIndex=on?0:-1;
      });
    }

    function pick(roleId){
      draft[ip]=roleId;
      syncBtns(roleId);
      placeThumb(false);
      updateSummary();
    }

    ROLES.forEach((r,idx)=>{
      const checked=(draft[ip]||'both')===r.id;
      const b=h('button',{
        type:'button',
        role:'radio',
        tabindex:checked?'0':'-1',
        'data-r':r.id,
        'aria-checked':String(checked),
        onclick:()=>pick(r.id),
        onkeydown:e=>{
          const prev=e.key==='ArrowLeft'||e.key==='ArrowUp';
          const nextK=e.key==='ArrowRight'||e.key==='ArrowDown';
          if(!prev&&!nextK)return;
          e.preventDefault();
          const next=ROLES[(idx+(nextK?1:-1)+ROLES.length)%ROLES.length];
          pick(next.id);
          btns.find(x=>x.dataset.r===next.id)?.focus();
        }
      },h('i',{'aria-hidden':'true'}),r.label);
      tip(b,()=>r.tip);
      btns.push(b);
      group.append(b);
    });

    placers.push({
      place:instant=>placeThumb(instant),
      sync:()=>{
        syncBtns(draft[ip]||'both');
        placeThumb(false);
      }
    });

    rowEl.append(meta,group);
    return rowEl;
  }

  let ro=null;
  if(typeof ResizeObserver!=='undefined'){
    ro=new ResizeObserver(()=>placers.forEach(p=>p.place(true)));
    ro.observe(body);
    d.addEventListener('close',()=>ro&&ro.disconnect());
  }

  async function load(){
    loaded=false;
    saveBtn.disabled=true;
    warn.hidden=true;
    foot.hidden=true;
    dirtyNote.hidden=true;
    body.replaceChildren(h('div.sk',null,h('i'),h('i'),h('i')));
    const r=await api('ip-roles',apiOpt).catch(()=>null);
    if(!d.open)return;
    if(!r||!r.ok){
      body.replaceChildren(h('div.note.bad',{css:{margin:0}},
        ico('warn'),
        h('div',null,h('b',null,'Could not load IP roles'),h('p',null,(r&&r.j&&r.j.error)||'The server did not answer.')),
        btn('Retry','',load)));
      return;
    }
    const rawIPs=Array.isArray(r.j.ips)?r.j.ips:[];
    const roles=r.j.roles&&typeof r.j.roles==='object'?r.j.roles:{};
    const seen=new Set();
    items=[];
    initial={};
    draft={};
    placers.length=0;
    for(const x of rawIPs){
      if(!x||!x.ip||seen.has(x.ip))continue;
      seen.add(x.ip);
      items.push({ip:x.ip,iface:x.iface||'',family:x.family||'',stale:false});
      const v=roles[x.ip]==='user'||roles[x.ip]==='tunnel'?roles[x.ip]:'both';
      initial[x.ip]=v;
      draft[x.ip]=v;
    }
    for(const [ip,role] of Object.entries(roles)){
      if(seen.has(ip)||(role!=='user'&&role!=='tunnel'))continue;
      seen.add(ip);
      items.push({ip,iface:'',family:ip.includes(':')?'ipv6':'ipv4',stale:true});
      initial[ip]=role;
      draft[ip]=role;
    }
    loaded=true;
    if(!items.length){
      body.replaceChildren(h('p.ipr-empty',null,'No unicast network interfaces were detected on this server.'));
      saveBtn.disabled=true;
      updateSummary();
      return;
    }
    body.replaceChildren(...items.map(buildRow));
    saveBtn.disabled=false;
    updateSummary();
    requestAnimationFrame(()=>placers.forEach(p=>p.place(true)));
  }

  async function save(){
    if(!loaded||saveBtn.disabled)return;
    const payload={};
    for(const x of items){
      const v=draft[x.ip]||'both';
      if(v==='user'||v==='tunnel')payload[x.ip]=v;
    }
    saveBtn.disabled=true;
    const r=await api('ip-roles',{method:'PUT',body:{roles:payload},...apiOpt}).catch(()=>null);
    if(!d.open)return;
    if(!r||!r.ok){
      updateSummary();
      toastErr((r&&r.j&&r.j.error)||'Could not save IP roles.');
      return;
    }
    await loadOverview();
    toast('IP roles saved'+(serverLabel?' for '+serverLabel:''));
    d.close();
  }

  load();
  return d;
}
