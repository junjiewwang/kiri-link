# Flaky test hardening 与 docs 版本化

仓库内的实施记录（随代码提交）。

## 需求

1. 彻底修掉 `docker/internal/dataplane` 的时序 flaky，让 CI 的 `host` job 不再
   因它变红（CI run `49063290295` 首次因此失败，重跑失败 job 才转绿）。
2. 把 `docs/` 纳入 git 管理，并同步根文档与 CI 的约定。

## 判定依据

失败日志（CI run `49063290295`）：`TestAnAnswerForAnAddressWhoseMACIsNotKnownIsDroppedNotGuessed`
报 `stats.NoMAC=0`，`TestIPv6AndFragmentsAreDropped` 报 stats 全 0；本机以 `git worktree`
检出 `ad3db40` 对照，基线 9 次失败 1 次、清理后的工作树 9 次失败 1 次，且改动未触及
`internal/dataplane`。根因不是生产逻辑，而是测试把「固定 sleep」当作异步屏障：
`Netstack.Run` 与网关 wire 的 goroutine 在繁忙 runner 上可能超过 100ms 未被调度，
于是读到尚未更新的计数器或 pair 状态。

## 变更清单

- 沿用仓库已有的 `waitFor` 条件等待约定，新增 `(*started).waitStats` 与
  `(*lab).waitStats`，把 netstack 与 gateway 测试里「固定静默窗口后读异步状态」
  的断言统一改为条件屏障；屏障条件用「至少达到」，原断言保留精确值以便诊断。
- `TestTheGatewayStaysOutWhereTheContainerWentOnWithTheHeldConnection`：把统计屏障
  前置到 pair 状态断言之前。
- `TestTheGatewayAnswersASynOfAPairOnceTheKernelIsSeenToDropIt`：等 pair 被判为
  `dropped` 后再发第二个 SYN，并把 `Reprobe` 设为 `time.Hour`，消除「300ms 后自动
  复测」造成的 `the second SYN was held too`（沿用 `TestRetestAsksForATestOnTheNextSyn`
  已有的写法）。
- `newLab` 的 cleanup 检查改为条件等待：bridge reader 关闭 echo socket 是异步的。
- `.gitignore` 移除 `docs/`；`CONTRIBUTING.md`、`README.md` 改为「随仓库维护」；
  CI 秘密扫描扩展到 `docs/*.md`；`CHANGELOG.md` 记录两条变更；四份 docs 头部措辞同步。

## 实施进展

- [x] 定位根因与既有 `waitFor` 约定
- [x] 条件屏障改造（两模块测试文件）
- [x] reprobe 与 cleanup 竞态修复
- [x] docs 纳入 git 管理与配套约定同步
- [x] 全套本地检查、记录更新、提交与推送

## 验证证据

- 关键四用例 `-race -count=30` 全绿；`internal/dataplane` 整包 `-race -count=1`
  连跑 8 次全绿；`docker` 模块 `go test -race -count=1 ./...` 全绿。
- `go vet ./internal/dataplane`、两模块 `go vet`/`go test -race -count=1 ./...`、
  dashboard `node --check`、`deploy/*.sh` `bash -n`、三平台交叉构建、改动文件
  `gofmt -l`、`git diff --check` 全通过。
- `*.md` 与 `docs/*.md` 通过 CI 同款秘密扫描正则。
- 推送后 CI run `49065318614` 一次通过：`host` / `frontend` / `scripts` / `vm`
  四 job 全绿；`host` 的 "test VM packages on macOS" 与 Linux 的
  "gateway wire tests on Linux" 步骤均为 success，未再重跑。

## 未完成 / 遗留问题

- Linux `vm` job 的 `internal/dataplane` 仍为 `continue-on-error`：run `49065318614`
  的该步骤 success，但只有一次 Linux 观察，取消该开关前建议再观察若干次；
  `gateway_wire_linux_test.go` 的 raw socket 时序假设未改动。
