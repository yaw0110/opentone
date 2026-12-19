#!/usr/bin/env bash
# scripts/mcp-replay.sh — 协议级回放：用脚本扮演一个 MCP 客户端，经 stdio 桥
# （opentone-sidecar mcp）跑一遍 initialize → tools/list → tools/call → tools/call（故意的参数错误）。
#
# 起一个一次性的 sidecar（临时 config、data、HOME，只监听 127.0.0.1），把桥接进它，
# 逐条发 JSON-RPC，检查：五个协议版本的协商、每个工具都带 outputSchema、
# 出错的那次同时有 isError + 文本和 _meta["opentone.io/error"] 里的 code / hint。
# 从头到尾不联网：这个配置里没有任何音源插件，只有内置的本地音乐。
#
# 用法：
#   scripts/mcp-replay.sh             跑一遍；通过退出 0，任一检查不过退出 1
#   scripts/mcp-replay.sh --json      额外把每条应答原样打出来
# 环境变量：MCP_REPLAY_KEEP=1 保留临时目录（打印路径）。
set -u

REPO=$(cd "$(dirname "$0")/.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/opentone-mcp-replay.XXXXXX")
JSON=0
[ "${1:-}" = "--json" ] && JSON=1

cleanup() {
  if [ -n "${SIDECAR_PID:-}" ]; then kill "$SIDECAR_PID" 2>/dev/null; wait "$SIDECAR_PID" 2>/dev/null; fi
  if [ "${MCP_REPLAY_KEEP:-0}" = "1" ]; then echo "临时目录保留在 $WORK"; else rm -rf "$WORK"; fi
}
trap cleanup EXIT INT TERM

export GOCACHE=${GOCACHE:-${TMPDIR:-/tmp}/opentone-go-cache}
export GOFLAGS=${GOFLAGS:-}

fail=0
pass() { printf 'PASS %s\n' "$*"; }
die() { printf 'FAIL %s\n' "$*"; fail=1; }

# 1. 编译 sidecar 到临时目录（同一个二进制既当服务端也当桥）。
BIN=$WORK/opentone-sidecar
if ! (cd "$REPO/sidecar" && go build -o "$BIN" ./cmd/opentone-sidecar); then
  die "go build ./cmd/opentone-sidecar"
  exit 1
fi
pass "构建 sidecar"

# 2. 一次性配置：只有本地音乐，MCP 全开，数据都在临时目录。
mkdir -p "$WORK/data" "$WORK/home"
cat > "$WORK/config.toml" <<'EOF'
[mcp]
enabled = true
allowWrite = true
allowDownload = true
EOF

# 3. 起服务（stdin 关掉就退出，所以用 FIFO 撑着）。
#    不要写成 `tail -f /dev/null | sidecar &`：sidecar 被 kill 之后那个 tail 还活着，
#    并且一直占着本脚本的输出管道，外面看起来就是永远跑不完（CLAUDE.md 的已知坑，
#    scripts/e2e/run.sh 也是用 FIFO 解决的）。本脚本退出时 fd 3 关闭，sidecar 随之退出。
mkfifo "$WORK/stdin.fifo"
exec 3<>"$WORK/stdin.fifo"
HOME="$WORK/home" "$BIN" --port 0 --token replay-token \
  --config "$WORK/config.toml" --data "$WORK/data" --no-default-sources \
  < "$WORK/stdin.fifo" > "$WORK/server.out" 2> "$WORK/server.log" 3>&- &
SIDECAR_PID=$!

# 运行时文件写在 config.toml 旁边（不是 --data 里）。
RUNTIME=$WORK/mcp-runtime.json
ready_wait=0
while [ ! -s "$RUNTIME" ]; do
  ready_wait=$((ready_wait + 1))
  if [ "$ready_wait" -gt 200 ]; then
    die "sidecar 没有写出 mcp-runtime.json（日志：$WORK/server.log）"
    exit 1
  fi
  sleep 0.1
done
pass "sidecar 就绪，mcp-runtime.json 已写出"

# 4. 扮演客户端：逐行发 JSON-RPC，读回逐行应答。
#    reply ID 把这一行的应答（stdout 的一行 JSON）打印出来。
lines=$WORK/lines.jsonl
cat > "$lines" <<'EOF'
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"mcp-replay","version":"1.0.0"},"capabilities":{}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_platforms","arguments":{}}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"list_my_playlists","arguments":{}}}
{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"add_to_playlist","arguments":{"playlist_id":"p1","song_ids":["s_000000000000"]}}}
{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"search_songs","arguments":{}}}
{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"no_such_tool","arguments":{}}}
EOF

HOME="$WORK/home" "$BIN" mcp --config "$WORK/config.toml" < "$lines" > "$WORK/replies.jsonl" 2> "$WORK/bridge.log"

# 5. 检查应答。
python3 - "$WORK/replies.jsonl" <<'PY' || fail=1
import json, sys

path = sys.argv[1]
replies = {}
for line in open(path, encoding="utf-8"):
    line = line.strip()
    if not line:
        continue
    msg = json.loads(line)
    if "id" in msg:
        replies[msg["id"]] = msg

def bad(msg):
    print("FAIL " + msg)
    sys.exit(1)

def result(i):
    r = replies.get(i)
    if r is None:
        bad(f"id={i} 没有应答")
    if "error" in r:
        bad(f"id={i} 是 JSON-RPC 错误：{r['error']}")
    return r["result"]

init = result(1)
if init.get("protocolVersion") != "2025-11-25":
    bad(f"initialize 回显 {init.get('protocolVersion')}，应为 2025-11-25")
if init.get("serverInfo", {}).get("name") != "opentone":
    bad(f"serverInfo {init.get('serverInfo')}")
print(f"PASS initialize 回显 2025-11-25，serverInfo={init['serverInfo']}")

tools = result(2).get("tools") or []
if len(tools) < 20:
    bad(f"tools/list 只给了 {len(tools)} 个工具")
missing = [t["name"] for t in tools if not t.get("outputSchema")]
if missing:
    bad("这些工具没有 outputSchema：" + ", ".join(missing))
bad_out = [t["name"] for t in tools if t.get("outputSchema", {}).get("type") != "object"]
if bad_out:
    bad("outputSchema 不是对象：" + ", ".join(bad_out))
print(f"PASS tools/list 给了 {len(tools)} 个工具，每个都有 object 形状的 outputSchema")

platforms = result(3)
if not isinstance(platforms.get("structuredContent"), dict) or "platforms" not in platforms["structuredContent"]:
    bad(f"list_platforms 的 structuredContent {platforms.get('structuredContent')}")
if json.loads(platforms["content"][0]["text"]) != platforms["structuredContent"]:
    bad("list_platforms 的文本与 structuredContent 不是同一份 JSON")
print("PASS list_platforms：content 文本与 structuredContent 一致")

playlists = result(4).get("structuredContent") or {}
if "playlists" not in playlists:
    bad(f"list_my_playlists {playlists}")
print("PASS list_my_playlists 返回 playlists")

# 故意的参数错误：客户端把 song_refs 写成了 song_ids（master 实测的写法）。
err = result(5)
if err.get("isError") is not True:
    bad(f"参数错误时 isError={err.get('isError')}")
text = err["content"][0]["text"]
if "song_refs" not in text:
    bad(f"错误文本没有指出 song_refs：{text!r}")
structured = (err.get("_meta") or {}).get("opentone.io/error") or {}
e = structured.get("error") or {}
if e.get("code") != "invalid_args":
    bad(f"_meta 里的 code={e.get('code')}，应为 invalid_args")
if not e.get("hint"):
    bad(f"_meta 里没有 hint：{e}")
fix = e.get("fix") or {}
if fix.get("param") != "song_refs":
    bad(f"_meta 里的 fix={fix}，应指向 song_refs")
print(f"PASS 参数错误：isError + 文本 {text!r}")
print(f"     _meta code={e['code']} hint={e['hint']!r} fix={fix}")

err = result(6)
e = ((err.get("_meta") or {}).get("opentone.io/error") or {}).get("error") or {}
if err.get("isError") is not True or e.get("code") != "invalid_args" or not (e.get("hint") or ""):
    bad(f"缺参数 query 的应答 {err}")
if (e.get("fix") or {}).get("param") != "query":
    bad(f"缺参数 query 的 fix {e.get('fix')}，应指向 query")
print("PASS 缺参数：_meta 里 code=invalid_args，fix 指向 query")

# 不存在的工具还是 JSON-RPC 错误（-32602），同时带 code。
unknown = replies.get(7) or {}
if unknown.get("error", {}).get("code") != -32602:
    bad(f"未知工具的应答 {unknown}")
u = ((unknown["error"].get("data") or {}).get("opentone.io/error") or {}).get("error") or {}
if u.get("code") != "unknown_tool":
    bad(f"未知工具的 _meta code={u.get('code')}")
print("PASS 未知工具：JSON-RPC -32602，data 里带 unknown_tool")
PY

# 6. 五种协议版本的协商（直接问服务端，不必重启：同一个 sidecar）。
for pair in "2025-03-26:2025-03-26" "2025-06-18:2025-06-18" "2025-11-25:2025-11-25" \
            "2026-07-28:2026-07-28" "1999-01-01:2026-07-28"; do
  asked=${pair%%:*}
  want=${pair##*:}
  body=$(printf '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"%s"}}' "$asked")
  url=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["url"])' "$RUNTIME")
  token=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["token"])' "$RUNTIME")
  got=$(curl -s -X POST -H "Content-Type: application/json" -H "X-Token: $token" --data "$body" "$url/mcp" \
    | python3 -c 'import json,sys; print(json.load(sys.stdin)["result"]["protocolVersion"])')
  if [ "$got" = "$want" ]; then
    pass "协议版本：客户端报 $asked → $got"
  else
    die "协议版本：客户端报 $asked → $got，应为 $want"
  fi
done

if [ "$JSON" = "1" ]; then
  echo "---- 应答（每行一条）----"
  cat "$WORK/replies.jsonl"
fi

if [ "$fail" -ne 0 ]; then
  echo "协议回放失败"
else
  echo "协议回放通过"
fi
exit "$fail"
