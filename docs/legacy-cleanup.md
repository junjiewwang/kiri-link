# Legacy cleanup: 移除与 kiri-link 无关的旧功能

仓库内记录（随代码提交）。需求来源：用户要求「完全移除与 kiri-link 无关无用的功能」，
范围由 Obsidian `需求与方案/kiri-link-上下文与交接.md` 第 7 节的运行态证据确定，
并确认为「彻底删除（含 UDP legacy control 线协议）+ 一并删除误入库的旧编译产物」。

## 判定依据

运行态证据（交接文档第 7 节）：`/api/config` 返回 `hosts=""`、`proxies=null`、
`pong=false`；宿主机日志为 `Prepared 0 legacy control rules`；VM 容器日志无
`legacy control` / `dns listen` / `dns command`；无 proxy 监听。即代码仍有消费者，
但配置与运行态全空，属上游 `mac-docker-connector` 遗留能力。

必须保留：`route ... expose` 是 MCP 与期望状态在用的路由标记；Mac 端 TUN 数据面；
container-dns（本项目自有的容器名解析）；VM API 反向代理（`httputil.ReverseProxy`）。

## 变更清单

1. desktop：删除 pong / hosts / proxy 的全局与 flag、配置解析与 JSON 字段、
   三个隐藏端点（其中 `/api/config/basic` 仅保留 loglevel）、`desktop/proxy.go`、
   `loadHosts` / `appendConfig` / `sendLegacyControls` 与控制包接收。
2. dashboard：删除 pong 选择、「高级 / 旧功能」面板、hosts/proxy 控件与 actions、
   `api.js` 中 hosts/proxy 方法、`advancedOpen` 状态与 region key、错误方向文案。
3. VM：删除 `docker/legacy.go`、`docker/dns_server.go`、`main.go` 的 controls 分支、
   `internal/tunnel` 的 Control 帧解析（Kind / Commands / readControl / queued）
   与相关测试；`legacy_test.go` 的公共 helper `captureCommands` 移到
   `control_test.go`，供 `gateway_wiring_test.go` 继续复用。
4. 依赖：`go mod tidy` 移除不再使用的 `golang.org/x/net` 与 `songgao/water`。
5. 根文档同步：`ARCHITECTURE.md` 改为 heartbeat + packet 线协议说明、
   `API_CONTRACT.md` 补 `/api/config/basic`、`README.md` 迁移说明、
   `CHANGELOG.md` 记录移除项；`.gitignore` 增加旧二进制与 `go.work.sum` 规则。
6. 删除 3 个已入库的上游 Mach-O 产物（`desktop/desktop`、
   `desktop/docker-connector`、`docker/desktop-connector`），以及被 `bin/`
   忽略、未入库的 `desktop/bin/docker-connector`。

## 实施进展

- [x] 提交 netstack `Run`/`Close` 数据竞争修复（`ad3db40`），工作区干净后开始。
- [x] desktop 宿主机侧清理
- [x] dashboard 前端清理
- [x] VM 端与线协议清理
- [x] 残留引用、根文档、二进制清理
- [x] 全套本地检查、残留 grep 复核、记录更新

净效果：28 个跟踪文件变动，约 54 行新增 / 1103 行删除；仓库不再含 41MB 旧二进制。

## 验证证据

- `desktop`、`docker` 两模块 `go vet ./...` 通过；`go test -race -count=1 ./...`
  除下述既有用例外全绿；dashboard `node --check`、`deploy/*.sh` `bash -n`、
  根 `*.md` 秘密扫描、三平台交叉构建、改动文件的 `gofmt -l` 全通过。
- 残留 grep：只剩 `netstack_test.go` 中作为 TCP payload 的 `"pong"` 字符串，
  以及 `ARCHITECTURE.md` / `CHANGELOG.md` 中说明「已移除」的文字。
- `internal/dataplane` 的 `TestAnAnswerForAnAddressWhoseMACIsNotKnownIsDroppedNotGuessed`
  间歇失败（`stats.NoMAC` 期望 1）。用 `git worktree` 检出 `ad3db40` 做基线对照：
  基线 9 次里 1 次失败，当前工作树 9 次里 1 次失败，且本次改动未触及
  `internal/dataplane`（`git diff --name-only` 无该目录），判定为既有时序 flaky。

## 提交与 CI

- `ad3db40`（netstack race 修复）与 `65ec2ca`（本次清理）已推送到 `origin/main`。
- CI run `49063290295`：首次 `host` job 的 macOS VM 套件报
  `TestAnAnswerForAnAddressWhoseMACIsNotKnownIsDroppedNotGuessed` 与
  `TestIPv6AndFragmentsAreDropped` 两个时序用例失败，其余 3 job 成功；
  `gh run rerun --failed` 重跑后 conclusion=success、4 job 全绿。
  netstack `Run`/`Close` 数据竞争在两次运行中均未复现，修复已由 CI 复验。

## 未完成 / 遗留问题

- 彻底删除 Control 帧改变了从上游继承的 UDP 线协议：旧版本 VM 镜像 / 旧宿主机
  二进制之间不再互通 legacy control（该通道本就无消费者）。部署时需成对更新。
- Homebrew 公式仍 pin 在 `dfdd1b9`（version `0.1.0`），本机运行态不会随源码
  改动自动变化；需重新构建服务与 VM 镜像、升版本后才生效。
- `internal/dataplane` 的网关 wire 用例仍是既有时序 flaky（Linux CI 为
  `continue-on-error`），本次对照确认与清理无关，根因未定位。
