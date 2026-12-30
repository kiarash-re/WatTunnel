// Outbound multi-IP strategy picker (Single IP, Priority Failover, Load Balance)
// and User Listen IP (bind) chip picker. Injects its own idempotent styles matching
// the panel's dark and light design tokens.
import {h, ico, btn, pickOne, small, ask} from './ui.js';
import {S, api} from './store.js';

const CSS_ID = 'wt-srcpool-css';
const CSS = `
.wt-sp{display:grid;gap:10px;margin-top:10px}
.wt-sp-hd{display:flex;align-items:flex-start;justify-content:space-between;gap:10px;flex-wrap:wrap}
.wt-sp-hd>div{min-width:0;flex:1}
.wt-sp-hd b{font-weight:500;font-size:13.5px;display:inline-flex;align-items:center;gap:6px}
.wt-sp-hd p{color:var(--mut);font-size:12.5px;margin-top:2px;line-height:1.45}
.wt-sp-hd .btn{height:30px;padding:0 11px;font-size:12.5px}
.wt-sp-bar{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:3px;padding:3px;border-radius:12px;background:var(--well);border:1px solid var(--line)}
.wt-sp-bar button{border:0;background:none;color:var(--mut);height:32px;padding:0 8px;border-radius:9px;font-size:12.5px;font-weight:500;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;transition:background .15s,color .15s,box-shadow .15s}
.wt-sp-bar button:hover{color:var(--fg)}
.wt-sp-bar button[aria-pressed=true]{background:var(--hover);color:var(--fg);box-shadow:0 1px 2px rgba(0,0,0,.18)}
:root[data-theme=light] .wt-sp-bar button[aria-pressed=true]{background:#fff;box-shadow:0 1px 3px rgba(0,0,0,.1)}
.wt-sp-sub{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;padding:6px 10px;border-radius:11px;background:var(--well);border:1px solid var(--line);font-size:12px}
.wt-sp-sub-tabs{display:inline-flex;gap:3px;padding:2px;border-radius:999px;background:var(--card);border:1px solid var(--line)}
.wt-sp-sub-tabs button{border:0;background:none;color:var(--mut);height:24px;padding:0 10px;border-radius:999px;font-size:12px;font-weight:500;transition:background .15s,color .15s}
.wt-sp-sub-tabs button:hover{color:var(--fg)}
.wt-sp-sub-tabs button[aria-pressed=true]{background:var(--hover);color:var(--fg)}
:root[data-theme=light] .wt-sp-sub-tabs button[aria-pressed=true]{background:var(--fg);color:var(--bg)}
.wt-sp-sub-desc{color:var(--mut);font-size:12px;line-height:1.35}
.wt-sp-presets{display:flex;align-items:center;gap:6px;flex-wrap:wrap;font-size:12px;color:var(--dim)}
.wt-sp-preset{height:26px;padding:0 10px;border:1px solid var(--line2);border-radius:999px;background:var(--card);color:var(--fg);font-size:12px;font-weight:500;display:inline-flex;align-items:center;gap:5px;transition:background .15s,border-color .15s}
.wt-sp-preset:hover{background:var(--hover);border-color:var(--dim)}
.wt-sp-list{display:grid;gap:6px}
.wt-sp-item{display:flex;align-items:center;justify-content:space-between;gap:8px;padding:8px 10px;border-radius:12px;background:var(--well);border:1px solid var(--line);min-width:0;transition:border-color .15s,background .15s}
.wt-sp-item.pri{border-color:color-mix(in srgb,var(--green) 38%,var(--line))}
.wt-sp-item-l{display:flex;align-items:center;gap:8px;min-width:0;flex:1;flex-wrap:wrap}
.wt-sp-rank{font-size:11.5px;font-weight:500;padding:2px 7px;border-radius:999px;white-space:nowrap;flex:none;background:var(--hover);color:var(--mut)}
.wt-sp-item.pri .wt-sp-rank{background:var(--greenB);color:var(--greenT)}
.wt-sp-ip{font-family:var(--mono);font-size:12.5px;color:var(--fg);overflow-wrap:anywhere}
.wt-sp-meta{font-size:11.5px;color:var(--dim);white-space:nowrap}
.wt-sp-acts{display:flex;align-items:center;gap:2px;flex:none}
.wt-sp-ic{width:26px;height:26px;border:0;border-radius:8px;background:none;color:var(--mut);display:grid;place-items:center;padding:0;font-size:13px;line-height:1;transition:background .15s,color .15s}
.wt-sp-ic:hover:not(:disabled){background:var(--hover);color:var(--fg)}
.wt-sp-ic.del:hover:not(:disabled){background:var(--redB);color:var(--redT)}
.wt-sp-ic:disabled{opacity:.3;cursor:default}
.wt-sp-tag{font:500 11px var(--sans);padding:1.5px 6px;border-radius:6px;white-space:nowrap;flex:none}
.wt-sp-tag.v6{background:color-mix(in srgb,var(--violet) 16%,transparent);color:var(--violet)}
.wt-sp-tag.v4{background:color-mix(in srgb,var(--blue) 14%,transparent);color:var(--blue)}
.wt-sp-tag.tun{background:var(--greenB);color:var(--greenT)}
.wt-sp-tag.usr{background:var(--orangeB);color:var(--orangeT)}
.wt-sp-tag.mut{background:var(--hover);color:var(--mut)}
.wt-sp-chips{display:flex;flex-wrap:wrap;gap:6px}
.wt-sp-chip{min-height:30px;padding:4px 10px;border:1px solid var(--line2);border-radius:999px;background:var(--card);color:var(--mut);font-size:12.5px;display:inline-flex;align-items:center;gap:6px;max-width:100%;transition:background .15s,border-color .15s,color .15s}
.wt-sp-chip:hover{background:var(--hover);color:var(--fg);border-color:var(--dim)}
.wt-sp-chip[aria-pressed=true]{background:color-mix(in srgb,var(--green) 14%,var(--card));border-color:color-mix(in srgb,var(--green) 55%,var(--line2));color:var(--fg)}
.wt-sp-chip.def[aria-pressed=true]{background:var(--fg);color:var(--bg);border-color:var(--fg)}
.wt-sp-chip.add{border-style:dashed;color:var(--mut)}
.wt-sp-chip .wt-sp-ip{font-size:12px}
.wt-sp-chip[aria-pressed=true] .wt-sp-dot{background:var(--green)}
.wt-sp-dot{width:6px;height:6px;border-radius:50%;background:var(--line2);flex:none}
.wt-sp-warn{display:flex;align-items:flex-start;gap:8px;padding:8px 11px;border-radius:11px;background:var(--orangeB);color:var(--orangeT);font-size:12px;line-height:1.4}
.wt-sp-warn .i{width:14px;height:14px;margin-top:1px;color:var(--orange)}
.wt-sp-peers{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:8px;padding:9px 10px;border-radius:11px;background:var(--well);border:1px solid var(--line)}
.wt-sp-peers label{display:grid;gap:4px;font-size:11.5px;color:var(--mut)}
.wt-sp-peers .in{height:32px;font-family:var(--mono);font-size:12px;background:var(--card)}
.wt-sp-res{display:grid;gap:2px;padding:6px 10px;border-radius:11px;background:var(--well);border:1px solid var(--line);font-size:12.5px}
.wt-sp-res .kv{min-height:30px;font-size:12.5px}
.wt-sp-note{color:var(--dim);font-size:12px;line-height:1.4}
.wt-bp{display:grid;gap:8px;margin-top:6px}
.wt-bp-hd{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap}
.wt-bp-hd p{color:var(--mut);font-size:12.5px;line-height:1.4}
.wt-hp-row{display:flex;align-items:center;justify-content:space-between;gap:8px;padding:8px 0;font-size:13px}
.wt-hp-row+.wt-hp-row{border-top:1px solid var(--line)}
.wt-hp-l{display:flex;align-items:center;gap:7px;min-width:0;flex:1;flex-wrap:wrap}
.wt-hp-r{display:flex;align-items:center;gap:6px;flex:none}
.wt-hp-b{display:inline-flex;align-items:center;gap:5px;height:21px;padding:0 8px;border-radius:999px;font-size:11.5px;font-weight:500;white-space:nowrap}
.wt-hp-b i{width:5.5px;height:5.5px;border-radius:50%;background:currentColor;flex:none}
.wt-hp-b.act{background:var(--greenB);color:var(--greenT)}
.wt-hp-b.stb{background:var(--well);color:var(--mut);border:1px solid var(--line2)}
.wt-hp-b.qur{background:var(--orangeB);color:var(--orangeT)}
.wt-hp-b.dwn{background:var(--redB);color:var(--redT)}
.wt-hp-b.mut{background:var(--well);color:var(--dim)}
@media(max-width:640px){.wt-sp-peers{grid-template-columns:1fr}.wt-sp-bar button{font-size:12px;padding:0 4px}}
`;

let sheetDone = false;
export function ensureSrcPoolStyle() {
  if (typeof document === 'undefined') return;
  if (!document.getElementById?.(CSS_ID)) {
    const st = document.createElement('style');
    st.id = CSS_ID;
    st.textContent = CSS;
    const host = document.head || document.body;
    if (host && typeof host.append === 'function') host.append(st);
  }
  if (!sheetDone && typeof CSSStyleSheet === 'function' && 'adoptedStyleSheets' in document) {
    sheetDone = true;
    try {
      const sh = new CSSStyleSheet();
      sh.replaceSync(CSS);
      document.adoptedStyleSheets = [...document.adoptedStyleSheets, sh];
    } catch (e) {}
  }
}

const isV6 = ip => String(ip || '').includes(':');
const cleanIP = ip => String(ip || '').trim().replace(/^\[(.*)\]$/, '$1');
const validIP = ip => /^[0-9a-fA-F:.]+$/.test(ip) && (ip.includes('.') || ip.includes(':'));
const parseList = v => {
  if (Array.isArray(v)) return [...new Set(v.map(cleanIP).filter(Boolean))];
  if (typeof v === 'string') return [...new Set(v.split(/[\s,]+/).map(cleanIP).filter(Boolean))];
  return [];
};
const outcome = r => r.ok ? 'OK · ' + r.rtt_ms + ' ms' : 'failed';

// Normalize S.ov.ip_roles which may be { user: [...], tunnel: [...] } or { "1.2.3.4": "tunnel"|"user"|"both" }.
function roleOf(ip, roles) {
  if (!roles || !ip) return '';
  const k = cleanIP(ip);
  if (Array.isArray(roles.tunnel) || Array.isArray(roles.user)) {
    const t = Array.isArray(roles.tunnel) && roles.tunnel.map(cleanIP).includes(k);
    const u = Array.isArray(roles.user) && roles.user.map(cleanIP).includes(k);
    if (t && u) return 'both';
    if (t) return 'tunnel';
    if (u) return 'user';
    return '';
  }
  const v = roles[k];
  if (typeof v === 'string') {
    const low = v.toLowerCase();
    if (low === 'both' || low === 'all') return 'both';
    if (low === 'tunnel' || low === 'outbound') return 'tunnel';
    if (low === 'user' || low === 'inbound' || low === 'listen') return 'user';
  }
  return '';
}

function userRoleIPs(ips, roles) {
  if (!roles) return [];
  if (Array.isArray(roles.user)) return roles.user.map(cleanIP).filter(Boolean);
  const explicit = ips.map(x => cleanIP(x.ip)).filter(ip => {
    const r = roleOf(ip, roles);
    return r === 'user' || r === 'both';
  });
  if (explicit.length) return explicit;
  const hasTunnel = Object.values(roles).some(v => typeof v === 'string' && v.toLowerCase() === 'tunnel');
  if (hasTunnel) return ips.map(x => cleanIP(x.ip)).filter(ip => roleOf(ip, roles) !== 'tunnel');
  return [];
}

function hasAnyRoles(roles) {
  if (!roles || typeof roles !== 'object') return false;
  if (Array.isArray(roles.tunnel) && roles.tunnel.length) return true;
  if (Array.isArray(roles.user) && roles.user.length) return true;
  return Object.keys(roles).length > 0;
}

function roleTag(role, context) {
  if (!role) return null;
  if (context === 'bind') {
    if (role === 'user' || role === 'both') return h('span.wt-sp-tag.tun', null, role === 'both' ? 'User · Tunnel' : 'User');
    if (role === 'tunnel') return h('span.wt-sp-tag.mut', null, 'Tunnel');
    return null;
  }
  if (role === 'tunnel' || role === 'both') return h('span.wt-sp-tag.tun', null, 'Tunnel');
  if (role === 'user') return h('span.wt-sp-tag.usr', null, 'User');
  return null;
}

/**
 * Multi-IP outbound strategy selector:
 *  - Single IP (classic dropdown, default)
 *  - Priority Failover (active-backup ordered list with reorder, remove, IPv6->IPv4 / IPv4->IPv6 presets)
 *  - Load Balance (adaptive auto-quarantine default vs balanced)
 */
export function srcPoolPicker(opts = {}) {
  ensureSrcPoolStyle();
  const roles = opts.ipRoles !== undefined ? opts.ipRoles : S.ov?.ip_roles;
  let ips = (opts.ips || []).map(x => ({
    ip: cleanIP(x.ip),
    iface: x.iface || '',
    family: x.family || (isV6(x.ip) ? 'ipv6' : 'ipv4')
  })).filter(x => x.ip);

  const initPool = parseList(opts.src_pool);
  const initMode = String(opts.src_pool_mode || '').toLowerCase();
  const initSrc = cleanIP(opts.src_ip || '');

  let strategy = 'single';
  let lbMode = 'adaptive';
  let singleIP = initSrc;
  let pool = [];
  let peerV4 = cleanIP(opts.peer_v4 || '');
  let peerV6 = cleanIP(opts.peer_v6 || '');
  let checked = new Map();

  if (initPool.length >= 2 || initMode === 'active-backup' || initMode === 'adaptive' || initMode === 'balanced') {
    pool = initPool.length ? [...initPool] : (initSrc ? [initSrc] : []);
    if (initMode === 'adaptive' || initMode === 'balanced') {
      strategy = 'balance';
      lbMode = initMode;
    } else {
      strategy = 'failover';
    }
  } else if (initPool.length === 1 && !singleIP) {
    singleIP = initPool[0];
  }

  const label = opts.label || 'Outbound IP';
  const help = opts.help || 'Which local IP address outbound tunnel traffic leaves from.';
  const root = h('div.wt-sp.ip-source');
  const body = h('div');
  const warnBox = h('div');
  const peerBox = h('div');
  const results = h('div.wt-sp-res', {hidden: true, role: 'status'});

  const metaOf = ip => ips.find(x => x.ip === ip) || {ip, iface: '', family: isV6(ip) ? 'ipv6' : 'ipv4'};

  function value() {
    if (strategy === 'single') {
      return {
        src_ip: singleIP,
        src_pool: [],
        src_pool_mode: '',
        peer_v4: '',
        peer_v6: ''
      };
    }
    const mode = strategy === 'failover' ? 'active-backup' : lbMode;
    const has4 = pool.some(ip => !isV6(ip));
    const has6 = pool.some(ip => isV6(ip));
    const mixed = has4 && has6;
    if (pool.length === 1) {
      return {
        src_ip: pool[0],
        src_pool: [],
        src_pool_mode: '',
        peer_v4: '',
        peer_v6: ''
      };
    }
    return {
      src_ip: '',
      src_pool: pool.length >= 2 ? [...pool] : [],
      src_pool_mode: pool.length >= 2 ? mode : '',
      peer_v4: has4 ? peerV4 : '',
      peer_v6: has6 ? peerV6 : ''
    };
  }

  const emit = () => {
    opts.onChange?.(value());
  };

  function seedPoolIfEmpty() {
    if (pool.length) return;
    if (singleIP) {
      pool = [singleIP];
      return;
    }
    const pref = ips.filter(x => roleOf(x.ip, roles) !== 'user');
    const src = pref.length >= 2 ? pref : ips;
    if (src.length >= 2) pool = src.slice(0, 4).map(x => x.ip);
    else if (src.length === 1) pool = [src[0].ip];
  }

  async function askCustomIP(forPool) {
    let err = '', val = !forPool && !ips.some(x => x.ip === singleIP) ? singleIP : '';
    for (;;) {
      const r = await ask(forPool ? 'Add custom outbound IP' : 'Source IP', {
        text: forPool
          ? 'Enter a local IPv4 or IPv6 address to add to the outbound pool.'
          : 'Enter a local IPv4 or IPv6 address for outbound carrier traffic, or leave empty for Auto.',
        fields: [{k: 'v', label: 'IP address', ph: '203.0.113.10', value: val}],
        ok: forPool ? 'Add' : 'Set',
        err
      });
      if (!r) return render();
      const v = cleanIP(r.v);
      if (!v) {
        if (!forPool) {
          singleIP = '';
          emit();
        }
        return render();
      }
      if (!validIP(v)) {
        err = 'Enter a valid IPv4 or IPv6 address.';
        val = r.v;
        continue;
      }
      if (forPool) {
        if (!pool.includes(v)) pool.push(v);
      } else {
        singleIP = v;
      }
      emit();
      return render();
    }
  }

  function applyPreset(firstFam) {
    const secondFam = firstFam === 'ipv6' ? 'ipv4' : 'ipv6';
    const order = fam => {
      const all = ips.filter(x => x.family === fam);
      const tun = all.filter(x => roleOf(x.ip, roles) !== 'user');
      return (tun.length ? tun : all).map(x => x.ip);
    };
    pool = [...order(firstFam), ...order(secondFam)];
    emit();
    render();
  }

  function renderWarn() {
    const activeIPs = strategy === 'single' ? (singleIP ? [singleIP] : []) : pool;
    const userOnly = activeIPs.filter(ip => roleOf(ip, roles) === 'user');
    if (!userOnly.length) {
      warnBox.replaceChildren();
      return;
    }
    warnBox.replaceChildren(h('div.wt-sp-warn', {role: 'note'},
      ico('warn'),
      h('span', null,
        (userOnly.length === 1 ? userOnly[0] + ' is' : userOnly.length + ' selected IPs are') +
        ' marked as User-only. Prefer Tunnel-role IPs for outbound tunnel traffic when available.'
      )
    ));
  }

  function renderPeers() {
    if (strategy === 'single') {
      peerBox.replaceChildren();
      return;
    }
    const has4 = pool.some(ip => !isV6(ip));
    const has6 = pool.some(ip => isV6(ip));
    if (!has6 && !peerV4) {
      peerBox.replaceChildren();
      return;
    }
    const fields = [];
    if (has4) {
      const i4 = h('input.in', {
        value: peerV4,
        placeholder: 'Exit IPv4 (auto)',
        spellcheck: 'false',
        autocomplete: 'off',
        oninput: e => { peerV4 = cleanIP(e.target.value); emit(); }
      });
      fields.push(h('label', null, 'Exit IPv4 target', i4));
    }
    if (has6) {
      const i6 = h('input.in', {
        value: peerV6,
        placeholder: 'Exit IPv6 (auto)',
        spellcheck: 'false',
        autocomplete: 'off',
        oninput: e => { peerV6 = cleanIP(e.target.value); emit(); }
      });
      fields.push(h('label', null, 'Exit IPv6 target', i6));
    }
    peerBox.replaceChildren(h('div.wt-sp-peers', null, ...fields));
  }

  function renderSingle() {
    const ddOpts = [['', 'Auto (route picks)']];
    for (const x of ips) {
      const r = checked.get(x.ip);
      const role = roleOf(x.ip, roles);
      const roleTxt = role === 'tunnel' || role === 'both' ? ' · Tunnel' : role === 'user' ? ' · User' : '';
      ddOpts.push([
        x.ip,
        (r ? outcome(r) + ' · ' : '') + x.ip + (x.iface ? ' · ' + x.iface : '') + ' (' + (x.family === 'ipv6' ? 'IPv6' : 'IPv4') + ')' + roleTxt
      ]);
    }
    if (singleIP && !ddOpts.some(([ip]) => ip === singleIP)) ddOpts.push([singleIP, singleIP]);
    ddOpts.push(['\0', 'Other IP…']);
    body.replaceChildren(pickOne(ddOpts, singleIP, v => {
      if (v === '\0') return askCustomIP(false);
      singleIP = v;
      emit();
      renderWarn();
    }, label));
  }

  function renderFailover() {
    const hasV4 = ips.some(x => x.family === 'ipv4');
    const hasV6 = ips.some(x => x.family === 'ipv6');
    const presets = hasV4 && hasV6 ? h('div.wt-sp-presets', null,
      h('span', null, 'Quick preset:'),
      h('button.wt-sp-preset', {type: 'button', onclick: () => applyPreset('ipv6')}, 'IPv6 → IPv4'),
      h('button.wt-sp-preset', {type: 'button', onclick: () => applyPreset('ipv4')}, 'IPv4 → IPv6')
    ) : null;

    const list = h('div.wt-sp-list', null, pool.map((ip, idx) => {
      const m = metaOf(ip);
      const role = roleOf(ip, roles);
      const r = checked.get(ip);
      const isPri = idx === 0;
      const move = dir => {
        const j = idx + dir;
        if (j < 0 || j >= pool.length) return;
        [pool[idx], pool[j]] = [pool[j], pool[idx]];
        emit();
        render();
      };
      const remove = () => {
        pool = pool.filter(x => x !== ip);
        emit();
        render();
      };
      return h('div.wt-sp-item' + (isPri ? '.pri' : ''), null,
        h('div.wt-sp-item-l', null,
          h('span.wt-sp-rank.n', null, '#' + (idx + 1) + (isPri ? ' Primary' : ' Backup')),
          h('span.wt-sp-ip', null, ip),
          h('span.wt-sp-tag.' + (m.family === 'ipv6' ? 'v6' : 'v4'), null, m.family === 'ipv6' ? 'IPv6' : 'IPv4'),
          roleTag(role, 'outbound'),
          m.iface && h('span.wt-sp-meta', null, m.iface),
          r && h('span.wt-sp-meta.n', {css: {color: r.ok ? 'var(--greenT)' : 'var(--redT)'}}, outcome(r))
        ),
        h('div.wt-sp-acts', null,
          h('button.wt-sp-ic', {type: 'button', disabled: idx === 0, 'aria-label': 'Move ' + ip + ' up', onclick: () => move(-1)}, '↑'),
          h('button.wt-sp-ic', {type: 'button', disabled: idx === pool.length - 1, 'aria-label': 'Move ' + ip + ' down', onclick: () => move(1)}, '↓'),
          h('button.wt-sp-ic.del', {type: 'button', 'aria-label': 'Remove ' + ip, onclick: remove}, '×')
        )
      );
    }));

    const avail = ips.filter(x => !pool.includes(x.ip));
    const addRow = h('div.wt-sp-chips', null,
      avail.map(x => {
        const role = roleOf(x.ip, roles);
        return h('button.wt-sp-chip', {
          type: 'button',
          onclick: () => { pool.push(x.ip); emit(); render(); }
        },
          h('span', null, '+'),
          h('span.wt-sp-ip', null, x.ip),
          h('span.wt-sp-tag.' + (x.family === 'ipv6' ? 'v6' : 'v4'), null, x.family === 'ipv6' ? 'v6' : 'v4'),
          roleTag(role, 'outbound')
        );
      }),
      h('button.wt-sp-chip.add', {type: 'button', onclick: () => askCustomIP(true)}, '+ Custom IP')
    );

    const note = pool.length < 2
      ? h('p.wt-sp-note', null, 'Select at least 2 IPs in priority order. If #1 fails or gets filtered, traffic fails over automatically to #2.')
      : null;

    body.replaceChildren(h('div', {css: {display: 'grid', gap: '8px'}}, presets, list, addRow, note));
  }

  function renderBalance() {
    const sub = h('div.wt-sp-sub', null,
      h('div.wt-sp-sub-tabs', {role: 'group', 'aria-label': 'Load balance mode'},
        h('button', {
          type: 'button',
          'aria-pressed': lbMode === 'adaptive',
          onclick: () => { if (lbMode === 'adaptive') return; lbMode = 'adaptive'; emit(); render(); }
        }, 'Adaptive (auto-quarantine)'),
        h('button', {
          type: 'button',
          'aria-pressed': lbMode === 'balanced',
          onclick: () => { if (lbMode === 'balanced') return; lbMode = 'balanced'; emit(); render(); }
        }, 'Balanced')
      ),
      h('span.wt-sp-sub-desc', null,
        lbMode === 'adaptive'
          ? 'Uses all selected IPs simultaneously; automatically quarantines filtered or failing IPs with exponential backoff.'
          : 'Spreads outbound traffic evenly across all selected IPs.'
      )
    );

    const allKnown = [...ips];
    for (const ip of pool) {
      if (!allKnown.some(x => x.ip === ip)) allKnown.push({ip, iface: '', family: isV6(ip) ? 'ipv6' : 'ipv4'});
    }

    const chips = h('div.wt-sp-chips', null,
      allKnown.map(x => {
        const on = pool.includes(x.ip);
        const role = roleOf(x.ip, roles);
        const r = checked.get(x.ip);
        return h('button.wt-sp-chip', {
          type: 'button',
          'aria-pressed': on,
          onclick: () => {
            if (on) pool = pool.filter(p => p !== x.ip);
            else pool.push(x.ip);
            emit();
            render();
          }
        },
          h('i.wt-sp-dot'),
          h('span.wt-sp-ip', null, x.ip),
          h('span.wt-sp-tag.' + (x.family === 'ipv6' ? 'v6' : 'v4'), null, x.family === 'ipv6' ? 'v6' : 'v4'),
          roleTag(role, 'outbound'),
          r && h('span.wt-sp-meta.n', {css: {color: r.ok ? 'var(--greenT)' : 'var(--redT)'}}, r.ok ? r.rtt_ms + ' ms' : 'fail')
        );
      }),
      h('button.wt-sp-chip.add', {type: 'button', onclick: () => askCustomIP(true)}, '+ Custom IP')
    );

    const note = pool.length < 2
      ? h('p.wt-sp-note', null, 'Select at least 2 IPs to balance outbound traffic across them.')
      : null;

    body.replaceChildren(h('div', {css: {display: 'grid', gap: '8px'}}, sub, chips, note));
  }

  let testBtn = null;
  async function probeIPv6() {
    if (!testBtn) return;
    const before = singleIP;
    testBtn.disabled = true;
    results.hidden = false;
    results.textContent = opts.target ? 'Testing the route to ' + opts.target + '…' : 'Testing public IPv6 connectivity…';
    checked.clear();
    render();
    try {
      const {ok, j} = await api('ipv6/test', {method: 'POST', entry: opts.entry, body: {target: opts.target || ''}});
      if (!root.isConnected) return;
      if (!ok || !Array.isArray(j.results)) {
        results.textContent = j.error || 'Could not test IPv6.';
        return;
      }
      checked = new Map(j.results.map(r => [cleanIP(r.ip), r]));
      const probed = j.results.map(r => ({ip: cleanIP(r.ip), iface: r.iface || '', family: 'ipv6'}));
      ips = [...ips.filter(x => x.family !== 'ipv6'), ...probed];
      results.replaceChildren(...j.results.map(r => {
        const ip = cleanIP(r.ip);
        return h('div.kv', null,
          r.ok
            ? h('button.lk', {
                type: 'button',
                'aria-label': 'Use ' + ip,
                onclick: () => {
                  if (strategy === 'single') singleIP = ip;
                  else if (!pool.includes(ip)) pool.unshift(ip);
                  emit();
                  render();
                }
              }, ip)
            : h('span.m', null, ip),
          h('span.n', {title: r.err || '', css: {color: r.ok ? 'var(--greenT)' : 'var(--redT)', 'white-space': 'nowrap'}}, outcome(r))
        );
      }));
      if (!j.results.length) results.textContent = 'No local IPv6 addresses found.';
      const best = cleanIP(j.best || '');
      if (strategy === 'single' && best && checked.get(best)?.ok && singleIP === before) {
        singleIP = best;
        emit();
      }
      render();
    } catch {
      results.textContent = 'Could not test IPv6. Check the connection and try again.';
    } finally {
      testBtn.disabled = false;
    }
  }

  const stratBtn = (k, text) => h('button', {
    type: 'button',
    'aria-pressed': strategy === k,
    onclick: () => {
      if (strategy === k) return;
      if (k === 'single' && !singleIP && pool.length) singleIP = pool[0];
      strategy = k;
      if (k !== 'single') seedPoolIfEmpty();
      emit();
      render();
    }
  }, text);

  function render() {
    testBtn = opts.test ? btn('Test IPv6', '', probeIPv6, 'pulse') : null;
    const head = h('div.wt-sp-hd', null,
      h('div', null,
        h('b', null, label, opts.optional !== false && small('optional')),
        help && h('p', null, help)
      ),
      testBtn
    );
    const bar = h('div.wt-sp-bar', {role: 'group', 'aria-label': 'Outbound IP strategy'},
      stratBtn('single', 'Single IP'),
      stratBtn('failover', 'Priority Failover'),
      stratBtn('balance', 'Load Balance')
    );

    if (strategy === 'single') renderSingle();
    else if (strategy === 'failover') renderFailover();
    else renderBalance();

    renderPeers();
    renderWarn();
    root.replaceChildren(head, bar, body, peerBox, warnBox, results);
  }

  render();
  return {
    el: root,
    value,
    refresh: render
  };
}

/**
 * Clean multi-select chip picker for User Listen IPs (`bind`):
 *  - Default: "Auto (User IPs)" when server IP roles exist, or "All IPs (0.0.0.0)".
 *  - Toggleable IP chips clearly separated from outbound tunnel IPs.
 */
export function bindIPPicker(opts = {}) {
  ensureSrcPoolStyle();
  const roles = opts.ipRoles !== undefined ? opts.ipRoles : S.ov?.ip_roles;
  const ips = (opts.ips || []).map(x => ({
    ip: cleanIP(x.ip),
    iface: x.iface || '',
    family: x.family || (isV6(x.ip) ? 'ipv6' : 'ipv4')
  })).filter(x => x.ip);

  let selected = parseList(opts.value !== undefined ? opts.value : opts.initial)
    .filter(ip => ip !== '0.0.0.0' && ip !== '::' && ip.toLowerCase() !== 'auto');

  const root = h('div.wt-bp');
  const uIPs = userRoleIPs(ips, roles);
  const rolesActive = hasAnyRoles(roles) && uIPs.length > 0;
  const defaultLabel = rolesActive ? 'Auto (User IPs)' : 'All IPs (0.0.0.0)';

  const value = () => selected.join(',');
  const emit = () => opts.onChange?.(value());

  async function askCustomBind() {
    let err = '', val = '';
    for (;;) {
      const r = await ask('Add user listen IP', {
        text: 'Enter a local IPv4 or IPv6 address that users connect to on this server.',
        fields: [{k: 'v', label: 'Listen IP', ph: '203.0.113.20', value: val}],
        ok: 'Add',
        err
      });
      if (!r) return;
      const v = cleanIP(r.v);
      if (!v) return;
      if (!validIP(v)) {
        err = 'Enter a valid IPv4 or IPv6 address.';
        val = r.v;
        continue;
      }
      if (!selected.includes(v)) {
        selected.push(v);
        emit();
        render();
      }
      return;
    }
  }

  function render() {
    const isDefault = selected.length === 0;
    const allKnown = [...ips];
    for (const ip of selected) {
      if (!allKnown.some(x => x.ip === ip)) allKnown.push({ip, iface: '', family: isV6(ip) ? 'ipv6' : 'ipv4'});
    }

    const desc = isDefault
      ? (rolesActive
        ? 'Listening on server User IPs (' + uIPs.join(', ') + '), kept separate from outbound tunnel IPs.'
        : 'Listening on all interfaces (0.0.0.0). Click specific IPs below to restrict where users connect.')
      : 'Users connect only on the ' + selected.length + ' selected ' + (selected.length === 1 ? 'IP' : 'IPs') + '.';

    const chips = h('div.wt-sp-chips', {role: 'group', 'aria-label': 'User listen IPs'},
      h('button.wt-sp-chip.def', {
        type: 'button',
        'aria-pressed': isDefault,
        onclick: () => {
          if (isDefault) return;
          selected = [];
          emit();
          render();
        }
      }, defaultLabel),
      allKnown.map(x => {
        const on = selected.includes(x.ip);
        const role = roleOf(x.ip, roles);
        return h('button.wt-sp-chip', {
          type: 'button',
          'aria-pressed': on,
          onclick: () => {
            if (on) selected = selected.filter(p => p !== x.ip);
            else selected.push(x.ip);
            emit();
            render();
          }
        },
          h('i.wt-sp-dot'),
          h('span.wt-sp-ip', null, x.ip),
          h('span.wt-sp-tag.' + (x.family === 'ipv6' ? 'v6' : 'v4'), null, x.family === 'ipv6' ? 'v6' : 'v4'),
          roleTag(role, 'bind')
        );
      }),
      h('button.wt-sp-chip.add', {type: 'button', onclick: askCustomBind}, '+ Custom IP')
    );

    root.replaceChildren(
      h('div.wt-bp-hd', null, h('p', null, desc)),
      chips
    );
  }

  render();
  return {
    el: root,
    value,
    defaultLabel,
    set(v) {
      selected = parseList(v).filter(ip => ip !== '0.0.0.0' && ip !== '::' && ip.toLowerCase() !== 'auto');
      render();
    }
  };
}
