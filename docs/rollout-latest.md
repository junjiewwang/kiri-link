# Rollout: 本机全部走新代码

仓库内的实施记录（随代码提交）。

## 需求

让本机运行态与 Homebrew 侧全部切到最新提交 `613cdd4`：

1. Homebrew tap 公式的源码归档与校验和指向新提交；
2. VM 端 `kiri-link-vm:netstack` 镜像与容器由新源码构建并替换；
3. root launchd 服务的宿主机二进制由新源码编译并重启。

## 判定依据

部署前的运行态（2026-12-13）：公式 pin 在 `dfdd1b9`（`version 0.1.0`），已安装二进制
构建于 10:32；root 服务约 10:44 启动；VM 镜像与容器创建/启动于 10:39，
`/api/health` 报 `version=dev`。均早于 11 点之后的源码提交，源码改动不会自动部署。
`65ec2ca` 删除了 UDP legacy control 帧，宿主机与 VM 必须成对更新。

## 实施进展

- [x] tap 公式指向 `613cdd4`（`url` / `sha256` / `revision 1`），推送到 tap 仓库并
  同步本地 tap clone；`ruby -c`、`brew audit`、`brew style` 通过
  （Homebrew 顺序要求 `sha256` → `license` → `revision`）。
- [x] `brew upgrade --build-from-source junjiewwang/tap/kiri-link`：
  `0.1.0` → `0.1.0_1`，`opt` 与 `bin` symlink 指向新 Cellar，二进制 12:44 构建。
- [x] VM 端：`deploy-kiri.sh` 从新源码构建 `kiri-link-vm:netstack` (`6d833c58b2a1`)，
  替换容器并保留回滚点 `b83c6d805e53`；健康检查通过。
- [x] 宿主机服务：通过本机 GUI 管理员认证重启 root 服务（非交互 `sudo` 与
  `launchctl kickstart` 都被拒），新进程 pid 16764、uptime 归零。
- [x] 端到端验证与记录文档更新。

## 验证证据

- 新宿主机 API：`/api/config` 顶层不再有 `hosts` / `proxies`，`basic` 不再有
  `pong`；`/api/status` 显示 `utun0`、10 条系统路由（9 条配置 + 1 条 extra）。
- 容器名解析：`/api/container-dns/status` 为 `listening=true`、`names_count=20`，
  `/etc/resolver/docker` 已写入。
- 期望状态收敛：约 30 秒重推后 `/api/vm/reconcile/status` 的 desired 为
  9 routes + 1 pair、无 last_error；`/api/vm/dataplane/status` 的 9 个
  destinations 与之一致，网关对 `172.18 ↔ 172.19`。
- 端到端：`172.18.0.5:8080` 返回 200（0.0065s），`172.19.0.2:4318` 可达。
- MCP：`initialize` 返回 `serverInfo {name: kiri-link, version: 0.1.0}`；
  `get_status` 报 `configured_routes=9`、`vm_route_prefixes=9`、
  `vm_reachable=true`、`container_dns_listening=true`、`mac_missing_routes=0`、
  `gateway_running=true`。

## 未完成 / 遗留问题

- 源码构建的 VM 镜像版本注入已另行实施，见 `vm-version-injection.md`。
- 公式 `version` 仍为 `0.1.0`，靠 `revision 1` 触发升级；打 release tag 后
  应按注释改用 release tarball 并重算 sha256。
- root 服务由 `sudo brew services` 管理；非交互终端无 sudo 时间戳，本次靠本机
  GUI 管理员认证完成重启，后续自动化部署仍需交互式认证。
- 用户级 `brew services info kiri-link` 对 root 服务显示 Running ✘，要用
  `sudo brew services list`。
- 公式 `version` 仍为 `0.1.0`，要触发 `brew upgrade` 需 bump `revision`。
