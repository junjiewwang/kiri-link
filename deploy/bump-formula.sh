#!/bin/bash

# ============================================================
# 手动重放 homebrew tap 的公式同步 workflow
# ============================================================
# 正常发版由 .github/workflows/release.yml 在 binaries 完成后发
# `kiri-link-release` repository_dispatch；tap 仓库的 update-formula.yml
# 负责校验 tag、取 checksums.txt、改双架构 url/sha256 并做 audit/style。
# 本脚本只用于补发或本地重放那一条 workflow_dispatch，不改公式文件。
#
# 用法:
#   bash deploy/bump-formula.sh [TAG] [--dry-run]
#   TAG 默认是当前仓库最新的 tag（如 v0.1.0）
# ============================================================

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
source "${SCRIPT_DIR}/common.sh"

TAG=""
DRY_RUN=false
for arg in "$@"; do
    case "$arg" in
        --dry-run) DRY_RUN=true ;;
        -h|--help)
            awk 'NR > 1 { if (NR > 4 && /^# ={10,}$/) exit; print }' "$0"
            exit 0 ;;
        -*) log_error "未知选项: $arg"; exit 1 ;;
        *) TAG="$arg" ;;
    esac
done

if [ -z "$TAG" ]; then
    TAG="$(git -C "$PROJECT_ROOT" describe --tags --abbrev=0)"
fi
if [[ ! "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.]+)?$ ]]; then
    log_error "tag 需要形如 vX.Y.Z: $TAG"
    exit 1
fi

if ! gh release view "$TAG" --repo junjiewwang/kiri-link > /dev/null; then
    log_error "找不到 ${TAG} 对应的 release，或本机 gh 无法访问该仓库"
    exit 1
fi

if [ "$DRY_RUN" = true ]; then
    log_info "DRY-RUN: 将重放 junjiewwang/homebrew-tap 的 update-formula.yml，tag=${TAG}"
    exit 0
fi

run_cmd gh workflow run update-formula.yml \
    --repo junjiewwang/homebrew-tap \
    --ref main \
    -f "tag=${TAG}"
log_info "已触发重放；在 homebrew-tap 的 Actions 页查看 update-formula 运行结果"
