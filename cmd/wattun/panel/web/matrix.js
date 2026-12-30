// Pictures drawn on a canvas: one loop for all of them, and the dot letters for the one big number or name of a page.
import {RM,h,cv,hash,card,small,part,live,rateStr} from './ui.js';
/* ---- one loop for all of them: 30 pictures a second, only for what is on screen, and none for what has settled ---- */
const ON=new Set(),ALL=new Set();let raf=0;
const eye=new IntersectionObserver(l=>l.forEach(e=>{const m=e.target.mx;m.vis=e.isIntersecting;if(m.vis)m.wake()}),{rootMargin:'60px'});
const tick=now=>{raf=0;{ON.forEach(m=>{if(now-m.at<(m.fast?0:30))return;m.at=now;
    if(!m.c.isConnected){if(now-m.born>4000){ON.delete(m);ALL.delete(m);eye.unobserve(m.c)}return}
    if(!m.vis||m.draw(now)===false)ON.delete(m)})}
  if(ON.size&&!raf)raf=requestAnimationFrame(tick)};
/* mount(canvas, draw): draw(now) paints one picture and answers false once nothing moves any more */
export function mount(c,draw){const m={c,draw,vis:true,at:0,fast:false,born:performance.now(),wake(){ON.add(m);if(!raf)raf=requestAnimationFrame(tick)}};c.mx=m;ALL.add(m);eye.observe(c);m.wake();return m}
/* ---- colours, read once per theme ---- */
let RGB={};export const rgb=v=>RGB[v]=RGB[v]||(x=>/^#[\da-f]{3}$/i.test(x)?[...x.slice(1)].map(c=>parseInt(c+c,16)).join():/^#[\da-f]{6}/i.test(x)?[1,3,5].map(i=>parseInt(x.slice(i,i+2),16)).join():x||'160,160,170')(v.startsWith('var(')?cv(v.slice(4,-1)):v);
new MutationObserver(()=>{RGB={};ALL.forEach(m=>{if(!m.c.isConnected)return ALL.delete(m);m.stale=true;m.wake()})}).observe(document.documentElement,{attributes:true,attributeFilter:['data-theme']});
export const fit=(c,w,H)=>{const r=Math.min(2,devicePixelRatio||1);c.width=Math.round(w*r);c.height=Math.round(H*r);c.style.width=w+'px';c.style.height=H+'px';const x=c.getContext('2d');x.setTransform(r,0,0,r,0,0);return x};
/* dots of one colour and strength are filled in one go, so a field of thousands stays cheap */
const pen=()=>{const P=new Map();return{dot(x,y,r,col,a){if(a<.02)return;const k=col+'|'+Math.round(Math.min(1,a)*20)/20;let p=P.get(k);if(!p)P.set(k,p=new Path2D());p.moveTo(x+r,y);p.arc(x,y,r,0,6.284)},
  flush(x){P.forEach((p,k)=>{const [c,a]=k.split('|');x.fillStyle=`rgba(${c},${a})`;x.fill(p)});P.clear()}}};
/* things play their entrance when a page opens, not each time it is redrawn in place */
export const fresh=()=>{const m=document.querySelector('#main');return !RM&&(!m||m.classList.contains('enter'))};
const ease=t=>t<=0?0:t>=1?1:1-(1-t)**3;
/* ---- dot letters and numbers, 5 by 7; each character is its columns, the lowest bit on top ---- */
const F={0:'3e4141413e',1:'427f40',2:'4261514946',3:'2141454b31',4:'1814127f10',5:'2745454539',6:'3c4a494930',7:'0171090503',8:'3649494936',9:'064949291e',
  A:'7e1111117e',B:'7f49494936',C:'3e41414122',D:'7f4141221c',E:'7f49494941',F:'7f09090901',G:'3e4149497a',H:'7f0808087f',I:'417f41',J:'2040413f01',K:'7f08142241',L:'7f40404040',M:'7f020c027f',N:'7f0408107f',O:'3e4141413e',P:'7f09090906',Q:'3e4151215e',R:'7f09192946',S:'4649494931',T:'01017f0101',U:'3f4040403f',V:'1f2040201f',W:'3f4038403f',X:'6314081463',Y:'0708700807',Z:'6151494543',
  '.':'60','-':'080808','–':'080808',' ':'0000','/':'2010080402','_':'40404040',':':'14'};
export const dotable=s=>[...String(s).toUpperCase()].every(c=>c in F);
/* led({p: pitch, dim: the part after the point in grey, max: widest in px}): .set(text) turns only the dots that differ */
export function led(o={}){const c=h('canvas',{'aria-hidden':'true'}),e=h('span.led',{role:'img'},c),q=pen();let text='',cols=[],D=[],x=null,nw=fresh(),p=o.p||6,t0=0,W=0;
  const m=mount(c,now=>{if(!x)return false;let busy=false;const fg=rgb('var(--fg)'),gd=rgb('var(--dim)');x.clearRect(0,0,W,7*p);
    D.forEach((col,i)=>{for(let j=0;j<7;j++){const d=col[j],go=RM||now>t0+d.w;if(go){const z=d.t-d.v;if(Math.abs(z)>.02){d.v+=RM?z:z*.3;busy=true}else d.v=d.t}else busy=true;
      if(d.v>.05)q.dot((i+.5)*p,(j+.5)*p,p*(.12+.32*d.v),cols[i].g?gd:fg,.2+.8*d.v)}});q.flush(x);return busy});
  return{el:e,set(s,label){s=String(s).toUpperCase();e.setAttribute('aria-label',label||s);if(s===text)return;const first=!text;text=s;const next=[];let g=false;
      [...s].forEach((ch,i)=>{const f=F[ch]||F[' '];if(ch==='.'&&o.dim)g=true;if(i)next.push({b:0,g});for(let k=0;k<f.length;k+=2)next.push({b:parseInt(f.slice(k,k+2),16),g})});
      cols=next;D=next.map((n,i)=>Array.from({length:7},(_,j)=>({v:first?nw?0:n.b>>j&1:(D[i]||[])[j]?.v||0,t:n.b>>j&1,w:first?i*16+hash(i,j)*260:hash(j,i)*170})));t0=performance.now();
      p=o.max?Math.min(o.p,o.max/D.length):o.p||6;if(W!==D.length*p)x=fit(c,W=D.length*p,7*p);m.wake()}}}
/* a word on the board, for a server's name */
export const board=s=>{const l=led({p:4,max:220});l.set(s,s);l.el.classList.add('board');return l.el};

// Overview route matrix
import {S,entryID,fleetRows,cityOf,exitLabel,hereName,statusOf} from './store.js';
function styles(){
  if(document.getElementById('wt-matrix-css'))return;
  const marker=h('style',{id:'wt-matrix-css'});
  document.head.append(marker);
  // The panel CSP permits same-origin sheets and blocks inline style text.
  const sheet=marker.sheet||Array.from(document.styleSheets).find(s=>s.href&&new URL(s.href).origin===location.origin);
  const css=`
.wtm{overflow-x:auto;background:var(--s1)}
.wtm table{width:100%;border-spacing:5px;font-size:13px;color:var(--txt)}
.wtm th{max-width:12rem;overflow-wrap:anywhere;padding:6px;color:var(--dim)}
.wtm tr>:first-child{position:sticky;left:0;background:var(--s1);text-align:left;min-width:5rem;z-index:1}
.wtm td{min-width:9rem;background:var(--bg);border-radius:10px}
.wtm button{width:100%;display:flex;align-items:center;justify-content:center;gap:7px;min-height:54px;padding:7px;border-radius:10px;border:1px solid var(--bd);background:var(--s2);color:var(--txt);font:inherit;cursor:pointer}
.wtm button+button{margin-top:4px}
.wtm button.empty-route{background:transparent;border-style:dashed;color:var(--dim);font-size:20px}
.wtm button:hover,.wtm button:focus-visible{border-color:var(--violet);color:var(--violet)}
.wtm i{width:8px;height:8px;border-radius:50%;background:currentColor;flex:none}
.wtm b{font-size:11px;padding:3px 5px;background:var(--bg);border-radius:5px}
.wtm span{white-space:pre-line;font-variant-numeric:tabular-nums;font-size:12px}
`
  for(const rule of css.trim().split('\n'))sheet.insertRule(rule,sheet.cssRules.length)
}

// Fleet routes already combine aliases of the same exit and exclude management links.
function columns(fleet){
  if(S.ov.exits?.length)return S.ov.exits.filter(k=>fleet||k.routes.some(r=>r.entry===entryID));
  const hosts=new Map();
  for(const k of S.ov.kharej||[]){
    if(!hosts.has(k.host))hosts.set(k.host,{host:k.host,label:k.label,routes:[{entry:entryID,host:k.host,tunnels:[]}]});
    const names=hosts.get(k.host).routes[0].tunnels;
    for(const n of k.via||[])if(n!==k.link&&!names.includes(n))names.push(n)
  }
  return [...hosts.values()]
}

function routeButton(e,t,fleet,read,openTunnel){
  const dot=h('i'),stats=h('span'),path='tunnels/'+t.name;
  const peer=(t.peer||'').split(',')[0],carrier=(t.carrier||'–').toUpperCase();
  const badge=peer.split(':').length>2?carrier.replace(/^(UDP|TCP|GRE)$/,c=>c+'6'):carrier;
  const button=h('button',{type:'button',onclick:()=>openTunnel(e.id,path)},dot,h('b',null,badge),stats);
  live(()=>{
    const r=read(),ok=r&&(!r.metrics||r.alive)&&t.active;
    const [state,label]=!fleet?statusOf(t):!e.online?['down','Unreachable']:
      !t.active?['down',t.enabled?'Down':'Stopped']:!r?['slow','Checking']:
      r.metrics&&!r.alive?['down','No link']:r.loss>=5?['slow','Lossy']:['up','Up'];
    dot.style.color=state==='up'?'var(--green)':state==='down'||label==='Stopped'?'var(--red)':'var(--amber)';
    button.title=t.name+' · '+label;
    button.setAttribute('aria-label',button.title);
    stats.textContent=(ok&&r.rtt?r.rtt.toFixed(0)+' ms':'–')+'\n↓ '+(ok?rateStr(r.down):'–')
  });
  return button
}

export function routeMatrix(fleet,openTunnel,newTunnel){
  const exits=columns(fleet);
  if(!exits.length)return null;
  const entries=fleet?S.ov.entries:[{id:entryID,label:hereName(),online:true,tunnels:S.ov.tunnels}];
  const labels=exits.map(k=>k.label||exitLabel(k.host)||cityOf(k.host)||k.host);
  const key=[fleet,labels,exits.map(k=>[k.host,k.routes]),entries.map(e=>[e.id,e.label,e.online,
    e.tunnels?.map(t=>[t.name,t.carrier,t.peer,t.active,t.enabled])])];
  return part('route-matrix',key,()=>{
    styles();
    const rows=entries.map(e=>{
      const tunnels=new Map((e.tunnels||[]).map(t=>[t.name,t]));
      let metrics;
      if(fleet)live(()=>metrics=new Map(fleetRows(e).map(r=>[r.name,r])));
      return h('tr',null,h('th',{scope:'row'},e.label),exits.map((k,i)=>{
        const route=k.routes.find(r=>r.entry===e.id),via=route?.host||k.host;
        const names=(route?.tunnels||[]).filter(n=>tunnels.has(n));
        return h('td',null,names.length?names.map(n=>routeButton(e,tunnels.get(n),fleet,
          ()=>fleet?e.online&&metrics.get(n):S.live[n],openTunnel)):
          h('button.empty-route',{type:'button',title:'New tunnel · '+e.label+' → '+labels[i],
            onclick:()=>newTunnel({entry:e.id,via})},'+'))
      }))
    });
    return card('c12',['Route Matrix',small('Iran × Exit')],null,h('div.wtm',null,
      h('table',{'aria-label':'Routes by entry and exit'},h('thead',null,h('tr',null,h('th',null,'Iran'),
        exits.map((k,i)=>h('th',{scope:'col',title:k.host},labels[i])))),h('tbody',null,rows))))
  })
}
