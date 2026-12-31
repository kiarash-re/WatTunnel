// Outbound multi-IP strategy picker (Single IP, Priority Failover, Load Balance)
// and User Listen IP (bind) chip picker. Styles live in app.css.
import {h, ico, btn, pickOne, small, ask} from './ui.js';
import {S, api} from './store.js';

const isV6 = ip => String(ip || '').includes(':');
const cleanIP = ip => String(ip || '').trim().replace(/^\[(.*)\]$/, '$1');
const validIP = ip => /^[0-9a-fA-F:.]+$/.test(ip) && (ip.includes('.') || ip.includes(':'));
const parseList = v => {
  if (Array.isArray(v)) return [...new Set(v.map(cleanIP).filter(Boolean))];
  if (typeof v === 'string') return [...new Set(v.split(/[\s,]+/).map(cleanIP).filter(Boolean))];
  return [];
};
const fmtRtt = v => {
  if (v == null || v === '') return '';
  const x = Number(v);
  if (!Number.isFinite(x) || x <= 0) return '';
  const r = Math.round(x * 10) / 10;
  return (r >= 1000 ? Math.round(r) : r.toFixed(1)) + ' ms';
};
const outcome = r => r.ok ? 'OK' + (fmtRtt(r.rtt_ms) ? ' · ' + fmtRtt(r.rtt_ms) : '') : 'failed';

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
  return poolPicker(opts, false);
}

const isPublicIP = ip => {
  const s = cleanIP(ip).toLowerCase();
  if (!s) return false;
  if (s.includes(':')) {
    if (s === '::1' || s === '::' || s.startsWith('fe80:') || s.startsWith('fc') || s.startsWith('fd') || s.startsWith('ff')) return false;
    return true;
  }
  const p = s.split('.').map(Number);
  if (p.length !== 4 || p.some(n => !Number.isInteger(n) || n < 0 || n > 255)) return false;
  if (p[0] === 10 || p[0] === 127 || p[0] === 0) return false;
  if (p[0] === 172 && p[1] >= 16 && p[1] <= 31) return false;
  if (p[0] === 192 && p[1] === 168) return false;
  if (p[0] === 169 && p[1] === 254) return false;
  if (p[0] === 100 && p[1] >= 64 && p[1] <= 127) return false;
  return true;
};

export function exitIPs(res) {
  const ips = Array.isArray(res?.ips) ? parseList(res.ips.map(x => x?.ip ?? x)).filter(isPublicIP) : [];
  return ips.length ? ips : parseList([res?.ip, res?.ip6]).filter(isPublicIP);
}

export function exitIPPicker(opts = {}) {
  return poolPicker({
    ips: exitIPs(opts).map(ip => ({ip})),
    src_ip: opts.peer_ip,
    src_pool: opts.peer_pool,
    src_pool_mode: opts.peer_pool_mode,
    label: 'Exit IP',
    help: 'Choose which IP addresses to connect to on the exit server.',
    optional: opts.optional,
    ipRoles: null,
    hidePeerInputs: true,
    onChange: opts.onChange
  }, true);
}

function poolPicker(opts, exit) {
  const roles = opts.ipRoles !== undefined ? opts.ipRoles : S.ov?.ip_roles;
  let ips = (opts.ips || []).map(x => ({
    ip: cleanIP(x.ip),
    iface: x.iface || '',
    family: x.family || (isV6(x.ip) ? 'ipv6' : 'ipv4')
  })).filter(x => x.ip);

  const initPool = parseList(opts.src_pool);
  const initMode = String(opts.src_pool_mode || '').toLowerCase();
  const initSrc = cleanIP(opts.src_ip || '');

  const isReverse = !!opts.isReverse;
  const hasReverseLeg = !!(opts.hasReverseLeg || opts.isReverse);
  const canSpread = !!opts.canSpread;

  let strategy = 'single';
  let lbMode = 'adaptive';
  let singleIP = initSrc;
  let pool = [];
  let spread = String(opts.src_pool_spread || '').toLowerCase() !== 'false';
  let peerV4 = isReverse ? '' : cleanIP(opts.peer_v4 || '');
  let peerV6 = isReverse ? '' : cleanIP(opts.peer_v6 || '');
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
  const warnBox = h('div', {hidden: true, css: {display: 'grid', gap: '6px'}});
  const peerBox = h('div', {hidden: true});
  const results = h('div.wt-sp-res', {hidden: true, role: 'status'});

  const metaOf = ip => ips.find(x => x.ip === ip) || {ip, iface: '', family: isV6(ip) ? 'ipv6' : 'ipv4'};

  function value() {
    if (exit) {
      const multi = strategy !== 'single' && pool.length >= 2;
      return {
        peer_ip: strategy === 'single' ? singleIP : multi ? '' : pool[0] || '',
        peer_pool: multi ? [...pool] : [],
        peer_pool_mode: multi ? (strategy === 'failover' ? 'active-backup' : lbMode) : ''
      };
    }
    if (strategy === 'single') {
      return {
        src_ip: singleIP,
        src_pool: [],
        src_pool_mode: '',
        src_pool_spread: '',
        peer_v4: '',
        peer_v6: ''
      };
    }
    const mode = strategy === 'failover' ? 'active-backup' : lbMode;
    const has4 = pool.some(ip => !isV6(ip));
    const has6 = pool.some(ip => isV6(ip));
    if (pool.length === 1) {
      return {
        src_ip: pool[0],
        src_pool: [],
        src_pool_mode: '',
        src_pool_spread: '',
        peer_v4: '',
        peer_v6: ''
      };
    }
    return {
      src_ip: '',
      src_pool: pool.length >= 2 ? [...pool] : [],
      src_pool_mode: pool.length >= 2 ? mode : '',
      src_pool_spread: (canSpread && strategy !== 'single' && pool.length >= 2 && !spread) ? 'false' : '',
      peer_v4: !isReverse && has4 ? peerV4 : '',
      peer_v6: !isReverse && has6 ? peerV6 : ''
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
      const r = await ask(exit ? (forPool ? 'Add custom Exit IP' : 'Exit IP') : forPool ? 'Add custom outbound IP' : 'Source IP', {
        text: exit ? 'Enter an IPv4 or IPv6 address on the exit server.' : forPool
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
    const warns = [];
    if (strategy !== 'single' && pool.length < 2) {
      warns.push(h('div.wt-sp-warn', {role: 'alert'},
        ico('warn'),
        h('span', null,
          'Select at least 2 ' + (exit ? 'Exit' : 'source') + ' IPs for failover / load balancing' +
          (pool.length === 1
            ? ' (saving with 1 IP falls back to Single IP mode).'
            : ' (saving with none falls back to Auto single IP).')
        )
      ));
    }
    const activeIPs = strategy === 'single' ? (singleIP ? [singleIP] : []) : pool;
    const userOnly = activeIPs.filter(ip => roleOf(ip, roles) === 'user');
    if (userOnly.length) {
      warns.push(h('div.wt-sp-warn', {role: 'note'},
        ico('warn'),
        h('span', null,
          (userOnly.length === 1 ? userOnly[0] + ' is' : userOnly.length + ' selected IPs are') +
          ' marked as User-only. Prefer Tunnel-role IPs for outbound tunnel traffic when available.'
        )
      ));
    }
    warnBox.hidden = !warns.length;
    warnBox.replaceChildren(...warns);
  }

  function renderPeers() {
    if (opts.hidePeerInputs || isReverse || strategy === 'single') {
      peerBox.hidden = true;
      peerBox.replaceChildren();
      return;
    }
    const has4 = pool.some(ip => !isV6(ip));
    const has6 = pool.some(ip => isV6(ip));
    if (!has6 && !peerV4) {
      peerBox.hidden = true;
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
    if (!fields.length) {
      peerBox.hidden = true;
      peerBox.replaceChildren();
      return;
    }
    peerBox.hidden = false;
    peerBox.replaceChildren(h('div.wt-sp-peers', null, ...fields));
  }

  function renderSingle() {
    const ddOpts = [['', exit ? 'Auto (primary)' : 'Auto (route picks)']];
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
    ddOpts.push(['\0', exit ? 'Custom IP…' : 'Other IP…']);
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
          h('button.wt-sp-ic', {type: 'button', css: {'min-width': '32px', 'min-height': '32px'}, disabled: idx === 0, 'aria-label': 'Move ' + ip + ' up', onclick: () => move(-1)}, '↑'),
          h('button.wt-sp-ic', {type: 'button', css: {'min-width': '32px', 'min-height': '32px'}, disabled: idx === pool.length - 1, 'aria-label': 'Move ' + ip + ' down', onclick: () => move(1)}, '↓'),
          h('button.wt-sp-ic.del', {type: 'button', css: {'min-width': '32px', 'min-height': '32px'}, 'aria-label': 'Remove ' + ip, onclick: remove}, '×')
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
      h('button.wt-sp-chip.add', {type: 'button', onclick: () => askCustomIP(true)}, exit ? '+ Add custom IP' : '+ Custom IP')
    );

    body.replaceChildren(h('div', {css: {display: 'grid', gap: '8px'}}, presets, list, addRow));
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
          r && h('span.wt-sp-meta.n', {css: {color: r.ok ? 'var(--greenT)' : 'var(--redT)'}}, r.ok ? (fmtRtt(r.rtt_ms) || 'OK') : 'fail')
        );
      }),
      h('button.wt-sp-chip.add', {type: 'button', onclick: () => askCustomIP(true)}, exit ? '+ Add custom IP' : '+ Custom IP')
    );

    body.replaceChildren(h('div', {css: {display: 'grid', gap: '8px'}}, sub, chips));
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
    const bar = h('div.wt-sp-bar', {role: 'group', 'aria-label': exit ? 'Exit IP strategy' : 'Outbound IP strategy'},
      stratBtn('single', 'Single IP'),
      stratBtn('failover', 'Priority Failover'),
      stratBtn('balance', 'Load Balance')
    );

    if (strategy === 'single') renderSingle();
    else if (strategy === 'failover') renderFailover();
    else renderBalance();

    renderPeers();
    renderWarn();
    const spreadRow = (canSpread && strategy !== 'single' && pool.length >= 2)
      ? h('label.wt-sp-sub.wt-sp-spread', {css: {cursor: 'pointer', 'justify-content': 'flex-start', 'align-items': 'flex-start', gap: '10px', padding: '9px 11px'}},
          h('input', {
            type: 'checkbox',
            checked: spread,
            css: {'margin-top': '2px', 'accent-color': 'var(--green)', width: '15px', height: '15px', flex: 'none'},
            onchange: e => { spread = !!e.target.checked; emit(); }
          }),
          h('span', {css: {display: 'grid', gap: '2px'}},
            h('b', {css: {'font-size': '12.5px', 'font-weight': '500', color: 'var(--fg)'}}, 'Spread primary IP across carriers (Recommended)'),
            h('span.wt-sp-sub-desc', null, 'Each carrier starts on a different IP and keeps the rest as automatic backups.')
          )
        )
      : null;
    const revNote = (isReverse || hasReverseLeg)
      ? h('p.wt-sp-note', null, 'For reverse legs, this ordered IP list is automatically synced to the exit server.')
      : null;
    root.replaceChildren(head, bar, body, ...(spreadRow ? [spreadRow] : []), ...(revNote ? [revNote] : []), peerBox, warnBox, results);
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
 *  - Default: "Auto (User IPs)" when server IP roles exist, or "All interfaces".
 *  - Toggleable IP chips clearly separated from outbound tunnel IPs.
 */
export function bindIPPicker(opts = {}) {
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
  const defaultLabel = rolesActive ? 'Auto (User IPs)' : 'All interfaces';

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
        : 'Listening on all interfaces. Click specific IPs below to restrict where users connect.')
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
