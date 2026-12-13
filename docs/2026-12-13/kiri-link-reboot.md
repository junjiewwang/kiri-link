# Kiri Link：从 fork 转正为独立开源项目（实施记录）

## 需求与决定（用户确认）

- 全新目录 `<workspace>/github/kiri-link`（不继承旧仓库的 git 历史）。
2. `LICENSE` 保留上游版权行并追加 `Copyright (c) 2025-2026 junjiewwang`。
3. **删除**旧 tun 数据面、`vm-link`、token/expose，以及 `scripts/`、`skills/`。
4. brew tap / GHCR / releases 用 `junjiewwang` 账号。
5. **全新仓库**（不继承 git 历史），dated dev logs 公开，发布前脱敏。

## 取证

- 上游 `wenjunxiao/mac-docker-connector`：MIT、262 stars / 48 forks、`pushed_at=2022-06-02`、未 archived（GitHub API）。
- 源仓 69 提交：上游作者 21 个、`junjiewwang` 48 个；上游最后提交 `99c31d1`（2022-06-02），本人首个提交 `1662805`（2025-09-10）。
- `LICENSE` 要求「版权声明与许可声明随副本保留」，故上游行不可删。
- Mac 端 TUN 不能删：netstack 只替换 VM 端数据面（`docs/2026-12-10/netstack-dataplane.md:13,20`）。
- `route ... expose` 标记与 token/expose 是两套东西，MCP 与期望状态仍在用，保留。
- `docs/` 30 份日志扫描：0 个用户目录绝对路径、0 个邮箱、无凭据值；`token` 命中均为配置键名/API 路径/design tokens。

## 实施进展

- [x] **S0**：全新目录 + `git init -b main`；LICENSE/NOTICE/THIRD_PARTY_NOTICES/.gitignore。
- [x] **S1**：选择性导入（排除旧仓 `.git`/`.codebuddy`/`build`/IDE 目录），删除遗留闭包：
  VM tun（`docker/internal/dataplane/tun.go`、`-dataplane` flag、tun 分支）、`vm-link`
  （5 个 `link_*.go`、`link_manager.go`、`infra_iptables/route/dns.go`、
  `iptables_rule_utils*`、`auto_reconciler.go` 托管规则/路由/DNS、SSE 与 links/apply/revert
  端点）、token/expose（配置 case、`desktop/expose.go`、两个 handler、前端入口与动作）、
  `scripts/`、`skills/`、Lima/minikube 部署脚本、旧 README/GUIDE/DEBUG_GUIDE。
  品牌与 module path 全量替换；`go.work` 联合两模块，Go 指令对齐 1.25.0；
  `-ldflags "-X main.version=<tag>"` 注入版本。
- [x] **S2**：dev logs 脱敏（3 个文件：IDE 的 MCP 配置路径 → 「IDE 的 MCP 配置文件」、
  `.codebuddy/skills*` → 「IDE 技能目录」、带版本号的 Cellar 路径 → 通用路径）；
  重写 README 与两个组件 README，新增 ARCHITECTURE / API_CONTRACT / KIRI_COMPATIBILITY /
  LIMITATIONS / CONTRIBUTING / CHANGELOG，以及 CI、release、GoReleaser、issue/PR 模板。
- [x] **S3**：全量验收（见下）并回填本文档。

## 验证证据（本地，2026-12-13）

- 两模块 `go vet ./...`、`go test -race -count=1 ./...` 全过（desktop 4.96s；
  docker 及 4 个 internal 包 1.3–16.4s）。
- 交叉构建成功：darwin/arm64 16M、windows/amd64 14M、linux/arm64 12M；
  `-ldflags "-X main.version=0.1.0"` 的二进制 `mcp -h` 正常。
- `node --check` 全部 dashboard ES 模块、`bash -n` 全部 deploy 脚本通过；
  CI 的 docs 秘密扫描命令在 `docs/` 与根 `*.md` 上返回 clean。
- 品牌/遗留审计：代码、脚本、配置中无 `wenjunxiao/` 依赖、`desktop-docker-connector`、
  `LinkManager`、`-dataplane`、`NameTun`、`/api/config/token|expose`、`192.168.251`；
  `route ... expose` 标记保留（MCP 与期望状态仍在用）。
- 当前新仓库 152 个文件，`git status` 全部为未跟踪（全新仓库、尚未提交）。
- **远端首跑 CI 抓到一个 CI 配置缺陷**：`desktop/` 只有 `net_darwin.go`/`net_windows.go`，
  在 ubuntu runner 上 `go vet` 报 `undefined: setup`（本地 macOS 检查通过掩盖了它）。
  已把 host 检查拆到 `macos-latest`、VM 检查留在 `ubuntu-latest`。
- **第二次 CI 又暴露能力问题**：Linux 网桥网关的 echo socket 测试需要 `NET_RAW`，
  在 runner 上直接跑会报 `an echo socket was left open with its bridge`
  （交接文档本就要求 `--cap-add NET_RAW` 的 Linux 容器）。已把 VM 测试放进
  `golang:1.25` 容器并加 `--cap-add NET_RAW`，vet 与交叉构建仍留在 runner。
- **第三次 CI 仍偶发失败**：加上 NET_RAW 后只剩 1 个网关用例失败；本地 Kiri 用完全相同的
  容器命令跑两次，第一次另一个用例失败、第二次全过，说明是继承来的
  `gateway_test.go` 在 Linux 上的时序竞态（macOS 稳定，本次未改动该文件）。
  CI 改为显式重试一次，并在 `LIMITATIONS.md` 记为待修遗留。
- **重试也不稳定**：hosted Linux runner 上两次重试都失败、失败用例数在多次运行间变化
  （本地 Kiri 同样是间歇失败）。最终 CI 定型：Linux 跑确定性包、macOS 跑整个 VM 模块
  （网关 wire 套件在 macOS 稳定），Linux wire 套件保留为 `continue-on-error` 的可见步骤。

## 未完成 / 遗留

- **没有提交、没有推送、没有在 GitHub 上创建 `junjiewwang/kiri-link` 远端仓库**；
  也没有发布 GHCR 镜像或更新 `junjiewwang/homebrew-brew` formula——这些需要账号侧操作与用户确认。
- **没有部署到真实 Kiri**：`deploy/deploy-kiri.sh` 只做了语法检查，真跑会替换线上容器；
  `deploy/deploy-desktop.sh` 需要 sudo，完整流程未实跑。因此「新二进制在 Kiri 上联动」尚未验证。
- `hosts` / `proxy` 旧配置与 `docker/infra_network.go` 里的 kubectl/minikube 辅助函数仍保留
  （不在本次删除范围），是后续清理候选。
- `pong` 基础配置项仍保留（dashboard 可写），但已无消费者。
- 旧仓 `/opt/homebrew/etc/docker-connector.conf` 的 7 行 `vm-link` 未清理；新项目用
  `kiri-link.conf`，README 写了迁移说明。
- Kiri 的 UDP 代发依赖 `libracoder/kiri#1329`，PR 仍 `mergeable_state=blocked`
  （`docs/2026-12-12/pr1329-rebase.md:66-73`）。
