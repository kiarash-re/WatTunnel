// The wizard and Settings share a source selector. A test only edits the
// current form. Creating the tunnel or applying settings saves the choice.
import {h,btn,pickOne,small} from './ui.js';
import {api} from './store.js';

const outcome=r=>r.ok?'OK · '+r.rtt_ms+' ms':'failed';
const ipLabel=x=>x.ip+(x.iface?' · '+x.iface:'')+' ('+(x.family==='ipv6'?'IPv6':'IPv4')+')';

export function sourcePicker({ips,current,choose,custom,help,test,entry,target}){
  const label=custom?'Source IP':'IPv6 source address',box=h('div.optc');
  const results=h('div',{hidden:true,role:'status',css:{'grid-column':'1 / -1','overflow-wrap':'anywhere'}});
  const button=test&&btn('Test IPv6','',probe,'pulse');
  const row=h('div.set.sm.wide.ip-source',null,
    h('div',null,h('div.flr',null,h('b',null,label,custom&&small('optional')),button),h('p',null,help)),
    box,results);
  let checked=new Map();
  function select(ip,automatic=false){
    choose(ip,automatic);
    if(custom)refresh(); // Settings refreshes both selectors together.
  }
  function refresh(){
    const value=current(),opts=[['','Auto (route picks)']];
    for(const x of ips){
      const r=checked.get(x.ip);
      opts.push([x.ip,(r?outcome(r)+' · ':'')+ipLabel(x)]);
    }
    if(value&&!opts.some(([ip])=>ip===value))opts.push([value,value]);
    if(custom)opts.push(['\0','Other IP…']);
    box.replaceChildren(pickOne(opts,value,v=>v==='\0'?custom():select(v),label));
  }
  async function probe(){
    const before=current();
    button.disabled=true;
    results.hidden=false;
    results.textContent=target?'Testing the route to '+target+'…':'Testing public IPv6 connectivity…';
    checked.clear();
    refresh();
    try{
      const {ok,j}=await api('ipv6/test',{method:'POST',entry,body:{target}});
      // Changing entry, exit or address family replaces the picker.
      if(!row.isConnected)return;
      if(!ok||!Array.isArray(j.results)){
        results.textContent=j.error||'Could not test IPv6.';
        return;
      }
      checked=new Map(j.results.map(r=>[r.ip,r]));
      ips=[...ips.filter(x=>x.family!=='ipv6'),...j.results.map(r=>({...r,family:'ipv6'}))];
      results.replaceChildren(...j.results.map(r=>h('div.kv',null,
        r.ok?h('button.lk',{type:'button',onclick:()=>select(r.ip),'aria-label':'Use '+r.ip},r.ip):h('span',null,r.ip),
        h('span.n',{title:r.err,css:{color:r.ok?'var(--greenT)':'var(--redT)','white-space':'nowrap'}},outcome(r)))));
      if(!j.results.length)results.textContent='No local IPv6 addresses found.';
      if(checked.get(j.best)?.ok&&current()===before)select(j.best,true);
      else refresh();
    }catch{
      results.textContent='Could not test IPv6. Check the connection and try again.';
    }finally{
      button.disabled=false;
    }
  }
  refresh();
  return {row,refresh};
}
