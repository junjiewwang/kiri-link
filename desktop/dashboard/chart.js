// The sparklines stay decorative; this module owns the only interactive chart:
// a hoverable zoomed view with axes, ticks and a value under the cursor.
// Events are delegated once, because patchLive never rebuilds the sparklines.
import { esc, fmtRate, pointsOf } from './core.js';
import { chartSeries } from './model.js';

const H = 100, MIN_W = 280;
const PAD = { left: 40, right: 8, top: 8, bottom: 18 };
const IH = H - PAD.top - PAD.bottom;
// A true zoom shows fewer samples, not just more pixels: 48 * 15s = 12 minutes.
const ZOOM_POINTS = 48;
const clamp = (lo, hi, v) => Math.max(lo, Math.min(hi, v));

let tip = null;
let current = null;
let anchorEl = null;
let hideTimer = null;
let initialized = false;

function ensureTip() {
  if (tip) return tip;
  tip = document.createElement('div');
  tip.id = 'chartTooltip';
  tip.className = 'chart-tooltip';
  tip.setAttribute('role', 'tooltip');
  tip.hidden = true;
  document.body.appendChild(tip);
  tip.addEventListener('mouseenter', () => clearTimeout(hideTimer));
  tip.addEventListener('mouseleave', scheduleHide);
  tip.addEventListener('mousemove', e => { clearTimeout(hideTimer); move(e); });
  return tip;
}

// The viewBox width is the SVG's CSS width, so user units are CSS pixels and
// preserveAspectRatio="none" does not stretch the axis text.
const plotW = W => W - PAD.left - PAD.right;

function zoom(data, center) {
  const n = data.times.length;
  const half = Math.floor(ZOOM_POINTS / 2);
  const start = clamp(0, Math.max(0, n - ZOOM_POINTS), center - half);
  const end = Math.min(n, start + ZOOM_POINTS);
  return {
    ...data, start, zoomed: n > ZOOM_POINTS,
    times: data.times.slice(start, end),
    lines: data.lines.map(l => ({ ...l, series: l.series.slice(start, end) })),
  };
}

function ticks(data, ceiling, W) {
  const IW = plotW(W);
  const span = Math.max(1, (data.times.at(-1) - data.times[0]) / 60000);
  const step = span <= 3 ? 1 : span <= 12 ? 2 : span <= 30 ? 5 : 15;
  const minutes = [];
  for (let m = Math.floor(span / step) * step; m >= 0; m -= step) minutes.push(m);
  const x = m => W - PAD.right - (m / span) * IW;
  const y = v => PAD.top + IH - 2 - (v / ceiling) * (IH - 6);
  const grid = [0, ceiling / 2, ceiling].map(v =>
    `<line class="chart-grid" x1="${PAD.left}" y1="${y(v).toFixed(1)}" x2="${W - PAD.right}" y2="${y(v).toFixed(1)}"/>` +
    `<text class="chart-axis" x="${PAD.left - 5}" y="${(y(v) + 3).toFixed(1)}" text-anchor="end">${esc(fmtRate(v).text)}</text>`).join('');
  const axis = minutes.map(m =>
    `<line class="chart-grid" x1="${x(m).toFixed(1)}" y1="${PAD.top}" x2="${x(m).toFixed(1)}" y2="${PAD.top + IH}"/>` +
    `<text class="chart-axis" x="${x(m).toFixed(1)}" y="${H - 5}" text-anchor="middle">${m ? `-${m}m` : 'now'}</text>`).join('');
  return grid + axis;
}

function frame(data, W, ceiling) {
  const IW = plotW(W);
  const lines = data.lines.map((l, idx) =>
    `<polyline class="chart-line ${l.cls}" points="${pointsOf(l.series, IW, IH, ceiling)}"/>` +
    `<circle class="chart-dot ${l.cls}" data-chart-dot="${idx}" r="2.5" hidden/>`).join('');
  return `<div class="chart-head"><b>${esc(data.title)}</b><span>${esc(data.note)}</span>` +
    `<span>${data.zoomed ? '局部放大' : '全部'} · ${data.times.length} 点 · 15 秒采样</span></div>` +
    `<svg class="chart-svg" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none">${ticks(data, ceiling, W)}` +
    `<g transform="translate(${PAD.left},${PAD.top})">` +
    `<line class="chart-cross" data-chart-cross x1="0" y1="0" x2="0" y2="${IH}" hidden/>${lines}</g></svg>` +
    `<div class="chart-foot"><span data-chart-time>—</span><span data-chart-value>把鼠标移到曲线上看数值</span></div>`;
}

// Centre under the anchor and keep the whole tooltip inside the viewport.
function place() {
  const r = (anchorEl || tip).getBoundingClientRect();
  // The rect keeps sub-pixel height; offsetHeight would round it and let the
  // bottom edge exceed the viewport by half a pixel.
  const box = tip.getBoundingClientRect(), w = box.width, h = box.height;
  let top = r.top - h - 12;
  if (top < 8) top = r.bottom + 12;
  const left = r.left + (r.width - w) / 2;
  tip.style.transform = `translate(${Math.floor(clamp(8, Math.max(8, innerWidth - w - 8), left))}px, ` +
    `${Math.floor(clamp(8, Math.max(8, innerHeight - h - 8), top))}px)`;
}

function annotate(i) {
  const view = current.view, step = plotW(current.W) / Math.max(1, view.times.length - 1);
  const x = i * step;
  const cross = tip.querySelector('[data-chart-cross]');
  cross.setAttribute('x1', x); cross.setAttribute('x2', x); cross.hidden = false;
  view.lines.forEach((l, idx) => {
    const dot = tip.querySelector(`[data-chart-dot="${idx}"]`);
    dot.setAttribute('cx', x);
    dot.setAttribute('cy', IH - 2 - ((l.series[i] || 0) / current.ceiling) * (IH - 6));
    dot.hidden = false;
  });
  tip.querySelector('[data-chart-time]').textContent = new Date(view.times[i]).toLocaleTimeString();
  tip.querySelector('[data-chart-value]').textContent =
    view.lines.map(l => `${l.label} ${fmtRate(l.series[i] || 0).text}`).join(' · ');
}

// Rebuilding only the frame keeps the tooltip's position stable while the
// cursor walks along the sparkline; place() is deliberately not called again.
function applyView(center) {
  const view = zoom(current.full, center);
  current.center = center;
  current.view = view;
  current.ceiling = Math.max(1, ...view.lines.flatMap(l => l.series.filter(Number.isFinite)));
  tip.innerHTML = frame(view, current.W, current.ceiling);
  annotate(clamp(0, view.times.length - 1, center - view.start));
}

function centerAt(e) {
  const r = current.spark.getBoundingClientRect();
  if (!r.width) return Math.floor((current.full.times.length - 1) / 2);
  return Math.round(clamp(0, 1, (e.clientX - r.left) / r.width) * (current.full.times.length - 1));
}

function recenter(e) {
  const c = centerAt(e);
  if (c !== current.center) applyView(c);
}

function show(key, el, e) {
  const data = chartSeries(key);
  if (!data || data.times.length < 2) return;
  anchorEl = el.closest('.rate-cell, .spark-stack') || el.parentElement;
  const t = ensureTip();
  const maxW = innerWidth - 16;
  t.style.width = `${Math.round(clamp(Math.min(MIN_W, maxW), maxW, anchorEl.getBoundingClientRect().width))}px`;
  t.hidden = false;
  const cs = getComputedStyle(t);
  const W = Math.round(t.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight));
  current = { key, full: data, spark: el, W, center: -1, view: null, ceiling: 1 };
  applyView(centerAt(e));
  place();
  anchorEl?.setAttribute('aria-describedby', t.id);
}

function move(e) {
  if (!current || !tip || tip.hidden) return;
  const svg = tip.querySelector('.chart-svg');
  const r = svg.getBoundingClientRect();
  if (!r.width) return;
  const IW = plotW(current.W);
  const vx = ((e.clientX - r.left) / r.width) * current.W;
  const n = current.view.times.length;
  const step = IW / Math.max(1, n - 1);
  annotate(clamp(0, n - 1, Math.round(clamp(0, IW, vx - PAD.left) / step)));
}

function scheduleHide() { clearTimeout(hideTimer); hideTimer = setTimeout(hide, 120); }
function hide() {
  if (tip) tip.hidden = true;
  current = null;
  anchorEl?.removeAttribute('aria-describedby');
  anchorEl = null;
}

export function initChartTooltip() {
  if (initialized) return;
  initialized = true;
  // The sparkline's polyline only paints a thin stroke, so hit-testing the
  // HTML box instead: any part of the cell / signal-band chart area opens it.
  const boxOf = e => e.target.closest?.('.rate-cell, .spark-stack');
  document.addEventListener('mouseover', e => {
    const box = boxOf(e);
    if (!box) return;
    const el = box.querySelector('[data-live-points]');
    if (!el) return;
    clearTimeout(hideTimer);
    if (current && tip && !tip.hidden && current.key === el.dataset.livePoints) return recenter(e);
    show(el.dataset.livePoints, el, e);
  });
  document.addEventListener('mouseout', e => {
    const box = boxOf(e);
    if (!box) return;
    if (e.relatedTarget?.closest?.('.chart-tooltip')) return;
    if (box.contains(e.relatedTarget)) return;
    scheduleHide();
  });
  document.addEventListener('mousemove', e => {
    if (!current) return;
    if (e.target.closest?.('.chart-tooltip')) {
      clearTimeout(hideTimer);
      move(e);
    } else if (boxOf(e)) {
      clearTimeout(hideTimer);
      recenter(e);
    }
  });
  document.addEventListener('keydown', e => { if (e.key === 'Escape') hide(); });
}
