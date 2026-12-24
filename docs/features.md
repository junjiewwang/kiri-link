# Features

仓库内记录（随代码提交）。公开发布的特性清单以 `README.md` 的能力表为准。
写法参考 Kiri 的 `docs/features.md`：只记当前支持什么，不记历史方案。

## Platform

- macOS 宿主机 + Kiri VM（`docker context kiri`）；Kiri 必须合入 PR 1329 提供
  `host.docker.internal` 的 UDP 代发。
- 宿主机侧是 root launchd 服务（`sh.brew.kiri-link`），VM 侧是 `--network host`
  的 `kiri-link-vm` 容器；无需 `NET_ADMIN`、`/dev/net/tun`。
- 仅 IPv4；dashboard / VM API / MCP 只连回环，无鉴权。

## What works

- **容器 IP 访问**：宿主机按容器 IP 访问任意 TCP/UDP 端口，VM 侧 netstack
  终结 TCP/UDP/ICMP 会话并从连接器进程本地拨号。
- **容器名解析**：`container-dns docker` + 端口 53534，`/etc/resolver/docker`
  指向隧道本机地址；`<容器名>.docker` 与 `<service>.<project>.docker`。
- **跨网段互通**：`iptables A+B` 网段对 → 每个网桥的用户态网关，状态
  `untested/dropped/forwarded/rejected` 与 `-gateway-reprobe` 复测。
  互通规则表格新增「速率」列：叠放 A→B / B→A 两条 56×24 sparkline
  （共用 Y 轴）+ 双向合计的自动单位数值，hover 看放大图；口径写在表格下方，
  不含内核直接转发的流量。
- **期望状态控制面**：`kiri-link.conf` 的 `route`/`iptables`/`container-dns`
  行 → `{routes, iptables_pairs}` → VM 收敛，30 秒重推。
- **Dashboard**：路由校验、容器清单（按 VM 选中的地址所在网段分组，组标题带网桥名
  与容器数，其它网段标在地址列）、子网拓扑、网关状态（`:2521`，仅回环）。
  拓扑边用颜色/线型/箭头表示检验状态，图例常驻状态短标签；hover 看状态长标签、
  依据全文、检验中与时间，点击边复测；节点 hover 看该网段的错误、网关桥与可达网段。
  路由管理表格新增「速率」列：每行叠放 IN/OUT 两条 56×24 sparkline（共用 Y 轴）
  + 竖排两行自动单位数值，hover 看当前值与近 1 小时峰值；口径写在表格下方，
  不含子网间/内核转发流量。
  信号带的「流量 / 15S 采样」把 IN/OUT 数值对称显示并叠两条 sparkline。
  任意小图 hover 会弹出带坐标轴刻度的放大图，鼠标移到曲线上显示该时刻数值。
  VM 容器内按自然 15 秒边界（`:00/:15/:30/:45`）采样并保留近 1 小时
  （`/api/dataplane/history`），所以曲线点时钟是整刻度；刷新页面、
  关闭页面、多浏览器都看同一份；`deploy-kiri.sh` 替换容器会清空这份文件。
- **抓包（默认关闭）**：`capture on` 后，宿主 TUN 的读写循环把每个 IPv4 包
  头解析为事件（方向、协议、五元组、长度、TTL、分片偏移），存入 2000 条的
  内存环形缓冲，每个包最多保存 1400 字节（隧道 MTU，一环约 2.8 MB）。
  `/api/capture` 支持 `since`/`limit` 增量读取，`/api/capture/export`
  导出经典 pcap（LINKTYPE_RAW），保存完整数据包（含应用内容），超过 1400
  字节的包才截断（`orig_len` 为真实长度）。接口返回的只有包头。
  `capture on` 是功能开关（配置页可改，关闭时抓包页隐藏并停止进行中的抓包）；
  抓包页的「开始/停止抓包」是会话级的 `PUT /api/capture/state`，重启服务后
  不自动恢复。抓包范围用 tcpdump 风格表达式：可填接口、源/目的 IP 与端口
  由页面拼接，也可直接编辑；支持 ip/tcp/udp/icmp/proto/host/net/port、
  src/dst、and/or/not 与括号，两端用共享解析器编译后再采集，运行中不可改范围。
  由关到开时环清空，不会混入上一次的事件。关闭时采集点只有一次原子读。
  环形缓冲、IPv4 头解析、pcap 与只读 handler 都在共享模块 `docker/capture`，
  宿主与 VM 各只有一个实现，DEBUG 日志也复用其解析。
  `capture on` 经期望状态（`capture` 字段）同步到 VM，VM netstack 的隧道入口
  (`UDP->NETSTACK`) 与出口 (`NETSTACK->UDP`，含中继 echo) 镜像到同样的 2000 条环，
  暴露 `/api/capture` 与 `/api/capture/export`；宿主代理为 `/api/vm/capture*`。
  dashboard 抓包页可开启/关闭抓包、切换「宿主 TUN / VM netstack」，时间按本地
  时区显示，接口不可达时有提示；仪表盘查询 VM 接口产生的流量带 `api` 标记，
  页面默认隐藏（可勾选显示），MCP 默认也不返回（`include_api=true` 才返回），
  pcap 中仍然保留；MCP 用 `source=host|vm`；
  方向两两对应，用来定位隧道丢包。桥接网关的容器间流量与容器侧会话仍不在内。
- **MCP**：`kiri-link mcp -port 2521` 暴露 12 个 stdio 工具，供 IDE/Agent
  查询与写入；写入路径与 dashboard 共用同一套校验。
- **部署**：`deploy/deploy-kiri.sh` 一条命令构建并替换 VM 容器，健康检查失败自动回滚；
  `--image=REF` 改为拉取已发布的镜像（GHCR `v0.1.0` 等）再沿用容器配置替换；
  `deploy/deploy-desktop.sh` 编译并重启宿主机服务。

## Not covered

IPv6、IP 分片、原生 Linux Docker、Kiri compose 场景，见 `LIMITATIONS.md`。
