// Everything the pages read: the API, the live stream, the job list, and what a tunnel's state means.
import {$,sum,toast,ask,tickLive,store,syncClock} from './ui.js';
export const S={me:null,rawOv:null,ov:null,ovSeq:0,fleetScope:false,fleetLive:{},live:{},hist:{},t:0,on:false,es:null,busy:{},jobs:[],job:{},jobsAt:0,lastTest:null,hosts:{}};
export const enc=encodeURIComponent;
// An absent parameter follows the fleet as peers join or leave. An explicit
// primary stays local, including when a second Entry is paired later.
const urlEntry=()=>new URLSearchParams(globalThis.location?.search||'').get('entry');
const initial=urlEntry();
export let entryID=initial==='primary'?'':initial||'';
export let fleetScope=false;
let autoScope=initial===null,scopeSeq=0;
export const entryHeaders=(path,id=entryID)=>id&&!/^(?:login|2fa|logout|logout-all|me|overview|entries|settings)(?:$|[/?])/.test(path)?{'X-Entry':id}:{};
function clearEntry(){
  scopeSeq++;clearTimeout(jt);at={};inflight={};
  Object.assign(S,{ports:{},tr:null,trDays:0,tp:{},uptime:null,tests:null,lastTest:null,hosts:{},
    jobs:[],job:{},jobsAt:0,fresh:null,hist:{},busy:{},live:{}})}
export function switchEntry(id,page){
  autoScope=id==='all';
  fleetScope=S.fleetScope=autoScope&&S.rawOv?.entries?.length>1;
  entryID=autoScope?'':id;
  S.ov=selectOverview(S.rawOv,entryID);
  if(S.rawOv&&!S.ov)return switchEntry('','servers');
  const q=new URLSearchParams(location.search);
  if(autoScope)q.delete('entry');else q.set('entry',entryID||'primary');
  const hash=page?'#'+page.split('/').map(enc).join('/'):location.hash;
  history.replaceState(null,'',location.pathname+(q.size?'?'+q:'')+hash);
  clearEntry();
  for(const row of S.fleetLive[entryID]||[])S.live[row.name]=row;
  hooks.scopeChanged?.(page)}
// Back and Forward can reach a hash saved before the last scope change.
addEventListener('popstate',()=>{
  if(!S.rawOv)return;
  const id=urlEntry();
  if(id!==(autoScope?null:entryID||'primary'))switchEntry(id===null?'all':id==='primary'?'':id)});

export function selectOverview(j,id){
  if(!id||!j)return j;
  const v=(j.entries||[]).find(e=>e.id===id);
  if(!v)return null;
  return {...j,...v,tunnels:v.tunnels||[],kharej:v.kharej||[],watchdog:v.watchdog||[],alerts:v.alerts||[],twofa:j.twofa}}
export const fleetRows=e=>e&&S.fleetLive?.[e.id]||[];
export function fleetTotals(entries,live){
  const total={down:0,up:0,conns:0,count:0,upCount:0};
  for(const e of entries){
    const rows=new Map((live[e.id]||[]).map(r=>[r.name,r]));
    for(const t of e.tunnels||[]){
      total.count++;
      const r=rows.get(t.name);
      if(!e.online||!r)continue;
      total.down+=r.down;total.up+=r.up;total.conns+=r.conns;
      if(t.active&&(!r.metrics||r.alive))total.upCount++}}
  return total}

/* what other modules hand in, so that this one needs none of them */
export const hooks={signedOut(){},overview(){},live(){},jobs(){},openJob(){},hosts(){},clearBoot(){}};
export async function api(path,o={}){
  const q={method:o.method||'GET',headers:{'X-Requested-With':'panel',...entryHeaders(path,o.entry!==undefined?o.entry:entryID)},credentials:'same-origin',cache:'no-store'};
  if(o.body!==undefined){q.headers['Content-Type']='application/json';q.body=JSON.stringify(o.body)}
  /* an answer that never comes must not hold up the pages; an exit server may take minutes */
  if(q.method==='GET'&&!path.startsWith('kharej/'))q.signal=AbortSignal.timeout(30000);
  const sent=Date.now(),r=await fetch('api/'+path,q);syncClock(r.headers.get('Date'),sent);let j={};try{j=await r.json()}catch(e){}
  if(r.status===401&&!o.auth){hooks.signedOut();throw new Error('signed out')}
  return {ok:r.ok,status:r.status,j}}
/* get returns the answer's body, or null when the server refused or did not answer */
// A slow response from an earlier scope must never populate a namesake's cache.
export function get(p,o){
  const seq=scopeSeq;
  return api(p,o).then(r=>r.ok&&(seq===scopeSeq||p==='overview'||p==='me')?r.j:null,()=>null)}
const twofa=()=>!!(S.ov&&S.ov.twofa);
export const askMe=(t,o={})=>ask(t,{...o,twofa:twofa()});
/* one call with every answer the server can give: a confirm, a last-link warning, a password check, a job, an error.
   opts: {full, title, confirm (text), danger, fields, body, method, ok, quiet (do not open the job)} */
export async function act(path,o={}){
  const seq=scopeSeq,body={...(o.body||{})};
  if(o.confirm||o.full||o.fields){const v=await askMe(o.title||'Are you sure?',{text:o.confirm,fields:o.fields,full:o.full,danger:o.danger,ok:o.ok});if(!v)return null;Object.assign(body,v)}
  for(let i=0;i<4&&seq===scopeSeq;i++){let r;try{r=await api(path,{method:o.method||'POST',body})}catch(e){toast('No answer from the server.',true);return null}
    if(seq!==scopeSeq)return null;
    if(r.ok){if(r.j.job){
      // A fleet job belongs to the primary even on a peer-scoped Servers page.
      if(entryID&&path.startsWith('entries/')){switchEntry('','jobs/'+r.j.job);return r.j}
      jobStarted(r.j.job);if(!o.quiet)hooks.openJob(r.j.job,true)}return r.j}
    if(r.status===409&&r.j.lastlink){const v=await askMe('Last link to '+r.j.host,{text:r.j.error,fields:[{k:'confirm',label:'Type '+(r.j.name||'the tunnel name')+' to confirm',ph:r.j.name}],danger:true});if(!v)return null;body.confirm=v.confirm;continue}
    if(r.status===403&&r.j.reauth){const v=await askMe(o.title||'Confirm',{full:true,err:r.j.error});if(!v)return null;Object.assign(body,v);continue}
    toast(r.j.error||('Failed ('+r.status+').'),true);return null}
  return null}
export function saveBlob(b,name){const a=document.createElement('a');a.href=URL.createObjectURL(b);a.download=name;document.body.append(a);a.click();a.remove();setTimeout(()=>URL.revokeObjectURL(a.href),5000)}
/* ---- overview: polled, and pushed by the stream when something changes ---- */
let ovBusy=false,ovAgain=false;
export async function loadOverview(){if(ovBusy){ovAgain=true;return}ovBusy=true;
  try{
    const session=S.me,j=await get('overview');if(!j||session&&!S.me)return;
    const wasFleet=fleetScope,first=!S.rawOv;
    S.rawOv=j;S.ovSeq=j.seq||0;
    fleetScope=S.fleetScope=autoScope&&j.entries?.length>1;
    S.ov=selectOverview(j,entryID);
    if(!S.ov)return switchEntry('','servers');
    if(!first&&wasFleet!==fleetScope)return switchEntry('all');
    hooks.overview()
  }finally{ovBusy=false;if(ovAgain){ovAgain=false;loadOverview()}}}
export const tunnels=()=>S.ov?S.ov.tunnels:[];
export const tun=n=>tunnels().find(t=>t.name===n);
/* a tunnel's colour is its place in the list; one that only lives in the history takes the next free colour */
const gone={};export const colOf=n=>{const a=tunnels(),i=a.findIndex(t=>t.name===n);if(i>=0)return 'var(--t'+(i%8+1)+')';if(!(n in gone))gone[n]=a.length+Object.keys(gone).length;return 'var(--t'+(gone[n]%8+1)+')'};
export const isGone=n=>!!S.ov&&!tun(n);
/* the exit server a tunnel ends on: the pairing knows it by host, the tunnel by its peer or by name */
export const khOf=t=>{const a=(S.ov&&S.ov.kharej)||[];return a.find(k=>k.via.includes(t.name))||a.find(k=>t.peer&&(k.host===t.peer||t.peer.startsWith(k.host+':')))};
export const exitLabel=host=>{const name=S.ov?.exit_labels?.[host];return typeof name==='string'?name:''};
export const cityOf=host=>exitLabel(host)||S.ov?.geo?.[host]?.city||'';
export const placeOf=t=>{const k=khOf(t),host=k?k.host:t.peer;return cityOf(host)||host||(t.role==='Kharej'?'entry server':'exit server')};
export const hereName=()=>S.ov?.label||S.ov?.geo?.[S.ov.host.ip]?.city||S.ov?.host.name||'here';
export const blockedOf=n=>{for(const k of (S.ov&&S.ov.kharej)||[])if(k.blocked&&k.blocked[n])return k.blocked[n];return ''};
/* [class, words]: never Up before the tunnel says so */
export function statusOf(t){const l=S.live[t.name];if(S.busy[t.name])return['slow',S.busy[t.name]];
  if(!t.active)return t.enabled?['down','Down']:['off','Stopped'];if(!l)return['off','Checking'];if(l.metrics&&!l.alive)return['down','No link'];
  if(blockedOf(t.name))return['slow','Ports refused'];if(l.loss>=5)return['slow','Lossy'];return['up','Up']}
export const isUp=t=>['up','slow'].includes(statusOf(t)[0])&&!S.busy[t.name]&&t.active;
/* the management channel lost its hello: it retries by itself and the tunnels keep forwarding */
export const reconnecting=k=>!k.online&&/pairing hello/.test(k.error||'');
export function newer(a,b){const p=v=>{const [base,suf]=String(v||'').trim().replace(/^v/,'').split('-');const n=base.split('.').map(x=>+x||0),r=suf&&suf.includes('.')?(+suf.split('.')[1]||0):0;return[n,r]};const [x,rx]=p(a),[y,ry]=p(b);for(let i=0;i<Math.max(x.length,y.length);i++)if((x[i]||0)!==(y[i]||0))return (x[i]||0)>(y[i]||0);return rx>ry}
// Shared Exits already have one version and one eligible route per machine.
const version=v=>/^v?\d{1,3}\.\d{1,3}\.\d{1,3}(?:-[a-z0-9]{1,12}\.\d{1,3})?$/.test(v?.trim())?v.trim().replace(/^v/,''):'';
export function fleetVersions(o=S.ov){
  const entries=o.entries.filter(e=>e.online),exits=(o.exits||[]).filter(k=>k.online);
  const versions=[...entries.flatMap(e=>[e.latest,e.host.version]),...exits.map(k=>k.version)];
  const latest=versions.map(version).reduce((a,b)=>newer(b,a)?b:a,'');
  const old=v=>version(v)&&newer(latest,version(v));
  const behind=entries.filter(e=>old(e.host.version)).map(e=>e.label);
  const manual=[];
  for(const k of exits)if(old(k.version))(k.can_update?behind:manual).push(k.label||k.host);
  return {latest,behind,manual}}
export const latest=()=>fleetScope&&S.ov?.entries?fleetVersions().latest:S.ov&&[S.ov.latest,S.ov.host.version,...S.ov.kharej.map(k=>k.version)].filter(Boolean).reduce((a,b)=>newer(b,a)?b:a,'');
/* what the pairing lets this panel do on an exit server; one that does not say is not held back */
const CAPS=['tunnel','create','manage','full'];export const may=(k,need)=>!CAPS.includes(k.caps)||CAPS.indexOf(k.caps)>=CAPS.indexOf(need);
/* the servers with an older version that this panel can update */
// Update targets depend on versions, even when an exit is named "this server".
export const localBehind=()=>!!(!fleetScope&&!entryID&&S.ov?.latest&&S.ov.host.version&&newer(S.ov.latest,S.ov.host.version));
export const behind=()=>{if(fleetScope&&S.ov?.entries)return fleetVersions().behind;if(entryID)return [];const o=S.ov,L=o&&o.latest;return L?[localBehind()&&(o.label||'this server'),...o.kharej.filter(k=>k.online&&k.version&&newer(L,k.version)&&may(k,'full')).map(k=>cityOf(k.host)||k.host)].filter(Boolean):[]};
/* ---- live: one sample a second, five minutes kept per tunnel ---- */
const KEEP=320;
export async function seed(n){if(S.hist[n]&&S.hist[n].seeded)return;const a=S.hist[n]=S.hist[n]||[];a.seeded=true;const d=await get('tunnels/'+enc(n)+'/history'),t=tun(n);if(!Array.isArray(d)||d.length<2||d.some(x=>x.bytes_in===undefined))return; // an engine before 4.0.1 kept no byte totals
  const out=[];
  for(let i=1;i<d.length;i++){const dt=Math.max(1,d[i].t-d[i-1].t);let dn=(d[i].bytes_in-d[i-1].bytes_in)/dt,up=(d[i].bytes_out-d[i-1].bytes_out)/dt;if(dn<0||up<0)dn=up=0;if(t&&t.role==='Kharej')[dn,up]=[up,dn];
    out.push({t:d[i].t,d:dn,u:up,r:d[i].srtt_ms||0,l:0})}
  const first=a.length?a[0].t:Infinity;a.unshift(...out.filter(x=>x.t<first))}
export function sample(d){
  S.fleetLive={...d.entries,'':d.tunnels};
  if(S.ov?.entries){
    S.total=fleetTotals(S.ov.entries,S.fleetLive);
    const a=S.network||(S.network=[]);
    if(a.length&&a.at(-1).t===d.t)a.pop();
    a.push({t:d.t,...S.total});while(a.length>300)a.shift()}
  S.t=d.t;S.live={};(S.fleetLive[entryID]||[]).forEach(t=>{S.live[t.name]=t;const a=S.hist[t.name]=S.hist[t.name]||[];a.push({t:d.t,d:t.down,u:t.up,r:t.rtt,l:t.loss,c:t.conns});while(a.length>KEEP||a.length&&a[0].t<d.t-KEEP)a.shift()});
  for(const n in S.hist)if(!S.live[n])delete S.hist[n]}
/* series(names, key, n, step): n buckets of step seconds ending now; the gaps between samples are filled in */
export function series(names,key,n,step){const out=new Array(n).fill(0),now=Math.floor((S.t||0)/step);
  names.forEach(m=>{const s=new Array(n).fill(0),c=new Array(n).fill(0);(S.hist[m]||[]).forEach(x=>{const i=n-1-(now-Math.floor(x.t/step));if(i>=0&&i<n){s[i]+=x[key]||0;c[i]++}});let p=-1;for(let i=0;i<n;i++){if(!c[i])continue;s[i]/=c[i];/* the server's own samples are 5 s apart: draw a line between them */if(p<0?i*step<=20:(i-p)*step<=12)for(let k=p+1;k<i;k++)s[k]=p<0?s[i]:s[p]+(s[i]-s[p])*(k-p)/(i-p);else if(p>=0)s.fill(s[p],p+1,i);p=i}if(p>=0)s.fill(s[p],p+1);s.forEach((x,i)=>out[i]+=x)});return out}
export const liveSum=k=>sum(tunnels(),t=>(S.live[t.name]||{})[k]||0);
export function openLive(){if(S.es)S.es.close();const es=S.es=new EventSource('api/live');const st=v=>{if(S.on!==v){S.on=v;hooks.live(true)}};let wasDown=false;
  es.onopen=()=>{const off=!S.on;st(true);if(off){if(wasDown)S.jobsAt=0;wasDown=false;loadOverview();pollJobs()}};es.onerror=()=>{wasDown=true;st(false);api('me').catch(()=>{})};
  es.onmessage=m=>{let d;try{d=JSON.parse(m.data)}catch(e){return}if(d.refresh)return loadOverview();if(Array.isArray(d.network)&&d.network.length){const cur=S.network||[],first=cur.length?cur[0].t:Infinity,merged=[...d.network.filter(x=>x&&x.t<first),...cur];while(merged.length>300)merged.shift();S.network=merged;if(!S.t&&merged.length)S.t=merged.at(-1).t;hooks.live(false);if(!document.hidden)tickLive();return}if(d.ov_seq&&S.ov&&d.ov_seq!==S.ovSeq)loadOverview();if(!d.tunnels)return;const had=JSON.stringify(tunnels().map(statusOf));sample(d);hooks.live(had!==JSON.stringify(tunnels().map(statusOf)));if(!document.hidden)tickLive()}}
export function closeLive(){if(S.es)S.es.close();S.es=null;S.on=false}
/* a page kept for the Back button would hold its connection open, and a browser allows six to one server */
addEventListener('pagehide',()=>{if(S.es)S.es.close()});addEventListener('pageshow',e=>{if(e.persisted&&S.es)openLive()});
/* ---- jobs: the list, and the full log of the ones that run ---- */
const subs=new Set();export const onJobs=f=>{subs.add(f);return()=>subs.delete(f)};
const emit=()=>{subs.forEach(f=>f());hooks.jobs()};
let jt=0,polling=null;
export const running=()=>S.jobs.filter(j=>j.state==='running');
/* the list can say that a job is over before its last log was read: it is read once more, or its view would run for ever */
const unread=()=>S.jobs.filter(j=>j.state==='running'||(S.job[j.id]||{}).state==='running');
export function jobStarted(id){if(!S.jobs.some(j=>j.id===id))S.fresh=id;pollJobs()}
export async function pollJobs(){clearTimeout(jt);if(polling===scopeSeq){jt=setTimeout(pollJobs,150);return}const seq=scopeSeq;polling=seq;
  try{const now=Date.now(),run=unread();
    if(!S.jobsAt||now-S.jobsAt>(run.length?3000:15000)||S.fresh){S.fresh=null;const j=await get('jobs');if(seq!==scopeSeq)return;if(j){S.jobs=j.jobs||[];S.jobsAt=now}}
    await Promise.all(unread().map(async j=>{const v=await get('jobs/'+j.id);if(!v){j.miss=(j.miss||0)+1;return}j.miss=0;const was=S.job[j.id];S.job[j.id]=v;Object.assign(j,{state:v.state,ended:v.ended,rc:v.rc});if(v.state!=='running'){S.jobsAt=0;ended(v,was)}}));
    if(seq===scopeSeq)emit()}catch(e){}finally{if(seq===scopeSeq)polling=null}
  if(!S.me||seq!==scopeSeq)return;const r=unread();clearTimeout(jt);jt=setTimeout(pollJobs,!S.jobsAt?200:r.some(j=>j.kind==='speedtest')?300:r.length?900:4000)}
/* the Jobs page opens with its list and its first result in place */
export async function firstJob(){if(!S.jobs.length){const j=await get('jobs');if(!j)return false;S.jobs=j.jobs||[];S.jobsAt=Date.now()}const j=S.jobs[0];if(j&&!S.job[j.id]){const v=await get('jobs/'+j.id);if(v)S.job[j.id]=v}return false}
export const jobsKnown=()=>S.jobsAt>0||S.jobs.length>0;
function ended(v){loadOverview();const watched=document.querySelector('[data-job="'+v.id+'"]');if(!watched)toast(v.title+(v.state==='done'?' is done':' failed'),v.state!=='done',()=>hooks.openJob(v.id))}
export async function jobDetail(id){if(S.job[id]&&S.job[id].state!=='running')return S.job[id];const v=await get('jobs/'+id);if(v)S.job[id]=v;return v}
export const jobTunnel=j=>j.tunnel||(tunnels().find(t=>(' '+j.title+' ').includes(' '+t.name+' '))||{}).name||'';
/* the running job of a tunnel, of one kind or of any */
export const jobOf=(n,k)=>running().find(j=>jobTunnel(j)===n&&(!k||j.kind===k));
export const lastJob=(n,k)=>S.jobs.find(j=>j.state!=='running'&&j.kind===k&&jobTunnel(j)===n);
export function stopStore(){closeLive();clearEntry();hooks.clearBoot?.();S.me=null;S.rawOv=null;S.ov=null;fleetScope=S.fleetScope=false;S.network=[];S.total=null;S.fleetLive={}}
const fleetOnline=()=>fleetScope&&S.rawOv?.entries?.length>1?S.rawOv.entries.filter(e=>e.online):null;
export const entryTag=(e,n)=>(e?.label||e?.id||'Primary')+' / '+n;
export function mergeFleetTraffic(parts){
  const dayM=new Map(),hrM=new Map(),totals={};
  for(const {entry:e,data:j} of parts){
    if(!j)continue;
    for(const d of j.days||[]){
      let row=dayM.get(d.day);if(!row)dayM.set(d.day,row={day:d.day,tunnels:{}});
      for(const [n,v] of Object.entries(d.tunnels||{})){
        const k=entryTag(e,n),p=row.tunnels[k]||[0,0];
        row.tunnels[k]=[p[0]+(v[0]||0),p[1]+(v[1]||0)]}}
    for(const h of j.hours||[]){
      const p=hrM.get(h.t)||{t:h.t,d:0,u:0};
      p.d+=h.d||0;p.u+=h.u||0;hrM.set(h.t,p)}
    for(const [n,v] of Object.entries(j.totals||{}))totals[entryTag(e,n)]=v}
  return {days:[...dayM.values()].sort((a,b)=>a.day.localeCompare(b.day)),hours:[...hrM.values()].sort((a,b)=>a.t-b.t),totals}}
/* ---- speed tests kept by the server, newest first ---- */
export async function loadTests(){
  const fe=fleetOnline();
  if(!fe){const j=await get('speedtests');if(j)S.tests=j.rows||[];return S.tests||[]}
  const res=await Promise.all(fe.map(async e=>({e,j:await get('speedtests',{entry:e.id})})));
  if(!res.some(x=>x.j))return S.tests||[];
  S.tests=res.flatMap(({e,j})=>(j?.rows||[]).map(r=>({...r,name:entryTag(e,r.name)}))).sort((a,b)=>b.t-a.t);
  return S.tests}
export const testsOf=n=>(S.tests||[]).filter(r=>(!n||r.name===n)&&(r.down||r.up));
/* the middle of a tunnel's last ten runs: what it usually does */
export function usual(n,k='down',before=Infinity){const a=testsOf(n).filter(r=>r.t<before&&r[k]>0).slice(0,10).map(r=>r[k]).sort((x,y)=>x-y);return a.length>1?a[Math.floor(a.length/2)]:0}
export const toastErr=m=>toast(m,true);
/* ---- slower data shared by the pages: per-port use, traffic totals, the chart's longer ranges ---- */
S.ports={};S.tr=null;S.tp={};S.uptime=null;let at={},inflight={};
const every=(k,ms,f)=>{const n=Date.now();if(at[k]&&n-at[k]<ms)return Promise.resolve(false);if(inflight[k])return inflight[k];const seq=scopeSeq;
  const p=f().then(ok=>{if(inflight[k]===p)delete inflight[k];if(ok==null||seq!==scopeSeq)return false;at[k]=Date.now();return true},()=>{if(inflight[k]===p)delete inflight[k];return false});
  return inflight[k]=p};
export const stale=k=>{delete at[k];delete inflight[k]};
export const loadPorts=(n,ms=15000,entry,key=n)=>every('p:'+key,ms,async()=>{const j=await get('tunnels/'+enc(n)+'/ports',entry!==undefined?{entry}:undefined);if(j)S.ports[key]=j.ports||[];return j});
export const loadAllPorts=()=>{
  const fe=fleetOnline();
  if(!fe)return Promise.all(tunnels().filter(t=>t.active).map(t=>loadPorts(t.name))).then(a=>a.some(Boolean));
  return Promise.all(fe.flatMap(e=>(e.tunnels||[]).filter(t=>t.active).map(t=>loadPorts(t.name,15000,e.id,entryTag(e,t.name))))).then(a=>a.some(Boolean))};
export const loadTraffic=(d=30,ms=60000)=>every('tr'+d,ms,async()=>{
  const fe=fleetOnline();
  if(!fe){const j=await get('traffic?days='+d);if(j){S.tr=j;S.trDays=d}return j}
  const parts=await Promise.all(fe.map(async entry=>({entry,data:await get('traffic?days='+d,{entry:entry.id})})));
  if(!parts.some(x=>x.data))return null;
  const m=mergeFleetTraffic(parts);S.tr=m;S.trDays=d;return m});
export const loadRange=h=>every('tp'+h,h>1?60000:15000,async()=>{
  const fe=fleetOnline();
  if(!fe){const j=await get('throughput?h='+h);if(j)S.tp[h]=j;return j}
  const parts=await Promise.all(fe.map(async e=>({e,j:await get('throughput?h='+h,{entry:e.id})})));
  const ok=parts.filter(x=>x.j);if(!ok.length)return null;
  const out={step:ok[0].j.step,tunnels:{}};
  for(const {e,j} of ok)for(const [n,pts] of Object.entries(j.tunnels||{}))out.tunnels[entryTag(e,n)]=pts;
  S.tp[h]=out;return out});
/* the hour-by-hour record of every server: CPU, memory, disk and network */
export const loadHosts=(h=24)=>every('hosts'+h,9000,async()=>{const j=await get('hosts?h='+h);if(j){S.hosts[h]=j;hooks.hosts()}return j});
export const loadUptime=()=>every('up',60000,async()=>{
  const fe=fleetOnline();
  if(!fe){const j=await get('uptime?days=30');if(j)S.uptime=(j.outages||[]).map(o=>o.open?{...o,now:true}:o);return j}
  const parts=await Promise.all(fe.map(async e=>({e,j:await get('uptime?days=30',{entry:e.id})})));
  if(!parts.some(x=>x.j))return null;
  S.uptime=parts.flatMap(({e,j})=>(j?.outages||[]).map(o=>({...o,tunnel:entryTag(e,o.tunnel),now:!!o.open})));
  return S.uptime});
export const todayOf=n=>{const x=S.tr&&S.tr.totals&&S.tr.totals[n];return x&&x.today?x.today[0]+x.today[1]:0};
export const portsOf=t=>(t.ports||[]).map(raw=>{const s=String(raw).trim(),m=/^(\d+)(?:(?::|→|->)(\d+))?(?:\/(\w+))?$/.exec(s);const here=m?m[1]:s,udp=m&&m[3]==='udp',list=S.ports[t.name]||[],u=udp?(list.find(p=>p.port===here+'/udp')||list.find(p=>p.port===here)):list.find(p=>p.port===here);return{raw:s,here,exit:(m&&m[2])||here,udp,u:u||null}});
export const usedPorts=()=>{const s=new Set();tunnels().forEach(t=>portsOf(t).forEach(p=>s.add(p.here+(p.udp?'/udp':''))));return s};
