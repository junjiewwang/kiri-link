# Fix registry

仓库内记录（随代码提交）。每个已合并的修复一条，newest first；`Check` 写出守住它的检查名，
写法参考 Kiri 的 `docs/fix-registry.md` 与 `tests/regressions.tsv`。

## Fixes

### netstack: Run 与 Close 的数据竞争（unreleased，已修）
- Fixes: CI run `49059042356` 的 macOS `host` job 在
  `go test -race -count=1 ./...` 下报
  `TestUDPToAnUnlistedDestinationIsDroppedWithoutDialing: race detected during execution of test`；
  `Netstack.Close()` 在 `sync.Once` 内把 `listeners` 置空，与 `Netstack.Run()` 遍历
  同一字段并发。改为 `NewNetstack` 之后该切片不再可变，`sync.Once` 仍保证只关一次。
  用 HEAD 版本对照复跑，3 次里 1 次复现该 race；修复后目标用例 `-count=10` 全过、
  完整 `internal/dataplane` 套件连续 3 次通过。
- Caused by: -
- Check: `go test -race -count=1 ./internal/dataplane`、CI `host` job 的
  "test VM packages on macOS" 步骤

### docs: tap 信任与 tap 名（unreleased）
- Fixes: 自有 tap 改名后 `brew services info` 报 `Refusing to load ... from untrusted tap`；
  同时文档仍写旧 tap 名。信任由本地路径记录改为 tap 名，快速开始补 `brew trust`。
- Caused by: -
- Check: `brew services info kiri-link`、`brew trust --json=v1`、CI `public docs secret scan`

### docs: NOTICE 自引用归因（unreleased）
- Fixes: `NOTICE` 首段把派生来源写成本项目自己的 GHCR 路径，抹掉了上游作者署名；
  改回 `wenjunxiao/mac-docker-connector`，并在 README 增加致谢与灵感来源。
- Caused by: -
- Check: 人工核对 `NOTICE` 与 `LICENSE` 版权行、CI `public docs secret scan`

### ci: Linux 网关 wire 套件环境敏感（unreleased，未修）
- Fixes: 继承来的 `docker/internal/dataplane/gateway_test.go` 在 Linux 上依赖 raw socket
  时序，hosted runner 间歇失败；Linux 跑确定性包、macOS 跑整个 VM 模块，
  Linux wire 套件保留为 `continue-on-error` 的可见步骤。根因仍是遗留项。
- Caused by: -
- Check: `go test -race -count=1 ./internal/dataplane`（Linux 可见步骤，非阻断）

### ci: host 模块在 Linux runner 上 vet 失败（已修）
- Fixes: `desktop/` 只有 `net_darwin.go`/`net_windows.go`，ubuntu runner 报
  `undefined: setup`；host 检查移到 `macos-latest`。
- Caused by: -
- Check: CI `vet and test (host)`（macos-latest）

### ops: 旧容器命令含已删除的 `-dataplane`（已规避）
- Fixes: 现网 `desktop-connector` 启动参数带 `-dataplane netstack`，新 `kiri-link-vm`
  已无该 flag；全量替换时用新镜像的默认命令，不复用旧命令。
- Caused by: -
- Check: `docker inspect kiri-link-vm` 的 `Config.Cmd`、`/api/health`

### ops: 启动瞬间期望状态同步超时（瞬态，未修）
- Fixes: 新宿主机服务起来时首次 `load-config` 因 VM 尚未可达超时，随后
  `vm-reachable` 重试成功；属启动瞬态，未改代码。
- Caused by: -
- Check: `/opt/homebrew/var/log/kiri-link.log`、`/api/reconcile/status`
