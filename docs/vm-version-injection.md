# VM 镜像版本号注入

仓库内的实施记录（随代码提交）。

## 需求

让源码构建的 `kiri-link-vm` 镜像在 `/api/health` 里报出可辨识的版本，而不是固定的
`dev`；不打 release tag，也不改公式的版本机制。

## 判定依据

- `docker/main.go` 的 `var version = "dev"` 靠 `-ldflags "-X main.version=<tag>"`
  注入，`docker/vm_http_server.go` 把它放进 `/api/health`。
- `.goreleaser.yaml` 的 vm build 已注入 `{{.Version}}`，但 `docker/Dockerfile` 的
  `go build` 只有 `-s -w`；本地 `deploy/deploy-kiri.sh` 与 `.github/workflows/release.yml`
  的镜像构建都走这个 Dockerfile，且 release 工作流没有 `build-args`。
  因此打 tag 也不会自动修好镜像版本。
- `debug.ReadBuildInfo` 读 VCS revision 不可行：镜像构建上下文是 `docker/`，
  不含仓库根目录的 `.git`。

## 变更清单

- `docker/Dockerfile`：新增 `ARG VERSION=dev`，ldflags 加 `-X main.version=${VERSION}`。
- `.github/workflows/release.yml`：image job 传 `build-args: VERSION=${{ github.ref_name }}`。
- `deploy/deploy-kiri.sh`：用 `git rev-parse --short HEAD`（无 git 时兜底 `dev`）算出
  `VM_VERSION`，构建时传 `--build-arg`，并在日志里打印版本标记。

## 实施进展

- [x] 三处改动与语法检查、dry-run 预演
- [x] 全套本地检查、重新构建并替换容器、核对 `/api/health`
- [x] 记录文档与交接文档状态同步

## 验证证据

- 预演：`deploy-kiri.sh --dry-run` 打印 `版本标记: a2206a9` 与
  `docker build --build-arg VERSION=a2206a9`；`bash -n`、release workflow 的
  YAML 解析通过。
- 全套检查：两模块 `go vet` / `go test -race -count=1 ./...`、dashboard
  `node --check`、`deploy/*.sh` 语法、根文档与 docs 秘密扫描、三平台交叉构建、
  `git diff --check` 全通过。
- 部署：新镜像 `c3d0cb88a098`（回滚点 `6d833c58b2a1`），健康检查直接返回
  `{"dataplane":"netstack","mode":"service","status":"ok","version":"a2206a9"}`；
  经宿主机反代的 `/api/vm/health` 同样报 `a2206a9`。
- 收敛与回归：约 30 秒重推后 desired 为 9 routes + 1 pair、无 last_error，
  destinations 9 个；`172.18.0.5:8080` 返回 200（0.0082s），
  `172.19.0.2:4318` 可达；宿主机 `/api/config` 仍无 hosts/proxies。

## 未完成 / 遗留问题

- 公式仍靠 `revision 1` 触发升级、用 commit 归档；打 `v0.1.0` tag 后应改用
  release tarball、去掉 revision、重算 sha256，并把 `CHANGELOG.md` 的
  `0.1.0 (unreleased)` 改为正式发布。这属于发布决策，本次未做。
- release 工作流的 `build-args` 只在 push tag 时才会真正跑到，本地无法验证。
