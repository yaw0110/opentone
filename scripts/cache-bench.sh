#!/usr/bin/env bash
# 缓存基准：真模型跑一个固定的 7 回合会话（找歌、展示、建歌单、加歌、查歌单），
# 本地转发代理逐次记录 prompt_tokens 与缓存命中，最后给出整体命中率（不计第一次请求）。
# 同一份测试文件拷进基线提交的临时 worktree 再跑一遍作对比。搜索走真实平台。
#
# 需要环境变量：OPENTONE_BENCH_BASE_URL（如 https://…/v1）、OPENTONE_BENCH_MODEL、OPENTONE_BENCH_API_KEY。
# Key 只经环境变量传给测试进程，不打印、不落盘。
#
# 用法：scripts/cache-bench.sh [基线提交，留空则只跑当前代码]
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
BASE=${1:-}
: "${OPENTONE_BENCH_BASE_URL:?}" "${OPENTONE_BENCH_MODEL:?}" "${OPENTONE_BENCH_API_KEY:?}"
WORK=$(mktemp -d)
OUT="$WORK/bench.log"
WT="$WORK/base"
cleanup() { git -C "$ROOT" worktree remove --force "$WT" >/dev/null 2>&1 || true; rm -rf "$WORK"; }
trap cleanup EXIT

run_bench() { # dir label
  (cd "$1/sidecar" && OPENTONE_CACHE_BENCH=1 OPENTONE_CACHE_BENCH_LABEL="$2" OPENTONE_CACHE_BENCH_OUT="$OUT" \
    go test ./internal/api -run '^TestCacheBench$' -count=1 -timeout 30m >/dev/null) || echo "($2 运行失败)"
}

if [[ -n "$BASE" ]]; then
  git -C "$ROOT" worktree add --detach "$WT" "$BASE" >/dev/null 2>&1
  cp "$ROOT/sidecar/internal/api/cache_bench_test.go" "$WT/sidecar/internal/api/"
  run_bench "$WT" "基线 $BASE"
fi
run_bench "$ROOT" "当前"
cat "$OUT"
