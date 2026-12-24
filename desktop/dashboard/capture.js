// Packet capture view. It polls faster than the 15s dashboard refresh and owns
// its own ring cursor, so switching tabs never replays the whole buffer.
import { esc, setHTML } from './core.js';
import { api } from './api.js';

const REFRESH_MS = 2000;
const MAX_ROWS = 500;
let timer = null;
let since = 0;
let packets = [];
let paused = false;
let filter = '';
let enabled = false;

function rowOf(p) {
  const endpoints = p.src_port
    ? `${esc(p.src)}:${esc(p.src_port)} → ${esc(p.dst)}:${esc(p.dst_port)}`
    : `${esc(p.src)} → ${esc(p.dst)}`;
  return `<tr><td>${esc(p.seq)}</td><td>${esc((p.time || '').slice(11, 23))}</td>` +
    `<td>${esc(p.direction)}</td><td>${esc(p.protocol)}</td><td>${endpoints}</td>` +
    `<td>${esc(p.length)}</td></tr>`;
}

function draw() {
  const state = document.getElementById('captureState');
  if (state) {
    state.textContent = enabled ? (paused ? '已暂停' : `已开启 · ${packets.length} 条`) : '未开启';
  }
  const rows = document.getElementById('captureRows');
  if (!rows) return;
  const needle = filter.toLowerCase();
  const shown = packets.filter(p => !needle || [p.direction, p.protocol, p.src, p.dst,
    String(p.src_port || ''), String(p.dst_port || '')].some(v => String(v).toLowerCase().includes(needle)));
  const html = shown.length
    ? shown.slice(-MAX_ROWS).reverse().map(rowOf).join('')
    : `<tr><td colspan="6" class="empty">${esc(enabled ? (paused ? '已暂停' : '等待包头事件…') : '抓包未开启')}</td></tr>`;
  setHTML(rows, html);
}

async function poll() {
  if (paused || document.hidden) return;
  try {
    const data = await api.capture(since, 2000);
    enabled = !!data.enabled;
    if (data.latest < since) { // service restarted: the ring is new
      packets = [];
    }
    since = data.latest || 0;
    const fresh = data.packets || [];
    if (fresh.length) {
      packets = packets.concat(fresh).slice(-MAX_ROWS);
    }
    draw();
  } catch (_) {
    // Keep the last good view; the normal dashboard polls report their own errors.
  }
}

export function mountCapture(el) {
  unmountCapture();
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
      draw();
    });
  }
  draw();
  poll();
  timer = setInterval(poll, REFRESH_MS);
}

export function unmountCapture() {
  if (timer) clearInterval(timer);
  timer = null;
}
