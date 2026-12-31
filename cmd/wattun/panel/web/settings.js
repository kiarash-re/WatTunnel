// Settings: who may sign in, where the panel answers, its certificate, alerts and what runs by itself.
import {h,ico,btn,seg,toggle,head,kv,row,info,ask,toast,copy,store,persian,dayName,dur,when,ago,$,nowS,nowD,unit,setUnit} from './ui.js';
import {S,api,act,get,loadOverview,toastErr} from './store.js';
import {openJob} from './jobs.js';
import {redraw,setTheme,themeNow,signOut} from './app.js';
const SEC=[['account','Account'],['panel','Panel address'],['cert','Certificate'],['schedules','Alerts and schedules'],['mcp','Assistant / MCP'],['look','This browser']];
/* ask() again with the error under the fields until the server accepts it or the user gives up */
async function form(title,o,path,body,method='POST'){let err='',v={};for(;;){v=await ask(title,{...o,fields:o.fields.map(f=>f.type==='password'?f:{...f,value:v[f.k]??f.value}),err});if(!v)return null;const bad=o.check&&o.check(v);if(bad){err=bad;continue}let r;try{r=await api(path,{method,body:body?body(v):v})}catch(e){err='No answer from the server.';continue}if(r.ok)return r.j;err=r.j.error||'Failed ('+r.status+').'}}
async function twoOn(){const pw=await ask('Confirm your password',{text:'Enter your password to set up two-step sign-in.',fields:[{k:'password',label:'Password',type:'password'}],ok:'Continue'});if(!pw||!pw.password)return;
  const r=await api('settings/2fa/setup',{method:'POST',body:{password:pw.password}}).catch(()=>null);if(!r||!r.ok)return toastErr((r&&r.j.error)||'Could not start the setup.');const svg=new DOMParser().parseFromString(r.j.svg,'image/svg+xml').documentElement;
  let err='';for(;;){const v=await ask('Turn on two-step sign-in',{body:h('div.tokb.q',null,h('div.qr',{'aria-label':'QR code for the authenticator app'},document.importNode(svg,true)),h('div',null,h('p.mut',null,'Scan it with your authenticator app, or type this key:'),h('p.m.keyt',null,r.j.secret),h('p.hint',null,'The app shows the name of this panel, not what it runs.'))),fields:[{k:'code',label:'The 6 digits the app shows',mode:'numeric',ph:'000000'}],ok:'Turn on',err});if(!v)return;
    if(!/^\d{6}$/.test(v.code)){err='Type the 6 digits the app shows.';continue}const x=await api('settings/2fa/enable',{method:'POST',body:{code:v.code,password:pw.password}}).catch(()=>null);if(!x||!x.ok){err=(x&&x.j.error)||'No answer from the server.';continue}
    const codes=x.j.recovery.join('\n');await refresh();info('Keep these recovery codes',h('div',null,h('p.mut.mb',null,'Each one signs you in once if you lose the phone. They are shown only now.'),h('div.codes.m',null,x.j.recovery.map((c,i)=>h('span',{css:{'--w':i}},c)))),{ok:'I saved them',acts:[btn('Copy','',()=>copy(codes),'copy')]});return}}
async function twoOff(){const r=await form('Turn off two-step sign-in?',{text:'Only the password protects this panel afterwards.',fields:[{k:'pass',label:'Password',type:'password'},{k:'code',label:'Code from the app, or a recovery code'}],ok:'Turn off',danger:true},'settings/2fa/disable',v=>({pass:v.pass,password:v.pass,code:v.code}));if(r){toast('Two-step sign-in is off');refresh()}}
const refresh=async()=>{const m=await get('me');if(m)S.me=m;await loadOverview();redraw(true)};
const num=(l,v,u,save)=>{const i=h('input.in.n',{value:v,inputmode:'decimal','aria-label':l+(u?', '+u:''),onfocus:e=>e.target.select(),onkeydown:e=>{if(e.key==='Enter')e.target.blur();if(e.key==='ArrowUp'||e.key==='ArrowDown'){e.preventDefault();i.value=Math.max(0,(+i.value||0)+(e.key==='ArrowUp'?1:-1))}},onblur:async()=>{if(+i.value===+v)return;const n=Number(i.value);if(i.value===''||!isFinite(n)||n<0){i.value=v;return toastErr('Enter a number, 0 or more.')}i.classList.add('sav');const ok=await save(n);i.classList.remove('sav');if(ok){v=n;toast('Saved')}else i.value=v}});return h('span.numf',null,i,h('span.mut',null,u))};
const agent=a=>{const b=/Edg\//.test(a)?'Edge':/OPR\//.test(a)?'Opera':/Firefox\//.test(a)?'Firefox':/Chrome\//.test(a)?'Chrome':/Safari\//.test(a)?'Safari':'A browser',o=/Android/.test(a)?'Android':/iPhone|iPad/.test(a)?'iPhone':/Windows/.test(a)?'Windows':/Mac OS/.test(a)?'Mac':/Linux/.test(a)?'Linux':'';return b+(o?' on '+o:'')};
export const daysTo=c=>c&&c.not_after?(Date.parse(c.not_after)/1000-nowS())/86400:NaN;
async function certPick(k,c){const done=r=>{if(r&&r.cert){toast('The panel uses the new certificate now. Reload the page if the browser asks.');redraw(true)}};
  if(k==='self')return done(await act('settings/cert/self',{title:'Use a self-signed certificate?',confirm:'It is made here and works at once, but every browser warns the first time.',ok:'Use it'}));
  if(k==='ca')return done(await act('settings/cert/ca',{title:'Make a private authority?',confirm:'It can vouch only for the addresses of this server. Download it afterwards and install it once on your phone or computer.',ok:'Make it'}));
  if(k==='owner')return done(await act('settings/cert',{title:'Use your own certificate',fields:[{k:'cert',label:'Certificate, PEM',area:true,rows:5},{k:'key',label:'Private key, PEM',area:true,rows:5}],ok:'Use it'}));
  const ip=S.ov.host.ip||'';return act('settings/cert/acme',{title:'Certificate from Let’s Encrypt',confirm:'For a domain that points here, or for the address of this server. An address certificate lasts 6 days and renews by itself. Port 80 or 443 has to be free for a few seconds during the check; if it fails, the current certificate stays.',fields:[{k:'domain',label:'Domain, optional',ph:ip,value:c&&c.kind==='acme'&&!/^[\d.:]+$/.test((c.names||[])[0]||'')?(c.names||[])[0]:'',hint:'Leave it empty for '+(ip||'this server’s address')}],ok:'Get it'})}
function certSec(c){const d=daysTo(c),gone=d<0,soon=d<14&&c.kind!=='acme'||d<2,nm=(c.names||[]).join(', ')||c.subject||'–',last=S.jobs.find(j=>j.kind==='acme'&&j.state!=='running'),fail=last&&last.state!=='done'?String((last.result&&(last.result.error||last.result.last))||last.last||''):'',busy2=/80 and 443 are both busy|busy/.test(fail);
  const K=[['acme','Let’s Encrypt','Trusted by every browser, renews by itself'],['owner','Your own','Paste a certificate and its key'],['ca','Private','Install it once on your devices'],['self','Self-signed','The browser warns once']];
  return[(gone||soon||fail&&c.kind==='acme')&&h('div.certw'+(gone?'.bad':''),null,ico('warn'),h('div',null,h('b',null,gone?'Expired '+dur(-d*86400)+' ago':isFinite(d)&&soon?'Expires in '+dur(d*86400):'The last renewal failed'),h('p',null,c.kind!=='acme'?'Pick a new one below. Let’s Encrypt renews by itself.':busy2?'It could not renew because other programs hold ports 80 and 443. Free one of them for a minute (a tunnel port on 80 can be closed and added again), then renew.':fail?'The last try failed: '+fail.slice(0,220):'It renews by itself. You can also do it now.')),c.kind==='acme'&&btn('Renew now',gone?'pri':'',()=>act('settings/cert/acme',{body:{domain:(c.names||[])[0]||''}})),last&&fail&&btn('What went wrong','',()=>openJob(last.id))),
    h('div.cert',null,K.map(([k,a,b],i)=>h('button.opt',{type:'button','aria-pressed':c.kind===k,css:{'--w':i},onclick:()=>certPick(k,c)},h('b',null,a),h('span',null,b)))),kv('Issued for',nm),kv('Issued by',c.issuer||'–'),h('div.kv',null,h('span',null,gone?'Expired':'Valid until'),h('span.n'+(gone?'.badt':''),null,c.not_after?dayName(Date.parse(c.not_after)/1000,{day:'numeric',month:'long',year:'numeric'}):'–')),h('div.life',{'aria-hidden':'true'},(()=>{const total=c.kind==='acme'?(/^[\d.:]+$/.test(nm)?6:90):365,left=Math.max(0,Math.min(1,d/total));return Array.from({length:48},(_,i)=>h('i'+(i/48<left?gone?'':'.on':''),{css:{'--w':i}}))})()),h('details.mo',null,h('summary',null,'Fingerprint'),h('p.m.fp',null,'SHA-256 '+c.fingerprint)),c.has_ca&&h('a.btn.mt',{href:'api/settings/ca.crt',download:'panel-ca.crt'},ico('down'),h('span.bl',null,'Download the private authority'))]}
function mcpSec(me,mcp){
  const readOnly=mcp?.read_only??true;
  const describe=v=>v?'On (safe). Monitoring and diagnostics only; control actions are blocked.':'Off. Control tools (restart, mute, IP pool, ports, carrier, speedtest, update) are enabled.';
  const subtitle=h('span',null,describe(readOnly));
  const mode=toggle('Read-only mode',readOnly,async v=>{
    mode.disabled=true;
    try{
      const r=await act('settings/mcp',{method:'PUT',body:{read_only:v}});
      if(!r)return false;
      subtitle.textContent=describe(r.read_only);
      toast(r.read_only?'Read-only mode is on':'MCP controls are enabled');
    }finally{mode.disabled=false}
  });
  mode.disabled=!mcp;
  const cli=(me&&me.cli)||'cli',host=(S.ov&&S.ov.host&&(S.ov.host.ip||S.ov.host.name))||location.hostname||'<server-ip>';
  let client='claude',unmasked=false;
  const pre=h('pre.log.m'),cmdEl=h('span.m'),hintEl=h('p.hint');
  const sshArgs=()=>unmasked?['root@'+host,cli,'mcp','--unmasked']:['root@'+host,cli,'mcp'];
  const sshCmd=()=>'ssh '+sshArgs().join(' ');
  const snippet=()=>{
    const a=sshArgs();
    if(client==='codex')return '[mcp_servers.tunnel_server]\ncommand = "ssh"\nargs = '+JSON.stringify(a);
    return JSON.stringify({mcpServers:{'tunnel-server':{command:'ssh',args:a}}},null,2);
  };
  const render=()=>{
    cmdEl.textContent=sshCmd();
    pre.textContent=snippet();
    const file=client==='claude'?'~/.claude.json or .mcp.json':client==='cursor'?'.cursor/mcp.json':'~/.codex/config.toml';
    hintEl.textContent='Add to '+file+'. Read-only tools include status, stats, doctor, logs, exits, fleet, traffic and ports. Turn off read-only mode to restart tunnels, mute alerts, manage IP pools, ports and carriers, run speed tests and install updates. Changes apply immediately.';
  };
  render();
  return[
    row('Read-only mode',subtitle,mode),
    h('p.mut.mb',null,'Connect an AI assistant over SSH stdio. Tunnel names are mapped to tunnel-1, tunnel-2, … and IPs/secrets are redacted by default.'),
    row('Unmasked output','Include real tunnel names and IP addresses (--unmasked).',toggle('Unmasked output',unmasked,v=>{unmasked=v;render()})),
    row('SSH command',cmdEl,btn('Copy','',()=>copy(sshCmd()),'copy')),
    row('Client snippet','Pick your assistant to generate its MCP config.',seg([['claude','Claude Code'],['cursor','Cursor'],['codex','Codex']],client,k=>{client=k;render()},'Assistant client')),
    pre,
    hintEl,
    h('div.wb.mt',null,btn('Copy config','pri',()=>copy(snippet()),'copy'))
  ];
}
export function settingsPage(jump){const col=h('div.scol',null,...SEC.map((x,i)=>h('section.card.sc',{id:'s-'+x[0],css:{'--k':i}},h('div.ch',null,h('h2',null,x[1])),h('div.sk',null,h('i'),h('i'),h('i'))))),put=(k,...c)=>{const s=col.querySelector('#s-'+k);if(s)s.replaceChildren(s.firstChild,...c.flat(9).filter(x=>x!=null&&x!==false&&x!==''))};
  const me=S.me||{},ses=h('div');let every=false;const sessions=()=>get('settings/sessions').then(j=>{const A=((j&&j.sessions)||[]).sort((a,b)=>(b.current?1:0)-(a.current?1:0));ses.replaceChildren(...(every?A:A.slice(0,4)).map(x=>row(x.current?'This browser':agent(x.agent||''),(x.current?agent(x.agent||'')+', ':'')+x.ip+(x.current?', active now':', '+ago(Date.parse(x.seen)/1000)),x.current?h('span.pill.up',null,h('i'),'Here'):btn('Sign out','',()=>act('settings/sessions/'+x.id+'/drop').then(r=>r&&sessions())))),!every&&A.length>4?btn('Show all '+A.length,'mt',()=>{every=true;sessions()}):'')});sessions();
  put('account',row('Username',me.user||'–',btn('Change','',()=>form('Change the username',{fields:[{k:'user',label:'New username',value:me.user},{k:'pass',label:'Password, to confirm',type:'password'},...(me.twofa?[{k:'code',label:'Code from the app, or a recovery code'}]:[])],ok:'Change'},'settings/username',v=>({user:v.user,pass:v.pass,password:v.pass,code:v.code||''})).then(r=>{if(r){S.me.user=r.user;toast('The username is '+r.user+' now. Use it the next time you sign in.');redraw(true)}}))),
    row('Password','12 characters or more',btn('Change','',()=>form('Change the password',{fields:[{k:'old',label:'Current password',type:'password'},{k:'new',label:'New password, 12 characters or more',type:'password'},...(me.twofa?[{k:'code',label:'Code from the app, or a recovery code'}]:[])],ok:'Change',check:v=>v.new.length<12?'The new password needs 12 characters or more.':''},'settings/password',v=>({old:v.old,new:v.new,password:v.old,code:v.code||''})).then(r=>r&&toast('Password changed. Use the new one the next time you sign in.')))),
    row('Two-step sign-in',me.twofa?'On. '+me.recovery_left+' recovery codes left.':'Asks for a 6-digit code from your phone. Off right now.',me.twofa?btn('Turn off','',twoOff):btn('Set up','pri',twoOn)),h('h3.sub',null,'Signed in now'),ses,h('div.wb.mt',null,btn('Sign out everywhere','red',()=>ask('Sign out everywhere?',{text:'Every browser is signed out, this one too.',ok:'Sign out'}).then(async v=>{if(v){await api('logout-all',{method:'POST'}).catch(()=>{});signOut()}}))));
  put('mcp',mcpSec(me));
  put('look',row('Theme','Remembered by this browser.',seg([['dark','Dark'],['light','Light']],themeNow(),k=>setTheme(k),'Theme')),
    row('Speed units','Applies to live speeds, charts and speed tests.',seg([['bytes','MB/s (bytes)'],['bits','Mbps (bits)']],unit,setUnit,'Speed units')),
    row('Persian calendar','Dates like 2 Dey 1405.',toggle('Persian calendar',persian(),v=>{store.set('cal',v?'persian':'gregory');toast('Today is '+dayName(nowD(),{day:'numeric',month:'long',year:'numeric'}))})),
    row('Notifications','A message from the browser for every new alert, while the panel is open in a tab.',toggle('Notifications',store.get('notify')==='1',async v=>{if(v){if(!window.Notification){toastErr('This browser has no notifications.');return false}if(await Notification.requestPermission()!=='granted'){toastErr('The browser did not allow notifications. An untrusted certificate blocks them too.');return false}}store.set('notify',v?'1':'0')})),row('About',(me.product||'')+' '+S.ov.host.version+', open source',me.repo?h('a.btn',{href:me.repo,target:'_blank',rel:'noreferrer noopener'},ico('git'),h('span.bl',null,'GitHub')):null));
  get('settings').then(j=>{if(!col.isConnected)return;if(!j)return col.querySelectorAll('.sk').forEach(e=>e.replaceWith(h('p.mut',null,'This could not be read. '),btn('Try again','mt',()=>redraw(true))));put('mcp',mcpSec(me,j.mcp));S.cert=j.cert;const save=(x)=>act('settings/panel',{method:'PUT',full:true,title:'Save the panel’s address',ok:'Save',body:{title:j.title,path:j.path,port:j.port,allow:j.allow,...x}}).then(r=>{if(!r)return;if(r.moved){const u=location.protocol+'//'+location.hostname+':'+r.port+'/'+r.path+'/';toast('The panel moved. Opening its new address');setTimeout(()=>{location.href=u},r.port_changed?5000:1200)}else{toast('Saved');redraw(true)}});
    const addr=async()=>{const rnd=btn('Random free port','',async()=>{const x=await get('settings/random-port');if(x&&x.port)$('#dlg_port').value=x.port},'restart');const v=await ask('Change the address',{text:'The old address stops answering. This page opens the new one by itself.',fields:[{k:'port',label:'Port, 10000 to 65535',value:j.port,mode:'numeric',hint:'Never a common port.'},{k:'path',label:'Secret path',value:j.path}],body:h('div.mb',null,rnd),ok:'Next'});if(v)save({port:+v.port,path:v.path})};
    const link=location.protocol+'//'+location.hostname+':'+j.port+'/',code=h('span.m',null,link+'••••••••');
    put('panel',row('Name','Shown before sign-in and in the authenticator app: '+j.title,btn('Change','',()=>ask('Name of the panel',{fields:[{k:'t',label:'Name',value:j.title}],ok:'Next'}).then(v=>v&&save({title:v.t})))),row('Address',code,h('span.wb',null,btn('Show','',e=>{const on=e.currentTarget.dataset.on=e.currentTarget.dataset.on?'':'1';code.textContent=link+(on?j.path+'/':'••••••••');e.currentTarget.lastChild.textContent=on?'Hide':'Show'}),btn('Change','',addr))),
      row('Who can open it',j.allow.length?j.allow.length+(j.allow.length===1?' address or range: ':' addresses or ranges: ')+j.allow.slice(0,3).join(', '):'Any address that knows the secret path and the password.',btn(j.allow.length?'Change':'Limit','',()=>ask('Who can open the panel',{text:'Your address now is '+j.your_ip+'. Keep it in the list, or you lock yourself out.',fields:[{k:'a',label:'One address or range per line, empty for anyone',area:true,rows:5,value:j.allow.join('\n')}],ok:'Next'}).then(v=>v&&save({allow:v.a.split(/[\n,]+/).map(x=>x.trim()).filter(Boolean)})))));
    put('cert',certSec(j.cert));
    const a={...j.alerts},sv=k=>async n=>{const b={...a,[k]:n};const r=await act('settings/alerts',{method:'PUT',body:{loss:b.loss,disk:b.disk,ram:b.ram,speedevery:b.speed_every,backupevery:b.backup_every,keep:b.keep}});if(r)a[k]=n;return !!r};
    const tg=j.telegram||{enabled:false,has_token:false,token_masked:'',chat_id:'',exit:'',exits:[],digest_hour:-1};
    const dh=typeof tg.digest_hour==='number'?tg.digest_hour:-1;
    const fmtHour=hr=>String(hr).padStart(2,'0')+':00';
    const digestOpts=[['-1','Off'],...Array.from({length:24},(_,i)=>[String(i),fmtHour(i)])];
    const tgRoute=e=>e==='direct'?'Direct from this server':e?'Via exit '+e:'Auto (paired exit, then direct)';
    const tgOpts=[['','Auto (paired exit server, then direct)'],...(tg.exits||[]).map(x=>[x,'Exit server: '+x]),['direct','Direct from this server']];
    const tgCfg=async wantOn=>{const fields=[
      {k:'bot_token',label:tg.has_token?'Bot token (leave empty to keep current)':'Bot token',type:'password',ph:tg.has_token?tg.token_masked:'123456789:ABCdef...'},
      {k:'chat_id',label:'Chat ID',value:tg.chat_id||'',ph:'123456789 or -1001234567890',hint:'Use your user ID, group ID, or @channel.'},
      {k:'exit',label:'Delivery path',value:tg.exit||'',options:tgOpts},
      {k:'digest_hour',label:'Daily fleet digest',value:String(dh),options:digestOpts,hint:'Send a daily fleet SLA & traffic summary at this hour (server time).'},
      {k:'enabled',label:'Turn on Telegram alerts',check:true,value:wantOn!=null?wantOn:tg.enabled||!tg.has_token}
    ];if(tg.has_token)fields.push({k:'clear_token',label:'Remove saved bot token',check:true,value:false});
      const r=await form('Telegram alerts',{text:'Alerts are delivered through a paired exit server first, with direct HTTPS fallback if no exit is reachable.',fields,ok:'Save'},'settings/telegram',v=>({enabled:!!v.enabled&&!v.clear_token,bot_token:v.bot_token||'',clear_token:!!v.clear_token,chat_id:v.chat_id||'',exit:v.exit||'',digest_hour:Number(v.digest_hour)}),'PUT');
      if(r){toast('Saved');redraw(true)}};
    const tgTest=async()=>{const r=await api('settings/telegram/test',{method:'POST',body:{}}).catch(()=>null);if(!r||!r.ok)return toastErr((r&&r.j&&r.j.error)||'Could not send the test message.');const via=r.j.via&&r.j.via.startsWith('exit:')?'via exit server '+r.j.via.slice(5):'directly';toast('Test message sent '+via)};
    const tgDigest=async()=>{const r=await api('settings/telegram/digest',{method:'POST',body:{}}).catch(()=>null);if(!r||!r.ok)return toastErr((r&&r.j&&r.j.error)||'Could not send the daily digest.');const via=r.j.via&&r.j.via.startsWith('exit:')?'via exit server '+r.j.via.slice(5):'via '+(r.j.via||'direct');toast('Daily digest sent '+via)};
    const tgDesc=tg.has_token&&tg.chat_id?'Bot '+tg.token_masked+' · Chat '+tg.chat_id+' · '+tgRoute(tg.exit)+(dh>=0?' · Daily digest '+fmtHour(dh):''):'Not configured yet. Create a bot with @BotFather and enter its token and your chat ID.';
    put('schedules',h('h3.sub',null,'Tell me when'),row('Packet loss stays high','For 5 minutes, above',num('Packet loss',a.loss,'%',sv('loss'))),row('The disk fills up','Above',num('Disk use',a.disk,'%',sv('disk'))),row('Memory fills up','Above',num('Memory use',a.ram,'%',sv('ram'))),h('p.hint',null,'Always raised: a tunnel or server down, a port at 90 % of its quota, a slow scheduled test, a new version, an expiring certificate, 10 failed sign-ins.'),
      h('h3.sub',null,'Telegram alerts'),
      row('Send alerts to Telegram',tg.enabled?'On. Alerts and recoveries are sent with anti-spam cooldown.':'Off right now.',toggle('Send alerts to Telegram',tg.enabled,async v=>{if(v&&(!tg.has_token||!tg.chat_id)){tgCfg(true);return false}const r=await act('settings/telegram',{method:'PUT',body:{enabled:v,chat_id:tg.chat_id,exit:tg.exit||'',digest_hour:dh}});if(r){toast(v?'Telegram alerts are on':'Telegram alerts are off');redraw(true)}return !!r})),
      row('Bot and delivery',tgDesc,h('span.wb',null,btn('Configure','',()=>tgCfg()),tg.has_token&&tg.chat_id&&btn('Test','',tgTest),tg.has_token&&tg.chat_id&&btn('Send digest','',tgDigest))),
      h('p.hint',null,'Alerts are delivered through a paired exit server first, with direct HTTPS fallback if no exit is reachable.'),
      h('h3.sub',null,'By itself'),row('Speed test of every tunnel','0 turns it off.',num('Speed test every',a.speed_every,'hours',sv('speed_every'))),row('Backup of this server','0 turns it off.',num('Backup every',a.backup_every,'hours',sv('backup_every'))),row('Scheduled backups to keep','Older ones are deleted.',num('Backups to keep',a.keep,'',sv('keep'))));
    jumpTo(jump)});
  setTimeout(()=>jumpTo(jump),80);return[head('Settings',null,seg(SEC,SEC.some(x=>x[0]===jump)?jump:'account',k=>{history.replaceState(null,'','#settings/'+k);jumpTo(k)},'Jump to')),col]}
function jumpTo(k){if(k==='alerts')k='schedules';const e=k&&$('#s-'+k);if(!e)return;e.scrollIntoView({block:'center',behavior:'smooth'});e.classList.remove('flash');void e.offsetWidth;e.classList.add('flash')}
