// Network views share the native cards, live chart, ribbons and dialogs.
// Actions on a tunnel always open the owning Entry, even for namesakes.
import {h,btn,ib,menu,head,card,small,live,part,pillOf,pickOne,info,ask,toast,rate,mb,when,copy} from './ui.js';
import {S,api,act,entryID,switchEntry,loadOverview,fleetRows,fleetVersions,cityOf,exitLabel,toastErr} from './store.js';
import {ribbons} from './charts.js';
import {plot} from './plot.js';
import {hostBars} from './servers.js';
import {go} from './app.js';

const bbrTag=b=>b==='bbrv3'&&h('span.tag.bbr',null,'BBRv3');

const entries=()=>S.ov.entries||[];
const entry=id=>entries().find(e=>e.id===id);
const open=(e,page)=>switchEntry(e.id,page);
const status=on=>pillOf(on?'up':'down',on?'Online':'Unreachable');
const link=(label,fn)=>h('button.lk',{type:'button',onclick:fn},label);
function tunnelLinks(e,names){
  const dots=names.map(()=>h('i.d'));
  live(()=>{
    const rows=new Map(fleetRows(e).map(r=>[r.name,r]));
    names.forEach((n,i)=>{
      const r=rows.get(n),t=e.tunnels?.find(x=>x.name===n);
      const state=!e.online||!r||!t?'Checking':!t.active?t.enabled?'Down':'Stopped':r.metrics&&!r.alive?'No link':'Up';
      dots[i].style.color=state==='Up'?'var(--green)':state==='Down'||state==='No link'?'var(--red)':'var(--dim)';
      dots[i].title=state})});
  return h('span.vias',null,names.map((n,i)=>link([dots[i],n],()=>open(e,'tunnels/'+n))))}
const list=(e,names)=>names.length?tunnelLinks(e,names):h('span.mut',null,'No tunnels');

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

function entryCard(e){
  const t=e.tunnels||[],speed=h('span.n');
  live(()=>{speed.textContent=e.online?rate(fleetRows(e).reduce((s,r)=>s+r.down,0))+' MB/s':'–'});
  return card('c6.srv',[e.label,small(e.id?'Entry server':'Primary entry')],status(e.online),
    h('p.mut.mb',null,[e.host.name,e.host.ip,e.host.version].filter(Boolean).join(' · '),bbrTag(e.host.bbr)),
    e.online?hostBars(()=>entry(e.id)?.host):h('p.mut',null,e.seen?'Last seen '+when(e.seen):'Waiting for the first reading.'),
    h('div.kv',null,'Download',speed),h('div.kv',null,'Tunnels',list(e,t.map(x=>x.name))),
    h('div.wb.end',null,e.online&&btn('Tunnels','',()=>open(e,'tunnels'),'route'),e.online&&btn('Manage','',()=>open(e,'servers/entry'),'gear'),
      renameButton('entry',e.id,e.label),e.id&&ib('trash','Remove '+e.label,()=>remove(e))))}
function exitCard(k){
  const speed=h('span.n');
  live(()=>{
    let sum=0;
    for(const r of k.routes)if(r.online){
      const names=new Set(r.tunnels);
      for(const t of fleetRows(entry(r.entry)))if(names.has(t.name))sum+=t.down}
    speed.textContent=k.online?rate(sum)+' MB/s':'–'});
  return card('c6.srv.ex',[k.label||cityOf(k.host)||'Exit server',small(k.host),bbrTag(k.res&&k.res.bbr)],status(k.online),
    k.version&&h('div.kv',null,'Version',h('span.n',null,k.version)),
    k.res&&hostBars(()=>k.res),h('div.kv',null,'Download',speed),
    k.routes.map(r=>{const e=entry(r.entry);return h('div.kv',null,
      h('span',null,link(e.label,()=>open(e,'servers/entry/'+r.host)),!r.online&&' · unreachable'),list(e,r.tunnels))}),
    h('div.wb.end',null,renameButton('exit',k.host,k.label||exitLabel(k.host)),k.routes.filter(r=>r.online).map(r=>btn('Manage via '+entry(r.entry).label,'',()=>switchEntry(r.entry,'servers/entry/'+r.host)))))}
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
  const res=await Promise.all(picked.map(async e=>{
    const r=await api('kharej-add',{method:'POST',body:{token},entry:e.id}).catch(()=>null);
    return {e,ok:!!(r&&r.ok),err:r&&r.j&&r.j.error}}));
  const bad=res.filter(x=>!x.ok);
  if(bad.length===res.length)return toastErr(bad.map(x=>x.e.label+': '+(x.err||'failed')).join('; '));
  toast(bad.length?'Started on '+(res.length-bad.length)+' of '+res.length+' entries ('+bad.map(x=>x.e.label).join(', ')+' failed)':'Pairing started on '+res.length+' '+(res.length===1?'entry':'entries'),bad.length>0);
  loadOverview()}
export function allServers(){
  const X=S.ov.exits||[],{latest,behind,manual}=fleetVersions(),n=behind.length;
  const summary=entries().length+' entry servers · '+X.length+' exit servers'+
    (latest?' · Latest version '+latest:'')+(n?' · '+n+' behind':'')+
    (manual.length?' · Update '+manual.join(', ')+' from the exit console.':'');
  return [head('Servers',summary,
    n>0&&btn('Update all','pri',updateFleet,'down'),btn('Check for updates','on-bg',checkFleet,'restart'),
    btn('Add an entry server','on-bg',addEntry,'plus'),btn('Add an exit server',n?'on-bg':'pri',addExitFleet,'plus'),
    ib('more','Entry pairing',ev=>menu(ev.currentTarget,entryActions().slice(1)))),
    h('div.grid',null,entries().map(e=>part('entry-'+e.id,[e.online,e.host,e.tunnels,e.label,e.online?0:e.seen],()=>entryCard(e))),X.map((k,i)=>part('exit-'+i,[k,cityOf(k.host),entries().map(e=>[e.id,e.label,e.tunnels])],()=>exitCard(k))))]}

function networkChart(){
  const dn=h('span.n'),up=h('b.n'),cn=h('b.n'),count=h('b.n');
  const series=(key,c)=>({c,p:(S.network||[]).map(x=>[x.t,mb(x[key])])});
  const ch=plot(()=>({id:'network',live:true,beat:S.t,span:300,step:1,
    series:[series('down','var(--green)'),series('up','var(--blue)')]}),{key:'network',label:'All entries over the last five minutes',h:200});
  live(()=>{const x=S.total||{};dn.textContent=rate(x.down);up.textContent=rate(x.up)+' MB/s';cn.textContent=x.conns??'–';
    count.textContent=x.count==null?'–':x.upCount+' of '+x.count;ch.redraw()});
  return card('c8',['Speed now',small('all entries')],small('Last 5 min'),
    h('div.liveh',null,h('div.big.lbig.dn',null,dn,h('span.u',null,'MB/s down')),
      h('div.st',null,h('div',null,h('span',null,'Upload'),up),h('div',null,h('span',null,'Connections'),cn),
        h('div',null,h('span',null,'Tunnels up'),count))),ch)}
export function allOverview(){
  const E=entries(),T=E.flatMap(e=>e.tunnels||[]),alerts=E.flatMap(e=>e.online?(e.alerts||[]).map(a=>[e,a.text]):[[e,'Entry unreachable']]);
  const W=E.flatMap(e=>e.online?(e.watchdog||[]).map(w=>({...w,name:e.label+' · '+w.name,off:!e.tunnels.find(t=>t.name===w.name)?.active})):[]);
  return [head('Overview',T.length+' tunnels · '+E.filter(e=>e.online).length+' of '+E.length+' entry servers online',
    S.ov.tg_on&&h('button.pill.up.tg-pill',{type:'button',onclick:()=>go('settings/alerts')},h('i'),'Telegram alerts on'),
    pickOne([['*','All entries'],...E.map(e=>[e.id,e.label])],'*',id=>id!=='*'&&switchEntry(id,'overview/entry'),'Entry overview'),
    btn('Manage tunnels','pri',()=>switchEntry(entryID,'tunnels'),'route')),
    h('div.grid.ov',null,part('network',1,networkChart),
      card('c4',['Needs you',small(alerts.length)],null,alerts.length?alerts.map(([e,text])=>h('div.kv',null,
        link(e.label,()=>open(e,e.online?'activity':'servers')),h('span',null,text))):h('p.mut',null,'No active alerts.')),
      card('c6',['Uptime',small('last 24 h')],null,W.length?ribbons(W):h('p.mut',null,'No readings yet.')),
      card('c6','Entry servers',null,E.map(e=>h('div.kv',null,link(e.label,()=>open(e,'overview/entry')),list(e,(e.tunnels||[]).map(t=>t.name)),status(e.online)))))]}
