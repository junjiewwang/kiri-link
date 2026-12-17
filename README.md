# Kiri Link

**Host ↔ [Kiri](https://github.com/libracoder/kiri) VM 的网络伴侣。** 让 macOS 宿主机按容器 IP 或容器名访问 Kiri 里运行的容器，
让不同容器网段之间的容器互通，并把这套能力交给 dashboard 和 MCP 工具操作。

Kiri Link 是 `wenjunxiao/mac-docker-connector` 的独立派生项目（MIT，见 `LICENSE`/`NOTICE`），
在 netstack 数据面、网桥网关、容器名解析、dashboard 和 MCP 工具这一整套能力上独立维护。

## 致谢与灵感来源

Kiri Link 站在 [Wenjun Xiao 的 mac-docker-connector](https://github.com/wenjunxiao/mac-docker-connector)
之上，感谢原作者把这些设计与知识以 MIT 开源：

- 宿主机 TUN 设备 ↔ VM 的隧道思路，以及含心跳与遗留控制帧的 UDP 线协议；
  `ARCHITECTURE.md` 明确这套线协议沿用至今。
- 用一份配置文件驱动 `route`/`iptables`/DNS 的控制方式，仍是宿主机侧唯一策略来源。
- MIT 授权让派生成为可能；`LICENSE` 保留 `Copyright (c) 2020 Wenjun Xiao`，
  `NOTICE` 记录派生关系与分叉点。

上游最后一次提交是 2022-06-02。netstack 数据面、网桥网关、容器名解析、dashboard 与
MCP 工具是在这套基础上独立发展的能力，不归功于上游。

## 与 Kiri 的关系

[Kiri](https://github.com/libracoder/kiri)（[官网](https://runkiri.com)、
[文档](https://docs.runkiri.com)）是 Apache-2.0 的独立容器运行时；Kiri Link 是它的
网络伴侣，不是官方组件，也未获其维护者背书。安装方式与 `docker context kiri` 见
[Kiri README](https://github.com/libracoder/kiri#readme)，兼容矩阵、依赖状态与端口见
`KIRI_COMPATIBILITY.md`。

## 为什么需要它

Kiri 解决了「在 Mac 上跑容器」，但它的转发防火墙会丢掉内核转发的跨网段流量，自带的
`<容器名>.kiri.local` 只走 80/443。Kiri Link 补上的是：

| 能力 | 说明 |
|---|---|
| netstack 数据面 | VM 端用用户态协议栈终结 TCP/UDP/ICMP 并本地拨号，不需要 `NET_ADMIN` 或 `/dev/net/tun` |
| 跨子网网桥网关 | `iptables A+B` 网段对 → 每个网桥的用户态网关；`untested/dropped/forwarded/rejected` 判定与复测 |
| 按容器名访问 | `<容器名>.docker`、`<service>.<project>.docker`（端口 53534），任意 TCP/UDP 端口 |
| 期望状态控制面 | 宿主机配置 → `routes` + `iptables_pairs` → VM 收敛，30 秒重推 |
| Dashboard | 路由校验、容器清单、子网拓扑、网关状态、按网段速率（15 秒平均、自动单位）（`/`，仅回环） |
| MCP | `kiri-link mcp` 暴露 11 个 stdio 工具，供 IDE/Agent 查询与写入 |

## 架构

```mermaid
flowchart LR
  subgraph mac["macOS 宿主机"]
    app["浏览器 / CLI / IDE Agent"]
    conf["kiri-link.conf<br/>唯一策略来源"]
    host["kiri-link（root 服务）"]
    tun["TUN utun0 + 内核路由"]
    dns["container-dns :53534<br/>容器名.docker"]
    ui["Dashboard :2521 / MCP 11 工具"]
    conf --> host
    app --> host
    host --> tun
    host --> dns
    host --> ui
  end

  subgraph vm["Kiri VM（docker context kiri）"]
    relay["UDP 代发 :2521<br/>需合入 Kiri PR 1329"]
    vmb["kiri-link-vm（--network host）"]
    ns["netstack 用户态栈<br/>TCP/UDP/ICMP 本地终结"]
    gw["网桥网关<br/>iptables 网段对"]
    api["VM HTTP API :2522<br/>期望状态收敛"]
    net1["容器网段 172.18.0.0/16"]
    net2["容器网段 172.19.0.0/16"]
    relay --> vmb
    vmb --> ns
    vmb --> gw
    vmb --> api
    ns --> net1
    ns --> net2
    gw -.->|跨网段互通| net1
    gw -.->|跨网段互通| net2
  end

  tun <-->|"UDP 隧道 2521"| relay
  conf -.->|"routes + iptables_pairs，30 秒重推"| api
```

一眼看清价值：Mac 上的应用按**容器 IP 访问任意端口**（`tun` → UDP 隧道 → `netstack`），
用 `容器名.docker` 解析到容器地址（`dns`），并让两个容器网段经 `gw` 互通；
`kiri-link.conf` 是唯一策略来源，dashboard 与 MCP 只是读写这套状态的操作面。
细节见 `ARCHITECTURE.md` 与 `API_CONTRACT.md`。

**适不适合你**：需要 macOS + Kiri 且已合入
[#1329](https://github.com/libracoder/kiri/pull/1329)；只处理 IPv4，
原生 Linux Docker、IPv6 与 IP 分片未验证或未实现，dashboard/VM API/MCP 只连回环且无鉴权
（见 `LIMITATIONS.md`）。

## 快速开始（Kiri）

**硬性前置条件：Kiri 必须合入
[libracoder/kiri#1329](https://github.com/libracoder/kiri/pull/1329) 才能使用 Kiri Link。**
该 PR 提供 `host.docker.internal` 的 UDP 代发；连接器两端靠 UDP 隧道通信，未合入的
Kiri 构建无法把隧道数据转发到 Mac 回环，隧道就起不来。PR 目前
`mergeable_state=blocked`（需维护者批准 CI）。另需 `docker context kiri` 本机 socket
可用，依赖细节见 `KIRI_COMPATIBILITY.md`。

```bash
# 1) 部署 VM 端连接器（健康检查失败自动回滚）
bash deploy/deploy-kiri.sh                 # 从源码本地构建
# 或直接用已发布的镜像，无需本地构建：
bash deploy/deploy-kiri.sh --image=ghcr.io/junjiewwang/kiri-link-vm:v0.1.0

# 2) 安装宿主机端（自有 tap）
brew tap junjiewwang/tap
brew trust junjiewwang/tap          # Homebrew 默认要求信任非官方 tap
brew install kiri-link
sudo brew services start kiri-link # root 服务，需要 TUN 权限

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
删掉 `vm-link`、`token`、`expose` 行（这些功能已移除）。上游遗留的 `hosts`、
`proxy`、`pong` 行也已不再识别；未知行只会告警，不会阻止启动。
`route ... expose` 是路由标记，不是旧功能，保留。IDE 里的 MCP 命令改成
`/opt/homebrew/bin/kiri-link mcp -port 2521`。

## 实测过的价值证据

- `172.17.0.3 → 172.19.0.2:4317` 打通前不通、`connect_subnets` 后通、删除后恢复不通。
- TCP/UDP/ICMP 双向通，64MB 下载 61–145 MB/s。
- 容器名可解析到 Elasticsearch 9300 等非 HTTP 端口。
- 11 个 MCP 工具在真实环境完整验收并复原。
- 部署脚本约 3 秒完成替换并可回滚。
- 本机全量替换后，Mac 直连 `172.18.0.5:8080` 返回 200、跨网段 `172.19.0.2:4318` 可达；
  9 条路由与 1 个网段对由新宿主机端推送到新 VM 端收敛。

以上测量来自真实环境验收，公开发布的能力与边界以 `README.md`、`LIMITATIONS.md`
与 `KIRI_COMPATIBILITY.md` 为准。

## 已知边界

见 `LIMITATIONS.md`。特别注意：只在 Kiri 上验证过、原生 Linux Docker 未测；IP 分片与 IPv6
未实现；MCP 与 dashboard 只连回环、没有鉴权。

## 开发

```bash
make check            # 完整检查：vet、race 测试、语法、文档、交叉构建、diff
make help             # 列出所有检查项
bash deploy/deploy-kiri.sh --dry-run
```

`docs/` 随仓库维护 `features.md`、`fix-registry.md`、`testing.md` 三份主题记录，
本地实施记录不入库。当前代码与配置以本 README 及 `ARCHITECTURE.md` 为准。
贡献方式见 `CONTRIBUTING.md`。

## 许可

MIT，见 `LICENSE`、`NOTICE` 与 `THIRD_PARTY_NOTICES.md`。
