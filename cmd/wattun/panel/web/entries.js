// Network views share the native cards, live chart, ribbons and dialogs.
// Actions on a tunnel always open the owning Entry, even for namesakes.
import {h,btn,ib,menu,head,card,small,serverName,live,part,pillOf,pickOne,info,ask,toast,dur,when,copy,rate,rateVal,rateStr,rateUnit} from './ui.js';
import {S,api,act,askMe,entryID,switchEntry,loadOverview,fleetRows,fleetVersions,cityOf,exitLabel,toastErr,jobStarted} from './store.js';
import {ribbons} from './charts.js';
import {plot} from './plot.js';
import {hostBars} from './servers.js';
import {openJob} from './jobs.js';
import {openIPRoles,ipRolePill} from './iproles.js';
import {go} from './app.js';

const bbrTag=b=>b==='bbrv3'&&h('span.tag.bbr',null,'BBRv3');

const entries=()=>S.ov.entries||[];
const entry=id=>entries().find(e=>e.id===id);
const open=(e,page)=>switchEntry(e.id,page);
const status=on=>pillOf(on?'up':'down',on?'Online':'Unreachable');
const count=(n,what)=>n+' '+what+(n===1?'':'s');
const entryNames=e=>(e.tunnels||[]).map(t=>t.name);
const exitName=k=>{const o=S.rawOv||S.ov,lbl=o?.exit_labels?.[k.host];return k.label||(typeof lbl==='string'&&lbl)||o?.geo?.[k.host]?.city||cityOf(k.host)||k.host};
// The native dot display needs a pixel ratio to size its canvas.
const nameplate=(label,fallback)=>globalThis.devicePixelRatio?serverName(label,fallback):serverName(label||fallback);
function tunnelLinks(e,names){
  if(!names.length)return h('span.mut',null,'No tunnels');
  const pills=names.map(n=>h('button.pill.off',{type:'button',css:{border:0,'max-width':'100%'},
    onclick:()=>open(e,'tunnels/'+n)},h('i'),h('span',{css:{overflow:'hidden','text-overflow':'ellipsis'}},n)));
  live(()=>{
    const current=entry(e.id),rows=new Map(fleetRows(current).map(r=>[r.name,r]));
    names.forEach((n,i)=>{
      const r=rows.get(n),t=current?.tunnels?.find(x=>x.name===n);
      const state=!current?.online||!t?'Checking':!t.active?t.enabled?'Down':'Stopped':!r?'Checking':r.metrics&&!r.alive?'No link':'Up';
      const cls=state==='Up'?'up':state==='Down'||state==='No link'?'down':'off';
      const pill=pills[i];
      if(pill.title===state)return;
      pill.className='pill '+cls;
      pill.title=state;
      pill.setAttribute('aria-label',e.label+' · '+n+' · '+state)})});
  return h('span.vias',null,pills)}

async function invite(){
  const r=await act('entries/token',{title:'Make an entry pairing token?',full:true,ok:'Make token',
    confirm:'The first panel to use this token can manage this entry, its tunnels and its paired exit servers. Pairing replaces any previous primary.',
    fields:[{k:'address',label:'Entry IP and panel port',value:location.hostname+(location.port?':'+location.port:':443'),hint:'Use an address reachable from the primary entry, for example 192.0.2.10:8443.'}]});
  if(!r)return;
  const t=h('textarea.in',{rows:4,readonly:true,value:r.token,'aria-label':'Entry pairing token'});
  info('Entry pairing token',h('div.tokb',null,h('div',null,t,btn('Copy the token','pri',()=>copy(r.token),'copy'),
    h('p.hint',null,'Keep this token private. It works once for 10 minutes. On the primary, open Servers, then More for this server and Add an entry server.'))))}
export async function addEntry(){
  const cmd=S.me.cli+' panel on --entry-token';
  const r=await act('entries/add',{title:'Add an entry server',full:true,ok:'Pair entry',
    confirm:['Run this command over SSH on the new entry server to enable its panel and get a token.',
      h('span.kb.set.sm',null,h('code.m.keyt',null,cmd),btn('Copy','',()=>copy(cmd),'copy'))],
    fields:[{k:'label',label:'Entry name',ph:'Tehran-2',hint:'Use letters, numbers, - or _.'},
      {k:'token',area:true,rows:4,label:'Entry pairing token',ph:'wate1:',hint:'Paste the wate1: token within 10 minutes. You can also get one from Servers → More → Make an entry token on the new entry.'}]});
  if(r){toast('Entry paired');await loadOverview()}}
const revoke=()=>act('entries/revoke',{title:'Revoke entry access?',full:true,danger:true,ok:'Revoke',
  confirm:'The primary loses access to this entry. Unused invitations expire now. Tunnels keep running.'}).then(r=>r&&toast('Access revoked'));
export const entryActions=()=>[['plus','Add an entry server',addEntry],['key','Make an entry token',invite],['trash','Revoke entry access',revoke,1]];
async function remove(e){
  const r=await act('entries/'+e.id+'/remove',{title:'Remove '+e.label+'?',full:true,danger:true,ok:'Remove',
    confirm:'Forget its pairing here. Tunnels keep running. To invalidate copies of the key, revoke access on that entry too.'});
  if(r){if(entryID===e.id)switchEntry('','servers');else await loadOverview()}}

export function entryBar(page,part){
  if(!S.ov.entries)return null;
  const global=(page==='overview'||page==='servers')&&part!=='entry';
  if(global)return null;
  if(page==='settings')return h('div.wb.mb',null,h('span.mut',null,'Settings of the primary panel'));
  const target=page==='servers'||page==='overview'?page+'/entry':page;
  return h('div.wb.mb',null,h('span.fl',null,'Entry server'),
    pickOne(entries().map(e=>[e.id,e.label+(e.online?'':' · unreachable')]),entryID,id=>switchEntry(id,target),'Entry server'),
    entryID&&!S.ov.online&&status(false),page==='overview'&&btn('All entries','on-bg',()=>switchEntry(entryID,'overview'),'grid'),btn('All servers','on-bg',()=>switchEntry('','servers'),'server'))}

export function renameButton(kind,id,value){
  const exit=kind==='exit',name=value||(exit?cityOf(id)||id:'Primary');
  const hint=exit?'Leave blank to use the city or host.':id?'Choose a unique entry name.':'Leave blank to use Primary.';
  return ib('pen','Rename '+name,async()=>{
    const r=await act('entries/rename',{title:'Rename '+name,ok:'Save',body:{kind,id},
      fields:[{k:'label',label:'Server name',value,ph:name,hint:'Up to 48 characters. '+hint}]});
    if(r)await loadOverview()})}

function speed(online,read){
  const v=h('b.n',null,'–');
  if(online)live(()=>{v.textContent=rateStr(read())});
  return v}
const entrySpeed=e=>speed(e.online,()=>fleetRows(e).reduce((sum,t)=>sum+t.down,0));
function exitSpeed(k){
  // Identical tunnel names on different entries are separate traffic.
  const routes=k.routes.filter(r=>r.online).map(r=>[r.entry,new Set(r.tunnels)]);
  return speed(k.online,()=>{
    let sum=0;
    for(const [id,names] of routes)
      for(const t of fleetRows(entry(id)))if(names.has(t.name))sum+=t.down;
    return sum})}
const download=(on,value)=>h('div.lrow',null,h('span.mut.sm13',null,'Download'),h('div.ln'+(on?'':'.off')),value);

function entryCard(e){
  const host=()=>entry(e.id)?.host,up=h('span.n'),ip=e.host?.ip||e.host?.ip6;
  const rolePill=ipRolePill(e.ip_roles,e.online?()=>openIPRoles(e.id,e.label):null);
  if(e.online)live(()=>{const t=host()?.uptime_s;up.textContent=t?(ip?' · ':'')+'up '+dur(t):''});
  return card('c6.srv',[e.id?'Entry server':'Primary entry',small(e.host?.version),bbrTag(e.host?.bbr)],status(e.online),
    h('div',null,nameplate(e.label,cityOf(e.host?.ip)||e.host?.name),h('p.mut.sm13',null,h('span.m',null,ip),up)),
    download(e.online,entrySpeed(e)),
    e.online?hostBars(host):h('p.mut',null,e.seen?'Last seen '+when(e.seen):'Waiting for the first reading.'),
    h('div.kv',null,h('span',null,'Tunnels'),tunnelLinks(e,entryNames(e))),
    rolePill&&h('div.kv.ipr-kv',null,h('span',null,'IP roles'),rolePill),
    h('div.wb.end',null,e.online&&btn('Tunnels','',()=>open(e,'tunnels'),'route'),e.online&&btn('Manage','',()=>open(e,'servers/entry'),'gear'),
      e.online&&btn('IP roles','ipr-act',()=>openIPRoles(e.id,e.label),'stack'),
      renameButton('entry',e.id,e.label),e.id&&ib('trash','Remove '+e.label,()=>remove(e))))}

async function postEntry(path,body,entryId,title,auth){
  const b={...(body||{}),...(auth||{})};
  for(let i=0;i<4;i++){
    const r=await api(path,{method:'POST',body:b,entry:entryId}).catch(()=>null);
    if(!r)return {ok:false,err:'No answer from the server.'};
    if(r.ok)return {ok:true,j:r.j};
    if(r.status===403&&r.j?.reauth){
      const v=await askMe(title||'Confirm',{full:true,err:r.j.error});
      if(!v)return {ok:false,cancelled:true};
      Object.assign(b,v);
      if(auth)Object.assign(auth,v);
      continue;
    }
    return {ok:false,err:r.j?.error||('Failed ('+r.status+').')};
  }
  return {ok:false,err:'Confirmation failed.'};
}
function trackJobs(list){
  const jobs=list.filter(x=>x.ok&&x.job);
  for(const x of jobs)if(x.entry===entryID)jobStarted(x.job);
  return jobs;
}

function manageExit(button,k){
  const routes=k.routes.filter(r=>r.online),manage=r=>switchEntry(r.entry,'servers/entry/'+r.host);
  if(!routes.length)return go('servers');
  if(routes.length===1)return manage(routes[0]);
  menu(button,routes.map(r=>['server','Manage via '+(entry(r.entry)?.label||r.entry||'Primary'),()=>manage(r)]))}
async function linkExitToEntry(k){
  const paired=new Set(k.routes.filter(r=>r.online).map(r=>r.entry));
  const targets=entries().filter(e=>e.online&&!paired.has(e.id));
  if(!targets.length)return toast('This exit server is already linked to every online entry.');
  const via=k.routes.find(r=>r.online);
  if(!via)return toastErr('No online route to '+exitName(k)+'.');
  const v=await ask('Link '+exitName(k)+' to entry',{ok:'Link now',
    text:'Fetches the pairing credentials from '+exitName(k)+' over its encrypted channel and pairs it to the selected entry servers — no SSH needed.',
    fields:targets.map((e,i)=>({k:'e'+i,label:e.label+(e.id?'':' (Primary)'),check:true,value:true}))});
  if(!v)return;
  const picked=targets.filter((_,i)=>v['e'+i]);
  if(!picked.length)return toastErr('Select at least one entry server.');
  const auth={};
  const tr=await postEntry('kharej/'+encodeURIComponent(via.host)+'/token',{},via.entry,'Link '+exitName(k),auth);
  if(tr.cancelled)return;
  if(!tr.ok||!tr.j?.token)return toastErr(tr.err||'Could not fetch token from '+exitName(k)+' (update the exit server to custom.16+ first).');
  const {token,claim}=tr.j;
  const res=[];
  for(const e of picked){
    const r=await postEntry('kharej-add',{token,claim:claim||''},e.id,'Link '+exitName(k),auth);
    if(r.cancelled)return;
    res.push({e,entry:e.id,ok:r.ok,job:r.j?.job,err:r.err});
  }
  const jobs=trackJobs(res);
  const bad=res.filter(x=>!x.ok);
  if(bad.length===res.length)return toastErr(bad.map(x=>x.e.label+': '+(x.err||'failed')).join('; '));
  if(jobs.length===1&&!bad.length){
    const x=jobs[0];
    if(x.entry===entryID)openJob(x.job);else switchEntry(x.entry,'jobs/'+x.job);
  }else{
    toast(bad.length?'Linked on '+(res.length-bad.length)+' of '+res.length+' entries ('+bad.map(x=>x.e.label).join(', ')+' failed)':'Linking '+exitName(k)+' to '+res.length+' '+(res.length===1?'entry':'entries'),bad.length>0);
  }
  loadOverview()}
export async function linkExistingExitTo(targetEntryId,targetLabel){
  const allExits=S.rawOv?.exits||[];
  const avail=allExits.filter(k=>k.routes.some(r=>r.online)&&!k.routes.some(r=>r.entry===targetEntryId&&r.online));
  if(!avail.length)return toast('Every online exit server is already linked to '+(targetLabel||'this entry')+'.');
  const v=await ask('Link existing exit to '+(targetLabel||'this entry'),{ok:'Link now',
    text:'Pick one or more exit servers already paired in this panel — no SSH or token copy-paste needed.',
    fields:avail.map((k,i)=>({k:'x'+i,label:exitName(k)+' ('+k.host+')',check:true,value:avail.length===1}))});
  if(!v)return;
  const picked=avail.filter((_,i)=>v['x'+i]);
  if(!picked.length)return toastErr('Select at least one exit server.');
  const auth={},res=[];
  for(const k of picked){
    const via=k.routes.find(r=>r.online);
    const tr=await postEntry('kharej/'+encodeURIComponent(via.host)+'/token',{},via.entry,'Link '+exitName(k),auth);
    if(tr.cancelled)return;
    if(!tr.ok||!tr.j?.token){res.push({k,entry:targetEntryId,ok:false,err:tr.err||'token fetch failed'});continue}
    const r=await postEntry('kharej-add',{token:tr.j.token,claim:tr.j.claim||''},targetEntryId,'Link '+exitName(k),auth);
    if(r.cancelled)return;
    res.push({k,entry:targetEntryId,ok:r.ok,job:r.j?.job,err:r.err});
  }
  const jobs=trackJobs(res);
  const bad=res.filter(x=>!x.ok);
  if(bad.length===res.length)return toastErr(bad.map(x=>exitName(x.k)+': '+(x.err||'failed')).join('; '));
  if(jobs.length===1&&!bad.length){
    const x=jobs[0];
    if(x.entry===entryID)openJob(x.job);else switchEntry(x.entry,'jobs/'+x.job);
  }else{
    toast(bad.length?'Linked '+(res.length-bad.length)+' of '+res.length+' ('+bad.map(x=>exitName(x.k)).join(', ')+' failed)':'Linking '+res.length+' exit '+(res.length===1?'server':'servers')+' to '+(targetLabel||'this entry'),bad.length>0);
  }
  loadOverview()}
function exitCard(k,index){
  // The slot and its routes are keyed together, even when two exits share a dial host.
  const host=()=>S.ov.exits?.[index]?.res;
  const label=k.label||exitLabel(k.host);
  const paired=new Set(k.routes.filter(r=>r.online).map(r=>r.entry));
  const canLink=k.routes.some(r=>r.online)&&entries().some(e=>e.online&&!paired.has(e.id));
  return card('c6.srv.ex',['Exit server',bbrTag(k.res?.bbr)],status(k.online),
    h('div',null,nameplate(label,cityOf(k.host)||k.host),
      h('p.mut.sm13',null,h('span.m',null,k.host),k.version&&' · version '+k.version)),
    download(k.online,exitSpeed(k)),k.res&&hostBars(host),
    h('div.kts',null,k.routes.map(r=>{
      const e=entry(r.entry),lbl=e?.label||r.entry||'Primary';
      return h('div.kv',null,h('span.lgn',{css:{'overflow-wrap':'anywhere'}},
        h('i.d',{title:r.online?'Online':'Unreachable',css:{color:r.online?'var(--green)':'var(--red)'}}),lbl),
        e?tunnelLinks(e,r.tunnels):h('span.mut',null,'–'))})),
    h('div.wb.end',null,canLink&&btn('Link to entry','on-bg',()=>linkExitToEntry(k),'plus'),
      k.routes.some(r=>r.online)&&btn('Manage','',ev=>manageExit(ev.currentTarget,k),'gear'),
      renameButton('exit',k.host,label)))}
export async function checkFleet(){
  const r=await act('entries/update-check');
  if(!r)return;
  await loadOverview();
  toast('Latest known fleet version is '+r.latest+'.')}
export const updateFleet=()=>act('entries/update-all',{title:'Update all servers?',ok:'Update all',full:true,
  confirm:'Only outdated servers update. Shared exits update once each, then online peer entries start their updates. The primary entry updates last. Tunnels restart and open connections may drop. This page reconnects automatically.'});
export async function addExitFleet(){
  const online=entries().filter(e=>e.online);
  if(!online.length)return toastErr('No entry server is online.');
  const v=await ask('Add an exit server',{ok:'Add server',
    text:'Pairs this exit server with the selected entry servers and tests which carriers work on each.',
    fields:[
      {k:'token',label:'Pairing token of the exit server',area:true,rows:3,ph:'wat1:',hint:'On the exit server run '+((S.me&&S.me.cli)||'the installer')+' and press t, or open its panel under Servers.'},
      ...online.map((e,i)=>({k:'e'+i,label:e.label+(e.id?'':' (Primary)'),check:true,value:true}))]});
  if(!v)return;
  const token=(v.token||'').trim();
  if(!token)return toastErr('Paste the pairing token first.');
  const picked=online.filter((_,i)=>v['e'+i]);
  if(!picked.length)return toastErr('Select at least one entry server.');
  const auth={},res=[];
  for(const e of picked){
    const r=await postEntry('kharej-add',{token},e.id,'Add exit server',auth);
    if(r.cancelled)return;
    res.push({e,entry:e.id,ok:r.ok,job:r.j?.job,err:r.err});
  }
  const jobs=trackJobs(res);
  const bad=res.filter(x=>!x.ok);
  if(bad.length===res.length)return toastErr(bad.map(x=>x.e.label+': '+(x.err||'failed')).join('; '));
  if(jobs.length===1&&!bad.length){
    const x=jobs[0];
    if(x.entry===entryID)openJob(x.job);else switchEntry(x.entry,'jobs/'+x.job);
  }else{
    toast(bad.length?'Started on '+(res.length-bad.length)+' of '+res.length+' entries ('+bad.map(x=>x.e.label).join(', ')+' failed)':'Pairing started on '+res.length+' '+(res.length===1?'entry':'entries'),bad.length>0);
  }
  loadOverview()}
const section=(title,n)=>h('div.srv-sec.c12',null,h('span.fl',{css:{margin:0}},title),small(n));
// Only card structure belongs in the keys. Gauges and tunnel status read the latest snapshot on each tick.
const entryKey=e=>[e.label,e.online,e.online?0:e.seen,e.host?.name,e.host?.ip,e.host?.ip6,cityOf(e.host?.ip),
  e.host?.version,e.host?.bbr,e.ip_roles,entryNames(e)];
const exitKey=k=>[k.host,k.label,exitLabel(k.host),cityOf(k.host),k.online,k.version,!!k.res,k.res?.bbr,
  entries().filter(e=>e.online).map(e=>e.id),
  k.routes.map(r=>[r.entry,entry(r.entry)?.label||r.entry||'Primary',r.host,r.online,r.tunnels])];
export function allServers(){
  const E=entries(),X=S.ov.exits||[],{latest,behind,manual}=fleetVersions(),n=behind.length;
  const summary=count(E.length,'entry server')+' · '+count(X.length,'exit server')+
    (latest?' · Latest version '+latest:'')+(n?' · '+n+' behind':'')+
    (manual.length?' · Update '+manual.join(', ')+' from the exit console.':'');
  return [head('Servers',summary,
    n>0&&btn('Update all','pri',updateFleet,'down'),btn('Check for updates','on-bg',checkFleet,'restart'),
    btn('Add entry','on-bg',addEntry,'plus'),btn('Add exit',n?'on-bg':'pri',addExitFleet,'plus'),
    ib('more','Entry pairing',ev=>menu(ev.currentTarget,entryActions().slice(1)))),
    h('div.grid',null,section('Entry servers',E.length),
      E.map(e=>part('entry-'+e.id,entryKey(e),()=>entryCard(e))),
      section('Exit servers',X.length),
      X.length?X.map((k,i)=>part('exit-'+i,exitKey(k),()=>exitCard(k,i))):
        card('c12','No exit server yet',btn('Add exit','',addExitFleet,'plus'),h('p.mut',null,'Pair an exit server with one or more entries using its token.')))]}

function networkChart(){
  const dn=h('span.n'),up=h('b.n'),cn=h('b.n'),count=h('b.n');
  const series=(key,c)=>({c,p:(S.network||[]).map(x=>[x.t,rateVal(x[key])])});
  const ch=plot(()=>({id:'network',live:true,beat:S.t,span:300,step:1,
    series:[series('down','var(--green)'),series('up','var(--blue)')]}),{key:'network',label:'All entries over the last five minutes',h:200});
  live(()=>{const x=S.total||{};dn.textContent=rate(x.down);up.textContent=rateStr(x.up);cn.textContent=x.conns??'–';
    count.textContent=x.count==null?'–':x.upCount+' of '+x.count;ch.redraw()});
  return card('c8',['Speed now',small('all entries')],small('Last 5 min'),
    h('div.liveh',null,h('div.big.lbig.dn',null,dn,h('span.u',null,rateUnit()+' down')),
      h('div.st',null,h('div',null,h('span',null,'Upload'),up),h('div',null,h('span',null,'Connections'),cn),
        h('div',null,h('span',null,'Tunnels up'),count))),ch)}

function needsCard(alerts){
  return card('c4',['Needs you',small(alerts.length)],null,
    alerts.length?alerts.map(([e,text,bad])=>h('div.set.sm.need.'+(bad?'bad':'warn'),null,
      h('div',{css:{'overflow-wrap':'anywhere'}},h('b',null,h('i.d'),e.label),h('p',null,text)),
      btn('Open','',()=>e.online?open(e,'activity'):go('servers')))):
    h('div.calm',null,h('div.calmd',{'aria-hidden':'true'},Array.from({length:35},(_,i)=>h('i',{css:{'--x':i%7,'--y':Math.floor(i/7)}}))),
      h('p',null,'No active alerts.')))}
function summaryRow(name,detail,online,value,action){
  return h('button.xr',{type:'button',onclick:action},
    h('i.d',{css:{color:online?'var(--green)':'var(--red)'}}),
    h('span',{css:{'grid-column':'span 2','overflow-wrap':'anywhere'}},h('b',{dir:'auto'},name),h('em',null,detail)),
    online?value:h('span.mut.sm13',null,'Unreachable'))}
const onlineCount=servers=>small(servers.filter(x=>x.online).length+' of '+servers.length+' online');
function entrySummary(E){
  return card('c6',['Entry servers',onlineCount(E)],btn('Servers','',()=>go('servers'),'server'),
    h('div.xs',null,E.map(e=>summaryRow(e.label,[e.host?.ip||e.host?.ip6,count(e.tunnels?.length||0,'tunnel')].filter(Boolean).join(' · '),
      e.online,entrySpeed(e),()=>open(e,'overview/entry')))))}
function exitSummary(X){
  return card('c12',['Exit servers',onlineCount(X)],btn('Add exit','',addExitFleet,'plus'),
    X.length?h('div.xs',null,X.map(k=>summaryRow(exitName(k),
      [exitName(k)!==k.host&&k.host,k.routes.map(r=>entry(r.entry)?.label||r.entry||'Primary').join(', ')].filter(Boolean).join(' · '),
      k.online,exitSpeed(k),ev=>manageExit(ev.currentTarget,k)))):h('p.mut',null,'No exit server paired yet.'))}
export function allOverview(){
  const E=entries(),X=S.ov.exits||[],tunnelCount=E.reduce((n,e)=>n+(e.tunnels?.length||0),0);
  const alerts=E.flatMap(e=>e.online?(e.alerts||[]).map(a=>[e,a.text,['down','crash','kharej'].includes(a.kind)]):[[e,'Entry unreachable',true]]);
  const W=E.flatMap(e=>e.online?(e.watchdog||[]).map(w=>({...w,name:e.label+' · '+w.name,off:!e.tunnels?.find(t=>t.name===w.name)?.active})):[]);
  const summary=count(tunnelCount,'tunnel')+' · '+E.filter(e=>e.online).length+' of '+E.length+' entry servers online';
  return [head('Overview',summary,
    S.ov.tg_on&&h('button.pill.up.tg-pill',{type:'button',onclick:()=>go('settings/alerts')},h('i'),'Telegram alerts on'),
    btn('Manage tunnels','pri',()=>go('tunnels'),'route')),
    h('div.grid.ov',null,part('network',1,networkChart),
      part('fleet-alerts',alerts.map(([e,text,bad])=>[e.id,e.label,e.online,text,bad]),()=>needsCard(alerts)),
      part('fleet-uptime',[W.map(w=>[w.name,w.outages,w.ongoing_since,w.off,!!w.seen]),Math.floor(Date.now()/300000)],
        ()=>card('c6',['Uptime',small('last 24 h')],null,W.length?ribbons(W):h('p.mut',null,'No readings yet.'))),
      part('fleet-entries',E.map(e=>[e.id,e.label,e.online,e.host?.ip,e.host?.ip6,e.tunnels?.length]),()=>entrySummary(E)),
      part('fleet-exits',X.map(exitKey),()=>exitSummary(X)))]}
