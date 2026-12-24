# Testing

仓库内记录（随代码提交）。公开的检查清单见 `CONTRIBUTING.md` 的 "Local checks"，
CI 定义见 `.github/workflows/ci.yml`。写法参考 Kiri 的测试专题文档。

## Local checks

```bash
(cd desktop && go vet ./... && go test -race -count=1 ./...)
(cd docker && go vet ./... && go test -race -count=1 ./...)
for f in desktop/dashboard/*.js; do node --check "$f"; done
for f in deploy/*.sh; do bash -n "$f"; done
```

Raw-socket 路径需要 Linux；CI 在带 `--cap-add NET_RAW` 的环境跑，macOS 上整套
VM 模块稳定。

远端镜像部署的检查（无需本地构建）：

```bash
bash deploy/deploy-kiri.sh --image=ghcr.io/junjiewwang/kiri-link-vm:v0.1.0 --dry-run
bash deploy/deploy-kiri.sh --image=ghcr.io/junjiewwang/kiri-link-vm:v0.1.0
bash deploy/deploy-kiri.sh --status
```

## CI jobs

- `host`（macos-latest）：两模块 vet/test、darwin 与 windows 交叉构建。
- `vm`（ubuntu-latest）：VM vet、确定性包测试、linux/arm64 交叉构建；
  `internal/dataplane` 作为 `continue-on-error` 的可见步骤。
- `frontend`：dashboard ES 模块语法。
- `scripts`：deploy 脚本语法、根级 `*.md` 与 `docs/*.md` 秘密扫描。

## 全量替换验收（2026-12-13）

- 公式：`ruby -c`、`brew audit`、`brew style`、
  `brew install --build-from-source junjiewwang/tap/kiri-link` 通过。
- Kiri 侧：新镜像构建 14 秒；旧容器先停后删，新 `kiri-link-vm` 的 `/api/health`
  返回 `dataplane=netstack, mode=service, status=ok, version=dev`。
- Mac 侧：`sudo brew services start kiri-link` 后 `sh.brew.kiri-link` 以 root 运行；
  日志显示 `utun0`、9 条内核路由、`/etc/resolver/docker` 指向 `192.168.252.2:53534`。
- 联动：`/api/reconcile/status` 的 desired 为 9 条 route + 1 个 iptables 对，
  `/api/dataplane/status` 的 destinations 一致；期望状态 `routes=9 pairs=1`。
- 端到端：`172.18.0.5:8080` 返回 200（0.028s）、`172.19.0.2:4318` 可达；
  MCP `get_status` 报告 `configured_routes=9`、`vm_route_prefixes=9`、
  `vm_reachable=true`、`container_dns_listening=true`、`mac_missing_routes=0`。
- IDE MCP 命令切到 `/opt/homebrew/bin/kiri-link mcp -port 2521` 后握手返回
  `serverInfo {name: kiri-link, version: 0.1.0}`。

## 按网段速率的检查（2026-12-13）

后端 `Stats` 的字节计数与 `Traffic` 的前缀归属由
`docker/internal/dataplane/traffic_test.go` 的三个用例覆盖，随
`(cd docker && go test -race -count=1 ./...)` 一起跑；前端 `fmtRate()` 的
自动单位/迟滞与 `trafficRates()` 的差分可用 Node 直接导入 ES 模块验证。

- `0 → 0 B/s`、`432 → 432 B/s`、`12345 → 12.3 kB/s`、
  `2345678 → 2.35 MB/s`、`1200000000 → 1.20 GB/s`、无数据 `—`。
- 边界迟滞：`1000 B/s → 1.00 kB/s`，回落到 `960` 仍是 `0.96 kB/s`，
  `940` 才降为 `940 B/s`。
- 采样改为每次轮询都留样本，流量停止后下一个 15 秒周期归零；VM 重启导致
  累计回退时差分钳到 0，不产生负速率。
- 速率是「02 配置 → 路由管理」原有表格的一列，没有重复列表；
  子网互通拓扑右侧与图例恢复原样，口径是表格下方一行小字。
  真实流量后对应行显示非零速率，停手一个 15 秒周期归零。
- 双线速率格：`model.js` 的 `trafficInSeries()` / `trafficOutSeries()` /
  `trafficCeiling()` 与 `sharedCeiling()` 保证小图和放大图同尺；
  `sparkPoints` 用 `traffic.<cidr>.in` / `.out` 两个 key，
  `trafficRates()` 按方向分别存迟滞单位槽；`chartSeries('traffic.….in|.out')`
  返回 `IN`/`OUT` 两条线，`chart.js` 不改。
  `views.js` 用 `.rate-stack`（56×24 相对容器 + 两条绝对定位 svg），
  `.rate-nums` 竖排两个 `data-live`；配对表在该步骤保持 56×16 单线
  （后续也已改用 `.rate-stack`，见「按网段对速率的检查」）。
- CDP 验收：速率格 2 个 `[data-live-points]`、2 个 `[data-live]`、两条 svg 都是
  `viewBox 0 0 56 24` 且描边分别为 `--signal`/`--caution`；放大图 2 条线 2 个点，
  读数行 `IN …` / `OUT …`；`trafficCeiling()` 与两条线的坐标一致
  （小幅度方向贴底）；行高仍 74.8px，当时配对表小图仍是 16px 单 key。
- 文案与箭头：表格数值前缀 `↓`=IN / `↑`=OUT（等宽 8.1px，两行天然对齐），
  `.rate-nums [data-live]:first-child`/`:nth-child(2)` 分别染
  `--signal`/`--caution`，与两条 polyline 的描边一致；`patchLive()` 写
  `textContent`，CSS 着色不受影响。信号带标签与放大图 foot label 统一成
  `IN`/`OUT`，tip 与 `aria-label` 也用 `IN`/`OUT` 措辞。
  CDP 验收：两行 computed color 与两条 polyline stroke 相同、文本宽相等、
  速率列/表格宽/`panelScroll` 不变（137.7/438.4/458）、行高 74.8px。

## 按网段对速率的检查（2026-12-15）

`docker/gateway_wiring_test.go` 的 `TestDataplaneStatusReportsTheGatewayAndEachPair`
断言 `gateway.traffic` 的 `from`/`to`/`in_bytes`/`out_bytes`，以及历史快照里
`"from->to"` 键的累计值；随 `(cd docker && go test -race -count=1 ./...)` 一起跑。
前端 `pairKey()` / `pairSeries()` / `pairRates()` / `pairForwardSeries()` /
`pairReverseSeries()` / `pairCeiling()` / `chartSeries('pair.…')`
可用 Node 导入 ES 模块验证。

- 计数来源是每个网桥 `Netstack` 已有的 `Traffic`（`netstack.go` 入向按目标
  前缀、出向按源前缀 `note()`），`Gateway.View()` 只把它与 `br.network` 配对
  后暴露，不新增计数路径、不需要 `CAP_BPF` / `CAP_NET_ADMIN`。
- VM 侧 `Sample.pairs` 按方向存键；前端把 `A->B` 与 `B->A`、以及 in/out
  求和成一行双向速率（`pairKey()` 用排序后的 `A|B` 作为 UI 键）。
- 速率是「02 配置 → 子网互通 (iptables)」原有表格新增的一列，没有重复列表；
  口径写在表格下方，不含内核直接转发的流量。
- 双线（两方向）：`pairForwardSeries()` = `pairs["A->B"].in + pairs["B->A"].out`，
  `pairReverseSeries()` = `pairs["B->A"].in + pairs["A->B"].out`
  （`in` 是该网桥 netstack 收到的请求、`out` 是响应，故响应归到相反方向），
  **两者相加恒等于 `pairSeries()` 的合计**；`pairCeiling()` 与初始渲染、
  `sparkPoints`、放大图的 `sharedCeiling()` 同尺。
  `sparkPoints` 用 `pair.<k>.fwd` / `.rev` 两个 key，`chartSeries` 剥掉后缀
  返回两个方向的线；`pairRates()` 与 `pair.<k>.tip` 仍是合计，数值列不变。
  配对表复用 `.rate-stack`（56×24），`.rate-cell .spark` 与 `app.js` 不动。
- `app.css` 的 `table.pair-table` 是 `table-layout:fixed`，原先只定义了 4 列
  宽度，新增「速率」列后第 5 列「操作」被压到 0.05px；现按
  `24/24/26/14/12` 分配 5 列，行高仍 70.2px 且消除了原有 27px 横向溢出。
- CDP 验收：`gateway.traffic` 与 `ui.history[].pairs` 一致、两方向合计正确、
  `fwd+rev === pairSeries` 逐点守恒、两条 svg 都是 `viewBox 0 0 56 24`、
  `pairCeiling() === sharedCeiling([fwd,rev])`、放大图 2 线 2 点且读数含
  两个方向标签、合计 `data-live` 文本随轮询更新；
  `forwarded` 状态的配对无字节可见。

## VM 侧 1 小时历史的检查（2026-12-15）

`docker/history_test.go` 的三个用例覆盖环形缓冲裁剪、原子落盘后恢复、
累计计数器回退时的 epoch 分段与 TTL 淘汰，随
`(cd docker && go test -race -count=1 ./...)` 一起跑；前端 `rate()` /
`rateSeries()` / `trafficRates()` 的跨 epoch 行为可用 Node 导入 ES 模块验证
（跨 epoch 分别是 `null` / `0` / `0 B/s`，不产生负速率）。

- `GET /api/vm/dataplane/history` 返回 `{"samples":[…],"epoch":N}`；样本结构与
  `ui.history` 相同，微图表与信号带无需改动。
- 容器内文件 `/var/lib/kiri-link/history.json`（临时文件 + rename 原子写）。
- 已知代价：`deploy/deploy-kiri.sh` 每次 `rm -f` + `run -d` 会清空可写层，
  部署/回滚/换镜像后历史从头开始；普通 `docker restart` 不清空。
- 老 VM 镜像无该端点时前端回退到浏览器内 10 分钟采样。

## 图表 tooltip 的检查（2026-12-15）

`model.js` 的 `chartSeries(key)` 是 key → 序列/标签/时间轴的唯一映射，
`core.js` 的 `pointsOf(values, w, h, ceiling)` 支持共享 Y 轴；可用 Node 导入
ES 模块验证序列、共享坐标与 `fmtRate()` 刻度。`chart.js` 的事件在 document
上委托一次（`patchLive` 不重建小图），浮层有 `role="tooltip"` 与
`aria-describedby`，Escape 可关闭。

- 浮层宽度按锚点放大：`clamp(min(280, innerWidth-16), innerWidth-16,
  锚点宽 × 1.4)`，允许比原小图更宽；`viewBox` 的宽 = `.chart-svg` 的 CSS 宽
  （用户坐标 = CSS px），所以 `preserveAspectRatio="none"` 不会把 `.chart-axis`
  文字横向拉伸。高度固定 `H=100`，鼠标坐标按 `getBoundingClientRect()` 换算，
  不直接用 `offsetX`。
- 全量序列：`chartSeries()` 给出的 `times` / `lines` 原样交给 `pointsOf()`，
  不做切片、不设局部窗口，`ceiling` 用整段峰值。
  `place()` 按锚点居中并用 `getBoundingClientRect()` 的亚像素高度 clamp，
  translate 用 `Math.floor` 避免半像素越界；`annotate()` 是十字线/高亮点/
  读数的唯一写入处，锚点内 `mousemove` 只清隐藏定时器、不重算帧。
- Y 轴 0 / 半程 / 峰值三段（自动单位）；X 轴步长按跨度自适应
  （1 小时窗口 15 分钟刻度、老镜像 10 分钟窗口 5 分钟刻度）。
- 共享 Y 尺：`model.js` 的 `sharedCeiling(series)` 是唯一的峰值计算处，
  `chart.js` 的浮层、`model.js` 的 `sparkPoints`、`signal.js` 的初始渲染
  都用它；`core.js` 的 `sparkline(..., ceiling)` 透传给 `pointsOf()`。
  信号带双线因此与浮层同尺，表格单线小图不传 ceiling、仍按自身峰值归一化。
  `liveValues()` 暴露 `bandCeiling`，避免 `signal()` 与轮询各算一次。
- hover 命中范围是 HTML 容器（`.rate-cell` / `.spark-stack`），不是细描边的
  polyline；单元格内移动用 `box.contains(relatedTarget)` 避免反复弹。
- 点击固定：`chart.js` 的 `pinned` 状态让 `scheduleHide()`、`mouseover`、
  `mouseout` 在固定期间直接返回，`document` 上一次 `click` 委托处理
  「同格再点取消 / 切到另一格 / 点浮层内部保持 / 点外部关闭」；
  Escape 由 `hide()` 统一清 `pinned` 与 `aria-describedby`。
  `guardAnchor()` 用 `anchorEl.isConnected` 应对结构性 `render()` 重建视图，
  `patchLive()` 只补坐标不影响固定态；`.pinned` 用 CSS 伪元素显示
  「已固定 · Esc 关闭」，不改变 DOM 高度、`place()` 结果不变。
  固定期间数据冻结成快照，浮层内 `mousemove` 仍更新十字线与读数。
- 速率单元格用 `data-live-aria` 写 `aria-label`，不再有原生 `title` 与浮层叠加。
- 曲线点时间只显示样本的绝对时钟 `HH:MM:SS`；后端采样对齐到
  `:00/:15/:30/:45`，X 轴另给「距现在多久」的 `-Xm … now` 刻度。
  不再有四舍五入的 `-Xm` 点值，也不再有「距窗口起点」的时长序号——
  它与 X 轴刻度互补（`offset + ago = 窗口跨度`），方向相反且重复。
- 读数按线分行：`frame()` 生成与 `lines` 等量的 `<span data-chart-value="i">`，
  `annotate()` 逐个写 `textContent`，不再 `join(' · ')` 塞进同一个 span；
  `.chart-foot` 的 flex column 自动分行，CSS 不用改。初始第一行放提示文案、
  其余放 `—`，与 `annotate()` 后行数一致，所以 `place()` 的高度计算不跳变。
  CDP 断言每行 `getClientRects().length === 1`（不换行）、没有以 `→` 结尾的行、
  hover 前后浮层高度相同、矩形仍在视口内。
- 验证：hover 表格单元格任意位置与信号带图表区域都弹出浮层；`mousemove`
  后十字线、高亮点与「时间 + 各线速率」文本更新；轮询时浮层不重绑；窄屏不出界。
  CDP 断言两类锚点的 `viewBox` 与 `.chart-svg` CSS 宽一致、`.chart-line` 各有
  与 `ui.history` 相同的样本数（满窗 240）、浮层矩形完全在视口内；
  沿锚点移动后 points 不变；在浮层 SVG 上逐像素移动可命中全部 240 个时钟，
  且都能在 `ui.history` 找到。
  共享 Y 尺的验收：`liveValues().bandCeiling === sharedCeiling([sampleRates(),
  outRates()])`；信号带 `[data-live-points]` 的 y 范围与 `sparkPoints`、
  `patchLive()` 之后完全一致；把小图坐标按 `(40-y)/36`、浮层按 `(72-y)/68`
  归一后逐点比较，最大偏差 ≤0.002（四舍五入误差）；浮层 Y 刻度
  `0 B/s / 36.8 kB/s / 73.6 kB/s` 对应共享峰值；表格单线小图仍用自身峰值
  （非零序列 y 范围为 4…14 的 16px 满高）。
  点击固定的 CDP 验收：hover 第 0 行 → 点击 → 依次派发 9 行的
  `mouseout`/`mouseover`/`mousemove`，断言标题与浮层矩形不变；进入浮层后
  读数仍更新且十字线可见；点另一行切目标、`aria-describedby` 始终只有 1 个
  属主；再点同格 / Escape / 点外部三种关闭后 `hidden=true`、
  `aria-describedby` 全部清除；临时摘除锚点后 `mousemove` 会取消固定。

## 采样时钟相位的检查（2026-12-15）

`docker/history_test.go` 的 `TestHistorySampleGridAlignsToWallClock` 用固定时刻
验证 `sampleGrid()` 向下取整到 epoch 锚定的 15 秒网格、`nextSampleGrid()` 返回
下一个边界、零/亚毫秒间隔不除零；`TestHistoryRunAlignsSamplesToGrid` 以 100ms
间隔起 `Run()`，断言产出样本的 `t` 全部落在网格上。两者随
`(cd docker && go test -race -count=1 ./...)` 一起跑。

- 采样 Timer 每轮从 `time.Now()` 重算下一个边界，延迟 tick 不累积相位漂移；
  按落地时刻所在边界打戳，不会与恢复的历史样本产生相同 `t`（`rateSeries()` /
  `rate()` / `trafficRates()` 的 `dt` 才不会为 0）。
- 曲线点时间验收：hover 表格单元格后 `mousemove`，`[data-chart-time]` 匹配
  `^HH:MM:(00|15|30|45)$`（如 `13:10:45`），不含时长序号、不含 `-Xm`；
  同时与 `ui.history[i].t` 的本地时间一致。
- 新替换的容器在第一个边界前（≤15 秒）没有样本，此时前端用浏览器内采样兜底，
  下一次轮询切回 VM 数组；`docker restart` 保留可写层历史，不受影响。

## 多 sparkline 与信号带流量格的检查（2026-12-14）

`core.js` 的 `pointsOf()`、`sparkline(values, w, h, key)`、`patchLive()` 的多
`data-live-points` / `data-live-aria` 分支，以及 `model.js` 的 `rateSeries()`
可用 Node 直接导入 ES 模块验证：坐标字符串、key 化 SVG、mock DOM 上的补丁、
`trafficSeries()` 序列与 hover 文本（`当前 … · 近 1 小时峰值 …`）。
`sampleRates()`/`outRates()`/`trafficSeries()` 共用 `rateSeries()`，不重复差分逻辑。

- 表格 9 行各一个 `56×16` 小图，按 key 随轮询更新；无数据行是底线 + `—`。
- 信号带从 5 格变 4 格：IN/OUT 20px 对称数值 + 叠放双线
  （IN `--signal`、OUT `--caution`）+ 一行口径；重复的「累计包」已删
  （诊断面板「链路剖面」已有）。
- 1180px 断点 2 列时流量格不再与速率格拆开。

## 拓扑图无文字边标签的验收（2026-12-13）

- 改动只在 `desktop/dashboard/topology.js` 的 `styleOf()` 与 `views.js` 的图例；
  `node --check`、CI `frontend` job 通过，`data(label)` / `aria-label` / `sr-only` /
  tooltip 的 `detail` 未改。
- 本机预览用静态服务把 `/static/` 指向 `desktop/dashboard/`、把 `/api/*` 反代到
  `:2521`，避免为了看新前端去重启 root 服务。预览确认：图例常驻
  `已应答 / 内核转发 / 内核拒绝 / 未检验` 与「边颜色表示检验状态」说明；
  `.sr-only` 仍含每条边的状态文字；Cytoscape 主绘制层有像素、控制台无 warn/error；
  `edge.off` 的 `dotted` 需排在 `state-untested` 之后才不被 `dashed` 覆盖。

## 远端镜像部署验收（2026-12-13）

- `--dry-run` 打印 `pull -q`、本地 `tag`、`run -d` 三步，且不执行。
- 实际部署 GHCR `v0.1.0`：镜像 `6145c13607fc`，回滚点 `c3d0cb88a098`；
  `/api/health` 报 `version=v0.1.0`（镜像构建时 `VERSION=${{ github.ref_name }}`
  带 `v`，与 GoReleaser 归档的 `0.1.0` 不同）。
- 约 30 秒重推后 desired 为 9 routes + 1 pair、无 last_error，destinations 9 个；
  `172.18.0.5:8080` 返回 200（0.0063s）、`172.19.0.2:4318` 可达。

## 子网发现改走 Docker socket 的检查（2026-12-17）

`docker/internal/dockerapi` 的 `Networks()` 与 `NetworkInventory` 由
unix socket fake（`daemon(t, handler)`）覆盖：只读 `GET /v1.24/networks`、
IPAM 多 CIDR/Options/Labels 解析、TTL 缓存、失败保留上次好列表、无 socket 报错。
`docker/control_test.go` 的 `TestGetDockerBridgesUsesTheSocketAndHostInterfaceAddresses`
与 `TestDockerSubnetsAnswersBridgesAndWhyDiscoveryFailed` 覆盖 VM 侧。
随 `(cd docker && go test -race -count=1 ./...)` 一起跑。

- `GetDockerBridges()` 不再 shell 出 `docker network ls/inspect`，改为
  `NetworkLister` 注入的 `dockerapi.NetworkInventory`；`NewVMHTTPServer` 用变参
  `networks ...NetworkLister` 注入，16 个既有调用点签名不变。
- 判定「有宿主接口」用 `dataplane.HostInterfaces()`（与 `gateway.refresh()` 同一把尺子）
  检查 CIDR 是否 `Contains` 某接口地址，不再拼 `br-<id>` 再 `ip link show`；
  Kiri 的 `kiriN` 与原生 Linux 的 `br-xxx`/`docker0` 都适用。
- 网络没有活接口时**仍上报**，标 `active:false`（发现列的是网络不是链路）；
  「自动发现 Docker 子网」结果里显示「暂无宿主接口」。
- `/api/docker/subnets`：空结果是 `subnets: []` 而非 `null`；失败是
  `ok:false` + `message` + `subnets: []`。Mac 侧 `discoverDockerSubnets()` 把
  `message` 透传，`handleAPIConfigDiscover` 失败时不调用 `noteDiscovered()`，
  前端用 warn notice 显示原因，不静默清空上次结果。
- 真实验收：`/api/vm/docker/subnets` 返回真实 bridge 网段与 active 状态，
  点「自动发现 Docker 子网」有输出、失败时显示原因；`/api/subnets` 的
  `VM Docker 网桥`（priority 2）来源在点按钮后出现。

## 网关诊断信息归位到拓扑 hover 的检查（2026-12-17）

`desktop/dashboard/views.js` 的 `topologyData()` 可用 Node 直接导入验证节点/边
`detail`，预览页用 Cytoscape 的 `_cyreg.cy` 取 `renderedPosition()` 派发
`mousemove` 触发真实 hover，随 `node --check` 与 CDP 验收一起跑。

- 删除 `diagnostics.js` 的 `gatewayBody()` 与 `DIAGNOSTIC_PANELS` 的 gateway 项；
  清掉 `model.js` 的 `gw.bridge.<name>` 展开、`regions.js` 的
  `DIAGNOSTIC_SHAPE` 中 `'gateway'`、无用的 `fmt`/`PAIR_STATES` import。
  抽屉只剩目的策略/链路剖面/能力状态/已知边界（按 tab 过滤）。
- 节点 `detail` 增：`错误：${gw.errors[cidr]}`（有才加）、
  `网关桥：name · address · MTU`（按 `canonicalCIDR(b.address)` 归到节点）、
  `可达：前 3 个 CIDR … 共 M 个`（截断防 O(N²) 文本）；保留来源/VM 放行/规则/方向检验。
- 边 `detail` 增：`.slice(0,90)` → 240 字符上限（现有最长 evidence 96 字符）、
  `SHORT_STATE` → `PAIR_STATES[state][0]` 长标签（画布/图例仍用短标签）、
  `检验中`（`testing`）、空 evidence 用「还没有连接来检验它」占位；
  保留 `时间` 与「点击这条边可复测」。
- `.topo-tooltip` 的 `max-height` 180 → 240px；`topology.js` 不动，仍是
  `textContent` 纯文本、`pointer-events:none`、`role=tooltip`、`Escape` 关闭，
  复测仍走 `tap edge[?reprobe]` → `actions['gateway-reprobe']`。
- `detail` 只含低频字段（errors/bridge/evidence/since/testing/state），
  不含 `gw.stats` 与 `gateway.traffic` 累计字节（每轮询变会让
  `syncTopology` 的 `stable(data)` 签名变化、重建画布并隐藏 tooltip）；
  速率仍由 iptables 表双线列与 `chart-tooltip` 承担。
- CDP 验收：`#panelDiag-gateway` 不存在、抽屉 3 个 panel（config tab）在；
  节点 hover 8 行 / 149px、含 `网关桥`/`可达`；边 hover 4 行 / 85px、
  含长标签与依据占位；注入 errors 后节点出现 9 行并含错误文本；
  `syncTopology` 两次同数据 `cy` 实例不变；`reprobe` 标志为 true；
  tooltip `max-height=240px`；控制台 0 条 error。

## 容器清单按子网分组的检查（2026-12-17）

`model.js` 的 `containerNetworks()` / `containerPrimaryNetwork()` /
`containerGroups()` 可用 Node 直接导入，用线上 `/api/containers` 与
`/api/vm/dataplane/status` 验证；预览页 CDP 验收表格结构、搜索与交互。
随 `make check` 与目标 `check-frontend` 一起跑。

- 容器清单只有 `addresses`（IPv4 列表）没有网络名，分组靠
  `ipInPrefix()` 把每个地址匹配到 `consistency().prefixes`
  （即 `ui.dataplane.destinations`）中的**最长前缀**。
- **主网段** = `containerView.Address`（VM 的 `addressFor()` 选出的第一个落在
  放行网段内的地址、后端据此定 status 与 DNS 记录）所在的最长前缀；
  `containerGroups()` 按 VM 前缀顺序**互斥**分组，每个容器只出现一次，
  其它网段挂在该行的 `otherNetworks` 上，空组不渲染；「未匹配网段」与
  「host 网络 / 无地址」放最后；组标题带网桥名（由
  `canonicalCIDR(gateway.bridges[].address)` 归属）与组内容器数。
- `containerStatus()` 用同一个 `containerPrimaryNetwork()` 判定，避免
  "主网段未匹配、badge 却显示可解析"；旧 VM 镜像缺 address 时的兼容仍由
  前端重算保留（不直接读 `c.status`）。
- 形态：单个 `table.roster` 内插 `<tr class="roster-group"><td colspan="4">`，
  加一条 `.roster-group` CSS；表头 sticky、4 列宽度（30/14/42/14）、
  `ui.search` 先过滤再分组、`显示 N / 共 M`、名字 chip 与状态 badge 全部不变。
  后端/API 契约、`regions.js` 的 shape、`dockerapi` 均未改。
- Node 验收：线上容器分组总数守恒；重叠 CIDR 用例 `172.18.0.9` 在 `/16` 与
  `/24` 中选 `/24`；多网卡容器只进 1 个组、1 行，其余网段在 `otherNetworks`。
- CDP 验收：组行 `colspan=4`、色值 `--signal`；数据行数 = 容器数、名字 chip
  与状态 badge 齐全；搜索 `metronome` 后只剩对应组、计数同步；控制台 0 条 error。

## 主网段 + 标注其它网段的检查（2026-12-17）

- `views.js` 的 `rowOf()` 在**地址列**加一条 `.roster-sub`（复用已有样式，
  无 CSS 改动）：`另在 172.21.0.0/16`；其它网段超过 3 个时显示
  `另在 N 个网段`，全文放 `title`。这一列与名字列的 `service / project`
  副标题同款样式。
- 搜索仍匹配 `c.addresses` 全部地址，所以搜"其它网段"的 IP 仍能找到该容器，
  只是显示在主网段组里并带标注；`ui.search`、`regions.js` shape、
  后端/API 契约、`dockerapi` 均未改。
- Node 验收：线上 8 容器 → `172.17 1`、`172.18 (kiri1) 4`、`172.21 2`、
  `host 1`，总数 8/8；多网卡 `address=172.18.0.9` + 5 个其它地址 →
  `primary=172.18.0.0/24`、分组数 1、组内行数 1、`otherNetworks` 5 个。
- CDP 验收：线上单网卡数据组行/列宽 `[171.3,79.9,239.8,80]`/sticky/chip/
  badge/`显示 8 / 共 8` 不变、`另在` 标注 0 条；注入 2 个网段时标注
  `另在 172.21.0.0/16` 且 title 相同，注入 5 个网段时标注
  `另在 4 个网段` 且 title 为 4 个完整 CIDR；两次都只有 1 个组、1 行。

## 抓包底座的检查（2026-12-24）

`desktop/capture_test.go` 覆盖：`parsePacketMeta` 对 TCP/UDP/ICMP 的协议、
源目的 IP、端口、TTL、长度、分片偏移（非首片不带端口），短包/非 IPv4/
非法 IHL 的拒绝；`captureNote` 关闭时不记录；环形缓冲的 `since`/`limit`
增量读取、2000 条上限与最旧事件淘汰；pcap 头（magic、version、snaplen、
LINKTYPE_RAW）与记录（截断 `incl_len`、真实 `orig_len`、以 IP 头开头）。
由 `make check-host`（`go test -race -count=1 ./...`）覆盖，未新增 Makefile
target 与运行时依赖。

开关行为：`capture on` 写在 `/opt/homebrew/etc/kiri-link.conf`，配置每次
全量重读，删掉该行即关闭；`/api/config` 的 `basic.capture` 反映状态。
宿主 root 服务需重启才加载新二进制。

## 遗留测试问题

- Linux 网关 wire 套件是继承来的环境敏感用例，根因未定位（见 `fix-registry.md`）。
- macOS `host` job 的 `-race` 曾报 netstack `Run`/`Close` 数据竞争
  （CI run `49059042356`），已修，见 `fix-registry.md`；待推送后由 CI 复验。
  网关 wire 用例在本机高负载/重复跑时仍会间歇失败（`an echo socket was left open
  with its bridge`、`the second SYN was held too`），属既有时序问题，与本次修复无关。
- `TestAnAnswerForAnAddressWhoseMACIsNotKnownIsDroppedNotGuessed` 也是既有 flaky：
  以 `git worktree` 检出 `ad3db40` 做基线，基线 9 次失败 1 次，清理后的工作树
  9 次失败 1 次，且清理未改动 `internal/dataplane`；见 `legacy-cleanup.md`。
  CI run `49063290295` 的 macOS `host` job 首次也因它与
  `TestIPv6AndFragmentsAreDropped` 失败，`gh run rerun --failed` 重跑后 4 job 全绿；
  `host` job 未设 `continue-on-error`，所以这个 flaky 会让整次 CI 变红；
  已用条件屏障修复，见 `flaky-test-hardening.md`。
  `gh run view --json conclusion` 才是权威结论，`watch` 退出码曾不一致。
- 源码构建的 VM 镜像未注入版本，`/api/health` 报 `version=dev`。
- `brew services start` 有三条告警（`sudo` 非绝对路径、root:admin 归属、
  root 服务登录启动提示），沿袭旧公式写法，功能已验证正常。

## 抓包界面与 MCP 工具的检查（2026-12-24）

`desktop/mcp_test.go` 的工具清单断言含 `list_captured_packets`，并要求它标注
read-only；`capture_test.go` 覆盖抓包底座与 HTTP handler。
前端 `capture.js` 由 `make check-frontend`（`node --check desktop/dashboard/*.js`）
覆盖语法；视图注册在 `regions.js` 的 `TAB_VIEWS`，`TAB_IDS` 与键盘导航自动包含。
抓包页用独立的 2 秒轮询（`api.capture(since, limit)`），不影响 15 秒仪表盘刷新。

## 抓包 VM 观测点的检查（2026-12-24）

共享模块 `docker/capture` 由新的 `make check-capture`（`go vet` +
`go test -race -count=1`）覆盖：TCP/UDP/ICMP 与分片的解析、非法包拒绝、
关闭态不记录、环形缓冲的 `since`/`limit`/容量、pcap 头与记录、两个只读
handler 的 405；`BenchmarkNoteDisabled/Enabled` 给出单包采集点开销。
`go.work` 加入该模块，`desktop/go.mod` 与 `docker/go.mod` 用本地 `replace`
引用，因此 workspace、`GOWORK=off` 独立模块与 `./docker` 镜像构建上下文
三种模式都能解析；CI 的 `vm` job 加了 `make check-capture` 与
`make check-modules`。注意 `go work sync`（goreleaser 的 before hook 会跑）
会删掉两个 go.mod 里的本地 `require`（workspace 的 `use` 已覆盖），而
`./docker` 镜像上下文没有 `go.work`，会因「replaced but not required」失败；
`make check-modules` 用 `GOWORK=off` 复现这种构建，防止只在发布时才发现。

`docker/internal/dataplane/netstack_test.go` 的
`TestNetstackCaptureMirrorsBothEdges` 用真实 netstack 验证四个事件：
到隧道地址的 ping（入口 + 经 link 的出口）、到放行容器的 ping
（入口 + 直写 `out` 的 echo 中继出口），并断言 pcap 有记录；
`TestNetstackCaptureDisabledRecordsNothing` 验证关闭态零记录。
`docker/vm_capture_test.go` 覆盖 VM 只读 API（空环、事件、导出、405、
无环时 404）与 `capture` 字段经 desired-state 开关、周期性 reconcile
不丢失开关状态、没有该字段时关闭。
`desktop/capture_test.go` 现在是薄适配层的检查，另加
`TestListCapturedPacketsSources` 断言 MCP 的 `source=host|vm` 路径与
未知来源拒绝。

## 抓包整包导出与页面开关的检查（2026-12-24）

`docker/capture/capture_test.go`：`TestPCAPKeepsWholePackets`（1200 字节的包
整包进 pcap，头部与应用数据原样）、`TestPCAPTruncatesOnlyBeyondSnapLen`
（超过 1400 字节才截断，`orig_len` 为真实长度）、
`TestTurningOnClearsTheEarlierCapture`（由关到开清空环、序号延续、
重复设置已开状态不清空、关闭后仍可导出）。基准：关闭 1.32–1.33 ns/op，
开启 272–276 ns/op（120 字节包）、419–421 ns/op（1400 字节包）。

`desktop/capture_test.go` 的 `TestConfigCaptureSwitch` 走真实的
`handleAPIConfigBasic` → 配置文件 → `loadConfig` 链路：`capture:true` 写入
`capture on`，`capture:false` 删除该行且该行不存在时不报错；配置未变的重读
不会清空环；由关到开时清空。该测试顺带覆盖了路由注册：此前
`handleAPIConfigBasic` 有函数但没有 `mux.HandleFunc`，接口返回 404，
日志级别的「保存」按钮因此一直不可用，本次一并修复。

真实二进制的隔离实例验证（本机编译的 `kiri-link` 与 `kiri-link-vm`，
`-bind=false`、临时配置、独立端口）：
- 单独的 VM 实例：注入一个带 760 字节数据的 TCP 包，`/api/capture` 只有 1 个
  包头事件（不含任何包字节），导出的 pcap 记录 `incl_len=orig_len=760`，
  `tcpdump -A` 能直接读出注入的数据。
- 宿主 + VM 联动，CDP 操作真实页面：初始「未开启 / 开启抓包」；点按钮后
  配置文件出现 `capture on`，页面在热加载后变为「已开启 / 关闭抓包」，
  宿主环开启，VM 环经期望状态开启；再点变为「未开启」、配置行删除、两端
  关闭；再点开启后两端为空；用脚本让宿主接口失败时页面显示
  「宿主抓包接口不可达」，恢复后回到「已开启」；页面无未捕获脚本异常。
- 隔离实例里宿主与 VM 同机，VM 接口请求不经过隧道，没有隧道流量，
  所以「表格时间为本地时间」「真实流量下整包 pcap」「非零序号时重新开启
  清空」这三项在真实环境确认，结果见 `docs/packet-capture.md`「真实环境部署
  与复验」。

## 连接器自身接口流量标记的检查（2026-12-24）

`docker/capture/capture_test.go` 的 `TestOwnAPIIsMarkedNotDropped` 与
`desktop/capture_test.go` 的 `TestOwnAPIMarkedOnHostAndHiddenFromMCPByDefault`
覆盖标记规则与 MCP 的 `include_api`；真实环境的页面与接口验证见
`docs/packet-capture.md`「连接器自身接口流量的标记与默认隐藏」。

## 功能开关、会话级开始/停止与表达式的检查（2026-12-24）

`docker/capture/filter_test.go` 覆盖 tcpdump 风格表达式的优先级、隐式 and、
括号、not、src/dst、host/net/port/proto 与非法表达式拒绝；
`TestRingFilterKeepsOnlyMatchingPackets` 断言被过滤的包既不进事件也不进
pcap。`desktop/capture_test.go` 的 `TestConfigCaptureSwitch` 走真实的
「配置行 → 功能开关 → `/api/capture/state` 开始/停止 → 表达式过滤 →
功能停用级联停止」链路，并覆盖运行中改范围被拒绝、无效 target/表达式、
功能未启用时拒绝开始。`docker/vm_capture_test.go` 的
`TestDesiredStateAppliesCaptureFilter` 断言 VM 用同一表达式过滤、无效表达式
会使收敛报错并停掉采集。

真实环境验证见 `docs/packet-capture.md`：功能开关与开始/停止分离、快捷字段
拼表达式、两端 `not port 2522` / `port 2522` 的过滤效果、pcap 只含匹配包、
运行中改范围被拒、功能停用级联停止。

## snaplen、-c、计数口径与 latest 语义（本次）

`docker/capture/capture_test.go` 的 `TestSnapLenLimitAndCount` 覆盖会话
snaplen 进入 pcap 头与记录、达到上限自动停且不清空环、`count` 与 `latest`
的区别；`desktop/capture_test.go` 的 `TestCaptureSessionOptions` 覆盖
snaplen/limit 的校验与生效；`docker/vm_capture_test.go` 断言 VM 的 snaplen
跟随期望状态。`netstack.noteTraffic` 统一入口/出口/中继 echo 的按网段计数，
删除了因此不再使用的 `srcOf`。

真实环境验证（两端部署本轮代码）：`snaplen=64` + `limit=20` 自动停、
pcap 头与记录一致、VM 经期望状态同步停止；3 个 ping 后
`172.18.0.0/16` 的 in/out 各 +252；`count` 与 `latest` 的区别。
交替 6 轮的 API 吞吐中位数 799（关）/803（开）req/s，波动大，
不作为性能结论，见 `docs/packet-capture.md`。
