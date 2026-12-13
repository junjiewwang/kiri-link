#!/bin/bash

# ============================================================
# 发布后同步 homebrew tap 的公式到某个 release tag
# ============================================================
# 公式是源码构建（depends_on go + service block），所以 url 指向 GitHub 的
# source tarball，不是 GoReleaser 产出的二进制归档。
#
# 一次运行完成：算归档 sha256 → 改 url/sha256/去掉 revision → audit/style
# → 提交并推送 tap。可重复运行（内容没变就跳过提交），用 tap 的 git 回滚。
#
# 用法:
#   bash deploy/bump-formula.sh [TAG] [--dry-run]
#   TAG 默认是当前仓库最新的 tag（如 v0.1.0）
#   TAP_DIR 可覆盖默认的 `brew --repository junjiewwang/tap`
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
case "$TAG" in
    v*) ;;
    *) log_error "tag 需要以 v 开头: $TAG"; exit 1 ;;
esac

VERSION="${TAG#v}"
URL="https://github.com/junjiewwang/kiri-link/archive/refs/tags/${TAG}.tar.gz"
TAP_DIR="${TAP_DIR:-$(brew --repository junjiewwang/tap)}"
FORMULA="${TAP_DIR}/Formula/kiri-link.rb"
if [ ! -f "$FORMULA" ]; then
    log_error "找不到公式: $FORMULA"
    exit 1
fi

log_step "计算 ${TAG} 源码归档的 sha256"
archive="$(mktemp -t kiri-link-formula)"
trap 'rm -f "$archive"' EXIT
curl -fsSL "$URL" -o "$archive"
SHA="$(shasum -a 256 "$archive" | awk '{print $1}')"
log_info "tag=${TAG} version=${VERSION} sha256=${SHA}"

if [ "$DRY_RUN" = true ]; then
    log_info "DRY-RUN: 将把 ${FORMULA} 的 url 改为 ${URL}、sha256 改为 ${SHA}、删除 revision"
    exit 0
fi

log_step "更新公式 ${FORMULA}"
sed -i '' -E \
    -e "s|^  url \".*\"$|  url \"${URL}\"|" \
    -e "s|^  sha256 \"[a-f0-9]{64}\"$|  sha256 \"${SHA}\"|" \
    -e "/^  revision [0-9]+$/d" \
    "$FORMULA"

ruby -c "$FORMULA" >/dev/null
brew audit junjiewwang/tap/kiri-link
brew style junjiewwang/tap/kiri-link >/dev/null

log_step "提交并推送 tap"
run_cmd git -C "$TAP_DIR" add Formula/kiri-link.rb
if git -C "$TAP_DIR" diff --cached --quiet; then
    log_info "公式已是 ${TAG}，无需提交"
    exit 0
fi
run_cmd git -C "$TAP_DIR" commit -m "feat: build kiri-link from the ${TAG} release tarball"
run_cmd git -C "$TAP_DIR" push origin main

log_info "完成。本机升级：brew reinstall --build-from-source junjiewwang/tap/kiri-link"
log_info "然后重启 root 服务：sudo brew services restart kiri-link"
