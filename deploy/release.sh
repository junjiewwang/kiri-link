#!/bin/bash

# ============================================================
# 一次跑完 kiri-link 发版后的纯手动公式同步链路
# ============================================================
# 步骤：校验并打 tag → 等 release 产物 → 复用 bump-formula.sh 触发 tap
# → 等 tap workflow → 快进 brew 的 tap clone → 本机 upgrade/test。
# 不创建任何凭据；`sudo brew services restart` 仍需手工执行。
# 可重入：远端已有该 tag 时跳过打 tag，继续后续步骤。
#
# 用法:
#   bash deploy/release.sh vX.Y.Z [--dry-run]
#   --dry-run 只打印将执行的步骤，不访问远端、不改动本机
# ============================================================

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
source "${SCRIPT_DIR}/common.sh"

MAIN_REPO="junjiewwang/kiri-link"
TAP_REPO="junjiewwang/homebrew-tap"

TAG=""
DRY_RUN=false
for arg in "$@"; do
    case "$arg" in
        --dry-run) DRY_RUN=true ;;
        -h|--help)
            awk 'NR > 1 { if (NR > 5 && /^# ={10,}$/) exit; print }' "$0"
            exit 0 ;;
        -*) log_error "未知选项: $arg"; exit 1 ;;
        *) TAG="$arg" ;;
    esac
done

if [[ ! "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.]+)?$ ]]; then
    log_error "tag 需要形如 vX.Y.Z: ${TAG:-（未给）}"
    exit 1
fi
VERSION="${TAG#v}"

if [ "$DRY_RUN" = true ]; then
    log_info "DRY-RUN: tag=${TAG} version=${VERSION}"
    log_info "将依次执行（不实际运行）："
    for step in \
        "git fetch origin main --tags；检查工作区干净；检查 main CI" \
        "若远端无 ${TAG}：在 origin/main 上打 tag 并 push" \
        "gh run watch <最新 release run> --exit-status --interval 10" \
        "断言 release 含 checksums.txt 与两个 darwin 归档" \
        "bash deploy/bump-formula.sh ${TAG}（触发 ${TAP_REPO} 的 update-formula.yml）" \
        "定位并 gh run watch <tap 新 run> --exit-status --interval 10" \
        "快进 brew 的 tap clone 到 origin/main" \
        "brew upgrade junjiewwang/tap/kiri-link && brew test junjiewwang/tap/kiri-link"; do
        log_info "  - ${step}"
    done
    log_info "完成后按需要手工执行：sudo brew services restart kiri-link"
    exit 0
fi

log_step "同步远端并检查工作区"
run_cmd git -C "$PROJECT_ROOT" fetch origin main --tags
if [ -n "$(git -C "$PROJECT_ROOT" status --porcelain)" ]; then
    log_error "工作区不干净，先提交或清理"
    exit 1
fi
CI_CONCLUSION=$(gh api \
    "repos/${MAIN_REPO}/actions/workflows/ci.yml/runs?branch=main&per_page=1" \
    --jq '.workflow_runs[0].conclusion // "unknown"')
if [ "$CI_CONCLUSION" != success ]; then
    log_warn "main 最新 CI run 的 conclusion=${CI_CONCLUSION}（host job 常因 runner 容量 cancelled），请自行确认"
fi

log_step "确认并推送 ${TAG}"
if gh api "repos/${MAIN_REPO}/git/refs/tags/${TAG}" > /dev/null 2>&1; then
    log_info "${TAG} 已存在，跳过打 tag"
else
    run_cmd git -C "$PROJECT_ROOT" tag -a "$TAG" -m "$TAG" origin/main
    run_cmd git -C "$PROJECT_ROOT" push origin "$TAG"
fi

log_step "等待 release workflow 完成"
RID=$(gh api "repos/${MAIN_REPO}/actions/workflows/release.yml/runs?per_page=1" \
    --jq '.workflow_runs[0].databaseId')
RID_CONCLUSION=$(gh api "repos/${MAIN_REPO}/actions/runs/${RID}" --jq '.conclusion // "pending"')
if [ "$RID_CONCLUSION" = pending ] || [ "$RID_CONCLUSION" = "null" ]; then
    run_cmd gh run watch "$RID" --repo "$MAIN_REPO" --exit-status --interval 10
else
    # 重跑已有 tag 时会拿到历史 run；不把它的历史结论当成当前失败，
    # 产物是否就绪由下面的资产断言来判定。
    log_info "release run ${RID} 已完成（conclusion=${RID_CONCLUSION}），跳过 watch，以资产断言为准"
fi

log_step "断言 release 资产"
ASSETS=$(gh api "repos/${MAIN_REPO}/releases/tags/${TAG}" --jq '.assets[].name')
for asset in "checksums.txt" \
             "kiri-link_${VERSION}_darwin_arm64.tar.gz" \
             "kiri-link_${VERSION}_darwin_amd64.tar.gz"; do
    grep -qxF "$asset" <<< "$ASSETS" || {
        log_error "release 缺少资产: $asset"
        exit 1
    }
done
log_info "checksums.txt 与两个 darwin 归档齐全"

log_step "触发 tap 的公式更新"
BEFORE=$(gh run list --repo "$TAP_REPO" --workflow update-formula.yml --limit 1 \
    --json databaseId --jq '.[0].databaseId')
run_cmd bash "${SCRIPT_DIR}/bump-formula.sh" "$TAG"

# gh workflow run 不返回 run id，GitHub API 创建 run 有延迟；有限轮询（约 40s）。
TID=""
for _ in $(seq 1 20); do
    TID=$(gh run list --repo "$TAP_REPO" --workflow update-formula.yml --limit 1 \
        --json databaseId --jq '.[0].databaseId')
    [ "$TID" != "$BEFORE" ] && break
    sleep 2
done
if [ "$TID" = "$BEFORE" ]; then
    log_error "没有观察到新的 update-formula run，请到 tap 的 Actions 页确认"
    exit 1
fi
log_step "等待 tap run ${TID}"
run_cmd gh run watch "$TID" --repo "$TAP_REPO" --exit-status --interval 10

log_step "快进 brew 的 tap clone 并升级本机"
TAP_DIR="$(brew --repository junjiewwang/tap)"
run_cmd git -C "$TAP_DIR" fetch origin main
run_cmd git -C "$TAP_DIR" merge --ff-only FETCH_HEAD
run_cmd brew upgrade junjiewwang/tap/kiri-link
run_cmd brew test junjiewwang/tap/kiri-link

log_info "完成。root 服务需手工重启：sudo brew services restart kiri-link"
log_info "复验：curl -s http://127.0.0.1:2521/api/status | head -c 300"
log_info "      curl -s http://127.0.0.1:2521/api/vm/health"
