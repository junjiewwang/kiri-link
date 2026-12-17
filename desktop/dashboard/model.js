// Derived state. Every view reads the same selectors, so a figure has one
// definition and one meaning; nothing here writes to the DOM.
import { ui, fmt, rate, pointsOf, fmtRate, ipInPrefix, canonicalCIDR } from './core.js';

export const statusLabels = {
  ok: 'OK', missing: 'MISSING', conflict: 'CONFLICT', wrong_gw: 'WRONG GW', extra: 'EXTRA',
};
export const containerResolvable = 'resolvable';
export const containerHostNetwork = 'host-network-no-address';
export const containerOutsideOfRouting = 'not-in-routed-network';

// What the kernel does with a network pair's traffic, as the gateway saw it.
export const PAIR_STATES = {
  untested: ['未检验', 'muted'],
  dropped: ['内核丢弃 · 网关应答', 'ok'],
  forwarded: ['内核自己转发 · 网关不介入', 'warn'],
  rejected: ['内核拒绝 · 网关无效', 'error'],
};
export const SHORT_STATE = { dropped: '已应答', forwarded: '内核转发', rejected: '内核拒绝', untested: '未检验' };

// consistency joins three views of the same CIDR list: Mac config, Mac kernel
// routes (/api/status), and the VM's effective netstack prefixes.
export function consistency() {
  const conf = (ui.config?.routes || []).map(r => String(r.network).trim()).filter(Boolean);
  const prefixes = (ui.dataplane?.destinations || []).map(p => String(p).trim()).filter(Boolean);
  const sys = new Map((ui.status?.routes?.routes || []).map(r => [String(r.network), r.status]));
  const confSet = new Set(conf), prefSet = new Set(prefixes);
  return {
    conf, prefixes, sys,
    missing: conf.filter(c => !prefSet.has(c)),
    extra: prefixes.filter(p => !confSet.has(p)),
    sysBad: conf.filter(c => sys.has(c) && sys.get(c) !== 'ok'),
    sysOk: conf.filter(c => sys.get(c) === 'ok').length,
    aligned: conf.length === prefixes.length && conf.every(c => prefSet.has(c)),
  };
}

// subnetOptions are merged by the daemon (/api/subnets): the dashboard page
// and the MCP tools read the same list, with the same source for each network.
export function subnetOptions() { return ui.subnets?.options || []; }

// containerNetworks gives a container's routed networks from its IPv4
// addresses: the listing has no network names, so each address is matched to
// the longest prefix that contains it. A container on several networks gets
// several entries; the status badge and the roster groups read the same one.
export function containerNetworks(container, prefixes = consistency().prefixes) {
  const addresses = container?.addresses || [];
  const bits = cidr => Number(String(cidr).split('/')[1]);
  const best = new Map();
  for (const prefix of prefixes) {
    const width = bits(prefix);
    if (!Number.isInteger(width) || width < 0 || width > 32) continue;
    for (const ip of addresses) {
      if (ipInPrefix(ip, prefix) && (!best.has(ip) || width > bits(best.get(ip)))) {
        best.set(ip, prefix);
      }
    }
  }
  return [...new Set(best.values())];
}

// containerPrimaryNetwork is the routed network of the address the VM picked
// for DNS (containerView.Address, addressFor). It is the one place a container
// belongs in the roster; the others are only noted on its row.
export function containerPrimaryNetwork(container, prefixes = consistency().prefixes) {
  const address = container?.address || (container?.addresses || [])[0];
  if (!address) return '';
  return containerNetworks({ addresses: [address] }, prefixes)[0] || '';
}

// containerGroups groups the containers that survived the search: by their
// primary routed prefix in the VM's order, then the unmatched and host-network
// ones. A container appears exactly once; the other networks it is on are
// carried on its row as otherNetworks. Empty groups are left out.
export function containerGroups(containers, prefixes = consistency().prefixes) {
  const bridgeOf = new Map((ui.dataplane?.gateway?.bridges || [])
    .map(b => [canonicalCIDR(b.address), b.name]));
  const groups = new Map(prefixes.map(p => [p, []]));
  const unmatched = [], host = [];
  for (const c of containers) {
    const primary = containerPrimaryNetwork(c, prefixes);
    const others = containerNetworks(c, prefixes).filter(n => n !== primary);
    const item = others.length ? { ...c, otherNetworks: others } : c;
    if (!primary) {
      ((c.addresses || []).length ? unmatched : host).push(item);
      continue;
    }
    if (!groups.has(primary)) groups.set(primary, []);
    groups.get(primary).push(item);
  }
  const named = [...groups].filter(([, cs]) => cs.length)
    .map(([cidr, cs]) => ({ key: cidr, label: cidr, bridge: bridgeOf.get(cidr) || '', containers: cs }));
  if (unmatched.length) named.push({ key: 'unmatched', label: '未匹配网段', bridge: '', containers: unmatched });
  if (host.length) named.push({ key: 'host', label: 'host 网络 / 无地址', bridge: '', containers: host });
  return named;
}

function activeSessions(stats) {
  return {
    tcp: Math.max(0, (stats.tcp_sessions || 0) - (stats.tcp_closed || 0)),
    udp: Math.max(0, (stats.udp_sessions || 0) - (stats.udp_closed || 0)),
  };
}

// rateSeries differentiates any cumulative counter in the sample history.
export function rateSeries(pick) {
  return ui.history.map((h, i) => {
    if (i === 0) return 0;
    const prev = ui.history[i - 1];
    if (h.epoch !== prev.epoch) return 0;
    const dt = (h.t - prev.t) / 1000;
    return dt > 0 ? Math.max(0, (pick(h) - pick(prev)) / dt) : 0;
  });
}
export function sampleRates() { return rateSeries(h => h.in_bytes || 0); }
export function outRates() { return rateSeries(h => h.out_bytes || 0); }

// One network's in/out series; the table stacks them on one shared Y scale.
export function trafficInSeries(net) {
  return rateSeries(h => h.traffic?.[net]?.in || 0);
}
export function trafficOutSeries(net) {
  return rateSeries(h => h.traffic?.[net]?.out || 0);
}
export function trafficCeiling(net) {
  return sharedCeiling([trafficInSeries(net), trafficOutSeries(net)]);
}

// A configured iptables pair is bidirectional in the UI, so its key sorts the
// two networks; the VM samples each direction separately under "from->to".
export function pairKey(a, b) { return [a, b].sort().join('|'); }
export function pairKeys() {
  return (ui.config?.iptables || []).filter(p => p.action !== 'disconnect')
    .map(p => pairKey(p.subnet_a, p.subnet_b));
}
function pairBytes(h, key) {
  const [a, b] = key.split('|');
  const p = h.pairs || {};
  const x = p[`${a}->${b}`] || {}, y = p[`${b}->${a}`] || {};
  return (x.in || 0) + (x.out || 0) + (y.in || 0) + (y.out || 0);
}
export function pairSeries(key) { return rateSeries(h => pairBytes(h, key)); }

// A→B requests arrive at bridge A's netstack (that key's in), while A→B
// replies leave bridge B's netstack (the reverse key's out). Splitting this
// way keeps forward + reverse exactly equal to the combined pairSeries.
function pairDirectionBytes(h, key, forward) {
  const [a, b] = key.split('|');
  const p = h.pairs || {};
  const ab = p[`${a}->${b}`] || {}, ba = p[`${b}->${a}`] || {};
  return forward ? (ab.in || 0) + (ba.out || 0) : (ba.in || 0) + (ab.out || 0);
}
export function pairForwardSeries(key) { return rateSeries(h => pairDirectionBytes(h, key, true)); }
export function pairReverseSeries(key) { return rateSeries(h => pairDirectionBytes(h, key, false)); }
export function pairCeiling(key) {
  return sharedCeiling([pairForwardSeries(key), pairReverseSeries(key)]);
}

// chartSeries is the one place a sparkline key becomes its series, labels and
// time axis. The chart tooltip and the tiny charts read the same definition.
export function chartSeries(key) {
  const times = ui.history.map(h => h.t);
  if (key === 'global.in' || key === 'global.out') {
    return { title: '入站 / 出站', times, note: '15 秒平均 · 自动单位 · 累计差值算速率',
      lines: [{ label: 'IN', series: sampleRates(), cls: 'in' },
        { label: 'OUT', series: outRates(), cls: 'out' }] };
  }
  const prefix = 'traffic.';
  if (key.startsWith(prefix)) {
    const net = key.slice(prefix.length).replace(/\.(in|out)$/, '');
    return { title: `宿主机 ↔ ${net}`, times,
      note: '15 秒平均 · 自动单位 · IN/OUT 共用 Y 轴 · 不含子网间/内核转发流量',
      lines: [{ label: 'IN', series: trafficInSeries(net), cls: 'in' },
        { label: 'OUT', series: trafficOutSeries(net), cls: 'out' }] };
  }
  const pair = 'pair.';
  if (key.startsWith(pair)) {
    const k = key.slice(pair.length).replace(/\.(fwd|rev)$/, '');
    const [a, b] = k.split('|');
    return { title: `${a} ↔ ${b}`, times,
      note: '15 秒平均 · 自动单位 · A→B / B→A 共用 Y 轴 · 经网关转发的子网间流量',
      lines: [{ label: `${a} → ${b}`, series: pairForwardSeries(k), cls: 'in' },
        { label: `${b} → ${a}`, series: pairReverseSeries(k), cls: 'out' }] };
  }
  return null;
}

// One Y scale for lines drawn together: the signal band's stacked sparklines
// and the chart tooltip must agree on the same ceiling.
export function sharedCeiling(series) {
  return Math.max(1, ...series.flatMap(s => s.filter(Number.isFinite)));
}

// Formatting keeps the last unit per figure so unit changes do not flicker.
const rateUnits = {};
function formatted(bps, key) {
  const r = fmtRate(bps, rateUnits[key]);
  rateUnits[key] = r.unit;
  return r.text;
}

// trafficRates derives each allowed network's in/out byte rates from the last
// two samples. Directions keep their own hysteresis unit slot in formatted().
export function trafficRates() {
  const h = ui.history;
  if (h.length < 2) return {};
  const a = h[h.length - 2], b = h[h.length - 1];
  const dt = (b.t - a.t) / 1000;
  if (dt <= 0) return {};
  const out = {};
  for (const t of ui.dataplane?.traffic || []) {
    const cur = b.traffic?.[t.network], prev = a.traffic?.[t.network];
    const epochReset = a.epoch !== b.epoch;
    const diff = key => !epochReset && cur && prev ? Math.max(0, (cur[key] || 0) - (prev[key] || 0)) : 0;
    out[t.network] = {
      in: formatted(diff('in') / dt, `traffic.${t.network}.in`),
      out: formatted(diff('out') / dt, `traffic.${t.network}.out`),
    };
  }
  return out;
}

// pairRates differentiates the last two samples of every configured pair,
// summing both directions and the in/out counters like trafficRates does.
export function pairRates() {
  const h = ui.history;
  if (h.length < 2) return {};
  const a = h[h.length - 2], b = h[h.length - 1];
  const dt = (b.t - a.t) / 1000;
  if (dt <= 0) return {};
  const out = {};
  for (const key of pairKeys()) {
    const bytes = a.epoch !== b.epoch ? 0 : Math.max(0, pairBytes(b, key) - pairBytes(a, key));
    out[key] = formatted(bytes / dt, key);
  }
  return out;
}

// liveValues is the only source of the values patchLive writes. It is computed
// once per render; patchLive is scoped to one region at a time.
export function liveValues() {
  const c = ui.status?.connector || {};
  const dp = ui.dataplane || {};
  const s = dp.stats || {};
  const rec = ui.reconcile || {};
  const dns = ui.dns || {};
  const active = activeSessions(s);
  const inRate = rate('in_bytes'), outRate = rate('out_bytes');
  const cons = consistency();
  const ins = sampleRates(), outs = outRates();
  const bandCeiling = sharedCeiling([ins, outs]);
  return {
    'dp.name': dp.dataplane || 'unknown',
    'dp.mode': ui.vmHealth?.mode || '--',
    'dp.tunnel': `${c.local_ip || '--'} ↔ ${c.peer_ip || '--'} · UDP :${c.udp_port || '--'}`,
    'dp.health': `${ui.vm?.vm_reachable ? 'VM 在线' : 'VM 离线'} · ${c.tun_interface || '--'} · ${ui.vmHealth?.version || ''}`,
    'tcp.active': active.tcp,
    'tcp.cum': `累计 ${fmt(s.tcp_sessions)} / 关闭 ${fmt(s.tcp_closed)}`,
    'udp.active': active.udp,
    'udp.cum': `累计 ${fmt(s.udp_sessions)} / 关闭 ${fmt(s.udp_closed)}`,
    'rate.in': formatted(inRate, 'rate.in'),
    'rate.out': formatted(outRate, 'rate.out'),
    'flow.in': fmt(s.in), 'flow.dropped': fmt(s.dropped), 'flow.denied': fmt(s.denied),
    'flow.echo': fmt(s.echo_relayed), 'flow.dial': fmt(s.dial_errors), 'flow.out': fmt(s.out),
    'cap.dataplane': dp.dataplane || 'unknown',
    'cap.version': `${ui.vmHealth?.mode || '--'} / ${ui.vmHealth?.version || '--'}`,
    'cap.echo': dp.echo_relay_off ? `ping 中继关闭：${dp.echo_relay_off}` : (dp.echo_socket ? `ICMP 套接字 ${dp.echo_socket}` : '无 echo 信息'),
    'cap.dns': dns.enabled ? (dns.listening ? `运行中 .${dns.suffix}` : (dns.start_error || '未运行')) : '未启用',
    'cap.vm': ui.vm?.vm_reachable ? '可达' : '不可达',
    'cap.time': dp.time || '--',
    'policy.count': `${cons.prefixes.length} 个前缀`,
    'policy.state': cons.aligned ? '与配置一致' : `待收敛：VM 缺少 ${cons.missing.length}，VM 多出 ${cons.extra.length}`,
    'policy.reconcile': `最近收敛 ${rec.last_reconcile || '--'}${rec.last_error ? ` · 错误 ${rec.last_error}` : ''}`,
    'route.summary': `配置 ${cons.conf.length} · VM 生效 ${cons.prefixes.length} · 系统路由 ${cons.sysOk}/${cons.conf.length} 正常`,
    'health.dp': dp.dataplane || 'unknown',
    'health.vm': ui.vm?.vm_reachable ? 'VM 在线' : 'VM 离线',
    'health.pending': cons.aligned ? '策略已收敛' : `待收敛 ${cons.missing.length + cons.extra.length}`,
    bandCeiling,
    sparkPoints: {
      'global.in': pointsOf(ins, 160, 42, bandCeiling),
      'global.out': pointsOf(outs, 160, 42, bandCeiling),
      ...Object.fromEntries((dp.traffic || []).flatMap(t => {
        const net = t.network, ceiling = trafficCeiling(net);
        return [[`traffic.${net}.in`, pointsOf(trafficInSeries(net), 56, 24, ceiling)],
          [`traffic.${net}.out`, pointsOf(trafficOutSeries(net), 56, 24, ceiling)]];
      })),
      ...Object.fromEntries(pairKeys().flatMap(k => {
        const ceiling = pairCeiling(k);
        return [[`pair.${k}.fwd`, pointsOf(pairForwardSeries(k), 56, 24, ceiling)],
          [`pair.${k}.rev`, pointsOf(pairReverseSeries(k), 56, 24, ceiling)]];
      })),
    },
    ...Object.fromEntries(Object.entries(trafficRates()).flatMap(([net, r]) => [
      [`traffic.${net}.rate.in`, `↓ ${r.in}`],
      [`traffic.${net}.rate.out`, `↑ ${r.out}`],
      [`traffic.${net}.tip`, `当前 IN ${r.in} · OUT ${r.out} · 近 1 小时峰值 IN ${fmtRate(Math.max(0, ...trafficInSeries(net))).text} · OUT ${fmtRate(Math.max(0, ...trafficOutSeries(net))).text}`],
    ])),
    ...Object.fromEntries(Object.entries(pairRates()).flatMap(([k, text]) => [
      [`pair.${k}.rate`, text],
      [`pair.${k}.tip`, `当前 ${text} · 近 1 小时峰值 ${fmtRate(Math.max(0, ...pairSeries(k))).text}`],
    ])),
  };
}
