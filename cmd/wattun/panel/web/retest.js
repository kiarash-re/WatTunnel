// Existing tunnels only. Pair and create still use the original test and picker.
import {h,btn,ico,spin,pillOf,seg,pickOne,speedStr} from './ui.js';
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
  const hint=h('p.hint',{'aria-live':'polite'},describe[mode]),pick=testPick({cur:PRESETS[initial.preset]?.[1]?initial.preset:'normal'});
  const options=h('div.rt-options',null,
    h('div',null,h('span.fl',null,'Test mode'),seg(modes,mode,v=>{mode=v;hint.textContent=describe[v]},'Test mode')),
    h('div',null,h('span.fl',null,'Rank by'),pickOne(policies,policy,v=>{policy=v},'Rank by')));
  const box=h('div.rt-form',null,options,hint,pick);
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
  if(!t||!labels.length||labels.some(l=>l.includes('→')))return null;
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
function metrics(r){
  const parts=[r.down>0?speedStr(r.down)+' down':'– down',r.up>0?speedStr(r.up)+' up':'– up'];
  if(r.rtt>0)parts.push(r.rtt+' ms RTT');
  if(r.loss!=null)parts.push(r.loss+'% loss');
  if(r.jitter!=null&&r.rtt>0)parts.push(r.jitter+' ms jitter');
  return h('div.rt-metrics.n',null,parts.map(v=>h('span',null,v)));
}
function reportRow(l,r,applied,control,add){
  return h('div.rt-row',null,control,h('div.rt-info',null,
    h('div.rt-name',null,h('b',null,l),status(r),applied&&pillOf('up','In use')),
    r.ok&&metrics(r),r.why&&h('div.mut',null,r.why)),add);
}

// A completed report is rendered once, preserving keyboard focus and the
// user's selection when the jobs list polls again.
export function reportView(box){
  let previous,previousState;
  return (p,j)=>{
    if(!p||(!p.rows.size&&!p.plan&&!p.mode))return false;
    if(previousState===j.state&&(previous===p||j.state==='running'&&previous?.lines.length===p.lines.length&&previous.lines.at(-1)===p.lines.at(-1)))return true;
    previous=p;
    previousState=j.state;
    const run=j.state==='running',matrix=p.mode==='matrix'||[...p.rows.keys()].some(l=>l.includes('→')),t=tun(p.tun||j.tunnel);
    const confirmed=!matrix&&matchesSelection(t,[...p.applied]);
    const good=orderedRows(p),other=[...p.rows].filter(([,r])=>!r.ok);
    const info=[p.mode&&stateText(p.mode),p.policy&&('Rank by '+stateText(p.policy)),presetName(p.preset)].filter(Boolean);
    const count=p.rows.size+(p.plan?' of '+p.plan:'')+((p.plan||p.rows.size)===1?' result':' results');
    const header=h('div.rt-head',null,h('b',null,good.length+' connected'),h('span.mut',null,[count,...info].join(' · ')));
    const note=h('div.rt-note.mut',{'aria-live':'polite'});
    const board=h('div.rt-board'),actions=h('div.pickb.rt-actions',{hidden:true});
    box.replaceChildren(header,note,board,actions);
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
    for(const [l,r] of good){
      const inUse=confirmed&&p.applied.has(l);
      let control,add;
      if(selectable){
        if(t.auto){
          control=h('button.ckb',{type:'button',role:'checkbox','aria-label':'Select '+l,onclick:()=>{sel.has(l)?sel.delete(l):sel.add(l);paint()}},ico('check'));
          checks.set(l,control);
        }else if(selectionAction(t,[l]))add=btn('Switch','',()=>apply(t,[l]));
        if(addLegCarrier(t,l))add=btn('Add as Leg','',()=>apply(t,[l],true),'plus');
      }
      board.append(reportRow(l,r,inUse,control,add));
    }
    if(checks.size){actions.hidden=false;actions.append(say,go);paint()}
    if(other.length){
      const details=h('details.mo',{open:!good.length},h('summary',null,'Failed or skipped ('+other.length+')'),
        h('div.rt-board',null,other.map(([l,r])=>reportRow(l,r,false))));
      box.append(details);
    }
    return true;
  };
}
