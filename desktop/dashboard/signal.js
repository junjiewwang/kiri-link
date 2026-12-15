// The global signal band is a strip of decisive numbers, not a grid of cards.
// It is tab-independent by design: the data plane identity is app-wide.
import { ui, esc, sparkline } from './core.js';
import { signalCell } from './primitives.js';
import { liveValues, sampleRates, outRates } from './model.js';

export function signal() {
  const v = liveValues();
  const name = v['dp.name'];
  const healthCls = name === 'netstack' && ui.vm?.vm_reachable ? 'good' : (ui.vm?.vm_reachable ? 'warn' : 'bad');
  return [
    signalCell('DATA PLANE / 数据面', `<div class="signal-hero"><strong data-live="dp.name">${esc(name)}</strong>` +
      `<span class="tag" data-live="dp.mode">${esc(v['dp.mode'])}</span></div>` +
      `<div class="signal-mono" data-live="dp.tunnel">${esc(v['dp.tunnel'])}</div>` +
      `<div class="signal-mono" data-live="dp.health">${esc(v['dp.health'])}</div>`, healthCls),
    signalCell('活跃 TCP 会话', `<div class="signal-num" data-live="tcp.active">${esc(v['tcp.active'])}</div>` +
      `<div class="signal-mono" data-live="tcp.cum">${esc(v['tcp.cum'])}</div>`),
    signalCell('活跃 UDP 会话', `<div class="signal-num" data-live="udp.active">${esc(v['udp.active'])}</div>` +
      `<div class="signal-mono" data-live="udp.cum">${esc(v['udp.cum'])}</div>`),
    signalCell('流量 / 15S 采样', `<div class="signal-flow">` +
      `<div><span class="signal-mono">入 IN</span><b data-live="rate.in">${esc(v['rate.in'])}</b></div>` +
      `<div><span class="signal-mono">出 OUT</span><b data-live="rate.out">${esc(v['rate.out'])}</b></div></div>` +
      `<div class="spark-stack">${sparkline(sampleRates(), 160, 42, 'global.in', v.bandCeiling)}` +
      `${sparkline(outRates(), 160, 42, 'global.out', v.bandCeiling)}</div>` +
      `<div class="signal-mono">15 秒平均 · 累计差值算速率，刷新页面后重新采样</div>`),
  ].join('');
}
