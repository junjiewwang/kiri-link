# Kiri Link

**Host ↔ Kiri VM 的网络伴侣。** 让 macOS 宿主机按容器 IP 或容器名访问 Kiri 里运行的容器，
让不同容器网段之间的容器互通，并把这套能力交给 dashboard 和 MCP 工具操作。

Kiri Link 是 `wenjunxiao/mac-docker-connector` 的独立派生项目（MIT，见 `LICENSE`/`NOTICE`）。
上游最后一次提交是 2022-06-02；本项目从 netstack 数据面、网桥网关、容器名解析、dashboard
和 MCP 工具这一整套能力开始独立维护。

## 为什么需要它

Kiri 解决了「在 Mac 上跑容器」，但它的转发防火墙会丢掉内核转发的跨网段流量，自带的
`<容器名>.kiri.local` 只走 80/443。Kiri Link 补上的是：

| 能力 | 说明 |
|---|---|
| netstack 数据面 | VM 端用用户态协议栈终结 TCP/UDP/ICMP 并本地拨号，不需要 `NET_ADMIN` 或 `/dev/net/tun` |
| 跨子网网桥网关 | `iptables A+B` 网段对 → 每个网桥的用户态网关；`untested/dropped/forwarded/rejected` 判定与复测 |
| 按容器名访问 | `<容器名>.docker`、`<service>.<project>.docker`（端口 53534），任意 TCP/UDP 端口 |
| 期望状态控制面 | 宿主机配置 → `routes` + `iptables_pairs` → VM 收敛，30 秒重推 |
| Dashboard | 路由校验、容器清单、子网拓扑、网关状态（`/`，仅回环） |
| MCP | `kiri-link mcp` 暴露 11 个 stdio 工具，供 IDE/Agent 查询与写入 |

## 架构

```
macOS 宿主机                                  Kiri VM
┌───────────────────────────┐              ┌──────────────────────────────┐
│ kiri-link (root 服务)      │   UDP 隧道   │ kiri-link-vm (host 网络)      │
│  ├─ TUN 设备 / 内核路由    │◄────────────►│  ├─ netstack 用户态栈         │
│  ├─ Dashboard 127.0.0.1:2521│  2521      │  ├─ HTTP API 127.0.0.1:2522  │
│  ├─ container-dns :53534   │              │  ├─ 网桥网关 / 网段对状态机   │
│  └─ MCP (stdio, 仅回环)    │              │  └─ Docker socket 容器清单    │
└───────────────────────────┘              └──────────────────────────────┘
```

宿主机配置是唯一策略来源：`route`/`iptables`/`container-dns` 行 → 期望状态 → VM 收敛。
细节见 `ARCHITECTURE.md` 与 `API_CONTRACT.md`。

## 快速开始（Kiri）

前置条件见 `KIRI_COMPATIBILITY.md`：**需要 Kiri 提供 `host.docker.internal` 的 UDP 代发**
（`libracoder/kiri#1329`，目前仍需维护者批准 CI）；`docker context kiri` 本机 socket 可用。

```bash
# 1) 部署 VM 端连接器（构建约 2 秒，健康检查失败自动回滚）
bash deploy/deploy-kiri.sh

# 2) 安装宿主机端（自有 tap）
brew tap junjiewwang/brew
brew install kiri-link

# 3) 配置放行网段 / 互通规则（示例）
#    /opt/homebrew/etc/kiri-link.conf
#      route 172.17.0.0/16
#      route 172.18.0.0/16
#      iptables 172.17.0.0/16+172.18.0.0/16
#      container-dns docker
```

打开 `http://127.0.0.1:2521/` 看 dashboard。Agent 接入用 `kiri-link mcp -port 2521`
（stdio，无鉴权，只连回环；配置示例见 `API_CONTRACT.md`）。

### 从旧项目迁移

新项目使用新的配置文件 `/opt/homebrew/etc/kiri-link.conf` 与新的服务名。复制旧配置时
删掉 `vm-link`、`token`、`expose` 行（这些功能已移除）；未知行只会告警，不会阻止启动。
`route ... expose` 是路由标记，不是旧功能，保留。IDE 里的 MCP 命令改成
`/opt/homebrew/bin/kiri-link mcp -port 2521`。

## 实测过的价值证据

- `172.17.0.3 → 172.19.0.2:4317` 打通前不通、`connect_subnets` 后通、删除后恢复不通
  （`docs/2026-12-11/desktop-mcp.md`）。
- TCP/UDP/ICMP 双向通，64MB 下载 61–145 MB/s（`docs/2026-12-10/bridge-gateway.md`）。
- 容器名可解析到 Elasticsearch 9300 等非 HTTP 端口（`docs/2026-12-10/handoff-dashboard.md`）。
- 11 个 MCP 工具在真实环境完整验收并复原（`docs/2026-12-11/desktop-mcp.md`）。
- 部署脚本约 3 秒完成替换并可回滚（`docs/2026-12-11/deploy-kiri.md`）。

## 已知边界

见 `LIMITATIONS.md`。特别注意：只在 Kiri 上验证过、原生 Linux Docker 未测；IP 分片与 IPv6
未实现；MCP 与 dashboard 只连回环、没有鉴权。

## 开发

```bash
go test ./...        # 在 desktop/ 与 docker/ 两个模块下（根有 go.work）
bash deploy/deploy-kiri.sh --dry-run
```

`docs/YYYY-MM-DD/` 是 fork 时期至今的开发日志，公开保留（已脱敏）；里面的旧项目名是历史记录，
当前代码与配置以本 README 及 `ARCHITECTURE.md` 为准。贡献方式见 `CONTRIBUTING.md`。

## 许可

MIT，见 `LICENSE`、`NOTICE` 与 `THIRD_PARTY_NOTICES.md`。
