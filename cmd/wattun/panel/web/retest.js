// Existing tunnels only. Pair and create still use the original test and picker.
import {h,btn,ico,spin,pillOf,seg,pickOne,speedVal,rateUnit} from './ui.js';
import {act,enc,tun} from './store.js';
import {CAR,SHAPES,PRESETS,testPick,presetName} from './carriers.js';

const modes=[['quick','Quick'],['full','Full'],['matrix','Matrix']];
const policies=[['balanced','Balanced'],['gaming','Gaming'],['download','Download'],['upload','Upload'],['stability','Stability'],['bond','Bond']];
const describe={
  quick:'Check connectivity with small transfers. Rates are estimates.',
  full:'Measure download, upload, latency, loss and jitter. This uses more traffic.',
  matrix:'Compare IP paths for diagnostics only. You cannot apply a matrix result.'
};
export function retestOptions(initial={}){
  let mode=initial.mode||'full',policy=initial.policy||'balanced';
  const hint=h('p.hint',{'aria-live':'polite'},describe[mode]),pick=testPick({compact:true,cur:PRESETS[initial.preset]?.[1]?initial.preset:'normal'});
  const options=h('div.rt-options',null,
    h('div',null,h('span.fl',null,'Test mode'),seg(modes,mode,v=>{mode=v;hint.textContent=describe[v]},'Test mode')),
    h('div',null,h('span.fl',null,'Rank by'),pickOne(policies,policy,v=>{policy=v},'Rank by')));
  options.querySelector('[aria-pressed=true]')?.setAttribute('autofocus','');
  const box=h('div.rt-form',null,options,hint,h('span.fl',null,'Carriers'),pick);
  box.value=()=>({...pick.value(),mode,policy});
  box.wrong=pick.wrong;
  return box;
}

const number=s=>s?.trim()&&Number.isFinite(+s)&&+s>=0?+s:null;
export function readRow(kind,body){
  const f=body.split('|');
  if(kind==='fail'){
    const state=f.length>1&&['unreachable','error','skipped'].includes(f.at(-1))?f.pop():'failed';
    return {ok:false,state,why:f.join('|')};
  }
  const [down,up,rtt,status]=f;
  const state=['working','connected','partial','slow','unstable'].includes(status)?status:'working';
  return {ok:true,down:number(down),up:number(up),rtt:number(rtt),state,
    why:f.length>=7?f.slice(4,-2).join('|'):f[4]||'',loss:number(f.length>=7?f.at(-2):''),jitter:number(f.length>=7?f.at(-1):'')};
}
export function orderedRows(p){
  const order=new Map(p.rank.map((l,i)=>[l,i]));
  // Only rank the final observation of each label. Older tests had no policy.
  return [...p.rows].filter(([,r])=>r.ok).sort(([a,x],[b,y])=>
    p.rank.length?(order.get(a)??p.rank.length)-(order.get(b)??p.rank.length):p.mode?0:y.down-x.down);
}

export const REVCAP=new Set(['tcp','tls','ws','wss','h2','h2c','grpc']);
const bondable=new Set([...REVCAP,'icmp','udp','gre','gre-plain','ipip']);
const fixedCarriers=new Set([...CAR.map(c=>c[0]).filter(c=>c!=='udp-hop'),...SHAPES]);
const matrixLabel=l=>l.includes('→')||l.includes(' · entry ');
const reverse=l=>l.endsWith(' reverse');
const base=l=>l.split(' ')[0];
const legs=t=>(t.carrier||'').split('+').map(l=>l.split(':')[0]);
// An old job may describe a carrier that has since been replaced.
export function matchesSelection(t,labels){
  if(!t||!labels.length||t.reverse&&!labels.every(reverse))return false;
  const current=legs(t),applied=labels.map(l=>base(l)+(!t.reverse&&reverse(l)?'-rev':''));
  return current.length===labels.length&&current.every(l=>applied.includes(l));
}
export function canBuildBond(labels,paired){
  if(labels.length<2||labels.length>8)return false;
  const mixed=labels.some(reverse)&&!labels.every(reverse);
  const keys=new Set();
  for(const l of labels){
    const c=base(l),rev=reverse(l);
    if(!bondable.has(c)||!(l===c||l==='udp hop'||rev||/ via CDN$| · chrome\+ech/.test(l)))return false;
    if(mixed&&rev&&(!paired||!REVCAP.has(c)))return false;
    // UDP and UDP hop, or direct and CDN variants, write the same peer key.
    keys.add(c+(rev?'-rev':''));
  }
  return keys.size===labels.length;
}
export function addLegCarrier(t,l){
  if(!t?.paired||!reverse(l)||!REVCAP.has(base(l)))return '';
  const current=legs(t),key=base(l)+(t.reverse?'':'-rev');
  return current.length<8&&current.every(c=>bondable.has(c.replace(/-rev$/,'')))&&!current.includes(key)?base(l):'';
}
export function selectionAction(t,labels){
  if(!t||!labels.length||labels.some(matrixLabel))return null;
  if(t.auto){
    if(labels.length>1&&!canBuildBond(labels,t.paired))return null;
    return {path:'use',body:{labels},label:labels.length>1?'Build bond':'Switch'};
  }
  // The temporary test listeners have been removed. Only a plain carrier
  // switch is reproducible on a single, direct fixed tunnel.
  const car=labels[0].replace(/ \(shape only\)$/,'');
  if(labels.length!==1||!t.paired||t.reverse||legs(t).length!==1||car===t.carrier||!fixedCarriers.has(car))return null;
  return {path:'carrier',body:{carrier:car},label:'Switch'};
}
function apply(t,labels,leg=false){
  const current=tun(t.name),carrier=leg&&addLegCarrier(current,labels[0]);
  const action=leg?carrier&&{path:'tool',body:{op:'addrev',carrier},label:'Add as Leg'}:selectionAction(current,labels);
  if(!action||current.auto!==t.auto)return;
  const {path,body,label}=action;
  const title=leg?'Add '+labels[0]+' to '+t.name+'?':'Switch '+t.name+' to '+labels.join(' + ')+'?';
  const details=leg?'The exit server will dial a new reverse leg on a free port. Both ends restart. ':
    path==='carrier'?'This changes the protocol on both servers using the live tunnel settings. ':labels.length>1?'This replaces the current carriers with the selected bond. ':'';
  return act('tunnels/'+enc(t.name)+'/'+path,{body,title,confirm:details+'Open connections may drop during the restart.',ok:label});
}
const stateText=s=>s[0].toUpperCase()+s.slice(1);
const status=r=>pillOf(r.state==='working'?'up':r.state==='skipped'?'off':r.ok?'slow':'down',stateText(r.state));
function reportRow(l,r,applied,control,add,peak){
  if(!r.ok)return h('div.rt-fail',null,h('b',null,l),status(r),h('span.mut',null,r.why));
  const rate=v=>v>0?speedVal(v).toFixed(1):'–';
  const facts=[r.loss!=null&&r.loss+'% loss',r.rtt>0&&r.jitter!=null&&r.jitter+' ms jitter',r.why].filter(Boolean);
  const width=peak&&r.down>0?r.down/peak*100:0;
  const label=l.replace(/ reverse$/,' rev').replace(/ via CDN$/,' CDN');
  if(add){
    add.setAttribute('aria-label',add.textContent.trim()+' · '+l);
    add.setAttribute('title',add.textContent.trim()+' · '+l);
  }
  const summary=h('summary.rt-line.n',{title:l+' · '+stateText(r.state)},
    h('b',null,applied?'✓ ':'',label),h('div.trk'+(width===100?'.g':''),{'aria-hidden':true},h('i',{css:{width:width+'%'}})),
    h('span',null,rate(r.down)),h('span',null,rate(r.up)),h('span',null,r.rtt>0?Math.round(r.rtt):'–'),ico('chev'));
  return h('div.rt-row',null,control,h('details',{'data-label':l},summary,
    h('div.rt-extra',null,h('b',null,l),status(r),applied&&pillOf('up','In use'),facts.join(' · '))),add);
}
function progress(p,run){
  const rows=[...p.rows],n=Math.max(p.plan||0,rows.length);
  if(!n)return null;
  // A large matrix can have more results than pixels in the dialog.
  const size=Math.min(n,64),marks=Array.from({length:size},(_,i)=>{
    const start=Math.floor(i*n/size),end=Math.floor((i+1)*n/size);
    const group=rows.slice(start,end);
    const state=run&&(group.some(([l])=>l===p.now)||!p.phase&&start<=rows.length&&end>rows.length)?'now':
      group.some(([,r])=>!r.ok)?'bad':group.length?'ok':'';
    return h('i',{class:state,title:group.map(([l,r])=>l+' · '+stateText(r.state)).join(', ')});
  });
  return h('div.pst.rt-progress',{'aria-hidden':true},marks);
}

// A completed report is rendered once, preserving keyboard focus and the
// user's selection when the jobs list polls again.
export function reportView(box){
  let previous;
  return (p,j)=>{
    if(!p||(!p.rows.size&&!p.plan&&!p.mode))return false;
    const run=j.state==='running',matrix=p.mode==='matrix'||[...p.rows.keys()].some(matrixLabel),t=tun(p.tun||j.tunnel);
    const key=JSON.stringify([j.state,p.lines??[...p.rows],p.mode,p.policy,p.rank,p.plan,p.now,p.phase,p.truncated,[...p.applied],
      t?.name,t?.auto,t?.paired,t?.reverse,t?.carrier,rateUnit()]);
    if(previous===key)return true;
    previous=key;
    const expanded=new Set();
    let failuresOpen;
    for(const d of box.querySelectorAll('details')){
      const label=d.getAttribute('data-label');
      if(label==null)failuresOpen=d.open;
      else if(d.open)expanded.add(label);
    }
    const confirmed=!matrix&&matchesSelection(t,[...p.applied]);
    const good=orderedRows(p),other=[...p.rows].filter(([,r])=>!r.ok);
    const info=[p.mode&&stateText(p.mode),p.policy&&('Rank by '+stateText(p.policy)),presetName(p.preset)].filter(Boolean);
    const count=p.rows.size+(p.plan?' of '+p.plan:'')+((p.plan||p.rows.size)===1?' result':' results');
    const header=h('div.rt-head',null,h('b',null,good.length+' connected'),h('span.mut',null,[count,...info].join(' · ')));
    const note=h('div.rt-note.mut',{'aria-live':'polite'});
    const board=h('div.rt-board'),actions=h('div.pickb.rt-actions',{hidden:true});
    box.replaceChildren(header);
    const strip=progress(p,run);
    if(strip)box.append(strip);
    box.append(note,board,actions);
    if(run)note.append(spin(),p.phase===2?' Confirming':p.phase?' Measuring':' Checking connectivity',p.now?' · '+p.now:'…');
    else if(matrix)note.textContent=describe.matrix;
    else if(!good.length)note.textContent=p.rows.size?'No confirmed connections.':'No carrier results were recorded.';
    else if(!t)note.textContent='This tunnel is no longer available.';
    else if(!t.auto)note.textContent='Fixed tunnel. Test listeners were temporary. You can switch supported direct carriers on a single direct tunnel or add a supported reverse leg.';
    if(p.truncated)note.append(h('p',null,'Only the latest rows fit in this job log. Check the tunnel’s last test for the saved report.'));
    if(p.mode==='quick'&&!run&&good.length)note.append(h('p',null,'Rates are estimates from small transfers.'));
    if(p.miss)note.append(h('p',null,'Unavailable on this exit server: '+p.miss));
    const selectable=!run&&j.state==='done'&&!matrix&&t;
    const sel=new Set(),checks=new Map(),say=h('span.mut');
    const go=btn('Switch','pri',()=>apply(t,[...sel]));
    function paint(){
      const labels=[...sel],action=selectionAction(t,labels);
      for(const [l,cb] of checks){
        cb.setAttribute('aria-checked',sel.has(l));
        cb.disabled=!!(sel.size&&!sel.has(l)&&!canBuildBond([...labels,l],t.paired));
      }
      const same=confirmed&&labels.length===p.applied.size&&labels.every(l=>p.applied.has(l));
      go.disabled=!action||same;
      go.lastChild.textContent=action?.label||'Switch';
      say.textContent=same?'Already in use':sel.size?labels.join(' + '):'Select one carrier to switch, or up to eight compatible legs to build a bond.';
    }
    const peak=good.reduce((max,[,r])=>Math.max(max,r.down||0),0);
    if(good.length)board.append(h('div.rt-line.rt-columns.mut',null,
      h('b',null,'Carrier'),h('span',null,'Download'),h('span',null,'↓ '+rateUnit()),h('span',null,'↑ '+rateUnit()),h('span',null,'ms')));
    for(const [l,r] of good){
      const inUse=confirmed&&p.applied.has(l);
      let control,add;
      if(selectable){
        if(t.auto){
          control=h('button.ckb',{type:'button',role:'checkbox','aria-label':'Select '+l,onclick:()=>{sel.has(l)?sel.delete(l):sel.add(l);paint()}},ico('check'));
          checks.set(l,control);
        }else if(selectionAction(t,[l]))add=btn('Switch','',()=>apply(t,[l]),'swap');
        if(addLegCarrier(t,l))add=btn('Add as Leg','',()=>apply(t,[l],true),'plus');
      }
      const row=reportRow(l,r,inUse,control,add,peak);
      if(expanded.has(l))row.querySelector('details').open=true;
      row.setAttribute('data-state',r.state);
      if(inUse)row.setAttribute('data-current','');
      board.append(row);
    }
    if(checks.size)board.setAttribute('data-checks','');
    if(checks.size){actions.hidden=false;actions.append(say,go);paint()}
    if(other.length){
      const details=h('details.mo',{open:failuresOpen??!good.length},h('summary',null,'Failed or skipped ('+other.length+')'),
        h('div.rt-failures',null,other.map(([l,r])=>reportRow(l,r,false))));
      box.append(details);
    }
    return true;
  };
}
