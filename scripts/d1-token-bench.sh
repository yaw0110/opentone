#!/usr/bin/env bash
# D1：一轮对话发给模型的字符数，前后对比（可重复）。
#
# 用假模型（sidecar/internal/api/d1_bench_test.go 里的本地 OpenAI 兼容服务）回放同一套工具调用，
# 走真实的 provider 客户端和真实平台搜索，累加每一步请求体的大小：
#   旧路径：12 次 search_songs（一步一次）+ 2 次 show_songs + 收尾
#   新路径：1 次 find_songs（同样 12 首）+ 2 次 show_songs + 收尾
# 「D1 之前」在临时 worktree 里用基线提交跑旧路径；「D1」在当前代码上跑两条路径。
# 不读、不用任何模型 Key。需要能访问音乐平台。
#
# 用法：scripts/d1-token-bench.sh [基线提交，默认 70cc344] [每组重复次数，默认 1]
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
BASE=${1:-70cc344}
REPEAT=${2:-1}
WORK=$(mktemp -d)
OUT="$WORK/d1.jsonl"
WT="$WORK/base"
git -C "$ROOT" worktree add --detach "$WT" "$BASE" >/dev/null 2>&1
cleanup() { git -C "$ROOT" worktree remove --force "$WT" >/dev/null 2>&1 || true; rm -rf "$WORK"; }
trap cleanup EXIT
cp "$ROOT/sidecar/internal/api/d1_bench_test.go" "$WT/sidecar/internal/api/"

run() { # dir label paths
  (cd "$1/sidecar" && OPENTONE_D1_BENCH=1 OPENTONE_D1_LABEL="$2" OPENTONE_D1_PATHS="$3" OPENTONE_D1_OUT="$OUT" \
    go test ./internal/api -run '^TestD1TokenBench$' -count=1 -timeout 15m >/dev/null)
}
for _ in $(seq "$REPEAT"); do
  run "$WT" "D1 之前" old
  run "$ROOT" "D1" old,new
done

python3 - "$OUT" <<'PY'
import json, sys, collections
rows = [json.loads(l) for l in open(sys.argv[1]) if l.strip()]
by = collections.OrderedDict()
for r in rows:
    by.setdefault((r["label"], r["path"]), []).append(r)
name = {("D1 之前", "old"): "D1 之前 · 旧路径（12×search_songs）",
        ("D1", "old"): "D1 · 旧路径（12×search_songs）",
        ("D1", "new"): "D1 · 新路径（1×find_songs）"}
avg = lambda rs, k: sum(r[k] for r in rs) / len(rs)
base = None
print("| 代码 · 路径 | 请求数 | 请求体合计（字节） | 合计（字符） | 最大一次请求（字节） | 工具定义/次（字节） | 展示的歌 | 相对 D1 之前 |")
print("|---|---|---|---|---|---|---|---|")
for key, rs in by.items():
    b = avg(rs, "bytes")
    base = base or b
    print(f"| {name.get(key, key)} | {avg(rs,'requests'):.0f} | {b:,.0f} | {avg(rs,'chars'):,.0f} | {avg(rs,'maxRequestBytes'):,.0f} | {avg(rs,'toolDefBytes'):,.0f} | {avg(rs,'refs'):.0f} | {b/base:.0%} |")
print()
for key, rs in by.items():
    print(f"{name.get(key, key)} 每步请求体（字节）：{rs[0]['steps']}")
for key, rs in by.items():
    if rs[0].get("picked"):
        print(f"\n{name.get(key, key)} 挑中的歌：")
        for line in rs[0]["picked"]:
            print(f"- {line}")
PY
