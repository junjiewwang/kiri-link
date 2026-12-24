// Packet capture view. It polls faster than the 15s dashboard refresh and owns
// its own ring cursor, so switching tabs or observation points never replays
// the whole buffer. Host and VM expose the same JSON and pcap shapes.
import { esc, setHTML } from './core.js';
import { api } from './api.js';

const REFRESH_MS = 2000;
const SETTLE_TRIES = 20;
const MAX_ROWS = 500;
const QUICK = [
  ['capSrc', v => `src host ${v}`],
  ['capSrcPort', v => `src port ${v}`],
  ['capDst', v => `dst host ${v}`],
  ['capDstPort', v => `dst port ${v}`],
];
let timer = null;
let since = 0;
let packets = [];
let paused = false;
let filter = '';
let showAPI = false;
let session = { feature: false, running: false, target: 'both', filter: '' };
let wanted = null; // the start/stop state a click asked for, until a poll shows it
let error = '';
let source = 'host';

function exportPath() {
  return source === 'vm' ? '/api/vm/capture/export' : '/api/capture/export';
}

// Events carry UTC RFC 3339 timestamps; the table shows the viewer's clock.
function localTime(stamp) {
  const date = new Date(stamp);
  if (Number.isNaN(date.getTime())) return esc(stamp || '');
  const pad = (n, width) => String(n).padStart(width, '0');
  return `${pad(date.getHours(), 2)}:${pad(date.getMinutes(), 2)}:` +
    `${pad(date.getSeconds(), 2)}.${pad(date.getMilliseconds(), 3)}`;
}

function rowOf(p) {
  const endpoints = p.src_port
    ? `${esc(p.src)}:${esc(p.src_port)} → ${esc(p.dst)}:${esc(p.dst_port)}`
    : `${esc(p.src)} → ${esc(p.dst)}`;
  return `<tr><td>${esc(p.seq)}</td><td>${localTime(p.time)}</td>` +
    `<td>${esc(p.direction)}</td><td>${esc(p.protocol)}</td><td>${endpoints}</td>` +
    `<td>${esc(p.length)}</td></tr>`;
}

// The connector's own requests to the VM's API cross the tunnel and are
// captured like anything else: they are the observer's traffic, hidden here
// unless asked for (the pcap export always keeps them).
function keptPackets() {
  return showAPI ? packets : packets.filter(p => !p.api);
}

function outsideScope() {
  return session.running && session.target !== 'both' && session.target !== source;
}

function stateText() {
  if (error) return error;
  if (wanted !== null) return '正在生效…';
  if (outsideScope()) return `当前范围不含该观测点（接口：${session.target === 'host' ? '宿主 TUN' : 'VM netstack'}）`;
  if (!session.running) return '未开始 · 设置范围后点开始抓包';
  const hidden = packets.length - keptPackets().length;
  return (paused ? '已暂停' : `已开始 · ${keptPackets().length} 条`)
    + (hidden ? `，已隐藏连接器自身接口流量 ${hidden} 个` : '');
}

function draw() {
  const state = document.getElementById('captureState');
  if (state) state.textContent = stateText();
  const run = document.getElementById('captureRun');
  if (run) {
    const settling = wanted !== null;
    run.textContent = settling ? '正在生效…' : session.running ? '停止抓包' : '开始抓包';
    run.disabled = settling;
  }
  document.querySelectorAll('[data-cap-scope]').forEach(el => {
    el.disabled = session.running || wanted !== null;
  });
  const rows = document.getElementById('captureRows');
  if (!rows) return;
  const needle = filter.toLowerCase();
  const kept = keptPackets();
  const shown = kept.filter(p => !needle || [p.direction, p.protocol, p.src, p.dst,
    String(p.src_port || ''), String(p.dst_port || '')].some(v => String(v).toLowerCase().includes(needle)));
  const onlyOwn = kept.length === 0 && packets.length > 0;
  const empty = error || (wanted !== null ? '正在生效…'
    : onlyOwn ? '目前只有连接器自身接口的流量：勾选「显示连接器自身接口流量」可查看'
    : session.running ? (paused ? '已暂停' : '等待包头事件…') : '抓包未开始');
  const html = shown.length
    ? shown.slice(-MAX_ROWS).reverse().map(rowOf).join('')
    : `<tr><td colspan="6" class="empty">${esc(empty)}</td></tr>`;
  setHTML(rows, html);
}

// refresh reads the session and what came since the ring cursor. A paused view
// skips the periodic calls; a view waiting for its switch still asks.
async function refresh() {
  try {
    const [state, data] = await Promise.all([
      api.captureState(),
      source === 'vm' ? api.vmCapture(since, 2000) : api.capture(since, 2000),
    ]);
    error = '';
    const wasRunning = session.running;
    session = state;
    if (wanted !== null && session.running === wanted) wanted = null;
    if (!wasRunning && session.running) packets = []; // a new capture starts empty
    if (data.latest < since) packets = []; // service restarted: the ring is new
    since = data.latest || 0;
    const fresh = data.packets || [];
    if (fresh.length) packets = packets.concat(fresh).slice(-MAX_ROWS);
    draw();
    return true;
  } catch (_) {
    error = source === 'vm'
      ? 'VM 抓包不可达：需要新版本 kiri-link-vm 镜像'
      : '宿主抓包接口不可达：请确认 kiri-link 服务在运行';
    draw();
    return false;
  }
}

function poll() {
  if (paused && wanted === null) return;
  return refresh();
}

// Quick fields are compiled into one tcpdump-like expression; the expression
// itself stays editable for anything the quick fields cannot express.
function expressionFromQuick(el) {
  const terms = [];
  for (const [id, term] of QUICK) {
    const value = (el.querySelector('#' + id)?.value || '').trim();
    if (value) terms.push(term(value));
  }
  const expr = el.querySelector('#capExpr');
  if (expr) expr.value = terms.join(' and ');
}

function scopeOf(el) {
  const num = id => {
    const raw = (el.querySelector(id)?.value || '').trim();
    const n = Number(raw);
    return raw === '' || !Number.isInteger(n) ? 0 : n;
  };
  return {
    target: el.querySelector('#capTarget')?.value || 'both',
    filter: (el.querySelector('#capExpr')?.value || '').trim(),
    snaplen: num('#capSnaplen'),
    limit: num('#capLimit'),
  };
}

// Start/stop is session-scoped: it writes a runtime state, not the config
// line. The view waits for a poll to show it rather than assume it.
async function runSwitch(el) {
  if (wanted !== null) return;
  const { target, filter: expr, snaplen, limit } = scopeOf(el);
  const next = !session.running;
  wanted = next;
  error = '';
  draw();
  try {
    const answer = await api.captureState({ running: next, target, filter: expr, snaplen, limit });
    if (answer.ok === false) {
      error = answer.message || '开关写入失败';
      wanted = null;
      draw();
      return;
    }
  } catch (_) {
    error = '开关写入失败：请确认 kiri-link 服务在运行';
    wanted = null;
    draw();
    return;
  }
  if (next) {
    source = target === 'vm' ? 'vm' : 'host';
    const select = el.querySelector('#captureSource');
    if (select) select.value = source;
    const link = el.querySelector('#captureExport');
    if (link) link.href = exportPath();
    since = 0;
    packets = [];
  }
  for (let tries = 0; tries < SETTLE_TRIES && wanted !== null; tries++) {
    await new Promise(resolve => setTimeout(resolve, 500));
    if (!(await refresh())) break;
  }
  if (wanted !== null) {
    error = '开关尚未生效：请检查服务与配置';
    wanted = null;
    draw();
  }
}

function resetView() {
  since = 0;
  packets = [];
  error = '';
  draw();
  poll();
}

export function mountCapture(el) {
  unmountCapture();
  const target = el.querySelector('#capTarget');
  const expr = el.querySelector('#capExpr');
  [target, ...QUICK.map(([id]) => el.querySelector('#' + id)), expr,
    el.querySelector('#capSnaplen'), el.querySelector('#capLimit')].forEach(node => {
    if (node) node.setAttribute('data-cap-scope', '');
  });
  QUICK.forEach(([id]) => {
    el.querySelector('#' + id)?.addEventListener('input', () => expressionFromQuick(el));
  });
  const run = el.querySelector('#captureRun');
  if (run) run.addEventListener('click', () => runSwitch(el));
  const select = el.querySelector('#captureSource');
  if (select) {
    select.value = source;
    select.addEventListener('change', () => {
      source = select.value === 'vm' ? 'vm' : 'host';
      const link = el.querySelector('#captureExport');
      if (link) link.href = exportPath();
      resetView();
    });
  }
  const link = el.querySelector('#captureExport');
  if (link) link.href = exportPath();
  const own = el.querySelector('#captureOwn');
  if (own) {
    own.checked = showAPI;
    own.addEventListener('change', () => { showAPI = own.checked; draw(); });
  }
  const input = el.querySelector('#captureFilter');
  const pause = el.querySelector('#capturePause');
  if (input) {
    input.value = filter;
    input.addEventListener('input', () => { filter = input.value.trim(); draw(); });
  }
  if (pause) {
    pause.textContent = paused ? '继续' : '暂停';
    pause.setAttribute('aria-pressed', String(paused));
    pause.addEventListener('click', () => {
      paused = !paused;
      pause.textContent = paused ? '继续' : '暂停';
      pause.setAttribute('aria-pressed', String(paused));
      if (paused) draw(); else poll();
    });
  }
  api.captureState().then(state => {
    session = state;
    if (target) target.value = state.target || 'both';
    if (expr) expr.value = state.filter || '';
    const snap = el.querySelector('#capSnaplen');
    const limit = el.querySelector('#capLimit');
    if (snap) snap.value = state.snaplen || '';
    if (limit) limit.value = state.limit || '';
    if (state.target === 'vm') source = 'vm';
    if (select) select.value = source;
    if (link) link.href = exportPath();
    draw();
  }).catch(() => {});
  draw();
  poll();
  timer = setInterval(poll, REFRESH_MS);
}

export function unmountCapture() {
  if (timer) clearInterval(timer);
  timer = null;
}
