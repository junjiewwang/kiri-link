// The sparklines stay decorative; this module owns the only interactive chart:
// a hoverable enlarged view with axes, ticks and a value under the cursor.
// Events are delegated once, because patchLive never rebuilds the sparklines.
import { esc, fmtDuration, fmtRate, pointsOf } from './core.js';
import { chartSeries } from './model.js';

const W = 240, H = 100;
const PAD = { left: 40, right: 8, top: 8, bottom: 18 };
const IW = W - PAD.left - PAD.right;
const IH = H - PAD.top - PAD.bottom;
const clamp = (lo, hi, v) => Math.max(lo, Math.min(hi, v));
// The VM samples every 15s (HistoryInterval); the browser's fallback polls at
// the same rate, so a point's time snaps to this grid.
const SAMPLE_MS = 15000;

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

function ticks(data, ceiling) {
  const span = Math.max(1, (data.times.at(-1) - data.times[0]) / 60000);
  const step = span <= 11 ? 5 : 15;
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

function frame(data) {
  const ceiling = data.ceiling;
  const lines = data.lines.map((l, idx) =>
    `<polyline class="chart-line ${l.cls}" points="${pointsOf(l.series, IW, IH, ceiling)}"/>` +
    `<circle class="chart-dot ${l.cls}" data-chart-dot="${idx}" r="2.5" hidden/>`).join('');
  return `<div class="chart-head"><b>${esc(data.title)}</b><span>${esc(data.note)}</span></div>` +
    `<svg class="chart-svg" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none">${ticks(data, ceiling)}` +
    `<g transform="translate(${PAD.left},${PAD.top})">` +
    `<line class="chart-cross" data-chart-cross x1="0" y1="0" x2="0" y2="${IH}" hidden/>${lines}</g></svg>` +
    `<div class="chart-foot"><span data-chart-time>—</span><span data-chart-value>把鼠标移到曲线上看数值</span></div>`;
}

function place(el) {
  const r = el.getBoundingClientRect();
  const w = tip.offsetWidth, h = tip.offsetHeight;
  let left = r.left + 14, top = r.top - h - 12;
  if (left + w > innerWidth - 8) left = r.left - w - 14;
  if (top < 8) top = r.bottom + 12;
  tip.style.transform = `translate(${clamp(8, innerWidth - w - 8, left)}px, ${clamp(8, innerHeight - h - 8, top)}px)`;
}

function show(key, el) {
  const data = chartSeries(key);
  if (!data || data.times.length < 2) return;
  current = { ...data, ceiling: Math.max(1, ...data.lines.flatMap(l => l.series.filter(Number.isFinite))) };
  anchorEl = el.closest('.rate-cell, .spark-stack') || el.parentElement;
  const t = ensureTip();
  t.innerHTML = frame(current);
  t.hidden = false;
  place(el);
  anchorEl?.setAttribute('aria-describedby', t.id);
}

function move(e) {
  if (!current || !tip || tip.hidden) return;
  const svg = tip.querySelector('.chart-svg');
  const r = svg.getBoundingClientRect();
  if (!r.width) return;
  const vx = ((e.clientX - r.left) / r.width) * W;
  const n = current.times.length;
  const step = IW / (n - 1);
  const i = clamp(0, n - 1, Math.round(clamp(0, IW, vx - PAD.left) / step));
  const x = i * step;
  const cross = tip.querySelector('[data-chart-cross]');
  cross.setAttribute('x1', x); cross.setAttribute('x2', x); cross.hidden = false;
  current.lines.forEach((l, idx) => {
    const v = l.series[i] || 0;
    const dot = tip.querySelector(`[data-chart-dot="${idx}"]`);
    dot.setAttribute('cx', x);
    dot.setAttribute('cy', IH - 2 - (v / current.ceiling) * (IH - 6));
    dot.hidden = false;
  });
  const t = current.times[i];
  const offset = Math.round((t - current.times[0]) / SAMPLE_MS) * (SAMPLE_MS / 1000);
  tip.querySelector('[data-chart-time]').textContent =
    `${fmtDuration(offset)} · ${new Date(t).toLocaleTimeString()}`;
  tip.querySelector('[data-chart-value]').textContent =
    current.lines.map(l => `${l.label} ${fmtRate(l.series[i] || 0).text}`).join(' · ');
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
    show(el.dataset.livePoints, el);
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
    }
  });
  document.addEventListener('keydown', e => { if (e.key === 'Escape') hide(); });
}
