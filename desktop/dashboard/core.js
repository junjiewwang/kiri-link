// One state object, one set of rendering helpers. Views are pure functions of
// `ui` that return HTML strings; nothing else writes to the DOM.
export const ui = {
  tab: 'routes',
  status: null,
  config: null,
  containers: null,
  // Candidate networks, merged by the daemon (/api/subnets).
  subnets: null,
  dns: null,
  vm: null,
  vmHealth: null,
  dataplane: null,
  reconcile: null,
  discover: null,
  raw: null,
  rawOpen: false,
  forms: {},
  search: '',
  fixResult: '',
  error: '',
  loading: true,
  // Local combobox UI state: never part of a region key, so a poll cannot
  // close the list or drop what is being typed.
  combo: { open: null, query: {}, active: {} },
  // Local drawer state: never part of a region key, so a poll cannot close it.
  diagOpen: false,
  diagUserSet: false,
  prevNorm: '',
  lastToast: { message: '', at: 0 },
  // In-memory samples of the cumulative counters, for rates and the sparkline.
  // Reloading the page starts over; there is no backend history.
  history: [],
};

export const HISTORY_LIMIT = 40;

export function esc(value) {
  return String(value ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;')
    .replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

// setHTML only touches the DOM when the markup really changed, so a poll does
// not clear a search box or a half-typed form. Every view escapes data through
// esc() before it reaches innerHTML; only literal markup from the views is HTML.
export function setHTML(el, html) {
  if (el.dataset.html === html) return false;
  el.dataset.html = html;
  el.innerHTML = html;
  return true;
}

export function table(headers, rows, cls = '') {
  const head = headers.map(h => `<th>${esc(h)}</th>`).join('');
  return `<table${cls ? ` class="${esc(cls)}"` : ''}><thead><tr>${head}</tr></thead><tbody>${rows.join('')}</tbody></table>`;
}

export function badge(status, label) {
  return `<span class="badge ${esc(status)}">${esc(label || status)}</span>`;
}

export function dash(value) {
  return value === undefined || value === null || value === ''
    ? '<span class="dash">—</span>' : esc(value);
}

export function emptyState(text, hint) {
  return `<div class="empty">${esc(text)}${hint ? `<div class="hint">${esc(hint)}</div>` : ''}</div>`;
}

// fmt keeps large cumulative counters legible without changing their meaning.
export function fmt(n) {
  const v = Number(n);
  if (!Number.isFinite(v)) return '—';
  if (v >= 1e6) return `${(v / 1e6).toFixed(1)}M`;
  if (v >= 1e4) return `${(v / 1e3).toFixed(1)}k`;
  return v.toLocaleString('en-US');
}

// rates are per second between the last two polls of a cumulative counter.
export function rate(key) {
  const h = ui.history;
  if (h.length < 2) return null;
  const a = h[h.length - 2], b = h[h.length - 1];
  if (a.epoch !== b.epoch) return null; // counters restarted: no meaningful difference
  const dt = (b.t - a.t) / 1000;
  if (dt <= 0) return null;
  return Math.max(0, (Number(b[key] || 0) - Number(a[key] || 0)) / dt);
}

const RATE_UNITS = ['B/s', 'kB/s', 'MB/s', 'GB/s'];

// fmtRate renders bytes/s in decimal (10^3) units. Keeping the previous unit
// across the 1000 boundary stops a hovering value from flickering.
export function fmtRate(bps, prevUnit) {
  if (bps === null || bps === undefined || !Number.isFinite(bps)) return { text: '—', unit: null };
  if (bps === 0) return { text: '0 B/s', unit: 'B/s' };
  let idx = 0;
  while (idx < RATE_UNITS.length - 1 && bps >= Math.pow(1000, idx + 1)) idx++;
  const prev = RATE_UNITS.indexOf(prevUnit);
  if (prev > 0 && idx === prev - 1 && bps >= 0.95 * Math.pow(1000, prev)) idx = prev;
  const value = bps / Math.pow(1000, idx);
  const digits = value >= 100 ? 0 : (value >= 10 ? 1 : 2);
  return { text: `${value.toFixed(digits)} ${RATE_UNITS[idx]}`, unit: RATE_UNITS[idx] };
}

// fmtDuration renders a 15s-grid offset in the smallest exact units: seconds
// below a minute, then minutes with the leftover seconds (zero omitted).
export function fmtDuration(sec) {
  const n = Number(sec);
  const s = Number.isFinite(n) ? Math.max(0, Math.trunc(n)) : 0;
  const m = Math.floor(s / 60);
  const rest = s % 60;
  if (!m) return `${rest}s`;
  return rest ? `${m}m${rest}s` : `${m}m`;
}

// pointsOf is the derived coordinates of one rate series, shared by the
// markup renderer and patchLive so no SVG parsing is needed.
export function pointsOf(values, width = 160, height = 42, ceiling) {
  const pts = values.filter(v => Number.isFinite(v));
  if (pts.length < 2) return '';
  const max = ceiling === undefined ? Math.max(1, ...pts) : Math.max(1, ceiling);
  const step = width / (pts.length - 1);
  return pts.map((v, i) => `${(i * step).toFixed(1)},${(height - 2 - (v / max) * (height - 6)).toFixed(1)}`).join(' ');
}

// A shared ceiling lets several lines be drawn on one comparable Y axis.
// sparkline draws one rate series. key names the live coordinate slot, so many
// sparklines can be patched independently from one values object.
export function sparkline(values, width = 160, height = 42, key = '') {
  return `<svg class="spark" viewBox="0 0 ${width} ${height}" preserveAspectRatio="none" aria-hidden="true">` +
    `<line x1="0" y1="${height - 1}" x2="${width}" y2="${height - 1}"/>` +
    `<polyline data-live-points="${esc(key)}" points="${pointsOf(values, width, height)}"/></svg>`;
}

// stable is a key-sorted serialization, so two identical responses compare
// equal regardless of the order their fields arrived in.
export function stable(v) {
  if (v === null || typeof v !== 'object') return JSON.stringify(v);
  if (Array.isArray(v)) return '[' + v.map(stable).join(',') + ']';
  return '{' + Object.keys(v).sort().map(k => JSON.stringify(k) + ':' + stable(v[k])).join(',') + '}';
}

// clock fields change on every poll without meaning anything changed.
const VOLATILE = new Set(['time', 'timestamp', 'last_check', 'generated_at']);
function stripVolatile(v) {
  if (v === null || typeof v !== 'object') return v;
  if (Array.isArray(v)) return v.map(stripVolatile);
  const out = {};
  for (const k of Object.keys(v)) if (!VOLATILE.has(k)) out[k] = stripVolatile(v[k]);
  return out;
}

export function normalized(data) { return stable(stripVolatile(data)); }

// patchLive is the "no perceptible refresh" path: it writes only changed text
// nodes, aria labels and chart points, never innerHTML, so no animation replays
// and no focus, caret or scroll position is lost.
export function patchLive(values, root = document) {
  root.querySelectorAll('[data-live]').forEach(el => {
    const v = values[el.dataset.live];
    if (v === undefined) return;
    const s = String(v);
    if (el.textContent !== s) el.textContent = s;
  });
  root.querySelectorAll('[data-live-points]').forEach(el => {
    const pts = values.sparkPoints?.[el.dataset.livePoints];
    if (pts !== undefined && el.getAttribute('points') !== pts) el.setAttribute('points', pts);
  });
  root.querySelectorAll('[data-live-aria]').forEach(el => {
    const v = values[el.dataset.liveAria];
    if (v !== undefined && el.getAttribute('aria-label') !== String(v)) el.setAttribute('aria-label', String(v));
  });
}

// CIDR helpers shared by the views (topology/options) and app.js (form checks).
export function ipInPrefix(ip, cidr) {
  const parts = String(ip || '').split('.');
  const [base, bits] = String(cidr || '').split('/');
  const net = base.split('.');
  if (parts.length !== 4 || net.length !== 4) return false;
  const asInt = a => a.reduce((acc, v) => ((acc << 8) | (Number(v) & 255)) >>> 0, 0);
  const n = Number(bits);
  if (!Number.isInteger(n) || n < 0 || n > 32) return false;
  const mask = n === 0 ? 0 : (0xffffffff << (32 - n)) >>> 0;
  return (asInt(parts) & mask) === (asInt(net) & mask);
}

export function canonicalCIDR(raw) {
  const [base, bits] = String(raw || '').trim().split('/');
  const parts = base.split('.'), n = Number(bits);
  if (parts.length !== 4 || !Number.isInteger(n) || n < 0 || n > 32) return '';
  const ip = parts.reduce((acc, v) => ((acc << 8) | (Number(v) & 255)) >>> 0, 0);
  const mask = n === 0 ? 0 : (0xffffffff << (32 - n)) >>> 0;
  const net = (ip & mask) >>> 0;
  return `${(net >>> 24) & 255}.${(net >>> 16) & 255}.${(net >>> 8) & 255}.${net & 255}/${n}`;
}

export function overlaps(a, b) {
  if (!a || !b) return false;
  return a === b || ipInPrefix(a.split('/')[0], b) || ipInPrefix(b.split('/')[0], a);
}

export function toast(message, type = '') {
  const el = document.getElementById('toast');
  el.textContent = message;
  el.className = `toast show ${type}`;
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => { el.className = 'toast'; }, 3000);
}
