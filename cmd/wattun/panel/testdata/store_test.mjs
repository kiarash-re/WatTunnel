// Run by web_test.go, next to a copy of the panel's web files.
import assert from 'node:assert';
const el = () => new Proxy(function () {}, { get: (_, k) => k === Symbol.toPrimitive ? () => '' : k === 'then' ? undefined : el(), set: () => true, apply: () => el() });
Object.assign(globalThis, { IntersectionObserver: class { observe() {} unobserve() {} }, MutationObserver: class { observe() {} }, getComputedStyle: () => ({ getPropertyValue: n => ({ '--card': '#fff', '--fg': '#17171a' })[n] || '' }), document: Object.assign(Object.create(null), { documentElement: {}, addEventListener() {}, querySelector: () => null, querySelectorAll: () => [], createElement: el, createElementNS: el, createTextNode: el, body: el() }), addEventListener() {}, matchMedia: () => ({ matches: true, addEventListener() {} }), localStorage: { getItem: () => null, setItem() {} }, requestAnimationFrame: () => 0 });

/* a server whose clock is 91 minutes ahead of this browser, with one speed test that ends while the page looks away */
const AHEAD = 5460, started = Math.floor(Date.now() / 1000) + AHEAD;
let state = 'running', details = 0;
globalThis.fetch = async path => {
  const j = { id: 'j1', kind: 'speedtest', title: 'Speed test of a', tunnel: 'a', started, state, rc: 0 };
  if (path === 'api/jobs/j1') { details++; Object.assign(j, { log: ['a: 10 MB download ...'].concat(state === 'done' ? ['RESULT=35.68/25.65'] : []) }) }
  return { ok: true, status: 200, headers: new Headers({ Date: new Date(Date.now() + AHEAD * 1000).toUTCString() }), json: async () => path === 'api/jobs' ? { jobs: [j] } : path.startsWith('api/jobs/') ? j : { tunnels: [], kharej: [] } };
};
const { S, pollJobs } = await import('./store.js'), ui = await import('./ui.js');
/* Live samples use B/s, test results use MB/s, and totals always use bytes. */
const prefs = new Map(), events = [];
localStorage.setItem = (k, v) => prefs.set(k, v);
localStorage.getItem = k => prefs.get(k) ?? null;
globalThis.dispatchEvent = e => events.push(e.type);
assert.equal(ui.rateStr(1250000), '1.25 MB/s');
assert.equal(ui.speedStr(2.5), '2.5 MB/s');
const volume = ui.bytes(1250000);
ui.setUnit('bits');
assert.equal(prefs.get('wt-unit'), 'bits');
assert.equal(ui.rateStr(1250000), '10.0 Mbps');
assert.equal(ui.speedStr(2.5), '20.0 Mbps');
assert.equal(ui.speedText('2.5 MB/s over 10 MB'), '20.0 Mbps over 10 MB');
assert.equal((await import('./ui.js?restored')).rateUnit(), 'Mbps');
assert.equal(ui.bytes(1250000), volume);
ui.setUnit('bytes');
assert.equal(ui.rateVal(1250000), 1.25);
assert.deepEqual(events, ['unit', 'unit']);

S.me = {};
await pollJobs();
assert.equal(S.job.j1.state, 'running');

/* it ends, and the next answer the page gets is the list, which already says so */
state = 'done';
S.jobsAt = 0;
await pollJobs();
assert.equal(S.jobs[0].state, 'done');
assert.equal(S.job.j1.state, 'done', 'the open view of a finished job still says running');
const n = details;
S.jobsAt = 0;
await pollJobs();
assert.equal(details, n, 'a finished job is read only once');

/* ages count from the server's clock, not from the browser's */
assert.ok(Math.abs(ui.nowS() - started) < 5, 'server time is off by ' + (ui.nowS() - started) + ' s');
assert.equal(ui.ago(started - 120), '2 min ago');

/* on a computer whose clock is right, an answer that took a minute says nothing about the clock */
ui.syncClock(new Date().toUTCString(), Date.now());
ui.syncClock(new Date().toUTCString(), Date.now() - 60000);
assert.ok(Math.abs(ui.nowS() - Date.now() / 1000) < 2, 'a slow answer moved the clock by ' + (ui.nowS() - Date.now() / 1000) + ' s');

/* a canvas takes "r,g,b", and a colour may be written with three digits: this was the invisible time under the charts */
const { rgb } = await import('./matrix.js');
assert.equal(rgb('var(--fg)'), '23,23,26');
assert.equal(rgb('var(--card)'), '255,255,255');
// A tunnel name is local to one entry. The fleet can count both while the
// selected panel still sees the original unqualified name and primary 2FA.
const { entryHeaders, selectOverview, fleetTotals, sample } = await import('./store.js');
const local = { id: '', label: 'Primary', online: true, host: { name: 'local' }, tunnels: [{ name: 'same', active: true }], kharej: [] };
const peer = { ...local, id: 'north', label: 'North', host: { name: 'north' }, watchdog: [{ name: 'same', seen: 1, from: 1, uptime_pct: 99.5, outages: 1 }], alerts: [{ text: 'disk full' }] };
const offline = { ...peer, id: 'south', label: 'South', online: false };
const single = { host: local.host, twofa: true, tunnels: local.tunnels, kharej: [] };
const all = { ...single, entries: [local, peer, offline], exits: [{host:'203.0.113.1', online:true, routes:[{entry:'',online:true,tunnels:['same']},{entry:'north',online:true,tunnels:['same']}]}] };
assert.strictEqual(selectOverview(single, ''), single);
assert.strictEqual(selectOverview(all, 'removed'), null);
assert.equal(selectOverview(all, 'north').host.name, 'north');
assert.equal(selectOverview(all, 'north').twofa, true);
for (const path of ['jobs/123','tunnels/same/stop','tunnels/same/carrier-operation','tunnels/same/carrier-cancel','tunnels/same/carrier-cooldown','new','kharej/host/delete','traffic.csv','bulk'])
  assert.deepEqual(entryHeaders(path, 'north'), { 'X-Entry': 'north' });
for (const path of ['me','overview','login','logout','settings/2fa/setup','entries/token','entries/rename','entries/update-all','entries/update-check'])
  assert.deepEqual(entryHeaders(path, 'north'), {});
assert.deepEqual(entryHeaders('tunnels/same/delete',''), {});
const { cityOf, placeOf, hereName } = await import('./store.js');
const dial = '203.0.113.1';
S.ov = { ...single, label:'Central', geo:{[dial]:{city:'Paris'}}, exit_labels:{[dial]:'West coast'},
  kharej:[{host:dial, via:['same']}] };
assert.equal(hereName(), 'Central');
assert.equal(cityOf(dial), 'West coast');
assert.equal(placeOf(local.tunnels[0]), 'West coast');
assert.equal(cityOf('constructor'), '');
delete S.ov.exit_labels;
assert.equal(placeOf(local.tunnels[0]), 'Paris');
S.ov = selectOverview({ ...all, label:'Central', exit_labels:{[dial]:'West coast'} }, 'north');
assert.equal(hereName(), 'North');
assert.equal(cityOf(dial), 'West coast');
const { fleetVersions, latest, behind, localBehind } = await import('./store.js');
const fleet = { ...all, entries: [
  { ...local, host: { version: 'v5.0.8' }, latest: '5.0.9' },
  { ...peer, host: { version: '5.0.9' }, latest: 'v5.0.10' },
  { ...offline, host: { version: '5.0.1' }, latest: '6.0.0' }
], exits: [
  { ...all.exits[0], version: '5.0.7', can_update: true },
  { host: 'restricted', routes: [], online: true, version: '5.0.4', can_update: false },
  { host: 'offline', routes: [], online: false, version: '7.0.0' }
] };
S.ov = fleet;
assert.equal(fleetVersions().latest, '5.0.10');
assert.deepEqual(fleetVersions().behind, ['Primary', 'North', '203.0.113.1']);
assert.deepEqual(fleetVersions().manual, ['restricted']);
assert.equal(fleetVersions({ ...fleet, exits: [{online:true, version:'5.1.0'}] }).latest, '5.1.0');
S.ov = { ...single, latest: '5.0.1', host: { version: '5.0.0' } };
assert.deepEqual(behind(), ['this server']);
assert.ok(localBehind());
S.ov = { ...single, latest:'5.0.1', host:{version:'5.0.1'}, exit_labels:{[dial]:'this server'},
  kharej:[{host:dial, online:true, version:'5.0.0'}] };
assert.deepEqual(behind(), ['this server']);
assert.ok(!localBehind());

// UDP and TCP port stats match their own protocol without colliding on the same port number.
const { portsOf } = await import('./store.js');
S.ports = { same: [{ port: '443', down: 10, up: 1 }, { port: '443/udp', down: 20, up: 2 }, { port: '53', down: 30, up: 3 }] };
const matched = portsOf({ name: 'same', ports: ['443', '443/udp', '53/udp'] });
assert.equal(matched[0].u.port, '443');
assert.equal(matched[0].u.down, 10);
assert.equal(matched[1].u.port, '443/udp');
assert.equal(matched[1].u.down, 20);
assert.equal(matched[2].u.port, '53');
assert.equal(matched[2].u.down, 30);
const row = { name: 'same', alive: true, metrics: true, down: 15, up: 3, conns: 2 };
const live = { '': [row], north: [{ ...row, down: 20 }], south: [{ ...row, down: 55 }] };
assert.deepEqual(fleetTotals(all.entries, live), { down: 35, up: 6, conns: 4, count: 3, upCount: 2 });
S.ov = all;
sample({t: 100, tunnels: [row], entries: { north: live.north }});
assert.equal(S.live.same.down, 15);
assert.equal(S.total.down, 35);
assert.equal((await import('./store.js')).entryID, '');
// Simulate history replacement only. A reload would throw in this harness.
globalThis.location = new URL('https://panel.test/panel/?keep=1#overview');
let destination;
globalThis.history = { replaceState(state, title, path) {
  assert.strictEqual(state, null);
  assert.strictEqual(title, '');
  destination = path;
  globalThis.location = new URL(path, location);
} };
const response = j => ({ ok:true, status:200, headers:new Headers(), json:async()=>j });
let overview = single;
globalThis.fetch = async path => {
  assert.equal(path, 'api/overview');
  return response(overview);
};
let onPopState;
const addListener = globalThis.addEventListener;
globalThis.addEventListener = (name, fn) => { if (name==='popstate') onPopState=fn };
const spa = await import('./store.js?spa');
globalThis.addEventListener = addListener;
await spa.loadOverview();
assert.strictEqual(spa.fleetScope, false);
assert.strictEqual(spa.S.ov, single);
overview = all;
await spa.loadOverview();
assert.strictEqual(spa.fleetScope, true);
assert.strictEqual(spa.S.rawOv, all);
assert.strictEqual(spa.S.ov, all);

const changes = [];
spa.hooks.scopeChanged = page => changes.push([page, spa.entryID, spa.fleetScope, spa.S.live.same?.down]);
let streams = 0;
globalThis.EventSource = class {
  constructor(path) { assert.equal(path, 'api/live'); streams++ }
  close() { assert.fail('switching scope closed the stream') }
};
spa.openLive();
const stream = spa.S.es;
const send = t => stream.onmessage({data:JSON.stringify({t, tunnels:[row], entries:{north:live.north}})});
send(100);
Object.assign(spa.S, {ports:{same:[1]}, tr:{}, tests:[1], hosts:{24:{}}, jobs:[{id:'a'}], job:{a:{}}, jobsAt:1, tp:{1:{}}, uptime:[1]});
spa.switchEntry('north', 'tunnels/same name');
assert.equal(destination, '/panel/?keep=1&entry=north#tunnels/same%20name');
assert.deepEqual(changes.pop(), ['tunnels/same name', 'north', false, 20]);
assert.strictEqual(spa.S.rawOv, all);
assert.deepEqual(spa.S.ov, selectOverview(all,'north'));
assert.deepEqual(spa.entryHeaders('jobs'), {'X-Entry':'north'});
for (const k of ['ports','hosts','job','hist','tp']) assert.deepEqual(spa.S[k], {}, k);
for (const k of ['tr','tests','uptime']) assert.strictEqual(spa.S[k], null, k);
assert.deepEqual(spa.S.jobs, []);
assert.equal(spa.S.jobsAt, 0);
send(101);
assert.equal(spa.S.hist.same.length, 1);
assert.equal(spa.S.hist.same[0].d, 20);
assert.equal(spa.S.total.down, 35);
await spa.loadOverview();
assert.equal(spa.entryID, 'north');
assert.equal(spa.fleetScope, false);

// Slow requests and freshness timers belong to the Entry that started them.
const pending = {};
globalThis.fetch = (path, opts) => {
  assert.equal(opts.headers['X-Entry'], 'north');
  return new Promise(resolve => { pending[path] = j => resolve(response(j)) });
};
const oldPorts = spa.loadPorts('same'), oldJobs = spa.pollJobs();
spa.switchEntry('');
assert.equal(destination, '/panel/?keep=1&entry=primary#tunnels/same%20name');
assert.deepEqual(changes.pop(), [undefined, '', false, 15]);
assert.strictEqual(spa.S.ov, all);
assert.deepEqual(spa.entryHeaders('jobs'), {});
globalThis.fetch = async path => response(path==='api/jobs'?{jobs:[{id:'local'}]}:{ports:[80]});
await Promise.all([spa.loadPorts('same'), spa.pollJobs()]);
pending['api/tunnels/same/ports']({ports:[443]});
pending['api/jobs']({jobs:[{id:'peer'}]});
await Promise.all([oldPorts, oldJobs]);
assert.deepEqual(spa.S.ports.same, [80]);
assert.deepEqual(spa.S.jobs, [{id:'local'}]);

globalThis.fetch = async () => response(overview);
const primary = await import('./store.js?primary');
await primary.loadOverview();
assert.strictEqual(primary.entryID, '');
assert.strictEqual(primary.fleetScope, false);
assert.strictEqual(primary.S.ov, all);
spa.switchEntry('all', 'servers');
assert.equal(destination, '/panel/?keep=1#servers');
assert.deepEqual(changes.pop(), ['servers', '', true, 15]);
assert.strictEqual(spa.S.ov, all);
assert.strictEqual(spa.S.es, stream);
assert.equal(streams, 1);
location.search = '?keep=1&entry=north';
onPopState();
assert.deepEqual(changes.pop(), [undefined, 'north', false, 20]);
location.search = '?keep=1';
onPopState();
assert.deepEqual(changes.pop(), [undefined, '', true, 15]);
const refreshed = await import('./store.js?fleet');
await refreshed.loadOverview();
assert.strictEqual(refreshed.fleetScope, true);
// Verify fleetScope vs Primary localBehind / behind / latest in multi-entry mode.
const fleetPrimary = { ...fleet, label: 'Primary', latest: '5.0.9', host: { name: 'local', version: 'v5.0.8' },
  kharej: [{ host: dial, online: true, version: '5.0.7' }] };
overview = fleetPrimary;
await refreshed.loadOverview();
assert.strictEqual(refreshed.fleetScope, true);
assert.equal(refreshed.latest(), '5.0.10');
assert.deepEqual(refreshed.behind(), ['Primary', 'North', '203.0.113.1']);
assert.strictEqual(refreshed.localBehind(), false);
refreshed.switchEntry('');
assert.strictEqual(refreshed.fleetScope, false);
assert.strictEqual(refreshed.entryID, '');
assert.equal(refreshed.latest(), '5.0.9');
assert.strictEqual(refreshed.localBehind(), true);
assert.deepEqual(refreshed.behind(), ['Primary', '203.0.113.1']);
refreshed.switchEntry('north');
assert.strictEqual(refreshed.fleetScope, false);
assert.strictEqual(refreshed.localBehind(), false);
assert.deepEqual(refreshed.behind(), []);
overview = single;
await refreshed.loadOverview();
assert.strictEqual(refreshed.S.ov, single);
assert.strictEqual(refreshed.entryID, '');
assert.strictEqual(refreshed.fleetScope, false);
assert.equal(location.hash, '#servers');
overview = all;
globalThis.location = new URL('https://panel.test/panel/?entry=north');
const scoped = await import('./store.js?peer');
await scoped.loadOverview();
assert.equal(scoped.entryID, 'north');
assert.strictEqual(scoped.fleetScope, false);
scoped.sample({t: 100, tunnels: [row], entries: { north: live.north }});
assert.equal(scoped.S.live.same.down, 20);
scoped.sample({t: 101, tunnels: [row]});
assert.equal(scoped.S.live.same, undefined, 'stale peer sample fell back to primary');
assert.equal(scoped.S.total.down, 15);

// Load the real module graph (including the app's circular imports), and
// build the views against the same lightweight document as the store.
if (!globalThis.navigator) globalThis.navigator = {};
globalThis.ResizeObserver = class { observe() {} disconnect() {} };
document.querySelector = el;
globalThis.fetch = () => new Promise(() => {});
const views = await import('./entries.js');
globalThis.fetch = async path => {
  assert.equal(path, 'api/entries/update-all');
  return { ok:true, status:200, headers:new Headers(), json:async()=>({job:'fleet-id'}) };
};
await scoped.act('entries/update-all');
assert.equal(destination, '/panel/?entry=primary#jobs/fleet-id');
assert.strictEqual(scoped.entryID, '');
assert.strictEqual(scoped.fleetScope, false);
globalThis.fetch = () => new Promise(() => {});
S.ov = single;
assert.equal(views.entryBar('tunnels'), null);
S.ov = all;
assert.ok(views.entryBar('settings'));
assert.equal(views.allServers().length, 2);
assert.equal(views.allOverview().length, 2);
const labels = [], buttons = [], scopes = [];
document.createElement = tag => {
  const e = el();
  if (tag === 'details') scopes.push(e);
  if (tag === 'button') return new Proxy(e, { get: (target, key) => key === 'setAttribute' ?
    (k,v) => { if (k === 'aria-label') buttons.push(v) } : target[key] });
  if (tag !== 'span') return e;
  return new Proxy(e, { get: (target, key) => key === 'append' ? x => labels.push(x) : target[key] });
};
views.allServers();
assert.ok(labels.includes('Check for updates'));
assert.ok(!labels.includes('Update all'));
S.ov = fleet;
views.allServers();
assert.ok(labels.includes('Update all'));
assert.ok(buttons.includes('Rename Primary'));
assert.ok(buttons.includes('Rename North'));
assert.ok(buttons.includes('Rename '+dial));
S.ov = { ...single, latest:'5.0.1', label:'Central', exit_labels:{[dial]:'West coast'}, kharej:[{host:dial, via:[]}] };
const { serversPage, checkUpdates } = await import('./servers.js');
serversPage();
assert.ok(buttons.includes('Rename Central'));
assert.ok(buttons.includes('Rename West coast'));
// The sidebar tracks pairing changes even when the page itself stays put.
const { hooks } = await import('./store.js');
scopes.length = 0;
S.rawOv = S.ov = single;
hooks.jobs();
assert.equal(scopes.length, 0);
S.rawOv = S.ov = all;
hooks.jobs();
assert.equal(scopes.length, 1);
assert.ok(buttons.includes('All servers, 3 tunnels'));
assert.ok(buttons.includes('Primary, online, 1 tunnel'));
assert.ok(buttons.includes('North, online, 1 tunnel'));
assert.ok(buttons.includes('South, unreachable, 1 tunnel'));
hooks.jobs();
assert.equal(scopes.length, 1, 'polling rebuilt an open switcher');
// Verify cmdk, entries, and live exports.
const cmdkMod = await import('./cmdk.js');
assert.equal(typeof cmdkMod.openCmdk, 'function');
assert.equal(typeof cmdkMod.closeCmdk, 'function');
for (const fn of ['allServers', 'allOverview', 'entryBar', 'renameButton', 'entryActions', 'addEntry', 'checkFleet', 'updateFleet', 'addExitFleet', 'linkExistingExitTo'])
  assert.equal(typeof views[fn], 'function', 'entries.js missing export ' + fn);
const liveMod = await import('./live.js');
assert.equal(typeof liveMod.clearBoot, 'function');
liveMod.boots()[':same'] = { t0: Date.now(), verb: 'restart', fail: '' };
const { stopStore, mergeFleetTraffic } = await import('./store.js');
// Fleet traffic aggregation merges days, hours, and totals with entry-labeled tunnel names.
const mergedTr = mergeFleetTraffic([
  { entry: { id: '', label: 'Primary' }, data: { days: [{ day: '2026-12-30', tunnels: { a: [100, 50] } }], hours: [{ t: 1000, d: 10, u: 5 }], totals: { a: { today: [100, 50] } } } },
  { entry: { id: 'e1', label: 'North' }, data: { days: [{ day: '2026-12-30', tunnels: { a: [200, 80] } }, { day: '2026-12-31', tunnels: { b: [30, 10] } }], hours: [{ t: 1000, d: 20, u: 8 }, { t: 4600, d: 30, u: 10 }], totals: { a: { today: [200, 80] } } } },
]);
assert.deepEqual(mergedTr.days.map(d => d.day), ['2026-12-30', '2026-12-31']);
assert.deepEqual(mergedTr.days[0].tunnels, { 'Primary / a': [100, 50], 'North / a': [200, 80] });
assert.deepEqual(mergedTr.hours, [{ t: 1000, d: 30, u: 13 }, { t: 4600, d: 30, u: 10 }]);
assert.deepEqual(Object.keys(mergedTr.totals).sort(), ['North / a', 'Primary / a']);
// A known upgrade must not hide the manual check in an individual server view.
const { switchEntry } = await import('./store.js');
const scopeChanged = hooks.scopeChanged;
hooks.scopeChanged = undefined;
S.rawOv = {...fleetPrimary, kharej: []};
const checks = [];
globalThis.fetch = (url, opts) => {
  if (url !== 'api/update-check') return new Promise(() => {});
  checks.push([opts.method, opts.headers['X-Entry']]);
  return Promise.resolve({ok:true, status:200, headers:new Headers(), json:async()=>({latest:'5.0.10',here:'5.0.9'})});
};
for (const id of ['', 'north', 'south']) {
  switchEntry(id);
  labels.length = 0;
  serversPage('entry');
  assert.equal(labels.includes('Check for updates'), id !== 'south', 'check button for ' + (id || 'primary'));
  if (id !== 'south') await checkUpdates();
}
assert.deepEqual(checks, [['POST', undefined], ['POST', 'north']]);
// A delayed operation status must not put a peer's Cancel button on the Primary.
const { carrierOperationCard } = await import('./tunnels.js');
const operationText = [], cancelButtons = [];
document.createElement = tag => {
  const b={append(x){if(typeof x==='string')operationText.push(x)},setAttribute(){},addEventListener(){},replaceChildren(){}};
  if(tag==='button')cancelButtons.push(b);
  return b
};
const operation = {locked:true,kind:'auto-heal',progress:'Testing TLS',elapsed_s:12,cancellable:true,id:'peer-owner',cooldown_s:900};
const operationChecks = [];
let answer;
globalThis.fetch = (url, opts) => {
  operationChecks.push([url,opts.headers['X-Entry']]);
  return new Promise(resolve=>{answer=op=>resolve(response(op))})
};
switchEntry('north');
carrierOperationCard('same');
switchEntry('');
answer(operation);
await new Promise(resolve=>setImmediate(resolve));
assert.ok(!operationText.includes('Cancel'));
ui.leave();
for(const cancellable of [true,false]){
  switchEntry('north');
  carrierOperationCard('same');
  answer({...operation,cancellable});
  await new Promise(resolve=>setImmediate(resolve));
  assert.ok(operationText.includes('Auto-Heal · 12 s'));
  assert.ok(operationText.includes('Testing TLS'));
  assert.ok(operationText.includes('Cancel'));
  assert.equal(cancelButtons.at(-2).disabled,!cancellable);
  ui.leave();
}
assert.deepEqual(operationChecks,Array(3).fill(['api/tunnels/same/carrier-operation','north']));
hooks.scopeChanged = scopeChanged;
stopStore();
assert.deepEqual(Object.keys(liveMod.boots()), []);
await import("./retest_test.mjs");
process.exit(0);
