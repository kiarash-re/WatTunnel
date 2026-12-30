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
const offline = { ...peer, id: 'south', online: false };
const single = { host: local.host, twofa: true, tunnels: local.tunnels, kharej: [] };
const all = { ...single, entries: [local, peer, offline], exits: [{host:'203.0.113.1', online:true, routes:[{entry:'',online:true,tunnels:['same']},{entry:'north',online:true,tunnels:['same']}]}] };
assert.strictEqual(selectOverview(single, ''), single);
assert.strictEqual(selectOverview(all, 'removed'), null);
assert.equal(selectOverview(all, 'north').host.name, 'north');
assert.equal(selectOverview(all, 'north').twofa, true);
for (const path of ['jobs/123','tunnels/same/stop','new','kharej/host/delete','traffic.csv','bulk'])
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
assert.equal(latest(), '5.0.10');
assert.deepEqual(behind(), ['Primary', 'North', '203.0.113.1']);
assert.deepEqual(fleetVersions().manual, ['restricted']);
assert.equal(fleetVersions({ ...fleet, exits: [{online:true, version:'5.1.0'}] }).latest, '5.1.0');
S.ov = { ...single, latest: '5.0.1', host: { version: '5.0.0' } };
assert.deepEqual(behind(), ['this server']);
assert.ok(localBehind());
S.ov = { ...single, latest:'5.0.1', host:{version:'5.0.1'}, exit_labels:{[dial]:'this server'},
  kharej:[{host:dial, online:true, version:'5.0.0'}] };
assert.deepEqual(behind(), ['this server']);
assert.ok(!localBehind());
const row = { name: 'same', alive: true, metrics: true, down: 15, up: 3, conns: 2 };
const live = { '': [row], north: [{ ...row, down: 20 }], south: [{ ...row, down: 55 }] };
assert.deepEqual(fleetTotals(all.entries, live), { down: 35, up: 6, conns: 4, count: 3, upCount: 2 });
S.ov = all;
sample({t: 100, tunnels: [row], entries: { north: live.north }});
assert.equal(S.live.same.down, 15);
assert.equal(S.total.down, 35);
assert.equal((await import('./store.js')).entryID, '');
globalThis.location = { search: '?entry=north', pathname: '/panel/' };
const scoped = await import('./store.js?peer');
scoped.S.ov = selectOverview(all, scoped.entryID);
scoped.sample({t: 100, tunnels: [row], entries: { north: live.north }});
assert.equal(scoped.S.live.same.down, 20);
scoped.sample({t: 101, tunnels: [row]});
assert.equal(scoped.S.live.same, undefined, 'stale peer sample fell back to primary');
assert.equal(scoped.S.total.down, 15);

// Load the real module graph (including the app's circular imports), and
// build the views against the same lightweight document as the store.
if (!globalThis.navigator) globalThis.navigator = {};
globalThis.ResizeObserver = class { observe() {} };
document.querySelector = el;
globalThis.fetch = () => new Promise(() => {});
const views = await import('./entries.js');
let destination;
location.assign = path => { destination = path };
globalThis.fetch = async path => {
  assert.equal(path, 'api/entries/update-all');
  return { ok:true, status:200, headers:new Headers(), json:async()=>({job:'fleet-id'}) };
};
await scoped.act('entries/update-all');
assert.equal(destination, '/panel/#jobs/fleet-id');
globalThis.fetch = () => new Promise(() => {});
S.ov = single;
assert.equal(views.entryBar('tunnels'), null);
S.ov = all;
assert.ok(views.entryBar('tunnels'));
assert.equal(views.allServers().length, 2);
assert.equal(views.allOverview().length, 2);
const labels = [], buttons = [];
document.createElement = tag => {
  const e = el();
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
const { serversPage } = await import('./servers.js');
serversPage();
assert.ok(buttons.includes('Rename Central'));
assert.ok(buttons.includes('Rename West coast'));
process.exit(0);
