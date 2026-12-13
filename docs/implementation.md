# Kiri Link：独立开源项目实施记录

`docs/` 采用扁平的主题式文档组织（与 Kiri 仓库一致）：只保留当前有效的文档，
不保留按日期归档的历史开发日志。本文是唯一的需求、进展、未完成项与遗留问题记录。

## 需求与决定（用户确认）

1. 全新仓库 `junjiewwang/kiri-link`，不继承旧仓库的 git 历史。
2. `LICENSE` 保留上游版权行并追加 `Copyright (c) 2025-2026 junjiewwang`。
3. 删除旧 VM tun 数据面、`vm-link`、token/expose，以及 `scripts/`、`skills/`。
4. brew tap / GHCR / releases 用 `junjiewwang` 账号；tap 为 `junjiewwang/tap`。
5. 明确致谢 `wenjunxiao/mac-docker-connector` 及原作者的灵感与知识，README 关联 Kiri。
6. `docs/` 不保留历史日志，只保留新的文档，参考 Kiri 的扁平主题式管理方式。
7. 本机做全量替换验证：不保留 `desktop-connector` 旧容器与旧服务。

## 取证

- 上游 `wenjunxiao/mac-docker-connector`：MIT、262 stars / 48 forks、`pushed_at=2022-06-02`、
  未 archived（GitHub API）。
- 源仓 69 提交：上游作者 21 个、`junjiewwang` 48 个；上游最后提交 `99c31d1`
  （2022-06-02），本人首个提交 `1662805`（2025-09-10）。
- `LICENSE` 要求「版权声明与许可声明随副本保留」，故上游行不可删。
- Mac 端 TUN 不能删：netstack 只替换 VM 端数据面；`ARCHITECTURE.md` 说明两端仍沿用
  上游的 UDP 隧道协议（含心跳与遗留控制帧）。
- `route ... expose` 标记与 token/expose 是两套东西，MCP 与期望状态仍在用，保留。
- 历史日志脱敏扫描：0 个用户目录绝对路径、0 个邮箱、无凭据值；`token` 命中均为
  配置键名/API 路径/design tokens。这些日志现已删除。
- Kiri 仓库的 `docs/` 为扁平主题式（如 `features.md`、`development.md`），
  版本发布说明集中在 `docs/releases/`；无按日期归档的开发日志。
- 本机旧容器 `desktop-connector` 的命令含 `-dataplane netstack`，而新二进制
  `docker/main.go` 已无该 flag；两者都用 `--network host` 与 2521/2522，不能并存。

## 实施进展

- [x] **S0**：全新目录 + `git init -b main`；LICENSE/NOTICE/THIRD_PARTY_NOTICES/.gitignore。
- [x] **S1**：选择性导入（排除旧仓 `.git`/IDE 目录/`build`），删除遗留闭包：
  VM tun（`-dataplane` flag 与 tun 分支）、`vm-link`（link 管理、托管 iptables/route/DNS、
  SSE 与 links 端点）、token/expose（配置 case、handler、前端入口）、
  `scripts/`、`skills/`、Lima/minikube 部署脚本。品牌与 module path 全量替换，
  `go.work` 联合两模块，Go 指令对齐 1.25.0，版本可由 ldflags 注入。
- [x] **S2**：重写 README 与两个组件 README，新增 ARCHITECTURE / API_CONTRACT /
  KIRI_COMPATIBILITY / LIMITATIONS / CONTRIBUTING / CHANGELOG，以及 CI、release、
  GoReleaser、issue/PR 模板。
- [x] **S3**：全量本地验收；远端仓库 `junjiewwang/kiri-link` 与 `junjiewwang/homebrew-tap`
  已创建并推送，CI 在 `dfdd1b9` 四个 job 全绿。
- [x] **S4**：修复 `NOTICE` 的自引用归因；README 增加致谢与灵感来源、关联 Kiri；
  tap 名同步为 `junjiewwang/tap` 并补信任说明；`docs/` 改为扁平主题式；
  同步所有文档引用与 CI 的文档布局检查。
- [x] **S5**：本机全量替换真实验证（见下）。

## 验证证据（2026-12-13）

- 两模块 `go vet ./...`、`go test -race -count=1 ./...` 全过；交叉构建
  darwin/arm64、windows/amd64、linux/arm64 成功；`node --check` 与 `bash -n` 通过。
- 公式：`ruby -c`、`brew audit junjiewwang/tap/kiri-link`、`brew style` 通过；
  `brew install --build-from-source junjiewwang/tap/kiri-link` 成功，
  `/opt/homebrew/bin/kiri-link` 就位。
- Kiri 侧：镜像 `kiri-link-vm:netstack` 由 `docker/Dockerfile` 构建；旧容器先停后删，
  新容器 `kiri-link-vm` 用 `-mode service -docker-socket /var/run/docker.sock`、
  `--network host`、只读 socket 挂载、`--restart always` 启动；`/api/health` 返回
  `dataplane=netstack, mode=service, status=ok, version=dev`。
- Mac 侧：`brew trust junjiewwang/tap` 后 `sudo brew services start kiri-link` 成功，
  旧 `sh.brew.docker-connector` plist 被移除，新 `sh.brew.kiri-link` 以 root 运行
  `/opt/homebrew/opt/kiri-link/bin/kiri-link -config /opt/homebrew/etc/kiri-link.conf`。
  配置从旧 `docker-connector.conf` 迁移：9 条 `route`、1 个 `iptables` 网段对、
  `container-dns docker` 与端口 53534；去掉 `vm-link`、`pong` 与旧注释。
- 联动：日志显示 `utun0`、9 条内核路由、`/etc/resolver/docker` 指向
  `192.168.252.2:53534`，期望状态 `routes=9 pairs=1` 同步成功；VM 的
  `/api/reconcile/status` 与 `/api/dataplane/status` 目标网段一致。
- 端到端：Mac 直连 `172.18.0.5:8080` 返回 200（0.028s），`172.19.0.2:4318` 返回
  404（可达）；新二进制 MCP `get_status` 报告 `configured_routes=9`、
  `vm_route_prefixes=9`、`vm_reachable=true`、`container_dns_listening=true`、
  `mac_missing_routes=0`、`gateway_running=true`。
- 文档：CI 的 docs 秘密扫描与扁平布局检查在本地复跑通过；仓库内无残留
  日期日志引用与旧 tap 名。

## 未完成 / 遗留

- 源码构建的 VM 镜像未注入版本，`/api/health` 报 `version=dev`；
  发布流程需决定是否用 ldflags 注入。
- `brew services start` 有三条告警：`sudo` 作为 ProgramArguments 首项（brew 认为
  不是绝对路径）、部分路径被改为 root:admin、root 服务不应在登录时启动。
  这些沿用自旧公式的写法，功能已验证正常，但是公式侧可优化项。
- 用户级 `brew services info kiri-link` 对 root 服务显示 `Running: ✘`，
  需用 `sudo brew services list` 查看。
- 启动瞬间首次期望状态同步因 VM 尚未可达报 `load-config` 超时，随即
  `vm-reachable` 重试成功；属启动瞬态，未改动代码。
- 旧 `docker-connector` 公式与其配置、旧 `desktop-connector:netstack*` 镜像仍在本机
  （服务已停、容器已删），是否卸载/删除待确认。
- Kiri 的 UDP 代发依赖 `libracoder/kiri#1329`，PR 仍 `mergeable_state=blocked`。
- Linux 网关 wire 测试是继承来的环境敏感用例：Linux 跑确定性包、macOS 跑整个 VM
  模块，Linux wire 套件保留为 `continue-on-error` 的可见步骤；修
  `docker/internal/dataplane/gateway_test.go` 的清理竞态是后续工作。
- `hosts` / `proxy` 旧配置、`pong` 基础配置项与 `docker/infra_network.go` 里的
  kubectl/minikube 辅助函数仍保留（不再有消费者或不在本次删除范围），是清理候选。
