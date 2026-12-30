// Per-server IP role assignment: User (user configs & ports only), Tunnel (Iran <-> Exit only), or Both (default).
import {h,ico,btn,ib,tip,dlg,fx,toast} from './ui.js';
import {api,loadOverview,toastErr} from './store.js';

const ROLES=[
  {id:'user',label:'User',color:'var(--violet)',tip:'User configs only — user ports bind here'},
  {id:'tunnel',label:'Tunnel',color:'var(--green)',tip:'Iran ⇄ Exit only — user ports never bind here'},
  {id:'both',label:'Both',color:'var(--dim)',tip:'Default — accepts user ports and tunnel traffic'}
];

const RULES=[
  'dialog.ipr-dlg{width:min(640px,calc(100vw - 24px));display:flex;flex-direction:column;gap:0;overflow:hidden}',
  '.ipr-hd{display:flex;align-items:flex-start;justify-content:space-between;gap:12px}',
  '.ipr-hd h2{display:flex;align-items:center;gap:8px;flex-wrap:wrap;margin:0}',
  '.ipr-srv{font-size:12.5px;font-weight:500;color:var(--mut);background:var(--well);border:1px solid var(--line);padding:2px 9px;border-radius:999px;line-height:1.5}',
  '.ipr-sub{color:var(--mut);font-size:13.5px;line-height:1.45;margin:6px 0 14px}',
  '.ipr-leg{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:8px;margin-bottom:14px}',
  '.ipr-li{display:flex;align-items:flex-start;gap:8px;padding:9px 11px;border-radius:13px;background:var(--well);border:1px solid var(--line);font-size:12px;line-height:1.35;color:var(--mut)}',
  '.ipr-li b{display:block;color:var(--fg);font-weight:550;font-size:12.5px;margin-bottom:1px}',
  '.ipr-li i{width:7px;height:7px;border-radius:50%;flex:none;margin-top:4px}',
  '.ipr-li[data-r=user] i{background:var(--violet)}',
  '.ipr-li[data-r=tunnel] i{background:var(--green)}',
  '.ipr-li[data-r=both] i{background:var(--dim)}',
  '.ipr-body{display:flex;flex-direction:column;gap:10px;min-height:84px;max-height:min(46dvh,380px);overflow-y:auto;padding:2px 2px 4px;scrollbar-gutter:stable}',
  '.ipr-row{display:flex;align-items:center;justify-content:space-between;gap:14px;padding:12px 14px;border-radius:16px;background:var(--well);border:1px solid var(--line);transition:background .2s,border-color .22s}',
  '.ipr-row[data-role=user]{background:color-mix(in srgb,var(--violet) 7%,var(--well));border-color:color-mix(in srgb,var(--violet) 34%,var(--line))}',
  '.ipr-row[data-role=tunnel]{background:color-mix(in srgb,var(--green) 7%,var(--well));border-color:color-mix(in srgb,var(--green) 34%,var(--line))}',
  '.ipr-meta{min-width:0;display:flex;flex-direction:column;gap:5px}',
  '.ipr-ip{font-family:var(--mono);font-size:14px;font-weight:500;letter-spacing:-.01em;color:var(--fg);overflow-wrap:anywhere;user-select:all}',
  '.ipr-tags{display:flex;align-items:center;gap:6px;flex-wrap:wrap}',
  '.ipr-tag{display:inline-flex;align-items:center;height:20px;padding:0 7px;border-radius:7px;font-size:11.5px;line-height:1;background:var(--card);border:1px solid var(--line);color:var(--mut)}',
  '.ipr-tag.ipr-if{font-family:var(--mono);font-size:11px}',
  '.ipr-tag.ipr-fam{font-weight:550;letter-spacing:.01em}',
  '.ipr-tag.ipr-fam[data-fam=ipv6]{color:var(--blue);border-color:color-mix(in srgb,var(--blue) 28%,var(--line))}',
  '.ipr-tag.ipr-stale{color:var(--orangeT);background:var(--orangeB);border-color:transparent}',
  '.ipr-seg{position:relative;display:inline-grid;grid-template-columns:repeat(3,minmax(66px,1fr));align-items:center;padding:3px;border-radius:999px;background:var(--card);border:1px solid var(--line);flex:none}',
  '.ipr-thumb{position:absolute;left:0;top:3px;bottom:3px;border-radius:999px;background:var(--hover);box-shadow:inset 0 0 0 1px var(--line2);opacity:0;pointer-events:none;transition:transform .36s var(--spring),width .28s var(--ease),background .22s,box-shadow .22s}',
  ':root[data-theme=light] .ipr-thumb{background:#fff;box-shadow:0 1px 3px rgba(0,0,0,.1),inset 0 0 0 1px var(--line2)}',
  '.ipr-seg[data-role=user] .ipr-thumb{background:color-mix(in srgb,var(--violet) 20%,var(--card));box-shadow:inset 0 0 0 1px color-mix(in srgb,var(--violet) 46%,transparent)}',
  '.ipr-seg[data-role=tunnel] .ipr-thumb{background:color-mix(in srgb,var(--green) 18%,var(--card));box-shadow:inset 0 0 0 1px color-mix(in srgb,var(--green) 46%,transparent)}',
  ':root[data-theme=light] .ipr-seg[data-role=user] .ipr-thumb{background:color-mix(in srgb,var(--violet) 14%,#fff);box-shadow:0 1px 2px rgba(0,0,0,.06),inset 0 0 0 1px color-mix(in srgb,var(--violet) 42%,transparent)}',
  ':root[data-theme=light] .ipr-seg[data-role=tunnel] .ipr-thumb{background:var(--greenB);box-shadow:0 1px 2px rgba(0,0,0,.06),inset 0 0 0 1px color-mix(in srgb,var(--green) 42%,transparent)}',
  '.ipr-seg button{position:relative;z-index:1;display:inline-flex;align-items:center;justify-content:center;gap:5px;height:30px;padding:0 11px;border:0;border-radius:999px;background:none;color:var(--mut);font-size:12.5px;font-weight:500;white-space:nowrap;transition:color .18s}',
  '.ipr-seg button:hover{color:var(--fg)}',
  '.ipr-seg button:focus-visible{outline:2px solid var(--fg);outline-offset:-2px}',
  '.ipr-seg button i{width:6px;height:6px;border-radius:50%;flex:none;opacity:.55;transition:opacity .18s,transform .24s var(--spring)}',
  '.ipr-seg button[data-r=user] i{background:var(--violet)}',
  '.ipr-seg button[data-r=tunnel] i{background:var(--green)}',
  '.ipr-seg button[data-r=both] i{background:var(--dim)}',
  '.ipr-seg button[aria-checked=true]{color:var(--fg)}',
  '.ipr-seg button[aria-checked=true] i{opacity:1;transform:scale(1.15)}',
  '.ipr-seg button[data-r=user][aria-checked=true]{color:var(--violet)}',
  '.ipr-seg button[data-r=tunnel][aria-checked=true]{color:var(--greenT)}',
  '.ipr-warn{margin-top:12px!important;padding:11px 14px!important;border-radius:14px!important;font-size:13px!important}',
  '.ipr-foot{display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap;margin-top:14px;padding-top:12px;border-top:1px solid var(--line);font-size:13px;color:var(--mut)}',
  '.ipr-stats{display:flex;align-items:center;gap:14px;flex-wrap:wrap}',
  '.ipr-stat{display:inline-flex;align-items:center;gap:6px}',
  '.ipr-stat i{width:7px;height:7px;border-radius:50%;flex:none}',
  '.ipr-stat b{color:var(--fg);font-weight:550}',
  '.ipr-stat small{color:var(--dim);font-size:12px}',
  '.ipr-dlg .fx{align-items:center;margin-top:16px}',
  '.ipr-dirty{margin-right:auto;font-size:12.5px;color:var(--mut)}',
  '.ipr-empty{padding:24px 12px;text-align:center;color:var(--mut);font-size:13.5px}',
  '.ipr-pill{display:inline-flex;align-items:center;gap:6px;height:24px;padding:0 10px;border-radius:999px;font-size:12px;font-weight:500;line-height:1;white-space:nowrap;border:1px solid var(--line2);background:var(--well);color:var(--fg);transition:background .15s,border-color .15s,transform .2s var(--spring)}',
  'button.ipr-pill:hover{background:var(--hover);border-color:var(--dim)}',
  'button.ipr-pill:active{transform:scale(.97)}',
  '.ipr-pill.u-only{background:color-mix(in srgb,var(--violet) 13%,var(--well));border-color:color-mix(in srgb,var(--violet) 34%,transparent);color:var(--violet)}',
  '.ipr-pill.t-only{background:var(--greenB);border-color:color-mix(in srgb,var(--green) 34%,transparent);color:var(--greenT)}',
  '.ipr-dots{display:inline-flex;align-items:center;gap:3px}',
  '.ipr-dots i{width:6px;height:6px;border-radius:50%;display:block}',
  '.ipr-dots i.u{background:var(--violet)}',
  '.ipr-dots i.t{background:var(--green)}',
  '@media(max-width:600px){.ipr-leg{grid-template-columns:1fr;gap:6px}.ipr-row{flex-direction:column;align-items:stretch;gap:10px}.ipr-seg{width:100%}}'
];

let cssInjected=false;
function ensureCSS(){
  if(cssInjected||typeof document==='undefined')return;
  cssInjected=true;
  if(document.querySelector?.('#wt-iproles-css'))return;
  let applied=false;
  try{
    const sheet=[...(document.styleSheets||[])].find(s=>{
      try{return s.href&&s.cssRules!=null}catch{return false}
    });
    if(sheet){
      let count=0;
      for(const r of RULES){
        try{sheet.insertRule(r,sheet.cssRules.length);count++}catch{}
      }
      applied=count===RULES.length;
    }
  }catch{}
  try{
    const el=document.createElement('style');
    el.id='wt-iproles-css';
    if(!applied)el.textContent=RULES.join('\n');
    (document.head||document.documentElement||document.body)?.append?.(el);
  }catch{}
}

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
  ensureCSS();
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
  ensureCSS();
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
    warn.hidden=!(nicItems.length>0&&userFacing===0);
    const hasCustom=items.some(x=>(draft[x.ip]||'both')!=='both');
    resetBtn.hidden=!hasCustom;
    dirtyNote.hidden=sameDraft(initial,draft);
    foot.hidden=items.length===0;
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

    function pick(roleId){
      draft[ip]=roleId;
      rowEl.dataset.role=roleId;
      group.dataset.role=roleId;
      btns.forEach(b=>b.setAttribute('aria-checked',String(b.dataset.r===roleId)));
      placeThumb(false);
      updateSummary();
    }

    ROLES.forEach((r,idx)=>{
      const b=h('button',{
        type:'button',
        role:'radio',
        'data-r':r.id,
        'aria-checked':String((draft[ip]||'both')===r.id),
        onclick:()=>pick(r.id),
        onkeydown:e=>{
          if(e.key!=='ArrowLeft'&&e.key!=='ArrowRight')return;
          e.preventDefault();
          const next=ROLES[(idx+(e.key==='ArrowRight'?1:-1)+ROLES.length)%ROLES.length];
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
        const cur=draft[ip]||'both';
        rowEl.dataset.role=cur;
        group.dataset.role=cur;
        btns.forEach(b=>b.setAttribute('aria-checked',String(b.dataset.r===cur)));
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
    if(!loaded)return;
    const payload={};
    for(const x of items){
      const v=draft[x.ip]||'both';
      if(v==='user'||v==='tunnel')payload[x.ip]=v;
    }
    saveBtn.disabled=true;
    const r=await api('ip-roles',{method:'PUT',body:{roles:payload},...apiOpt}).catch(()=>null);
    if(!d.open)return;
    if(!r||!r.ok){
      saveBtn.disabled=false;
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
