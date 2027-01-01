// Runs at the end of store_test.mjs, after the real panel module graph loads.
import assert from 'node:assert/strict';
import {S} from './store.js';
import {parse,runTest,savedReport,pct,result} from './jobs.js';
import {orderedRows,reportView,canBuildBond,addLegCarrier,selectionAction,retestOptions} from './retest.js';
import {carrierHistory} from './tunnels.js';

const t={name:'east',role:'Iran',auto:true,paired:true,carrier:'tls'},fixed={...t,auto:false};
S.ov={tunnels:[t]};
S.jobs=[];
const rows=['ok|tcp|61|1|120','ok|tls|12|8|18|working||0|1.5','ok|tcp|20|0|122|partial|upload timeout|2|35',
  'ok|udp|0|0|25|connected|speed unavailable|0|4','ok|udp hop|0.1|0.1|30|slow|low rate|0|4',
  'ok|grpc reverse|9|10|40|unstable|earlier result retained|8|60',
  'fail|ws|blocked|unreachable','fail|h2|cannot launch|error','fail|wss|ended early|skipped'];
const saved={at:100,rows,mode:'full',policy:'gaming',rank:['tls','udp hop','grpc reverse','tcp','udp']};
const log=['TUNNEL=east','ATMODE=full','ATPOLICY=gaming','ATPLAN=8',...rows.map(r=>'ATROW='+r),'ATRANK='+JSON.stringify(saved.rank),'ATPICK=tcp'];
const p=parse({log});
assert.equal(p.rows.size,8);
assert.deepEqual(p.rows.get('tcp'),{ok:true,state:'partial',down:20,up:0,rtt:122,why:'upload timeout',loss:2,jitter:35});
assert.deepEqual(orderedRows(p).map(([l])=>l),saved.rank);
assert.deepEqual(orderedRows(savedReport(t.name,saved)),orderedRows(p));
assert.deepEqual([...p.applied],[]);
assert.deepEqual([...savedReport(t.name,{...saved,use:['udp']}).applied],[]);
assert.deepEqual([...savedReport(t.name,{...saved,use:['tls']}).applied],['tls']);
const old=savedReport(t.name,{rows:['ok|tcp|10|20|12','ok|udp|1|3|5','fail|tcp|no|link']});
assert.deepEqual(orderedRows(old).map(([l])=>l),['udp']);
assert.equal(old.rows.get('tcp').why,'no|link');
assert.equal(old.rows.get('udp').loss,null);
assert.deepEqual(parse({log:['ATRANK=[broken']}).rank,[]);
const j={kind:'retest',id:'r',state:'running',tunnel:'east',result:{ATPICK:'tcp'}};
const live=S.job.r={log:['ATMODE=full','ATPLAN=2','ATNOW=tcp','ATNOW=tls','ATROW=ok|tls|1|2|3']};
assert.equal(parse(live).now,'tcp');
live.log.push('ATROW=ok|tcp|4|5|6','ATREFINE=tcp|tls','ATNOW=tls','ATROW=ok|tls|2|3|4');
const measuring=pct(j);
live.log.push('ATREFINE=tls','ATNOW=tls');
assert.ok(pct(j)>measuring&&pct(j)<99);
assert.equal(parse(live).rdone.size,0);
assert.doesNotMatch(result({...j,state:'failed'}),/chosen|applied/i);

const eight=['udp hop','tcp','tcp reverse','tls','h2','h2c','ws','wss'];
assert.ok(canBuildBond(eight,true));
for(const invalid of [[...eight,'grpc'],['udp','udp hop'],['wss','wss via CDN'],['tls','tls'],['spray','tcp'],['tcp','udp reverse'],['tls fp chrome','udp']])
  assert.equal(canBuildBond(invalid,true),false,invalid.join(','));
assert.equal(canBuildBond(['tls','tcp reverse'],false),false);
assert.ok(canBuildBond(['tls reverse','udp reverse'],false));
assert.equal(addLegCarrier({...t,carrier:'tcp+grpc-rev'},'grpc reverse'),'');
assert.equal(addLegCarrier({...t,carrier:'tcp',reverse:true},'tcp reverse'),'');
assert.equal(addLegCarrier({...t,carrier:'tcp+tls+ws+wss+h2+h2c+udp+icmp'},'grpc reverse'),'');
assert.equal(addLegCarrier({...t,paired:false},'grpc reverse'),'');
assert.equal(addLegCarrier({...t,carrier:'spray'},'grpc reverse'),'');
for(const label of ['tls','udp hop','grpc reverse','wss via CDN','tcp rst example.com'])
  assert.equal(selectionAction(fixed,[label]),null,label);
assert.equal(selectionAction({...fixed,reverse:true},['udp']),null);
assert.equal(selectionAction({...fixed,carrier:'tls+tcp'},['udp']),null);

// Exercise the actual controls and confirmation handlers using a small DOM.
let dialog;
class Element {
  constructor(tag){this.tag=tag;this.children=[];this.attrs={};this.events={}}
  append(...xs){this.children.push(...xs)}
  replaceChildren(...xs){this.children=xs}
  get lastChild(){return this.children.at(-1)}
  get textContent(){return this.children.map(x=>x.textContent??x).join(' ')}
  set textContent(v){this.replaceChildren(v)}
  get selectedOptions(){return this.children.filter(x=>x.value===this.value)}
  setAttribute(k,v){this.attrs[k]=String(v)}
  getAttribute(k){return this.attrs[k]}
  addEventListener(k,f){(this.events[k]??=[]).push(f)}
  fire(k){for(const f of this.events[k]||[])f({currentTarget:this,preventDefault(){}})}
  querySelectorAll(tag){return this.children.filter(x=>x instanceof Element).flatMap(x=>[...(x.tag===tag?[x]:[]),...x.querySelectorAll(tag)])}
  querySelector(tag){return this.querySelectorAll(tag)[0]}
  showModal(){dialog=this}
  close(){this.fire('close')}
  focus(){}
  remove(){}
  contains(){return false}
  removeAttribute(k){delete this.attrs[k]}
  classList={remove(){}};
  style={setProperty(k,v){this[k]=v}};
}
document.createElement=tag=>new Element(tag);
document.createElementNS=(_,tag)=>new Element(tag);
const buttons=el=>el.querySelectorAll('button'),button=(el,label)=>buttons(el).find(b=>b.textContent.trim()===label||b.attrs['aria-label']===label);
const show=(data,state='done')=>{const box=new Element('div');reportView(box)(data,{...j,state});return box};
const posts=[];
globalThis.fetch=async(path,o)=>{
  posts.push([path,JSON.parse(o.body)]);
  return {ok:true,status:200,headers:new Headers(),json:async()=>({})};
};
const form=retestOptions();
assert.deepEqual(form.value(),{mode:'full',policy:'balanced',test:'normal'});
const policy=form.querySelector('select');
assert.deepEqual(policy.children.map(x=>x.value),['balanced','gaming','download','upload','stability','bond']);
policy.value='upload';policy.fire('change');
button(form,'Matrix').fire('click');
assert.deepEqual(form.value(),{mode:'matrix',policy:'upload',test:'normal'});
await runTest('east',{pick:'best'});
await runTest('east',{mode:'quick',policy:'bond',carriers:['udp/d']});
assert.deepEqual(posts.splice(0),[['api/tunnels/east/retest',{mode:'full',policy:'balanced'}],
  ['api/tunnels/east/retest',{mode:'quick',policy:'bond',carriers:['udp/d']}]]);
const polling=new Element('div'),update=reportView(polling);
update(p,{...j,state:'done'});
const checkbox=button(polling,'Select tls');
checkbox.fire('click');
update(parse({log:[...log]}),{...j,state:'done'});
assert.equal(button(polling,'Select tls'),checkbox);
assert.equal(checkbox.getAttribute('aria-checked'),'true');
S.ov.tunnels=[fixed];
update(p,{...j,state:'done'});
assert.ok(!button(polling,'Select tls'));
S.ov.tunnels=[t];
const liveBox=new Element('div'),refresh=reportView(liveBox);
refresh(p,j);
liveBox.querySelector('details').open=true;
refresh(parse({log:[...log,'ATNOW=udp']}),j);
assert.ok(liveBox.querySelector('details').open);
assert.doesNotMatch(show(savedReport(t.name,{rows:['ok|tls|1|2|0|connected||0|0']})).textContent,/ms jitter/);
const view=show(p);
const tracks=view.querySelectorAll('div').filter(e=>e.className?.split(' ').includes('trk'));
assert.equal(tracks.length,5);
assert.equal(tracks[0].children[0].style.width,'60%');
assert.equal(tracks[3].children[0].style.width,'100%');
assert.equal(tracks[4].children[0].style.width,'0%');
assert.equal(view.querySelectorAll('div').find(e=>e.className==='pst rt-progress').children.length,8);
assert.equal(buttons(show(savedReport(t.name,{rows:['ok|tls reverse · entry ::1|2|3|4']}))).length,0);
assert.doesNotMatch(view.textContent,/In use|NaN|\b0\.0 MB\/s up/);
for(const label of ['Gaming','Partial','Connected','Working','Slow','Unstable','Unreachable','Error','Skipped','upload timeout','1.5 ms jitter','8% loss'])
  assert.ok(view.textContent.includes(label),label);
assert.doesNotMatch(show(parse({log:[...log,'APPLIED=tcp']})).textContent,/In use/);
const applied=show(parse({log:[...log,'APPLIED=tls']}));
assert.match(applied.textContent,/In use/);
button(applied,'Select tls').fire('click');
assert.ok(button(applied,'Switch').disabled);
assert.equal(buttons(show(p,'running')).length,0);
const matrix=show(savedReport(t.name,{...saved,mode:'matrix'}));
assert.match(matrix.textContent,/diagnostics only/);
assert.equal(buttons(matrix).length,0);
const tail=show(parse({log:log.slice(4),result:{ATMODE:'matrix',ATPOLICY:'gaming',ATPLAN:'200',TUNNEL:'east'}}));
assert.equal(buttons(tail).length,0);
assert.match(tail.textContent,/latest rows/);
assert.match(carrierHistory(t,{at:0,rows:[]}).textContent,/No carrier test on record/);
assert.match(carrierHistory(t,{at:1,rows:[]}).textContent,/No carrier results/);
assert.match(carrierHistory(t,{at:1,rows:['fail|tcp|no link']}).textContent,/No confirmed connections/);
assert.match(carrierHistory(t,null).textContent,/Could not load/);
assert.doesNotMatch(carrierHistory(t,saved).textContent,/61\.0/);

async function confirmAction(view,label,path,body){
  button(view,label).fire('click');
  assert.equal(posts.length,0);
  dialog.querySelector('form').fire('submit');
  await new Promise(resolve=>setImmediate(resolve));
  assert.deepEqual(posts.splice(0),[['api/tunnels/east/'+path,body]]);
}
button(view,'Select udp').fire('click');
assert.ok(button(view,'Select udp hop').disabled);
await confirmAction(view,'Switch','use',{labels:['udp']});
button(view,'Select tls').fire('click');
await confirmAction(view,'Build bond','use',{labels:['udp','tls']});
await confirmAction(view,'Add as Leg','tool',{op:'addrev',carrier:'grpc'});
S.ov.tunnels=[fixed];
const fv=show(p);
assert.ok(!button(fv,'Select tcp'));
assert.equal(buttons(fv).filter(b=>b.textContent.trim()==='Switch').length,2);
await confirmAction(fv,'Switch','carrier',{carrier:'tcp'});
await confirmAction(fv,'Add as Leg','tool',{op:'addrev',carrier:'grpc'});
