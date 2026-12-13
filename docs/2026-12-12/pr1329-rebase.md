# PR #1329 rebase 实施记录

> 2026-12-12。用户说“开始实施”，范围按上一轮 PR 分析里的“建议的下一步”：
> 把 `libracoder/kiri#1329` 的分支 rebase 到当前 main、解决冲突、推回 fork。
> 不评论 PR、不替维护者批准 CI。

## 需求

1. 把 `junjiewwang/kiri:feat/host-internal-udp` rebase 到 `libracoder/kiri:main` 当前 head。
2. 解决 `git merge-tree` 算出的 4 个冲突文件：
   `crates/kiri-init/src/linux/relay.rs`、`crates/kiri-proto/src/lib.rs`、
   `docs/fix-registry.md`、`tests/regressions.tsv`。
3. 跑本地可用的检查，推送后在 GitHub 上确认 `mergeable`。
4. CI 的 4 个 `action_required` 工作流需要维护者批准，这一步我做不了，如实报告。

## 进展

| 步骤 | 状态 |
| --- | --- |
| 核对 fork 权限、PR head、main head | 完成 |
| rebase 并解决 4 个冲突 | 完成（`5946190` 基于 `86dff63`） |
| 本地静态检查 | 完成 |
| `force-with-lease` 推送、验证 GitHub 合并状态 | 完成 |
| 让 CI 真正跑起来 | **做不了**：需要维护者批准 fork PR 的工作流 |

## 实施

- `git rebase main` 后解决 4 个文件，原则都是保留双方：
  - `relay.rs`：保留 main 把 `dead_one` 改成 `pub`（CRI 代码用它），同时把 PR 新增的
    `udp_peer: None` 字段补进结构体。
  - `kiri-proto/src/lib.rs`：把 `HOST_UDP_PORT = 1042` 放在其他 vsock 端口常量旁边，
    保留 main 新增的 `pub mod crilog;`。
  - `docs/fix-registry.md`：按“newest first”，PR 的 #1328 条目在最上，后面接 main 的两个新条目。
  - `tests/regressions.tsv`：main 的 3 行在前，PR 的 5 行追加在后。
- 提交人和提交信息保持原样，仍是 1 个提交；用 `--force-with-lease` 推到
  `junjiewwang/kiri:feat/host-internal-udp`（`f6dd514` → `5946190`）。
- 之后按用户要求发了一条 PR 评论（`issuecomment-7650732625`），@ 维护者说明已再次 rebase、
  本地检查结果，并请他批准并运行 4 个工作流。没有改 PR 描述、没有批准任何工作流。

## 验证结果

| 检查 | 结果 |
| --- | --- |
| PR 内容是否丢失 | 原来 PR 的增/删行与 rebase 后的增/删行逐行比对，0 差异 |
| 与 main 是否还有冲突 | `git merge-tree` 干净；GitHub `mergeable: true` |
| `python3 tests/lib/check-regressions.py` | 747 项，0 问题（main 比 PR 描述里的 723 多了 24 行） |
| `bash -n tests/e2e.sh`、`git diff --check` | 通过 |
| `cargo clippy -p kiri -p kiri-proto --locked` | 完成，145 条既有告警；解析位置后确认 0 条落在本 PR 改动的行上 |
| `cargo test -p kiri --bin kiri host_udp` | 4 passed, 0 failed |
| GitHub 状态 | head `594619065`，`mergeable=true`，`mergeable_state=blocked`；review 0、评论 2 条不变 |

## 第二次 rebase（main 合入 #1375 之后）

- 起因：main 从 `86dff63` 前进到 `2a02c52`（`fix(win): ... #1363`），只往两个 append-only
  注册表追加了 #1363 的条目和 2 行检查名，正好与本 PR 追加的位置相同 → `mergeable=false`。
  `git merge-tree` 显示只有 `docs/fix-registry.md`、`tests/regressions.tsv` 两个冲突，Rust 代码无冲突。
- 解法仍是保留双方：`docs/fix-registry.md` 按 newest-first 把 #1328 条目放在 #1363 之上；
  `tests/regressions.tsv` 先 upstream 的 2 行，再本 PR 的 5 行。
- 新 head `9c8e674`，基于 `2a02c52`，仍是 1 个提交；`--force-with-lease` 推送（`5946190` → `9c8e674`）。
- 验证：PR 的增/删行与上一版逐行比对 0 差异；6 个 Rust 文件与 `5946190` 逐字节相同；
  `git merge-tree` 干净；`python3 tests/lib/check-regressions.py` 749 项 0 问题；
  `bash -n tests/e2e.sh`、`git diff --check` 通过。Rust 检查未重跑（代码没变）。
- GitHub 现在 `mergeable=true`、`mergeable_state=blocked`；新 head 上 0 个 CI 运行，
  4 个工作流仍要维护者批准。提醒评论已发，维护者尚未回应。

## 未完成 / 遗留问题

1. **`mergeable_state=blocked`、新 head 上没有任何 CI 运行**：fork PR 的 4 个工作流
   仍是 `action_required`（维护者才能批准）。`gh pr checks` 因此显示无结果。
   需要维护者点“Approve and run workflows”后再看 CI 结论。
2. `kiri-init` 的 netns 集成测试需要 guest kernel，本地 Mac 没跑；PR 描述里说在 6.18.58 上跑过。
3. 全量 `cargo test -p kiri` 的既有失败没有复测（PR 描述说未改动的 main 上也有，7 个 / 9 个）。
4. 上一轮 PR 分析里“UDP 会话没有全局上限”的疑问仍然没有查证，适合评审时提出。
