// Tunnels: cards that do everything, the page of one tunnel, and every action on a tunnel or its ports.
import {h,sv,$$,ico,btn,ib,tip,tb,card,small,row,seg,pickOne,toggle,menu,dlg,fx,info,ask,head,live,onLeave,part,odo,pillOf,bytes,dur,when,ago,toast,copy,modal,nowS,rate,rateVal,rateStr,speedStr,rateUnit,speedVal} from './ui.js';
import {S,khOf,entryID,switchEntry,fleetRows,exitLabel,act,get,enc,tunnels,tun,placeOf,cityOf,hereName,statusOf,isUp,blockedOf,colOf,portsOf,usedPorts,loadPorts,todayOf,loadOverview,stale,toastErr,askMe,onJobs,jobTunnel} from './store.js';
import {liveCard,mini,ribbonOf,unit,bootView,wdOf} from './live.js';
import {runSpeed,runTune,askTest,tool,jobsCard,tokenBox,savedReport,lastResults} from './jobs.js';
import {orderedRows} from './retest.js';
import {srcPoolPicker,exitIPPicker,exitIPs,bindIPPicker} from './srcpool.js';
import {newTunnel} from './wizard.js';
import {carLabel} from './carriers.js';
import {go,redraw} from './app.js';
const P=n=>'tunnels/'+enc(n);
export const pill=t=>{const [c,w]=statusOf(t);return pillOf(c,w)};
export const carName=t=>(t.carrier||'–').replace(/\+/g,' + ')+(t.reverse?', reverse':'');
const legs=t=>(t.carrier||'').split('+').length;
const iran=t=>t.role==='Iran';
const fmtRtt=v=>{if(v==null||v==='')return '';const x=Number(typeof v==='string'?v.trim().replace(/\s*ms$/i,''):v);if(!Number.isFinite(x)||x<=0)return '';const r=Math.round(x*10)/10;return(r>=1000?Math.round(r):r.toFixed(1))+' ms'};
const fmtLoss=v=>{const x=Number(v);return Number.isFinite(x)?(Math.round(x*10)/10).toFixed(1)+' %':'0.0 %'};
/* ================= actions ================= */
export async function bulk(a){const all=tunnels();const r=await act('bulk',{body:{action:a},title:a[0].toUpperCase()+a.slice(1)+' every tunnel?',confirm:a==='stop'?'Every tunnel on this server stops and its users lose their connections.':a==='start'?all.filter(t=>!t.active).length+' stopped tunnels start.':'Every tunnel restarts, so open connections drop for a few seconds.',danger:a==='stop',ok:a[0].toUpperCase()+a.slice(1)+' all'});if(!r)return;const bad=Object.entries(r.results||{}).filter(([,v])=>v!=='ok');toast(bad.length?bad.map(([k,v])=>k+': '+v).join('; '):'Every tunnel: '+a+' done',bad.length>0);loadOverview()}
export const bulkMenu=b=>menu(b,[['play','Start all',()=>bulk('start')],['restart','Restart all',()=>bulk('restart')],['stop','Stop all',()=>bulk('stop'),1]]);
const norm=s=>String(s).replace(/\s*(?:→|->)\s*/g,':').replace(/(\d)\s+(tcp|udp|both)\b/gi,'$1/$2');
async function savePorts(n,ports,msg){const r=await act(P(n)+'/ports',{method:'PUT',body:{ports}});if(r){toast(r.note||msg||'Saved');stale('p:'+n);await loadOverview()}return r}
/* what one typed mapping means, or why it is refused */
export function readPort(x,used){const m=/^(\d+)(?::(\d+))?(?:\/(tcp|udp|both))?$/i.exec(norm(x.trim()));if(!m||[m[1],m[2]].some(p=>p!=null&&(+p<1||+p>65535)))return{err:'Write a port like 443, or 8443:443 to reach another port on the exit server.'};const pr=(m[3]||'tcp').toLowerCase(),base=m[1]+(m[2]&&m[2]!==m[1]?':'+m[2]:''),out=pr==='both'?[base,base+'/udp']:pr==='udp'?[base+'/udp']:[base];const hit=out.find(o=>used.has(m[1]+(/udp$/.test(o)?'/udp':'')));return hit?{err:'Port '+m[1]+' is already used by a tunnel here.'}:{ports:out}}
export async function addPort(t){const v=await askMe('Add a port to '+t.name,{text:iran(t)?'Users connect to it here. Write 8443:443 to send port 8443 here to 443 on the exit server.':'The entry server may then forward to this port here.',fields:[{k:'p',label:'Port',ph:iran(t)?'8443:443':'443'},{k:'pr',label:'Protocol',options:[['tcp','TCP'],['udp','UDP'],['both','TCP and UDP']]}],ok:'Add port'});if(!v)return;const r=readPort(v.p.includes('/')?v.p:v.p+'/'+v.pr,iran(t)?usedPorts():new Set());if(r.err)return toastErr(r.err);return savePorts(t.name,[...(t.ports||[]),...r.ports],'Port '+r.ports[0]+' is open')}
async function removePort(t,p){if((t.ports||[]).length<2)return toastErr('A tunnel keeps at least one port. Add another one first, or delete the tunnel.');const u=p.u;const v=await askMe('Close port '+p.here+'?',{text:(u&&u.conns?u.conns+' connections use it right now and drop. ':'')+'You can add it again at any time.',danger:true,ok:'Close port'});if(v)return savePorts(t.name,t.ports.filter(x=>String(x).trim()!==p.raw),'Port '+p.here+' closed')}
export async function editPorts(t){const v=await askMe('Ports of '+t.name,{fields:[{k:'ports',label:'One per line: 443, 8443:443, 53/udp, 9990/both',area:true,rows:Math.min(14,Math.max(6,(t.ports||[]).length+1)),value:(t.ports||[]).join('\n')}],ok:'Save'});if(v)return savePorts(t.name,norm(v.ports).split(/[\n,]+/).map(x=>x.trim()).filter(Boolean))}
export async function movePorts(t){const to=tunnels().filter(x=>iran(x)&&x.name!==t.name),ps=portsOf(t);if(ps.length<2||!to.length)return toastErr(ps.length<2?t.name+' has one port, and a tunnel keeps at least one.':'There is no other entry tunnel to move to.');const v=await askMe('Move ports of '+t.name,{text:'Turn on the ports to move. The other tunnel takes them over within seconds, without a restart.',fields:[{k:'to',label:'Move to',options:to.map(x=>[x.name,x.name+', '+carName(x)])},...ps.map((p,i)=>({k:'p'+i,label:p.here+(p.exit!==p.here?' → '+p.exit:'')+(p.udp?' UDP':''),check:true}))],ok:'Move'});if(!v)return;const ports=ps.filter((p,i)=>v['p'+i]).map(p=>p.raw);if(!ports.length)return toastErr('Turn on at least one port.');const r=await act(P(t.name)+'/move-ports',{body:{to:v.to,ports}});if(r){toast(r.note||'Moved');stale('p:'+t.name);loadOverview()}}
export async function limitPort(t,port){const ps=portsOf(t);const cur=u=>ps.find(p=>p.here===u)||{},c=cur(String(port||(ps[0]||{}).here)).u||{};const v=await askMe('Limit a port of '+t.name,{fields:[...(port?[]:[{k:'port',label:'Port',options:[...new Set(ps.map(p=>p.here))].map(p=>[p,p])}]),{k:'rate',label:'Speed limit',ph:'none, or 10'+rateUnit(),value:c.rate_limit?rateVal(c.rate_limit)+rateUnit():''},{k:'quota',label:'Quota',ph:'none, or 50G',value:c.quota_limit?+(c.quota_limit/1073741824).toFixed(1)+'G':''},{k:'period',label:'The quota starts again every',options:[['month','month'],['week','week'],['day','day']],value:c.period||'month'}],ok:'Save'});if(!v)return;if(port)v.port=String(port);if(await act(P(t.name)+'/limit',{method:'PUT',body:v})){toast('Saved. Limits apply within seconds.');stale('p:'+t.name);loadPorts(t.name).then(redraw)}}
export async function resetQuota(t,p){const r=await act(P(t.name)+'/quota-reset',{body:{port:+p},title:'Reset the quota of port '+p+'?',confirm:'Its counted use goes back to zero now.',ok:'Reset'});if(r){toast('Quota reset');stale('p:'+t.name);loadPorts(t.name).then(redraw)}}
export async function showToken(t){const r=await act(P(t.name)+'/token',{title:'Show the token of '+t.name});if(r)info('Token of '+t.name,tokenBox(r.token,!entryID&&r.svg),{wide:!entryID&&!!r.svg})}
export async function rename(t){const r=await act(P(t.name)+'/rename',{title:'Rename '+t.name,fields:[{k:'name',label:'New name',value:t.name}],confirm:'It restarts under the new name, so open connections drop for a few seconds. The other server keeps its own name.',ok:'Rename'});if(r&&location.hash.includes('/'))go('tunnels')}
export async function removeT(t){const base=s=>String(s||'').replace(/-r$/,'').replace(/-e-.*$/,''),same=S.ov.kharej.filter(x=>(x.tunnels||[]).some(r=>r.name===t.name||base(r.name)===base(t.name))),k=S.ov.kharej.find(x=>x.via.includes(t.name))||(same.length===1?same[0]:null),tn=(k&&k.twins&&k.twins[t.name])||t.name,twin=k&&((k.tunnels||[]).find(x=>x.name===tn)||(k.tunnels||[]).find(x=>base(x.name)===base(tn)));
  const v=await askMe('Delete '+t.name+'?',{full:true,danger:true,ok:'Delete',fields:twin?[{k:'alsoK',label:'Also delete '+twin.name+' on '+(cityOf(k.host)||k.host),check:true,value:true}]:[],text:'It stops, and its settings, key and token are removed from this server. This cannot be undone.'+(k&&!twin?' The half on the exit server stays: no tunnel there has this name.':'')});if(!v)return;const body={password:v.password,code:v.code};if(v.alsoK)body.kharej=twin.name;const r=await act(P(t.name)+'/delete',{body});if(r&&location.hash.includes('/'))go('tunnels')}
const diagnose=t=>act(P(t.name)+'/diagnose');
/* a tunnel without a link has no speed to draw: its card says since when, and what to do */
const noLink=t=>{const s=(wdOf(t.name)||{}).ongoing_since,off=!t.active;return h('div.nol',null,h('div',null,h('b',null,off?'Not running':'No link'),h('span.mut',null,off?'Start it to connect its users':s?'since '+when(s):'to the other server')),off?btn('Start','',()=>unit(t.name,'start'),'play'):btn('Find out why','',()=>diagnose(t),'pulse'))};
const allowPorts=t=>act(P(t.name)+'/allow-ports').then(r=>{if(r){toast(r.note||'Allowed on the exit server');loadOverview()}});
const toolOp=(t,op,title,confirm,body)=>act(P(t.name)+'/tool',{body:{op,...body},title,confirm,ok:'Start'});
const REV=[['tls','tls','The usual choice'],['tcp','tcp','Plain TCP, fastest'],['wss','wss','WebSocket over TLS'],['ws','ws','WebSocket'],['h2','h2','HTTP/2 over TLS'],['h2c','h2c','HTTP/2 without TLS'],['grpc','grpc','gRPC']];
const SWITCH_CARS=[
  ['udp','udp','Fastest when UDP is open'],
  ['tls','tls','TLS disguise, reliable'],
  ['tcp','tcp','Plain TCP, low overhead'],
  ['grpc','grpc','gRPC over HTTP/2'],
  ['h2','h2','HTTP/2 over TLS'],
  ['h2c','h2c','HTTP/2 without TLS'],
  ['wss','wss','WebSocket over TLS'],
  ['ws','ws','WebSocket'],
  ['icmp','icmp','ICMP ping tunnel (IPv4)'],
  ['gre','gre','Raw GRE (IPv4)'],
  ['gre-plain','gre-plain','Unkeyed GRE (IPv4 or IPv6)'],
  ['ipip','ipip','Raw IPIP (IPv4)'],
  ['gre-tcp','gre-tcp','TCP inside GRE (IPv4)'],
  ['gre-tcp-plain','gre-tcp-plain','TCP inside unkeyed GRE'],
  ['ipip-tcp','ipip-tcp','TCP inside IPIP (IPv4)']
];
const switchCarrier=t=>{
  const cur=t.carrier||'';
  const opts=SWITCH_CARS.filter(c=>c[0]!==cur);
  return act(P(t.name)+'/carrier',{
    title:'Switch carrier of '+t.name,
    fields:[{k:'carrier',label:'New carrier',cards:opts}],
    confirm:t.name+' will switch carriers. Open connections may drop. If the new link fails, the previous settings are restored.'+(t.auto?' If the tunnel and management link are down, the entry can try a direct listener from the saved Auto plan without changing the exit.':''),
    ok:'Switch carrier'
  });
};
const addRev=t=>{const cur=(t.carrier||'').split('+').map(x=>x.replace(/:.*$/,''));return act(P(t.name)+'/tool',{title:(t.reverse?'Add a leg to ':'Add a reverse leg to ')+t.name,fields:[{k:'carrier',label:'Carrier of the new leg',cards:REV.filter(c=>!cur.includes(t.reverse?c[0]:c[0]+'-rev'))}],body:{op:'addrev'},confirm:t.reverse?'The exit server connects back to this server on a random free port for this carrier. Both restart, so open connections drop for a few seconds.':'The exit server connects back to this server for this leg, on a random free port. Both restart, so open connections drop for a few seconds.',ok:'Add the leg'})};
const SHAPES=/^(sit|6to4|xfrm-ipsec|etherip|l2tpv3|fou-gre|gue-ipip|vxlan|geneve|dnscrypt-udp|ntp-direct|openvpn-dco|srtp-direct|ptcp|spray|gre-tcp-plain|gre-tcp|ipip-tcp)/;
/* every tool of one tunnel, as data: the menu, the page and the "All tools" dialog all read this list */
function toolsOf(t){const c=t.carrier||'',ir=iran(t),pool=/^(tcp|tls|ws|wss|h2|h2c|grpc)(\+(tcp|tls|ws|wss|h2|h2c|grpc))*$/.test(c),cdn=/^(ws|wss|h2|h2c|grpc)$/.test(c),bl=blockedOf(t.name),far=placeOf(t);return[
  bl&&['check','Allow '+bl+' there','The exit server refuses these ports; no restart',()=>allowPorts(t),'hot'],
  ir&&t.paired&&!SHAPES.test(c)&&['swap',t.reverse?'Add a leg':'Add a reverse leg',t.reverse?far+' connects back on another carrier too, so one blocked carrier is not the end':far+' also connects back here, so one blocked direction is not the end',()=>addRev(t)],
  ir&&['swap','Switch carrier','Change the tunnel protocol atomically (with rollback)',()=>switchCarrier(t)],
  ir&&legs(t)>1&&['restart','Test the legs again','Adds back the ones that work now',()=>toolOp(t,'bondretest','Test the legs of '+t.name+' again','Every leg is tested, also the ones that failed before, and one that works again joins.')],
  ir&&!t.reverse&&pool&&['eye','Best anti-censorship','Tries every fake name, split and ECH mix',()=>toolOp(t,'acmatrix','Find the best anti-censorship for '+t.name,'Tests every fake name, desync mode and ECH mix on this route and applies the fastest. It takes a few minutes, and the tunnel restarts once at the end.')],
  ir&&!t.reverse&&cdn&&['bolt','Tune the Cloudflare path','Fastest edges for this tunnel’s domain',()=>toolOp(t,'cdntune','Tune the Cloudflare path of '+t.name,'Finds the edges that serve this tunnel’s domain, with ECH and TLS settings, and applies the best. The tunnel needs a domain for this.')],
  ['pulse','Why is it slow?','Checks the link, loss, limits and both servers',()=>diagnose(t)],
  ['plus','Add a port',ir?'One more port for your users':'One more port the entry server may use',()=>addPort(t)],
  ['list','Edit all ports','The whole list as text',()=>editPorts(t)],
  ir&&['route','IPv6','Turn it on or off for this tunnel',()=>go('tunnels/'+t.name+'/settings')],
  ir&&['route','Move ports','Hand ports over to another tunnel',()=>movePorts(t)],
  ['gauge','Limit a port','Speed cap or quota',()=>limitPort(t)],
  ['key','Show token','To set this tunnel up again',()=>showToken(t)],
  ['pen','Rename','It restarts under the new name',()=>rename(t)],
  ['box','Reset traffic','Sets the counters back to zero',()=>toolOp(t,'resettraffic','Reset the traffic of '+t.name+'?','The lifetime counters go back to zero. The tunnel restarts.')],
  t.paired&&ir&&['server','Forget pairing','Manage the exit server from its own console',()=>act(P(t.name)+'/pair-forget',{danger:true,title:'Forget the pairing of '+t.name+'?',confirm:'This panel can then no longer change the other side of '+t.name+'. The tunnel restarts and keeps working.',ok:'Forget'}).then(r=>{if(r){toast('Pairing forgotten');loadOverview()}})],
  ['trash','Delete','Removes its settings, key and token',()=>removeT(t),'bad']].filter(Boolean)}
/* the same list in three groups */
const GR=[['Ports',/port/i],['This tunnel',/^(Show token|Rename|Reset traffic|Delete)$/],['Connection',/./]],grp=a=>/^Allow/.test(a)?'Connection':GR.find(g=>g[1].test(a))[0];
const tiles=(t,after)=>h('div.xg',null,['Connection','Ports','This tunnel'].map(g=>[g,toolsOf(t).filter(x=>grp(x[1])===g)]).filter(g=>g[1].length).map(([g,L])=>h('div.xt',null,h('p.cgl',null,g),L.map(([i,a,b,f,c])=>h('button.tool'+(c?'.'+c:''),{type:'button',onclick:()=>{after&&after();f()}},h('span.ti2',null,ico(i)),h('span.tx',null,h('b',null,a),h('span',null,b)))))));
export const quickTunnel=t=>{const n=t.name,ok=isUp(t),ir=iran(t),no='it has no link';return[...(ir?[['gauge','Speed test',ok?'a few seconds':no,()=>runSpeed(n),!ok],['gear','Auto tune',ok?'5 to 10 minutes':no,()=>runTune(n),!ok],['swap','Test carriers','you pick which',()=>askTest(n)]]:[['gauge','Limit a port','speed or quota',()=>limitPort(t)],['key','Show token','for the entry server',()=>showToken(t)],['list','Edit all ports','as text',()=>editPorts(t)]]),['pulse','Why is it slow?','checks both ends',()=>diagnose(t)],['plus','Add a port',ir?'for your users':'the entry server may use',()=>addPort(t)],['restart','Restart',t.active?'drops connections':'it is stopped',()=>unit(n,'restart'),!t.active],t.active?['stop','Stop','until you start it',()=>unit(n,'stop')]:['play','Start','bring it up',()=>unit(n,'start')],['route','Open','its page',()=>go('tunnels/'+n)]]};
export const allTools=t=>{const d=dlg('w.job',h('h2.mb',null,'Tools for '+t.name),tiles(t,()=>d.close()),fx(btn('Close','',()=>d.close())))};
export const tmenu=(b,t,open)=>{const ok=iran(t)&&isUp(t),T=Object.fromEntries(toolsOf(t).map(x=>[x[1],x]));const it=k=>T[k]&&[T[k][0],k,T[k][3],k==='Delete'];menu(b,[open&&['route','Open',()=>go('tunnels/'+t.name)],ok&&['gauge','Speed test',()=>runSpeed(t.name)],ok&&['swap','Test carriers',()=>askTest(t.name)],ok&&open&&['gear','Auto tune',()=>runTune(t.name)],it('Why is it slow?'),it('Add a port'),['gear','Settings',()=>go('tunnels/'+t.name+'/settings')],it('Show token'),it('Rename'),['bolt','All tools',()=>allTools(t)],null,it('Delete')].filter(x=>x!==undefined&&x!==false))};
export const three=t=>{const off=!isUp(t),far=placeOf(t);return h('div.tools',null,
  tool({t:t.name,kind:'tune',icon:'gear',label:'Auto tune',off,desc:'Keeps '+carName(t)+' and finds its fastest settings, 5 to 10 minutes. The tunnel restarts once per try, so open connections drop for a few seconds each time.',run:()=>runTune(t.name)}),
  tool({t:t.name,kind:'retest',icon:'swap',label:'Test carriers',desc:'Compare routes to '+far+' without changing this tunnel. Choose a test and ranking policy.',run:()=>askTest(t.name)}),
  tool({t:t.name,kind:'speedtest',icon:'gauge',label:'Speed test',off,desc:'Sends data down, then up, and shows the speed as it runs.',run:()=>runSpeed(t.name)}))};
/* ================= pieces ================= */
const portTip=(p,t)=>{const u=p.u;return tb('Port '+p.here+(p.udp?' UDP':''),u?rateStr(u.rate_down)+' now':'',[iran(t)&&{l:'Goes to',v:placeOf(t)+', '+p.exit},u&&{l:'Connections',v:u.conns},u&&{l:'Total',v:bytes(u.down+u.up)},u&&u.quota_limit>0&&{l:'Quota',v:bytes(u.quota_used)+' of '+bytes(u.quota_limit)},u&&u.rate_limit>0&&{l:'Speed limit',v:rateStr(u.rate_limit)}],blocked(p,t)?'The exit server refuses this port.':'')};
const blocked=(p,t)=>{const b=blockedOf(t.name).split(',').map(x=>x.trim());return b.includes(p.exit)||b.includes(p.exit+'/udp')&&p.udp};
const chip=(p,t)=>tip(h('button.pc.m'+(blocked(p,t)?'.bad':''),{type:'button',onclick:()=>go('tunnels/'+t.name)},p.here+(p.exit!==p.here?' → '+p.exit:'')+(p.udp?' udp':'')),()=>portTip(portsOf(tun(t.name)||t).find(x=>x.raw===p.raw)||p,t));
export const quota=(p,t)=>{const u=p.u,x=Math.min(100,u.quota_used/u.quota_limit*100);return tip(h('div.qb',null,h('span.mut',null,'Quota of '+p.here),h('div.trk'+(x>=90?'.hot':''),null,h('i',{css:{width:x+'%'}})),h('span.n',null,bytes(u.quota_used)+' of '+bytes(u.quota_limit))),()=>tb('Port '+p.here,x.toFixed(0)+' %',[],(u.exceeded?'Used up: the port is closed. ':'')+(u.resets_at?'Starts again '+when(u.resets_at)+'.':'')))};
function route(t){const v=h('em.n'),r=h('div.rt',null,h('span',null,iran(t)?hereName():placeOf(t)),h('div.pk',null,h('i'),h('i'),h('i'),v),h('span',null,iran(t)?placeOf(t):hereName()));live(()=>{const l=S.live[t.name]||{},s=statusOf(t);v.textContent=isUp(t)?(fmtRtt(l.rtt)||'up'):s[1].toLowerCase()});return r}
/* ================= live 60s sparklines & quick filters ================= */
const SPARK_N=60,sparkRing=new Map();
function sparkEntry(eid,name){
  const k=(eid||'')+':'+name;
  let b=sparkRing.get(k);
  if(!b){
    b={d:new Float64Array(SPARK_N),u:new Float64Array(SPARK_N),head:0,len:0,lastT:-1};
    if((eid||'')===(entryID||'')&&S.hist[name]?.length){
      const src=S.hist[name].slice(-SPARK_N);
      for(const x of src){
        b.d[b.head]=Math.max(0,x.d||0);b.u[b.head]=Math.max(0,x.u||0);
        b.head=(b.head+1)%SPARK_N;if(b.len<SPARK_N)b.len++;b.lastT=x.t||-1;
      }
    }
    sparkRing.set(k,b);
  }
  return b;
}
function pushSpark(eid,name,down,up,ts){
  const b=sparkEntry(eid,name),dv=Math.max(0,down||0),uv=Math.max(0,up||0);
  if(ts&&b.lastT===ts&&b.len>0){
    const prev=(b.head-1+SPARK_N)%SPARK_N;
    b.d[prev]=dv;b.u[prev]=uv;return b;
  }
  b.d[b.head]=dv;b.u[b.head]=uv;
  b.head=(b.head+1)%SPARK_N;if(b.len<SPARK_N)b.len++;
  if(ts)b.lastT=ts;
  return b;
}
function readSpark(b){
  const n=b.len,d=new Array(n),u=new Array(n),start=(b.head-n+SPARK_N)%SPARK_N;
  for(let i=0;i<n;i++){const idx=(start+i)%SPARK_N;d[i]=b.d[idx];u[i]=b.u[idx]}
  return{d,u,n};
}
function syncFleetSparks(){
  const ts=S.t||0;if(!ts)return;
  const fl=S.fleetLive||{};
  for(const eid in fl){
    for(const r of fl[eid]||[]){
      if(r&&r.name){const ok=!r.metrics||r.alive;pushSpark(eid,r.name,ok?r.down:0,ok?r.up:0,ts)}
    }
  }
}
function miniSpark(eid,name){
  const W=64,H=18,padT=2,padB=2,plotH=H-padT-padB;
  const base=sv('line',{x1:'0',y1:String(H-1),x2:String(W),y2:String(H-1),stroke:'var(--line2)','stroke-width':'0.75',opacity:'0.65'});
  const area=sv('path',{fill:'var(--green)','fill-opacity':'0.14',stroke:'none',d:''});
  const upLine=sv('path',{fill:'none',stroke:'var(--violet)','stroke-width':'1.1','stroke-linecap':'round','stroke-linejoin':'round',opacity:'0.8',d:''});
  const dnLine=sv('path',{fill:'none',stroke:'var(--green)','stroke-width':'1.5','stroke-linecap':'round','stroke-linejoin':'round',d:''});
  const dot=sv('circle',{r:'1.6',fill:'var(--green)',cx:'-10',cy:'-10',opacity:'0'});
  const svg=sv('svg',{viewBox:`0 0 ${W} ${H}`,width:String(W),height:String(H),class:'wt-spark','aria-hidden':'true'},base,area,upLine,dnLine,dot);
  const wrap=h('span.wt-sparkw',{css:{display:'inline-flex','align-items':'center',flex:'none',width:W+'px',height:H+'px'}},svg);
  tip(wrap,()=>{
    const{d,u,n}=readSpark(sparkEntry(eid,name));
    if(!n)return null;
    const dMax=Math.max(...d),uMax=Math.max(...u),dAvg=d.reduce((a,x)=>a+x,0)/n;
    return tb(name+' · last '+n+' s',rateStr(d[n-1]),[
      {c:'var(--green)',l:'Down peak',v:rateStr(dMax)},
      {c:'var(--green)',l:'Down avg',v:rateStr(dAvg)},
      {c:'var(--violet)',l:'Up peak',v:rateStr(uMax)}
    ]);
  });
  const update=(down,up,alive)=>{
    const b=pushSpark(eid,name,alive?down:0,alive?up:0,S.t||0);
    const{d,u,n}=readSpark(b);
    if(n<2){
      if(n===1&&alive){
        const y=(H-padB-(d[0]>0?plotH*0.5:0)).toFixed(1);
        dnLine.setAttribute('d',`M1.5,${y}L${W-1.5},${y}`);upLine.setAttribute('d','');area.setAttribute('d','');
        dot.setAttribute('cx',String(W-1.5));dot.setAttribute('cy',y);dot.setAttribute('opacity','1');
      }else{
        dnLine.setAttribute('d','');upLine.setAttribute('d','');area.setAttribute('d','');dot.setAttribute('opacity','0');
      }
      return;
    }
    let peak=1024;
    for(let i=0;i<n;i++){if(d[i]>peak)peak=d[i];if(u[i]>peak)peak=u[i]}
    const step=(W-3)/(n-1),yOf=v=>(H-padB-Math.min(1,v/peak)*plotH).toFixed(1);
    let dp='',upP='',lastX='1.5',lastY=String(H-padB);
    for(let i=0;i<n;i++){
      const x=(1.5+i*step).toFixed(1),yd=yOf(d[i]),yu=yOf(u[i]);
      dp+=(i?'L':'M')+x+','+yd;upP+=(i?'L':'M')+x+','+yu;
      if(i===n-1){lastX=x;lastY=yd}
    }
    dnLine.setAttribute('d',dp);upLine.setAttribute('d',upP);
    area.setAttribute('d',dp+`L${lastX},${H-padB}L1.5,${H-padB}Z`);
    if(alive){dot.setAttribute('cx',lastX);dot.setAttribute('cy',lastY);dot.setAttribute('opacity','1')}
    else dot.setAttribute('opacity','0');
  };
  return{el:wrap,update};
}
function isTunnelV6(t,kh){
  if(t.ipv6===true)return true;
  if(t.ipv6===false)return false;
  const raw=(t.peer||(kh&&kh.host)||'').trim();
  if(!raw)return false;
  return raw.split(',').some(seg=>{
    const s=seg.trim().replace(/^\[([^\]]+)\](?::\d+)?$/,'$1');
    return /^[0-9a-fA-F:.]+$/.test(s)&&(s.match(/:/g)||[]).length>=2;
  });
}
const CHIPS=[['all','All'],['down','Down'],['loss','High loss'],['ipv6','IPv6'],['ipv4','IPv4']];
let find='',chipFilter='all';
function matchChip(c,m){
  if(c==='all')return true;
  if(c==='down')return m.down;
  if(c==='loss')return m.loss>1;
  if(c==='ipv6')return m.v6;
  if(c==='ipv4')return !m.v6;
  return true;
}
function tunnelHay(t,extra){
  const ps=(t.ports||[]).map(p=>String(p).trim()).join(' ');
  return(t.name+' '+(t.carrier||'')+' '+carName(t)+' '+(t.peer||'')+' '+ps+' '+(extra||'')).toLowerCase();
}
function localMeta(t){
  const st=statusOf(t)[0],l=S.live[t.name],kh=khOf(t);
  return{down:st==='down'||!t.active,loss:l&&(!l.metrics||l.alive)?(l.loss||0):0,v6:isTunnelV6(t,kh),hay:tunnelHay(t,(kh?.host||'')+' '+placeOf(t))};
}
function fleetMeta(e,t){
  const l=e.online?fleetRows(e).find(x=>x.name===t.name):null,st=entryStatusOf(e,t,l)[0],kh=entryKhOf(e,t);
  return{down:!e.online||st==='down'||!t.active,loss:e.online&&l&&(!l.metrics||l.alive)?(l.loss||0):0,v6:isTunnelV6(t,kh),hay:tunnelHay(t,(e.label||'')+' '+(kh?.host||'')+' '+entryPlaceOf(e,t))};
}
let curFilterApply=null;
function filterBar(fleet){
  const counts={},btns={};
  const chipRow=h('div.wt-fchips',{role:'group','aria-label':'Quick filters',css:{display:'flex','align-items':'center',gap:'6px','flex-wrap':'wrap'}});
  for(const [k,label] of CHIPS){
    const cnt=h('span.n.wt-fc');
    counts[k]=cnt;
    const b=h('button.wt-fchip'+(k==='down'?'.bad':k==='loss'?'.warn':''),{
      type:'button',
      'aria-pressed':chipFilter===k,
      onclick:()=>{chipFilter=k;syncBtns();apply()}
    },label,cnt);
    btns[k]=b;
    chipRow.append(b);
  }
  const clr=h('button.wt-fclr',{type:'button','aria-label':'Clear search',hidden:!find,onclick:()=>{find='';inp.value='';clr.hidden=true;apply();inp.focus()}},ico('x'));
  const inp=h('input.in',{
    type:'search',
    value:find,
    placeholder:'Search name, port, carrier, peer IP…',
    'aria-label':'Filter tunnels by name, port, carrier, or peer IP',
    oninput:e=>{find=e.target.value.toLowerCase().trim();clr.hidden=!find;apply()}
  });
  const searchBox=h('div.wt-fsearch',{css:{position:'relative',display:'flex','align-items':'center'}},inp,clr);
  const emptyNote=h('div.wt-fempty',{hidden:true},
    h('span',null,'No tunnels match the current filter.'),
    btn('Reset filters','',()=>{chipFilter='all';find='';inp.value='';clr.hidden=true;syncBtns();apply()})
  );
  const syncBtns=()=>{for(const [k] of CHIPS)btns[k].setAttribute('aria-pressed',String(chipFilter===k))};
  const apply=()=>{
    const active=chipFilter!=='all'||!!find;
    let total=0,shown=0,cDown=0,cLoss=0,cV6=0,cV4=0;
    if(fleet){
      const E=S.ov?.entries||[],map=new Map();
      for(const e of E){
        for(const t of e.tunnels||[]){
          const m=fleetMeta(e,t);
          total++;if(m.down)cDown++;if(m.loss>1)cLoss++;if(m.v6)cV6++;else cV4++;
          const ok=matchChip(chipFilter,m)&&(!find||m.hay.includes(find));
          if(ok)shown++;
          map.set((e.id||'')+':'+t.name,ok);
        }
      }
      $$('[data-et]').forEach(r=>{const ok=map.get(r.dataset.et);if(ok!==undefined)r.hidden=!ok});
      $$('[data-ec]').forEach(c=>{
        const rows=[...c.querySelectorAll('[data-et]')];
        if(!active){c.hidden=false;return}
        c.hidden=!rows.some(r=>!r.hidden);
      });
    }else{
      const T=tunnels(),map=new Map();
      for(const t of T){
        const m=localMeta(t);
        total++;if(m.down)cDown++;if(m.loss>1)cLoss++;if(m.v6)cV6++;else cV4++;
        const ok=matchChip(chipFilter,m)&&(!find||m.hay.includes(find));
        if(ok)shown++;
        map.set(t.name,ok);
      }
      $$('.tcard[data-tn]').forEach(c=>{const ok=map.get(c.dataset.tn);if(ok!==undefined)c.hidden=!ok});
    }
    counts.all.textContent=String(total);
    counts.down.textContent=cDown?String(cDown):'';
    counts.loss.textContent=cLoss?String(cLoss):'';
    counts.ipv6.textContent=cV6?String(cV6):'';
    counts.ipv4.textContent=cV4?String(cV4):'';
    emptyNote.hidden=!(active&&total>0&&shown===0);
  };
  curFilterApply=apply;
  live(()=>{syncFleetSparks();apply()});
  requestAnimationFrame(apply);
  return h('div',null,h('div.wt-fbar',{css:{display:'flex','align-items':'center','justify-content':'space-between',gap:'10px','flex-wrap':'wrap',margin:'-4px 0 14px'}},chipRow,searchBox),emptyNote);
}
function tcard(t){const n=t.name,big=h('div.big.n'),up=h('span.n'),us=h('b.n'),lo=h('b.n'),td=h('b.n'),sp=miniSpark(entryID||'',n),ps=portsOf(t),q=ps.filter(p=>p.u&&p.u.quota_limit>0).slice(0,2),open=()=>go('tunnels/'+n),st=statusOf(t),cls=S.busy[n]?'busy':st[0]==='down'?'down':st[0]==='off'?'off':'up';
  live(()=>{const l=S.live[n]||{},alive=isUp(t)&&(!l.metrics||l.alive);odo(big,rateVal(l.down||0),rateVal(l.down||0)<9.95?2:1);up.textContent='↑ '+rateStr(l.up);sp.update(l.down||0,l.up||0,alive);us.textContent=alive?l.conns||0:'–';lo.textContent=alive?(l.loss||0).toFixed(1)+' %':'–';td.textContent=todayOf(n)?bytes(todayOf(n)):'–'});ps.sort((a,b)=>(blocked(b,t)?1:0)-(blocked(a,t)?1:0));
  return h('section.card.tcard.st-'+cls,{css:{'--c':colOf(n)},'data-tn':n,'data-n':tunnelHay(t,((khOf(t)||{}).host||'')+' '+placeOf(t))},h('div.tch',null,h('button.tn',{type:'button',onclick:open},n),h('span.cc',null,carName(t)),pill(t),ib('more','More for '+n,e=>tmenu(e.currentTarget,t,true))),route(t),
   h('div.tnum',null,h('div',null,big,h('div',{css:{display:'flex','align-items':'center',gap:'8px','flex-wrap':'wrap'}},up,sp.el)),h('div.st',null,h('div',null,h('span',null,'Conns'),us),h('div',null,h('span',null,'Loss'),lo),h('div',null,h('span',null,'Today'),td))),['down','off'].includes(statusOf(t)[0])&&(S.live[n]||!t.active)?noLink(t):mini(n,96),h('div.tcu',null,ribbonOf(n,{})),
   h('div.pcs',null,ps.slice(0,3).map(p=>chip(p,t)),ps.length>3&&tip(h('button.pc.m',{type:'button',onclick:open},'+'+(ps.length-3)),()=>tb('More ports',null,ps.slice(3,11).map(p=>({l:p.here+(p.exit!==p.here?' → '+p.exit:''),v:p.u?bytes(p.u.down+p.u.up):''})),ps.length>11?'and '+(ps.length-11)+' more':'')),h('button.pc.ad',{type:'button','aria-label':'Add a port to '+n,onclick:()=>addPort(t)},ico('plus'),'Port')),
   q.map(p=>quota(p,t)),blockedOf(n)&&h('div.note.warn',null,ico('warn'),h('p',null,'The exit server refuses port '+blockedOf(n)+'.'),btn('Allow','',()=>allowPorts(t))),h('div.sp1'),iran(t)&&three(t),
   h('div.tcf',null,t.active||S.busy[n]?[btn('Restart','',()=>unit(n,'restart'),'restart'),btn('Stop','',()=>unit(n,'stop'),'stop')]:btn('Start','pri',()=>unit(n,'start'),'play'),btn('Details','',open)),bootView(n))}
/* ================= all entries tunnels ================= */
const entryCityOf=(e,host)=>exitLabel(host)||e.geo?.[host]?.city||cityOf(host)||'';
const entryKhOf=(e,t)=>{const a=e.kharej||[];return a.find(k=>(k.via||[]).includes(t.name))||a.find(k=>t.peer&&(k.host===t.peer||t.peer.startsWith(k.host+':')))};
const entryPlaceOf=(e,t)=>{const k=entryKhOf(e,t),host=k?k.host:t.peer;return entryCityOf(e,host)||host||(t.role==='Kharej'?'entry server':'exit server')};
const entryBlockedOf=(e,n)=>{for(const k of e.kharej||[])if(k.blocked&&k.blocked[n])return k.blocked[n];return ''};
function entryStatusOf(e,t,r){
  if(!e.online)return['off','Offline'];
  if(!t.active)return t.enabled?['down','Down']:['off','Stopped'];
  if(!r)return['off','Checking'];
  if(r.metrics&&!r.alive)return['down','No link'];
  if(entryBlockedOf(e,t.name))return['slow','Ports refused'];
  if(r.loss>=5)return['slow','Lossy'];
  return['up','Up']}
function entryTunnelsCard(e){
  const T=e.tunnels||[],speed=h('span.n.mut'),openEntry=()=>switchEntry(e.id,'tunnels');
  live(()=>{
    if(!e.online){speed.textContent=e.seen?'Last seen '+when(e.seen):'–';return}
    const rows=fleetRows(e),dn=rows.reduce((s,r)=>s+(r.down||0),0),up=rows.reduce((s,r)=>s+(r.up||0),0);
    speed.textContent='↓ '+rate(dn)+' · ↑ '+rateStr(up)});
  let body;
  if(!T.length){
    body=h('div.kv',null,h('span.mut',null,e.online?'No tunnels on this entry yet.':'Entry is unreachable.'),e.online&&btn('New tunnel','',()=>newTunnel({entry:e.id}),'plus'));
  }else{
    const rows=h('div.rows',null,h('div.tr.hd',null,h('span',null,'Name'),h('span',null,'Status'),h('span.o1',null,'Exit'),h('span.r',null,'Download'),h('span.r.hs',null,'Upload'),h('span.r.hs',null,'Conns'),h('span.r.hs',null,'Latency'),h('span.r.hs.o1',null,'Loss'),h('span')));
    T.forEach((t,i)=>{
      const n=t.name,ps=t.ports||[],openT=()=>switchEntry(e.id,'tunnels/'+n);
      const st=h('span'),dVal=h('span'),sp=miniSpark(e.id||'',n),d=h('span.r.n',{css:{display:'inline-flex','flex-direction':'column','align-items':'flex-end',gap:'2px','line-height':'1.2'}},dVal,sp.el),u=h('span.r.n.mut.hs'),cn=h('span.r.n.hs'),la=h('span.r.n.hs'),lo=h('span.r.n.hs.o1');
      live(()=>{
        const l=e.online?fleetRows(e).find(x=>x.name===n):null,[cls,txt]=entryStatusOf(e,t,l),sk=cls+':'+txt;
        if(st.dataset.s!==sk){st.dataset.s=sk;st.replaceChildren(pillOf(cls,txt))}
        const ok=!!(e.online&&l&&(!l.metrics||l.alive)&&t.active);
        dVal.textContent=ok?rateStr(l.down):'–';sp.update(ok?l.down:0,ok?l.up:0,ok);u.textContent=ok?rateStr(l.up):'–';
        cn.textContent=ok?l.conns:'–';la.textContent=(ok&&fmtRtt(l.rtt))||'–';
        lo.textContent=ok?(l.loss||0).toFixed(1)+' %':'–'});
      rows.append(h('div.tr',{'data-et':(e.id||'')+':'+n,css:{'--w':i,cursor:'pointer'},onclick:ev=>{if(!ev.target.closest('button'))openT()}},
        h('button.nm',{type:'button',onclick:openT},h('b',null,n),h('span',null,carName(t)+' · '+ps.length+(ps.length===1?' port':' ports'))),
        st,h('span.o1.mut',null,entryPlaceOf(e,t)),d,u,cn,la,lo,h('div.ra',null,btn('Open','',openT))))});
    body=rows}
  const sub=e.id?(e.host&&e.host.ip)||'Entry':'Primary'+(e.host&&e.host.ip?' · '+e.host.ip:'');
  const right=h('div.lrt',null,(T.length||!e.online)&&speed,e.online&&T.length>0&&btn('New tunnel','',()=>newTunnel({entry:e.id}),'plus'),h('button.lk',{type:'button',onclick:openEntry},'Open entry'));
  const c=card('c12',[e.label,pillOf(e.online?'up':'down',e.online?'Online':'Unreachable'),small(sub)],right,body);
  c.dataset.ec=e.id||'_';
  return c}
function allTunnelsPage(){
  const E=S.ov.entries||[],total=E.reduce((s,e)=>s+(e.tunnels||[]).length,0);
  const ekey=e=>[e.online,e.label,e.host&&e.host.ip,e.online?0:e.seen,(e.tunnels||[]).map(t=>[t.name,t.active,t.enabled,t.carrier,t.reverse,t.peer,(t.ports||[]).length,entryPlaceOf(e,t),entryBlockedOf(e,t.name)])];
  const hdr=part('ft-head',[E.length,total,E.map(e=>e.online)],()=>{
    const sumEl=h('span');
    live(()=>{
      syncFleetSparks();
      let up=0;
      for(const e of S.ov&&S.ov.entries||[]){
        if(!e.online)continue;
        const m=new Map(fleetRows(e).map(r=>[r.name,r]));
        for(const t of e.tunnels||[]){const r=m.get(t.name);if(t.active&&r&&(!r.metrics||r.alive))up++}}
      sumEl.textContent='Total '+total+(total===1?' tunnel':' tunnels')+' across '+E.length+(E.length===1?' entry':' entries')+' · '+up+' up'});
    return head('Tunnels',sumEl,btn('New tunnel','pri',()=>newTunnel(),'plus'))});
  if(total>=2)requestAnimationFrame(()=>curFilterApply&&curFilterApply());
  return[hdr,total>=2&&part('ft-fbar',['fleet'],()=>filterBar(true)),h('div.grid',null,E.map(e=>part('ft-'+(e.id||'_'),ekey(e),()=>entryTunnelsCard(e))))]}
/* ================= the list ================= */
/* what a tunnel's card is made of; everything else on it moves in place */
const wkey=n=>{const w=wdOf(n)||{};return[w.outages,w.ongoing_since]},tkey=t=>[statusOf(t),blockedOf(t.name),t.active,t.carrier,t.reverse,t.peer,t.ports,t.paired,t.uptime?1:0,placeOf(t),hereName(),wkey(t.name),portsOf(t).filter(p=>p.u&&p.u.quota_limit).map(p=>[p.here,Math.round(p.u.quota_used/p.u.quota_limit*50),p.u.exceeded])];
export function tunnelsPage(a,b){if(entryID&&!S.ov.online)return[head('Tunnels',S.ov.label+' is unreachable. Waiting to reconnect.')];const t=a&&tun(a);if(t)return tunnelPage(t,b);if(!a&&S.ov.entries&&S.fleetScope!==false&&!entryID)return allTunnelsPage();const T=tunnels(),up=T.filter(isUp).length,down=T.filter(x=>statusOf(x)[0]==='down').length,off=T.filter(x=>statusOf(x)[1]==='Stopped').length,wait=T.some(x=>statusOf(x)[1]==='Checking'),slow=Math.floor(Date.now()/300000);
  if(T.length>=2)requestAnimationFrame(()=>curFilterApply&&curFilterApply());
  if(!T.length)return[head('Tunnels','None on this server yet.'),empty()];
  return[head('Tunnels',wait?'Asking the tunnels how they are':up+' of '+T.length+' up'+(down?', '+down+' down':'')+(off?', '+off+' stopped':''),btn('New tunnel','pri',()=>newTunnel(),'plus'),ib('more','All tunnels',e=>bulkMenu(e.currentTarget))),T.length>=2&&part('t-fbar',[entryID,'local'],()=>filterBar(false)),h('div.tg',null,T.map(t=>part('t-'+t.name,[tkey(t),slow],()=>tcard(t))),part('t:jobs',1,()=>jobsCard('tgj',null,7)))]}
export const empty=()=>h('section.card.hero0',null,h('div.route0',{'aria-hidden':'true'},h('i'),h('span'),h('i')),h('h2',null,'No tunnel yet'),h('p.mut',null,'A tunnel carries your ports from this server to an exit server. Pick the exit server and the ports; the fastest carrier is found for you.'),h('div.wb',null,btn('New tunnel','pri',()=>newTunnel(),'plus')),h('ol.pstep',null,[['Add the exit server','Its token is on its own screen: run '+S.me.cli+' there and press t'],['Choose the ports','The ones your users connect to'],['Let it test','The fastest way through is found and used']].map(([x,y])=>h('li',null,h('div',null,h('b',null,x),h('p.mut',null,y))))));
/* ================= one tunnel ================= */
function thead(t,tab){const n=t.name,l=S.live[n]||{};return h('div.head',null,h('div.thd',null,ib('back','All tunnels',()=>go('tunnels')),h('div',null,h('h1',null,n,' ',pill(t)),h('p',null,(iran(t)?hereName()+' to '+placeOf(t):placeOf(t)+' to '+hereName())+' over '+carName(t)+(isUp(t)&&t.uptime?', up '+t.uptime:'')))),h('div.acts',null,seg([['live','Tunnel'],['settings','Settings']],tab,k=>go('tunnels/'+n+(k==='settings'?'/settings':'')),'View'),t.active||S.busy[n]?[btn('Restart','on-bg',()=>unit(n,'restart'),'restart'),btn('Stop','on-bg',()=>unit(n,'stop'),'stop')]:btn('Start','pri',()=>unit(n,'start'),'play'),ib('more','More for '+n,e=>tmenu(e.currentTarget,t))))}
// Keep each poll scoped to the Entry that rendered this tunnel. The same
// tunnel name may also exist on a different Entry.
export function carrierOperationCard(n){
  const scope=entryID,base=P(n)+'/carrier-',box=h('div'),view=card('','Carrier control',null,box);
  const owners={'auto-heal':'Auto-Heal','auto-heal-matrix':'Auto-Heal route test','manual-matrix':'Route test','unknown':'Unknown operation','auto-optimize':'Auto-Optimize','manual-switch':'Manual switch','manual-test':'Carrier test','auto-use':'Manual selection'};
  let left=false,reading=false,timer;
  const active=()=>!left&&entryID===scope;
  const cancel=async op=>{
    if(!active()||!op.cancellable||op.cancelling||!op.id)return;
    const r=await act(base+'cancel',{title:'Cancel carrier operation?',confirm:'Stop the current operation on '+n+' and wait for cleanup before another operation starts.',body:{id:op.id},ok:'Cancel operation'});
    if(r)toast('Cancellation requested.');
    poll()
  };
  const configure=async seconds=>{
    if(!active())return;
    const v=await ask('Manual carrier cooldown',{text:'How long should automatic carrier changes pause after a successful manual selection on '+n+'?',fields:[{k:'seconds',label:'Seconds',value:String(seconds),mode:'numeric',hint:'0 disables the pause. Maximum 86400 (one day).'}],ok:'Save'});
    if(!v||!active())return;
    if(!/^\d+$/.test(v.seconds)||Number(v.seconds)>86400)return toastErr('Enter 0 to 86400 seconds.');
    if(await act(base+'cooldown',{method:'PUT',body:{seconds:Number(v.seconds)}}))toast('Cooldown saved.');
    poll()
  };
  const poll=async()=>{
    if(!active()||reading)return;
    clearTimeout(timer);
    reading=true;
    const op=await get(base+'operation');
    reading=false;
    if(!active())return;
    if(!op||op.kind==='unavailable')box.replaceChildren(h('p.mut',null,'Carrier status unavailable.'));
    else {
      const rows=[];
      if(op.locked){
        const stop=btn(op.cancelling?'Cancelling…':'Cancel','',()=>cancel(op));
        stop.disabled=!op.cancellable||!op.id||!!op.cancelling;
        const owner=Object.hasOwn(owners,op.kind)?owners[op.kind]:op.kind||'Carrier operation';
        rows.push(row(op.kind==='unknown'?owner:owner+' · '+dur(op.elapsed_s),op.progress||'In progress',stop))
      }
      const cooldown=op.cooldown_s?dur(op.cooldown_s):'Off';
      rows.push(row('Manual cooldown',op.remaining_s>0?cooldown+' · '+dur(op.remaining_s)+' left':cooldown,btn('Edit','',()=>configure(op.cooldown_s))));
      box.replaceChildren(...rows)
    }
    timer=setTimeout(poll,op?.locked?2000:op?6000:15000)
  };
  onLeave(()=>{left=true;clearTimeout(timer)});
  poll();
  return view
}
function tunnelPage(t,tab){const n=t.name,bl=blockedOf(n),K=tkey(t),slow=Math.floor(Date.now()/300000),p=(id,key,f)=>part('p-'+n+id,key,f);if(tab==='settings')return[p('head2',K,()=>thead(t,'settings')),p('set',1,()=>settings(t)),p('boot',1,()=>bootView(n))];
  return[p('head',[K,S.busy[n]],()=>thead(t,'live')),bl&&h('div.note.warn.c12.mb',null,ico('warn'),h('div',null,h('b',null,'The exit server refuses port '+bl),h('p',null,'Users connect there and are cut at once. Allowing it needs no restart.')),btn('Allow it','pri',()=>allowPorts(t))),
   h('div.grid.tpg',null,p('three',[isUp(t),t.carrier,placeOf(t)],()=>h('div.c12.t4',null,iran(t)&&three(t),tool({icon:'pulse',t:n,kind:'diagnose',label:'Why slow?',sub:'checks both ends',desc:'Checks the link, loss, limits and the load of both servers.',run:()=>diagnose(t)}),!iran(t)&&[tool({icon:'gauge',label:'Limit a port',sub:'speed or quota',desc:'A cap or a quota for one port.',run:()=>limitPort(t)}),tool({icon:'key',label:'Show token',sub:'for the entry server',desc:'Paste it on the entry server to connect.',run:()=>showToken(t)})])),
    h('div.c8.stack',null,p('live',1,()=>h('section.card',null,liveCard([n],''))),p('ports',[t.ports,bl],()=>h('section.card',{id:'ports'},portsTable(t))),p('log',1,()=>logCard(n))),
    h('div.c4.stack',null,iran(t)&&p('carrier-op',entryID,()=>carrierOperationCard(n)),p('link',[entryID,t.auto,t.carrier,t.reverse,t.peer,t.src_pool,t.src_pool_mode,t.peer_pool,t.peer_pool_mode,isUp(t),t.paired,placeOf(t)],()=>linkCard(t)),p('up',[wkey(n),slow,t.active],()=>{const w=wdOf(n);return card('',['Uptime',small('last 24 h')],h('span.mut.n',null,w?w.ongoing_since?'down for '+dur(nowS()-w.ongoing_since):w.outages?w.outages+(w.outages>1?' outages':' outage'):'no outages':''),ribbonOf(n,{big:true}))}),p('jobs',1,()=>jobsCard('',n))),
    p('tools',[K],()=>card('c12','More tools',null,tiles(t)))),p('boot',1,()=>bootView(n))]}
/* ---- ports ---- */
function portsTable(t){const n=t.name,ir=iran(t),box=h('div'),tot=h('span.mut.n'),inp=h('input.in',{placeholder:ir?'443, 8443:443, 51820/udp':'443','aria-label':'New port',onkeydown:e=>{if(e.key==='Enter'){e.preventDefault();add()}}}),err=h('p.err',{role:'alert'});let all=false,key='';
  const add=async()=>{err.textContent='';const out=[],used=ir?usedPorts():new Set();for(const x of norm(inp.value).split(/[\s,]+/).filter(Boolean)){const r=readPort(x,used);if(r.err){err.textContent=r.err;return}r.ports.forEach(p=>out.push(p))}if(!out.length){inp.focus();return}const r=await savePorts(n,[...(tun(n)?.ports||[]),...out],out.length>1?out.length+' ports are open':'Port '+out[0]+' is open');if(r)inp.value=''};
  const draw=()=>{const cur=tun(n)||t,ps=portsOf(cur).map((p,i)=>({...p,i})),big=Math.max(1,...ps.map(p=>p.u?p.u.down+p.u.up:0));ps.sort((a,b)=>((b.u&&b.u.down+b.u.up)||0)-((a.u&&a.u.down+a.u.up)||0)||a.i-b.i);const L=all?ps:ps.slice(0,8);tot.textContent=ps.length+' open'+(todayOf(n)?', '+bytes(todayOf(n))+' today':'');
    const k=JSON.stringify([all,ps.length,L.map(p=>[p.raw,p.u&&[p.u.quota_limit,p.u.rate_limit,p.u.exceeded],blocked(p,cur)])]);if(k!==key){key=k;box.replaceChildren(h('div.pt.hd',null,h('span',null,'Port'),h('span.hs',null,'Conns'),h('span.r',null,'Now'),h('span.r.o1',null,'Total'),h('span.hs',null,'Share and limits'),h('span')),...L.map(p=>{const c=h('span.n.hs'),r=h('span.r.n'),o=h('span.r.n.o1'),u=p.u,x=h('div.shl');const lim=u&&(u.quota_limit>0||u.rate_limit>0);const e=h('div.pt',null,tip(h('span.m.pn',null,h('b',null,p.here),p.exit!==p.here&&h('span.dim',null,' → '+p.exit),p.udp&&h('em',null,'udp'),blocked(p,cur)&&h('em.bad',null,'refused')),()=>portTip({...p,u:(S.ports[n]||[]).find(q=>p.udp?(q.port===p.here+'/udp'||q.port===p.here):q.port===p.here)||p.u},cur)),c,r,o,x,h('div.ra',null,ib('gauge','Limit port '+p.here,()=>limitPort(cur,p.here)),ib('more','More for port '+p.here,b=>menu(b.currentTarget,[['gauge','Speed limit or quota',()=>limitPort(cur,p.here)],u&&u.quota_limit>0&&['restart','Reset the quota',()=>resetQuota(cur,p.here)],ir&&['route','Move to another tunnel',()=>movePorts(cur)],['list','Edit all ports',()=>editPorts(cur)],null,['trash','Close this port',()=>removePort(cur,p),1]].filter(q=>q!==undefined)))));e.f=()=>{const v=portsOf(tun(n)||t).find(q=>q.raw===p.raw),w=v&&v.u;c.textContent=w?w.conns:'–';r.textContent=w?rateStr(w.rate_down):'–';o.textContent=w?bytes(w.down+w.up):'–';if(!x.childElementCount){x.append(h('div.trk',null,h('i')),h('span.dim.n'))}const qx=w&&w.quota_limit>0,pc=qx?w.quota_used/w.quota_limit*100:w?(w.down+w.up)/big*100:0;x.firstChild.className='trk'+(qx?pc>=90?' hot':'':' g');x.firstChild.firstChild.style.width=Math.min(100,pc)+'%';x.lastChild.textContent=[qx&&bytes(w.quota_used)+' of '+bytes(w.quota_limit),lim&&w&&w.rate_limit>0&&'max '+rateStr(w.rate_limit)].filter(Boolean).join(', ')};return e}),...(ps.length>8?[btn(all?'Show the busiest 8':'Show all '+ps.length+' ports','mt',()=>{all=!all;draw()})]:[]))}
    box.querySelectorAll('.pt').forEach(e=>e.f&&e.f())};draw();const tick=()=>loadPorts(n,2500).then(x=>x&&!modal()&&draw());tick();const iv=setInterval(tick,3000);onLeave(()=>clearInterval(iv));
  return[h('div.ch',null,h('h2',null,'Ports'),tot),box,h('div.add',null,inp,btn('Add','',add,'plus')),err]}
/* ---- the carriers ---- */
const MODES=[['balanced','Balanced: every carrier works'],['adaptive','Adaptive: ride the best one'],['active-backup','Backup: the next only on failure'],['replicate','Replicate: every datagram on all, for games']];
const shade=(n,i)=>i?'color-mix(in srgb,'+colOf(n)+' '+[100,62,38,24][Math.min(i,3)]+'%,var(--track))':colOf(n);
const poolIPsOf=v=>Array.isArray(v)?v.filter(Boolean):String(v||'').split(',').map(x=>x.trim()).filter(Boolean);
function pathHealth(p,i,mode,ps){
  const q=!!(p.quarantined||p.quarantine_secs>0||p.state==='quarantined');
  if(p.muted)return{cls:'mut',text:'Muted'};
  if(q)return{cls:'qur',text:'Quarantined'+(p.quarantine_secs>0?' · '+dur(p.quarantine_secs):'')};
  if(!p.alive||p.state==='down')return{cls:'dwn',text:'#'+(i+1)+' Down'};
  if(p.state==='standby')return{cls:'stb',text:'#'+(i+1)+' Standby'};
  const one=mode==='active-backup'||mode==='adaptive';
  if(one&&+(p.share||0)===0&&p.state!=='active')return{cls:'stb',text:'#'+(i+1)+' Standby'};
  if(mode==='active-backup'&&Array.isArray(ps)){
    const firstLive=ps.find(x=>x.alive&&!x.muted&&!(x.quarantined||x.quarantine_secs>0||x.state==='quarantined'));
    if(firstLive&&firstLive!==p&&+(p.share||0)<=+(firstLive.share||0))return{cls:'stb',text:'#'+(i+1)+' Standby'};
  }
  return{cls:'act',text:'#'+(i+1)+' Active'};
}
export function carrierHistory(t,c){
  const n=t.name,p=c&&savedReport(n,c),rows=p?orderedRows(p):[];
  const test=btn('Test carriers','',()=>askTest(n),'swap');
  if(!p||(!c.at&&!p.rows.size))return h('div.blk2.none',null,
    h('p.mut',null,c?'No carrier test on record.':'Could not load the last carrier test.'),
    h('div.wb',null,test,!t.reverse&&legs(t)===1&&btn('Switch carrier','',()=>switchCarrier(t),'swap')));
  return h('div.blk2',null,
    h('div.flr',null,h('span.fl',null,p.mode==='matrix'?'Last matrix · diagnostics':'Last carrier test'),!!c.at&&h('span.dim.n',null,ago(c.at))),
    rows.length?rows.slice(0,3).map(([label,r])=>h('div.rt-summary',null,
      h('b',{title:label},label),h('span.mut',null,r.state),r.down>0&&h('span.n',null,speedStr(r.down)+' ↓'))):
      h('p.mut',null,p.rows.size?'No confirmed connections.':'No carrier results were recorded.'),
    h('div.wb.mt',null,btn('All results','',()=>lastResults(n,c)),test));
}
function linkCard(t){
  const n=t.name,box=h('div.lnkb'),titleEl=h('span');
  let multi=legs(t)>1,hasPool=false,exitOnly=false,poolList=[],poolMode='',poolTitle='';
  function readPools(config){
    poolList=poolIPsOf(config.src_pool??t.src_pool);
    exitOnly=poolList.length<2&&poolIPsOf(config.peer_pool??t.peer_pool).length>=2;
    hasPool=poolList.length>=2||exitOnly;
    poolMode=exitOnly?config.peer_pool_mode??t.peer_pool_mode:config.src_pool_mode??t.src_pool_mode;
    poolTitle=(exitOnly?'Exit':'Outbound')+' IP pool · '+(t.carrier||'–');
    multi=legs(t)>1||(!t.reverse&&hasPool);
    titleEl.textContent=!t.reverse&&hasPool&&legs(t)===1?poolTitle:multi?'Carriers together':'Carrier';
  }
  readPools(t);
  // The carrier itself no longer changes after a test. Refresh this part
  // independently when a job ends, including tests with only failures.
  const history=h('div');
  if(iran(t)){
    let key,request=0;
    const refresh=async()=>{
      const next=S.jobs.filter(j=>['retest','use','carrier','tool'].includes(j.kind)&&j.state!=='running'&&jobTunnel(j)===n).map(j=>j.id).join();
      if(key===next)return;
      key=next;
      const seq=++request,c=await get(P(n)+'/carriers');
      if(seq!==request)return;
      history.replaceChildren(carrierHistory(t,c));
    };
    refresh();
    onLeave(onJobs(refresh));
  }
  const renderMulti=async j=>{
    if(!j)return box.replaceChildren(h('p.mut',null,'Could not read the paths.'));
    const ps=j.paths||[],mode=j.mode||poolMode||'balanced',w=p=>p.alive&&!p.muted&&!p.quarantined?mode==='replicate'?1:+(p.share||0):0;
    const isMultiCarrier=legs(t)>1;
    const isPoolPaths=hasPool||ps.some(p=>p.src_ip||p.ip||p.quarantined||p.quarantine_secs>0||/@/.test(p.name||''));
    if(isPoolPaths&&!isMultiCarrier)titleEl.textContent=poolTitle;
    box.replaceChildren(
      !ps.length?h('p.mut.pe',null,t.active?'The tunnel is running but has not reported any paths.':'The tunnel is not running, so there are no live numbers.'):
      h('div.legb',null,ps.map((p,i)=>w(p)>0&&tip(h('i',{css:{flex:w(p),background:shade(n,i)}}),()=>tb(isMultiCarrier?String(p.name||'').replace(/-rev(?:@.*)?$/,'').replace(/@.*$/,'')+(p.src_ip?' ('+p.src_ip+')':''):(p.src_ip||p.ip||p.name),(p.share||0)+' %',[{l:'Latency',v:fmtRtt(p.rtt)||'–'},{l:'Loss',v:fmtLoss(p.loss)}],'Share of this tunnel’s traffic.')))),
      ...ps.map((p,i)=>{
        const s=+(p.share||0),hl=pathHealth(p,i,mode,ps);
        const baseName=String(p.name||'').replace(/-rev(?:@.*)?$/,'').replace(/@.*$/,'');
        const rawIP=p.src_ip||p.ip||(/[.:]/.test(p.name||'')?String(p.name).replace(/^[^@]+@/,''):'');
        const fam=rawIP?(rawIP.includes(':')?'v6':'v4'):'';
        const dispName=isMultiCarrier?baseName+(rawIP?' · '+rawIP:''):(rawIP||baseName);
        const rttStr=fmtRtt(p.rtt);
        const sharePart=mode==='replicate'?'copy':(mode==='balanced'||s>0&&mode==='adaptive'&&ps.filter(x=>+(x.share||0)>0).length>1)?s+' %':'';
        const metric=p.muted||!p.alive||p.quarantined?'':[sharePart,rttStr].filter(Boolean).join(', ');
        const badge=tip(h('span.wt-hp-b.'+hl.cls,null,h('i'),hl.text),()=>tb(dispName,hl.text,[rttStr&&{l:'Latency',v:rttStr},p.loss!=null&&p.loss!==''&&{l:'Loss',v:fmtLoss(p.loss)},s>0&&{l:'Share',v:s+' %'}],p.quarantine_reason||p.err||''));
        return h('div.wt-hp-row'+(p.muted?'.muted':''),null,
          h('span.wt-hp-l',null,
            isMultiCarrier
              ?[h('span.lgn',null,h('b',null,baseName)),rawIP&&h('span.wt-sp-tag.'+fam,null,fam),rawIP&&h('span.wt-sp-ip',null,rawIP)]
              :[h('span'+(rawIP?'.wt-sp-ip':'.lgn'),null,rawIP?dispName:h('b',null,dispName)),baseName&&rawIP&&h('span.wt-sp-tag.tun',null,baseName),fam&&h('span.wt-sp-tag.'+fam,null,fam)],
            /-rev(?:@|$)/.test(p.name||'')&&h('span.dim',null,'reverse'),
            badge
          ),
          h('span.wt-hp-r.n',null,
            metric&&h('span.mut',{css:{'font-size':'12px'}},metric),
            ib('more','More for '+p.name,e=>menu(e.currentTarget,[[p.muted?'play':'stop',p.muted?'Use '+p.name+' again':'Mute '+p.name,()=>act(P(n)+'/mute',{body:{path:p.name,mute:!p.muted},quiet:true}).then(r=>{if(r){toast(p.name+(p.muted?' carries traffic again':' is muted, no restart needed'));setTimeout(draw,2500)}})],iran(t)&&t.paired&&(/-rev$/.test(p.name)||(t.reverse&&REV.some(x=>x[0]===baseName)))&&ps.length>1&&['trash','Remove '+p.name,()=>toolOp(t,'delrev','Remove '+p.name+' from '+n+'?',(t.reverse?'The leg is taken out on both servers.':'The reverse leg is taken out on both servers.')+' Both restart, so open connections drop for a few seconds.',{carrier:p.name}),1]].filter(Boolean)))
          )
        );
      }),
      !iran(t)?'':(()=>{const poolOnly=isPoolPaths&&!isMultiCarrier,choices=poolOnly?MODES.slice(0,3):MODES,curMode=poolOnly?(poolMode||j.mode||'active-backup'):mode;return h('div.blk2',null,h('span.fl',null,'How they share the work'),pickOne(choices,curMode,m=>{const title=choices.find(x=>x[0]===m)[1].split(':')[0]+' mode?',confirm=n+' restarts with it, so open connections drop for a few seconds.';const req=poolOnly?act(P(n)+'/settings',{method:'PUT',body:{set:{[exitOnly?'peer-pool-mode':'src-pool-mode']:m}},title,confirm,ok:'Switch'}):act(P(n)+'/bond-mode',{body:{mode:m},title,confirm,ok:'Switch'});req.then(r=>{if(r){loadOverview();setTimeout(draw,poolOnly?2500:4000)}else draw()})},'How they share the work'),h('div.wb.mt',null,btn('Switch carrier','',()=>switchCarrier(t),'swap')))})()
    );
  };
  const draw=async()=>{
    if(multi){return renderMulti(await get(P(n)+'/paths'))}
    let pj=null;
    if(iran(t)&&t.active){
      pj=await get(P(n)+'/paths');
      if(pj&&Array.isArray(pj.paths)&&(pj.paths.length>1||(!t.reverse&&pj.paths.some(p=>p.src_ip||p.quarantined||p.quarantine_secs>0)))){
        multi=true;
        return renderMulti(pj);
      }
    }
    const c=h('span.n');live(()=>{const l=S.live[n]||{},rt=fmtRtt(l.rtt);c.textContent=isUp(t)?(rt?rt+', ':'')+(l.loss||0).toFixed(1)+' % loss':'no link'});const top=h('div.kv',null,h('span.lgn',null,h('i.d',{css:{color:isUp(t)?colOf(n):'var(--dim)'}}),h('b',null,t.carrier||'–'),h('span.dim',null,t.reverse?'reverse':'direct')),c);
    const far=placeOf(t);box.replaceChildren(top,h('div.kv',null,h('span',null,'Direction'),h('span',null,(t.reverse===iran(t)?far:hereName())+' connects to '+(t.reverse===iran(t)?hereName():far))));if(t.peer)box.append(h('div.kv',null,h('span',null,iran(t)?'Exit server':'Address'),h('span.m',null,t.peer)));
    if(pj?.active_local_ip){const ip=pj.active_local_ip,fam=ip.includes(':')?'v6':'v4';box.append(h('div.kv',null,h('span',null,'Active IP'),h('span',{css:{display:'inline-flex','align-items':'center',gap:'6px'}},h('span.wt-sp-tag.'+fam,null,fam),h('span.wt-sp-ip',null,ip))))}
    if(t.reverse&&poolList.length>=2){box.append(h('div.kv',null,h('span',null,'Synced IP pool'),h('span.m',{css:{'text-align':'right','overflow-wrap':'anywhere'}},poolList.join(' → ')+' ('+(t.src_pool_mode||'active-backup')+')')))}
  };
  // Older overviews omit the pool fields returned by settings.
  if(iran(t)&&!t.reverse&&legs(t)===1&&!hasPool&&t.peer_pool==null){
    get(P(n)+'/settings').then(config=>{if(config)readPools(config);draw()});
  }else draw();
  const iv=setInterval(()=>!modal()&&multi&&draw(),15000);onLeave(()=>clearInterval(iv));
  return card('lnkc',titleEl,iran(t)&&t.paired&&!SHAPES.test(t.carrier||'')?btn(t.reverse?'Add a leg':'Add a reverse leg','',()=>addRev(t),'plus'):null,box,iran(t)&&history,kernRow(n))}
/* Linux forwards the ports itself (a setting): only shown while the tunnel reports it */
function kernRow(n){const v=h('span'),why=h('p.mut'),b=h('div.blk2',null,h('div.kv',null,h('span',null,'Linux forwarding'),v),why);live(()=>{const l=S.live[n]||{};b.hidden=!l.kf;v.textContent=l.kf||'';why.hidden=!l.kf_why;why.textContent=l.kf_why?l.kf_why[0].toUpperCase()+l.kf_why.slice(1)+'.':''});return b}
/* ---- the log ---- */
function logCard(n){const box=h('div.log',{tabindex:0,'aria-label':'Log of '+n});let warn=false,L=[];const draw=()=>{const at=box.scrollTop+box.clientHeight>=box.scrollHeight-12,l=warn?L.filter(x=>/warn|error|fail|refus|timeout|lost|down/i.test(x)):L;box.replaceChildren(...(l.length?l.map(x=>h('div'+(/warn|error|fail|refus|timeout|lost/i.test(x)?'.w':''),null,x)):[h('div.dim',null,warn?'No warnings in the last 200 lines.':'The log is empty.')]));if(at||!box.scrollTop)box.scrollTop=box.scrollHeight};
  const load=()=>get(P(n)+'/logs?n=200').then(j=>{if(j&&!getSelection().toString()){L=j.lines||[];draw()}else if(!j)box.textContent='Could not read the log.'});load();const iv=setInterval(()=>!document.hidden&&load(),5000);onLeave(()=>clearInterval(iv));return card('logc',['Log',small('last 200 lines, follows')],h('div.lrt',null,seg([['all','All'],['w','Warnings']],'all',k=>{warn=k==='w';draw()},'Lines'),ib('copy','Copy the log',()=>copy(L.join('\n')))),box)}
/* ================= settings of one tunnel ================= */
export const edits={n:0};
const labelOf=(o,v)=>{if(o.key==='max-mbps'&&v)return speedVal(+v)+' '+rateUnit();const c=o.choices.find(x=>x.value===v);return c?c.label:v+(o.custom&&o.custom.unit?' '+o.custom.unit:'')};
function checkCustom(c,v){if(c.ip)return /^\[?[0-9a-fA-F:.]+\]?$/.test(v)?'':'Enter an IPv4 or IPv6 address.';const f=Number(v);return !v||!isFinite(f)||!c.float&&!Number.isInteger(f)||f<(c.min||0)||f>c.max?'Enter '+(c.float?'a number':'a whole number')+' from '+c.min+' to '+c.max+(c.unit?' '+c.unit:'')+'.':''}
const acIs=(now,v)=>{now=(now||'').toLowerCase();return v==='off'?/none|disabled/.test(now):now.includes(v)};
const IP_KEYS=new Set(['src-ip','src-pool','src-pool-mode','src-pool-spread','peer-ip','peer-pool','peer-pool-mode','peer-v4','peer-v6','bind']);
const IP_LABELS={'src-ip':'Source IP','src-pool':'Outbound IP pool','src-pool-mode':'Pool strategy','src-pool-spread':'Spread across carriers','peer-ip':'Exit IP','peer-pool':'Exit IP pool','peer-pool-mode':'Exit pool strategy','peer-v4':'Exit IPv4','peer-v6':'Exit IPv6','bind':'User listen IPs'};
function settings(t){const n=t.name,wrap=h('div.scol.ts'),bar=h('div.apply',{hidden:true}),pend={};let offJob=null;edits.n=0;onLeave(()=>{edits.n=0;offJob?.();offJob=null});
  const load=async()=>{const [j,ipData]=await Promise.all([get(P(n)+'/settings'),get('local-ips')]);if(!j||!j.options)return wrap.replaceChildren(h('section.card.sc',null,h('p.mut',null,'Could not read the settings.')));for(const k in pend)delete pend[k];edits.n=0;bar.hidden=true;const O=j.options,secs=[],localIPs=Array.isArray(ipData?.ips)?ipData.ips:[];
    const optVal=k=>O.find(o=>o.key===k)?.value??'';
    const asCSV=v=>Array.isArray(v)?v.filter(Boolean).join(','):String(v||'');
    const first=[row('Start at boot','Comes back by itself after this server reboots.',toggle('Start at boot',j.boot,async v=>{const r=await act(P(n)+'/boot',{body:{on:v}});if(!r)return false;loadOverview()}))];
    if(j.presets&&j.presets.length){const cur=(j.presets.find(p=>j.ac_where==='here'&&acIs(j.ac_now,p.value))||{}).value||'';first.push(h('div.set.sm.wide',null,h('div',null,h('b',null,'Anti-censorship'),h('p',null,j.ac_where==='kharej'?'This tunnel is reverse, so it is set on the exit server.':'Hides the start of each connection from filters.')),pickOne([...(cur?[]:[['',j.ac_where==='kharej'?'Pick a preset':'Custom']]),...j.presets.map(p=>[p.value,p.label])],cur,v=>{const p=j.presets.find(x=>x.value===v);if(!p)return;act(P(n)+'/ac-preset',{body:{preset:v},title:'Anti-censorship: '+p.label,confirm:(p.hint?p.hint[0].toUpperCase()+p.hint.slice(1)+'. ':'')+(j.ac_where==='kharej'?'The exit server applies it and goes back if the tunnel does not come up.':n+' restarts with it, so open connections drop for a few seconds.'),ok:'Apply'}).then(x=>x?setTimeout(()=>wrap.isConnected&&load(),x.job?6000:1500):load())},'Anti-censorship preset')));if(j.ac_where==='here')first.push(row('What passes the filter','Tries each disguise against this route.',btn('Test it','',()=>act(P(n)+'/ac-test'),'eye')))}
    const curPool=(optVal('src-pool')||asCSV(j.src_pool)||asCSV(t.src_pool)).split(',').filter(Boolean);
    const peerInit={
      peer_ip:j.peer_ip??(optVal('peer-ip')||t.peer_ip||''),
      peer_pool:poolIPsOf(j.peer_pool??(optVal('peer-pool')||t.peer_pool)),
      peer_pool_mode:j.peer_pool_mode??(optVal('peer-pool-mode')||t.peer_pool_mode||'')
    };
    let linkToggle;
    const syncToggle=()=>{
      if(linkToggle)linkToggle.hidden=poolIPsOf(pend['src-pool']??curPool).length>=2||poolIPsOf(pend['peer-pool']??peerInit.peer_pool).length>=2;
    };
    const curBind=(optVal('bind')||j.bind||t.bind||'').split(',').filter(Boolean);
    const bindAllowsV6=curBind.length===0||curBind.some(ip=>ip.includes(':'));
    const v6=j.ipv6;if(v6){
      {const sw=toggle('IPv6 between the servers',v6.link,async on=>{const srcChoice=pend['src-ip']||'';const r=await act(P(n)+'/ipv6',{body:{on,src_ip:on&&srcChoice.includes(':')?srcChoice:''},title:on?'Move '+n+' to IPv6?':'Move '+n+' back to IPv4?',confirm:!on?'Open connections drop for a few seconds.':v6.test?'Its carrier, '+carLabel(t.carrier)+', works on IPv4 only, so the other carriers are tested over IPv6 first and the best one is used. That takes a few minutes, and '+n+' keeps running.':'Open connections drop for a few seconds. If IPv6 does not connect, '+n+' goes back to IPv4 by itself.',ok:on?'Use IPv6':'Use IPv4'});
          if(r&&r.job&&wrap.isConnected){offJob?.();const off=onJobs(()=>{const q=S.jobs.find(x=>x.id===r.job);if(q&&q.state!=='running'){off();if(offJob===off)offJob=null;if(wrap.isConnected&&!edits.n)load()}});offJob=off}return false});sw.disabled=!!v6.why;
        linkToggle=row('IPv6 between the servers',v6.why||v6.note||(v6.link?'On. '+n+' goes back to IPv4 by itself if IPv6 stops working.':'Connects this server to the exit server over IPv6.'),sw);syncToggle();first.push(linkToggle)}
      if(v6.users&&bindAllowsV6)first.push(row('IPv6 for your users',(curBind.length?'Listening on your selected IPv6 listen address.':'Always on. They can use this address too.')+(v6.warn?' '+v6.warn:''),h('span',{css:{'max-width':'21ch','overflow-wrap':'anywhere','text-align':'right'}},v6.users)))}
    secs.push(['General',first]);
    const draw=()=>{const k=Object.keys(pend);edits.n=k.length;bar.hidden=!k.length;if(!k.length)return;const both=k.some(x=>O.find(o=>o.key===x)?.both_ends),only=k.length===1&&'max-mbps' in pend;bar.replaceChildren(h('span',null,h('b',null,k.length+(k.length>1?' changes':' change')),h('span.mut',null,' '+k.map(x=>{const o=O.find(q=>q.key===x);return o?o.label+': '+labelOf(o,pend[x]):(IP_LABELS[x]||x)+': '+(x==='src-pool-spread'?(pend[x]==='false'?'Off':'On'):(pend[x]||'Auto'))}).join(', '))),h('div.wb',null,btn('Discard','',load),btn(only?'Apply':'Apply and restart','pri',()=>act(P(n)+'/settings',{method:'PUT',body:{set:{...pend}},title:'Apply '+k.length+(k.length>1?' changes?':' change?'),confirm:only?'The new speed limit is saved on both servers when they are paired, and applies within a few seconds.':(both?'The exit server changes first; if it refuses, nothing changes here. ':'')+n+' restarts once, so open connections drop for a few seconds.',ok:only?'Apply':'Apply and restart'}).then(r=>{if(r){toast(r.note||'Applied. '+n+' restarted.');loadOverview();load()}}))))};
    const showOutbound=iran(t)||O.some(o=>o.key==='src-ip'||o.key==='src-pool');
    const showBind=iran(t)||O.some(o=>o.key==='bind');
    const showIPCard=showOutbound||showBind;
    if(showIPCard){
      const ipRows=[];
      if(showOutbound){
        const carLegs=(t.carrier||'').split('+').filter(Boolean);
        const reverseLeg=c=>c.split(':')[0].endsWith('-rev')||c.startsWith('reverse-');
        const isReverse=carLegs.length>1?carLegs.every(reverseLeg):!!t.reverse||carLegs.some(reverseLeg);
        const hasReverseLeg=isReverse||carLegs.some(reverseLeg);
        const peer=(t.peer||'').split(',')[0].replace(/^\[(.*)\](?::\d+)?$/,'$1');
        const kh=khOf(t);
        const target=kh?.res?.ip6||(/^[a-fA-F0-9]*:[a-fA-F0-9]*:[a-fA-F0-9:.]*$/.test(peer)?peer:'');
        const init={
          src_ip:optVal('src-ip')||asCSV(j.src_ip)||asCSV(t.src_ip),
          src_pool:optVal('src-pool')||asCSV(j.src_pool)||asCSV(t.src_pool),
          src_pool_mode:optVal('src-pool-mode')||j.src_pool_mode||t.src_pool_mode||'',
          src_pool_spread:String(optVal('src-pool-spread')||j.src_pool_spread||'').toLowerCase()==='false'?'false':'',
          peer_v4:optVal('peer-v4')||j.peer_v4||'',
          peer_v6:optVal('peer-v6')||j.peer_v6||''
        };
        const defPeerV4=kh?.host&&!kh.host.includes(':')?kh.host:'';
        const defPeerV6=target||'';
        const showExit=iran(t)&&!isReverse;
        const setKey=(k,nv,iv)=>{if((nv||'')===(iv||''))delete pend[k];else pend[k]=nv||''};
        const sp=srcPoolPicker({
          hidePeerInputs:showExit,
          ips:localIPs,
          ipRoles:S.ov?.ip_roles,
          ...init,
          canSpread:isReverse?legs(t)>1:carLegs.filter(c=>c.replace(/:.*$/,'').endsWith('-rev')).length>1,
          peer_v4:isReverse?'':(init.peer_v4||defPeerV4),
          peer_v6:isReverse?'':(init.peer_v6||defPeerV6),
          isReverse,
          hasReverseLeg,
          entry:entryID,
          target,
          test:!!(v6&&(v6.link||localIPs.some(x=>x.family==='ipv6'))),
          label:'Outbound IP pool / Failover',
          optional:false,
          help:'Choose a single outbound IP, priority failover, or multi-IP load balancing.',
          onChange:v=>{
            setKey('src-ip',v.src_ip,init.src_ip);
            setKey('src-pool',asCSV(v.src_pool),init.src_pool);
            setKey('src-pool-mode',v.src_pool_mode,init.src_pool_mode);
            setKey('src-pool-spread',v.src_pool_spread,init.src_pool_spread);
            if(!showExit&&!isReverse){
              setKey('peer-v4',v.peer_v4,init.peer_v4);
              setKey('peer-v6',v.peer_v6,init.peer_v6);
            }
            syncToggle();
            draw();
          }
        });
        ipRows.push(sp.el);
        if(showExit){
          const ep=exitIPPicker({
            ...peerInit,ips:exitIPs(kh?.res),optional:false,
            onChange:v=>{
              setKey('peer-ip',v.peer_ip,initial.peer_ip);
              setKey('peer-pool',asCSV(v.peer_pool),asCSV(initial.peer_pool));
              setKey('peer-pool-mode',v.peer_pool_mode,initial.peer_pool_mode);
              syncToggle();
              draw();
            }
          });
          // Compare against the picker's effective defaults, including implicit failover.
          const initial=ep.value();
          ipRows.push(ep.el);
        }
      }
      if(showBind){
        const normBind=v=>[...new Set(asCSV(v).split(/[\s,]+/).map(ip=>ip.trim().replace(/^\[(.*)\]$/,'$1')).filter(ip=>ip&&ip!=='0.0.0.0'&&ip!=='::'&&ip.toLowerCase()!=='auto'))].join(',');
        const initBind=normBind(optVal('bind')||asCSV(j.bind)||asCSV(t.bind));
        const bp=bindIPPicker({
          ips:localIPs,
          ipRoles:S.ov?.ip_roles,
          value:initBind,
          onChange:v=>{
            if((v||'')===(initBind||''))delete pend['bind'];
            else pend['bind']=v||'';
            draw();
          }
        });
        ipRows.push(h('div.blk2',null,h('span.fl',null,'User listen IPs'),bp.el));
      }
      secs.push(['Outbound & Listen IPs',ipRows]);
    }
    const rest=showIPCard?O.filter(o=>!IP_KEYS.has(o.key)):O;
    [...new Set(rest.map(o=>o.group))].forEach(g=>secs.push([g,rest.filter(o=>o.group===g).map(o=>{const box=h('div.optc'),b=h('div');const paint=()=>{const v=o.key in pend?pend[o.key]:o.value,known=o.choices.some(c=>c.value===v),set=x=>{if(x===o.value)delete pend[o.key];else pend[o.key]=x;paint();draw()};box.classList.toggle('chg',o.key in pend);
        const custom=async()=>{
          // Keep the pending settings and API payload in the server's original units.
          const scale=o.key==='max-mbps'?speedVal(1):1;
          const c=scale===1?o.custom:{...o.custom,min:o.custom.min*scale,max:o.custom.max*scale,unit:rateUnit()};
          let err='',val=known?'':scale===1?v:String(+v*scale);
          for(;;){const r=await ask(o.label,{text:o.help,fields:[{k:'v',label:'Value'+(c.unit?' in '+c.unit:''),ph:c.ip?'10.0.0.5':c.min+' to '+c.max,value:val,mode:c.ip?null:'decimal'}],ok:'Set',err});if(!r)return paint();err=checkCustom(c,r.v);if(!err)return set(scale===1?r.v:String(+r.v/scale));val=r.v}};
        b.replaceChildren(pickOne([...o.choices.map(c=>[c.value,labelOf(o,c.value)]),...(known?[]:[[v,labelOf(o,v)]]),...(o.custom?[['\0','Other value…']]:[])],v,x=>x==='\0'?custom():set(x),o.label))};paint();box.append(b);return h('div.set.sm.wide',null,h('div',null,h('b',null,o.label,o.both_ends&&tip(h('em.tag',null,'both ends'),()=>'Changed on both servers')),h('p',null,o.help)),box)})]));
    wrap.replaceChildren(...secs.map(([g,rs],i)=>h('section.card.sc',{css:{'--k':i}},h('div.ch',null,h('h2',null,g)),rs)))};load();return h('div',null,wrap,bar)}
