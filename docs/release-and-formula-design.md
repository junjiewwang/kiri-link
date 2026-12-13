# Release 与公式同步的重新设计

仓库内的实施记录（随代码提交）。

## 需求

发 `v0.1.0`，把公式从 commit 归档切到 release tarball，并重新设计公式与 release
之间的同步机制，让后续发版不再靠手工改 url / sha256 / revision。

## 现状证据

- `.github/workflows/release.yml` 由 `push: tags: ['v*']` 触发，两个 job：
  GoReleaser 出 4 个二进制归档 + `checksums.txt`，`docker/build-push-action` 推
  GHCR 镜像。`.goreleaser.yaml` 没有 `brews` section，工作流也没有 tap 步骤，
  所以打 tag 不会自动更新公式。
- `junjiewwang/homebrew-tap` 的公式是源码构建（`depends_on "go" => :build`）、
  自己写 `etc/kiri-link.conf`、并用 `service do` 定义 root launchd 服务；
  GoReleaser 的 `brews` 生成的是二进制 bottle 风格公式，两者结构不兼容。
- `brew audit` 对 `run ["sudo", opt_bin/"kiri-link", ...]` 会报两项：
  `formula_cellar_checks.rb` 的 `check_service_command` 用
  `File.exist?(formula.service.command.first)` 检查第一项，`check_plist` 又检查
  keg 内 plist 的 `ProgramArguments` 第一项；`sudo` 是相对命令名，被判不存在。
  这正是交接文档里「sudo 非绝对路径」的历史告警。

## 设计决策

- **单一入口 + 幂等脚本**：`deploy/bump-formula.sh` 以 tag 为唯一输入，算归档
  sha256、改 url/sha256、删 revision、`brew audit`/`style`、提交推送 tap；
  内容不变时跳过提交，可用 tap 的 git 回滚。默认操作 `brew --repository` 指向的
  clone（brew 实际读取的那份），避免两个 clone 手工不一致。
- **不用 GoReleaser `brews`**：会放弃源码构建、service block 与配置写入，
  改动面大且要重做 root 服务定义。
- **不用跨仓库自动推送**：release workflow 要写另一个仓库需 `TAP_TOKEN` 之类的
  secret；不臆造凭据，把自动化停在「发布后跑一个脚本」，把 SOP 写进
  `CONTRIBUTING.md`。将来要全自动，可在 tap 仓库加监听 `release` 事件的 workflow。
- **修 service block**：`run` 第一项改成 `opt_bin/"kiri-link"` 绝对路径，
  root 服务由 `sudo brew services start` 以 root 安装 plist 保证，去掉冗余的
  `sudo`，让 audit 全绿并消除历史告警。

## 实施进展

- [x] CHANGELOG 转正式发布、`v0.1.0` tag、release 产物与 GHCR 镜像验证
- [x] 公式切到 tag tarball、本机重装并重启服务
- [x] service block 修正、幂等脚本、发布 SOP 与设计记录
- [x] 全套检查、提交推送、CI 复验

## 验证证据

- release run `49070767249` 的 `binaries` / `image` 两 job 全绿；
  `v0.1.0` release 带 4 个 `kiri-link_0.1.0_<os>_<arch>.tar.gz` 与
  `checksums.txt`，GHCR 的 `v0.1.0` / `latest` manifest 均可查，
  tag source tarball 返回 200、sha256 为 `e5667540...d199fe`。
- tap 提交 `54aabcd`（切 tag tarball、去 revision）与 `53d6b62`
  （service 用绝对路径），`brew audit` / `brew style` / `ruby -c` 全通过；
  keg plist 与 `/Library/LaunchDaemons` plist 的第一项都是
  `/opt/homebrew/opt/kiri-link/bin/kiri-link`；`brew list --versions` 只剩 `0.1.0`。
- `deploy/bump-formula.sh --dry-run` 打印正确 tag/version/sha256；
  实际执行一遍输出「公式已是 v0.1.0，无需提交」，验证幂等。
- 本机：root 服务重启后 `client_connected=true`、reconcile 9 routes、
  `172.18.0.5:8080` 返回 200；MCP `initialize` 返回
  `serverInfo {name: kiri-link, version: 0.1.0}`。
- 全套检查：两模块 vet/test -race、dashboard JS 语法、`deploy/*.sh` 语法、
  根文档与 docs 秘密扫描、三平台交叉构建、`git diff --check` 全通过。

## 未完成 / 遗留问题

- 真正的全自动同步需要跨仓库 secret 与 tap 侧 workflow，未实施。
- 本机 VM 端仍用 `deploy-kiri.sh` 本地构建的 `kiri-link-vm:netstack`，
  没有切到 GHCR 的 `v0.1.0` 镜像；发 release 不等于自动部署。
- Kiri PR 1329 是硬依赖，发布时查到 `state=open`、`merged=false`、
  `mergeable_state=dirty`，用户仍需该 PR 合入才能使用。
