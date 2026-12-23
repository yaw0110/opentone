#!/usr/bin/env bash
# OpenTone 浏览器端到端测试的一条命令入口。
#   scripts/e2e/run.sh                      默认集合，两个内核（chromium + webkit）
#   scripts/e2e/run.sh h1c q1               只跑这几个套件
#   scripts/e2e/run.sh --browser webkit h1c 只用一个内核
#   scripts/e2e/run.sh prod                 生产构建检查（先 vite build，见 README）
#   scripts/e2e/run.sh --list               列出套件
# 每个套件、每个内核各起一套全新环境（临时 cfg/data/dl、sidecar、vite、假模型），跑完收拾干净；
# 结束时汇总 PASS/FAIL，退出码 = 失败条数（上限 125）。
# 运行产物全在仓库外：${E2E_WORK:-$TMPDIR/opentone-e2e}。详见 README.md。
set -u

HERE=$(cd "$(dirname "$0")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)
_T=${TMPDIR:-/tmp}
WORK=${E2E_WORK:-${_T%/}/opentone-e2e}
API_PORT=${E2E_API_PORT:-18951}
FAKE_PORT=${E2E_FAKE_PORT:-18952}
PROXY_PORT=${E2E_PROXY_PORT:-18996}
VITE_PORT=1420                      # 固定：sidecar 的 CORS 只放行 http://localhost:1420
TOKEN=${E2E_TOKEN:-e2e}
SUITE_TIMEOUT=${E2E_SUITE_TIMEOUT:-900}
DEFAULT_SUITES="app agent phone q1 q1b h1b h1c h1d h1e h1f plugins feeds links local idem setup models welcome update"
ALL_SUITES="$DEFAULT_SUITES prod shots"
export PLAYWRIGHT_BROWSERS_PATH=${PLAYWRIGHT_BROWSERS_PATH:-$WORK/browsers}

BROWSERS="chromium webkit"
SUITES=""

desc() {
  case $1 in
    app)   echo "App 模式：搜索/换版本/歌单/发现榜单/下载页/设置主题与MCP/模型表单/播放条/提示堆叠（A01-A12）" ;;
    agent) echo "Agent 模式：对话回合、步骤折叠、清单卡、审批、停止、续接、会话标签、工具面板、音乐区（B01-B20）" ;;
    phone) echo "手机宽度（Fastctx 式）：左侧抽屉与菜单按钮、粘顶页头、搜索平台行、底部面板、浮起播放条、Agent 全屏与音乐区、抽屉跟手、返回键、暖白/墨黑、深色总览（C01-C06, D01）" ;;
    q1)    echo "Q1 播放队列分组：组标题/高亮/键盘/手机/榜单追加（联网取真实榜单）" ;;
    q1b)   echo "Q1 补充：「播放这组」先跳到第一首；手机的队列在正在播放页" ;;
    h1b)   echo "H1b 软删/级联/created_by、一次一个操作写库、助手建歌单与撤销、导出会话、删除确认" ;;
    h1c)   echo "H1c 回合中插话（排队/合并/撤回/接续）、步数用完「继续」、Esc 退回输入框、三主题外观" ;;
    h1d)   echo "H1d 歌曲卡片的建议操作、隐藏的卡片会话记录、回合中点卡片" ;;
    h1e)   echo "H1e 模型 503 自动重试页脚与明细、sidecar 日志落盘与脱敏" ;;
    h1f)   echo "H1f 读往期会话工具（真模型：需要 OT_KEY / OT_UPSTREAM / OT_MODEL，否则 SKIP）" ;;
    idem)  echo "幂等键（D-50）：外部来源带同一个 idempotency_key 调 create_playlist 两次，库里只有一个歌单；不同 key 各建一个" ;;
    models) echo "模型表单（O1c）：服务商卡片来自目录、选中填地址与焦点到 Key、本机模型探测（隐藏参数指到假服务）一键使用并保存（M01）" ;;
    welcome) echo "首次启动引导（O1d）：出现条件与内容、zip 一次配完并进 Agent 模式、跳过/重开、已有数据不出现、本机音乐、自带与手动装 Jamendo、本机模型一键使用、外部客户端一键全部接入、手机宽度（W00-W07）" ;;
    setup) echo "设置导入（O1b）：空状态直接打开导入控件、设置页「添加音源」三项走同一个控件、确认框列出 zip 里的 3+1 并逐项勾选、取消不装、导入后音源启用与模型在用、同一服务再次导入只更新、合并文件、从链接（http 被拒、取不到时给出原因）、needsModel 未选不能勾、取模型名、Key 不外露、手机宽度（S00-S12）" ;;
    links) echo "opentone:// 链接与剪贴板：订阅链接与导入链接直接弹已有的确认框、组合链接依次弹、坏链接与不放行的地址被拒且不联网、盖在引导页之上、剪贴板提示一次且点之前不联网（只 Chromium）、设置开关（K00-K07）" ;;
    feeds) echo "订阅音源：设置「订阅」一节、非 https 被拒、确认框、订阅来的插件只在内存里（不落盘、无停用/卸载）、搜索、刷新、新增网站要重新确认、取消订阅、手机宽度（F00-F08）" ;;
    plugins) echo "音源插件：从文件导入与确认框、设置项、搜索与播放（假数据插件）、停用、AI 安装必弹确认框、卸载、手机宽度（P01-P09）" ;;
    shots) echo "README 截图（不是测试）：生产构建 + 真实音源插件 + 真模型，在隔离的临时数据里截图（需要 OT_KEY/OT_UPSTREAM/OT_MODEL 与 SHOTS_PLUGINS；需显式点名）" ;;
    update) echo "检查更新：有新版本时启动后弹提示（下载/更新内容/跳过这个版本）、关掉后下次启动再提醒、跳过后不再提醒、设置「版本与更新」手动检查与开关、检查失败的原因（U01-U04）" ;;
    prod)  echo "生产构建检查：构建好的生产前端逐页打开、搜索、队列、Agent 卡片（需显式点名）" ;;
  esac
}
usage() { sed -n '2,10p' "$0" | sed 's/^# \{0,1\}//'; }

# ---------- 参数 ----------
while [ $# -gt 0 ]; do
  case $1 in
    -h|--help) usage; exit 0 ;;
    --list) for s in $ALL_SUITES; do printf '%-6s %s\n' "$s" "$(desc "$s")"; done; exit 0 ;;
    --browser) shift; case ${1:-} in chromium) BROWSERS=chromium ;; webkit) BROWSERS=webkit ;; both) BROWSERS="chromium webkit" ;; *) echo "--browser 只能是 chromium | webkit | both" >&2; exit 2 ;; esac ;;
    --browser=*) b=${1#--browser=}; case $b in chromium|webkit) BROWSERS=$b ;; both) BROWSERS="chromium webkit" ;; *) echo "--browser 只能是 chromium | webkit | both" >&2; exit 2 ;; esac ;;
    -*) echo "未知选项：$1" >&2; usage >&2; exit 2 ;;
    *) case " $ALL_SUITES " in *" $1 "*) SUITES="$SUITES $1" ;; *) echo "未知套件：$1（可用：$ALL_SUITES）" >&2; exit 2 ;; esac ;;
  esac
  shift
done
[ -n "$SUITES" ] || SUITES=$DEFAULT_SUITES

# ---------- 清理 ----------
PIDS=""
SIDECAR_BIN=""
FIFO_OPEN=0
say() { printf '%s\n' "$*"; }
listener() { lsof -tnP -iTCP:"$1" -sTCP:LISTEN 2>/dev/null; }
killport() { local P; P=$(listener "$1"); [ -n "$P" ] && kill $P 2>/dev/null; return 0; }
stop_env() {
  local p
  for p in $PIDS; do kill "$p" 2>/dev/null; done
  killport "$API_PORT"; killport "$FAKE_PORT"; killport "$PROXY_PORT"; killport "$VITE_PORT"
  if [ "$FIFO_OPEN" = 1 ]; then exec 3>&-; FIFO_OPEN=0; fi
  sleep 1
  for p in $PIDS; do kill -9 "$p" 2>/dev/null; done
  PIDS=""
  return 0
}
cleanup() { stop_env; if [ -n "${WD:-}" ]; then pkill -P "$WD" 2>/dev/null; kill "$WD" 2>/dev/null; fi; return 0; }
trap cleanup EXIT
trap 'say "中断，清理中…"; exit 130' INT TERM

# ---------- 前置检查 ----------
need() { command -v "$1" >/dev/null 2>&1 || { say "缺少命令：$1（$2）"; exit 2; }; }
need node "Node 18+"; need npm "随 Node"; need sqlite3 "h1b/h1d/h1f 直接查库"; need lsof "按端口清理进程"; need curl "等服务就绪"
[ -n "${E2E_SIDECAR_BIN:-}" ] || need go "编译 sidecar；或设 E2E_SIDECAR_BIN 指向现成的二进制"
[ -x "$REPO/app/node_modules/.bin/vite" ] || { say "前端依赖没装：cd $REPO/app && npm ci"; exit 2; }
for pt in "$VITE_PORT" "$API_PORT" "$FAKE_PORT" "$PROXY_PORT"; do
  if [ -n "$(listener "$pt")" ]; then
    if [ "${E2E_FORCE_KILL:-0}" = 1 ]; then killport "$pt"; sleep 1
    else say "端口 $pt 已被占用（进程 $(listener "$pt" | tr '\n' ' ')）。先结束它，或设 E2E_FORCE_KILL=1 让本脚本结束它"; exit 2; fi
  fi
done
mkdir -p "$WORK/run" "$WORK/logs" "$WORK/bin"
need_install=0
[ -d "$HERE/node_modules/playwright" ] || need_install=1
case " $BROWSERS " in *" webkit "*) ls -d "$PLAYWRIGHT_BROWSERS_PATH"/webkit-* >/dev/null 2>&1 || need_install=1 ;; esac
if [ $need_install = 1 ]; then
  say "== 缺 Playwright 依赖或 WebKit，运行 install.sh（要代理请先设 HTTPS_PROXY）"
  "$HERE/install.sh" || { say "install.sh 失败"; exit 2; }
fi

# ---------- 构建 ----------
if [ -n "${E2E_SIDECAR_BIN:-}" ]; then
  SIDECAR_BIN=$E2E_SIDECAR_BIN
else
  say "== 编译 sidecar → $WORK/bin/opentone-sidecar"
  (cd "$REPO/sidecar" && go build -o "$WORK/bin/opentone-sidecar" ./cmd/opentone-sidecar) || { say "sidecar 编译失败"; exit 2; }
  SIDECAR_BIN=$WORK/bin/opentone-sidecar
fi
# 检查更新一律指到假服务器（fake/model.mjs 的 /update/latest，没起时连不上），任何套件都不去问 GitHub。
# 1.3.5 及更早的 sidecar 没有这个参数（E2E_SIDECAR_BIN 指向旧包时），就不传。
UPDATE_ARGS=""
"$SIDECAR_BIN" -h 2>&1 | grep -q -- '-update-url' && UPDATE_ARGS="--update-url http://127.0.0.1:$FAKE_PORT/update/latest"
PROD_DIST=$WORK/prod-dist
build_prod() {
  say "== 构建生产前端 → $PROD_DIST"
  (cd "$REPO/app" && rm -rf "$PROD_DIST" && \
    env -u VITE_SIDECAR_URL -u VITE_SIDECAR_TOKEN \
    node_modules/.bin/vite build --outDir "$PROD_DIST" --emptyOutDir > "$WORK/logs/prod-build.log" 2>&1) \
    || { say "前端构建失败，见 $WORK/logs/prod-build.log"; return 1; }
}

# ---------- 套件配置 ----------
# S_MODEL: none（不用模型）| fake（假模型）| real（真模型，经 keyproxy）
# S_SOURCES: 1 = 起环境后装上假的目录音源（fake/plugins.mjs 的 CATALOG；除 welcome 外 sidecar 不带随包 Jamendo，没有音源就搜不到歌）
# S_SEED: 1 = 首次启动自动装上随包的 Jamendo（只有 welcome 套件要）；0 = 传 --no-default-sources，其余套件从零开始
suite_cfg() {
  S_MODEL=fake; S_APPROVAL=ask; S_FRONT=dev; S_SHARE=0; S_LOOP=0; S_SOURCES=1; S_DETECT=0; S_SEED=0
  case $1 in
    plugins) S_APPROVAL=auto; S_SOURCES=0 ;;
    links) S_MODEL=none; S_SOURCES=0 ;;      # 从零开始；订阅清单与模型配置文件由套件自己的 http 服务给（回环）
    feeds) S_MODEL=none; S_SOURCES=0 ;;      # 从零开始；订阅服务器是套件自己起的 http 服务（回环）
    local) S_MODEL=none ;;   # 从零装插件；auto 用来证明 AI 安装仍要确认
    q1|q1b) S_MODEL=none ;;
    h1b|h1c|h1e) S_APPROVAL=auto ;;
    idem) S_MODEL=none ;;
    setup) S_MODEL=fake; S_SOURCES=0 ;;   # 从零开始：没有音源；假模型给导入的 .env 里的地址，也记下列模型名用的 Key
    models) S_MODEL=none; S_SOURCES=0; S_DETECT=1 ;;   # 没有 agent.toml；假本机模型给 GET /api/agent/detect
    welcome) S_MODEL=none; S_SOURCES=0; S_DETECT=1; S_SEED=1 ;;  # 全新环境（随包 Jamendo 照常自动装上）；假本机模型既给探测也给导入的 .env 地址
    update) S_MODEL=none; S_SOURCES=0 ;;   # 假服务器给 /update/latest（套件经 /update/set 设定「最新版本」）
    h1f) S_MODEL=real; S_APPROVAL=auto; S_SHARE=1 ;;
    shots) S_MODEL=real; S_APPROVAL=ask; S_SHARE=1; S_SOURCES=0; S_FRONT=prod ;;   # 真音源、真模型，不用假数据
    prod) S_FRONT=prod ;;
  esac
  [ "$S_SOURCES" = 1 ] && S_LOOP=1
  [ "$1" = plugins ] && S_LOOP=1   # 测试插件的音频在回环上
  [ "$1" = links ] && S_LOOP=1     # 同 feeds
  [ "$1" = feeds ] && S_LOOP=1     # 订阅从本机 http 服务器取（回环）
  [ "$1" = setup ] && S_LOOP=1     # 清单里的插件从本机假服务器下载（回环）
  return 0
}

wait_http() { # url 秒
  local i
  for i in $(seq 1 "$2"); do
    [ "$(curl -s -o /dev/null -w '%{http_code}' "$1")" != 000 ] && return 0
    sleep 1
  done
  return 1
}

# 起一套环境：cfg/data/dl/shots/日志都在 $W（= $WORK/run/<套件>-<内核>）
start_env() { # 套件 标签
  local s=$1 tag=$2
  W="$WORK/run/$tag"
  case $W in "$WORK"/run/?*) rm -rf "$W" ;; *) say "内部错误：工作目录 $W"; return 1 ;; esac
  mkdir -p "$W/cfg" "$W/data" "$W/dl" "$W/shots" "$W/home"
  printf 'downloadDir = "%s"\n' "$W/dl" > "$W/cfg/config.toml"
  case $S_MODEL in
    fake) printf "approval = '%s'\nactive = 'fake'\n\n[[services]]\nid = 'fake'\nbaseURL = 'http://127.0.0.1:%s/v1'\nmodel = 'fake-e2e'\napiKey = 'sk-fake'\n" "$S_APPROVAL" "$FAKE_PORT" > "$W/cfg/agent.toml" ;;
    real) printf "approval = '%s'\nactive = 'real'\n\n[[services]]\nid = 'real'\nbaseURL = 'http://127.0.0.1:%s/v1'\nmodel = '%s'\napiKey = 'sk-placeholder'\n" "$S_APPROVAL" "$PROXY_PORT" "$OT_MODEL" > "$W/cfg/agent.toml"
          [ -n "${OT_CONTEXT_WINDOW:-}" ] && printf 'contextWindow = %s\n' "$OT_CONTEXT_WINDOW" >> "$W/cfg/agent.toml" ;;
  esac
  [ -f "$W/cfg/agent.toml" ] && chmod 600 "$W/cfg/agent.toml"
  # sidecar：stdin 一关就退出，用 FIFO 撑着（本脚本退出时 fd 3 关闭，sidecar 随之退出，不留 tail 进程）
  mkfifo "$W/stdin.fifo"; exec 3<>"$W/stdin.fifo"; FIFO_OPEN=1
  # Every place a client config is looked up (clientsetup) points into $W/home: Claude
  # Desktop's path reads APPDATA on Windows / XDG_CONFIG_HOME on Linux.
  env HOME="$W/home" USERPROFILE="$W/home" APPDATA="$W/home/AppData/Roaming" XDG_CONFIG_HOME="$W/home/.config" \
    "$SIDECAR_BIN" --port "$API_PORT" --token "$TOKEN" --config "$W/cfg/config.toml" --data "$W/data" $([ "$S_LOOP" = 1 ] && echo --plugin-allow-loopback) $([ "$S_DETECT" = 1 ] && echo --agent-detect-ollama http://127.0.0.1:$FAKE_PORT/v1) $([ "$S_SEED" = 1 ] || echo --no-default-sources) $UPDATE_ARGS \
    < "$W/stdin.fifo" > "$W/sidecar.log" 2>&1 3>&- &
  PIDS="$PIDS $!"
  # 假服务器（fake/model.mjs）同时给假模型和测试音源的音频：用假模型或装了测试音源时都要起
  if [ "$S_MODEL" = fake ] || [ "$S_SOURCES" = 1 ] || [ "$S_DETECT" = 1 ] || [ "$s" = update ]; then
    FAKE_PORT=$FAKE_PORT node "$HERE/fake/model.mjs" > "$W/fake.log" 2>&1 3>&- & PIDS="$PIDS $!"
  fi
  [ "$S_MODEL" = real ] && { KEYPROXY_PORT=$PROXY_PORT node "$HERE/fake/keyproxy.mjs" > "$W/keyproxy.log" 2>&1 3>&- & PIDS="$PIDS $!"; }
  if [ "$S_FRONT" = prod ]; then
    ( cd "$REPO/app" && exec node_modules/.bin/vite preview --port "$VITE_PORT" --strictPort --outDir "$PROD_DIST" > "$W/vite.log" 2>&1 3>&- ) &
  else
    ( cd "$REPO/app" && VITE_SIDECAR_URL="http://127.0.0.1:$API_PORT" VITE_SIDECAR_TOKEN="$TOKEN" exec node_modules/.bin/vite --port "$VITE_PORT" --strictPort > "$W/vite.log" 2>&1 3>&- ) &
  fi
  PIDS="$PIDS $!"
  wait_http "http://127.0.0.1:$API_PORT/healthz" 30 || { say "sidecar 没起来，见 $W/sidecar.log"; return 1; }
  # 除 welcome 外的套件都不测引导页：预置 welcome_done，免得全新环境里它盖住别的套件（O1d）
  [ "$s" = welcome ] || curl -s -o /dev/null -X PUT -H "X-Token: $TOKEN" -H "Content-Type: application/json" \
    --data 'true' "http://127.0.0.1:$API_PORT/api/state/welcome_done"
  if [ "$S_SOURCES" = 1 ]; then
    OT_API="http://127.0.0.1:$API_PORT" OT_TOKEN="$TOKEN" FAKE_PORT="$FAKE_PORT" node "$HERE/fake/seed-sources.mjs" > "$W/seed.log" 2>&1 3>&- \
      || { say "装测试音源失败，见 $W/seed.log"; return 1; }
  fi
  wait_http "http://localhost:$VITE_PORT/" 40 || { say "vite 没起来，见 $W/vite.log"; return 1; }
  [ "$S_FRONT" = dev ] && curl -s -o /dev/null "http://localhost:$VITE_PORT/src/main.ts"   # 预热转换缓存
  sleep 1
  return 0
}

# 跑一个套件的一个内核；结果行追加到 $WORK/summary.tsv
run_browser() { # 套件 内核 标签 [PHASE]
  local s=$1 br=$2 tag=$3 phase=${4:-} log="$WORK/logs/$3.log" t0=$SECONDS rc pass fail skip
  say "### $s [$br]"
  ( cd "$HERE" && env OT_API="http://127.0.0.1:$API_PORT" OT_TOKEN="$TOKEN" OT_URL="http://localhost:$VITE_PORT/" FAKE_PORT="$FAKE_PORT" \
      SHOTS="$W/shots" DB="$W/data/opentone.db" OT_DATA="$W/data" OT_HOME="$W/home" OT_SIDECAR_BIN="$SIDECAR_BIN" ${phase:+PHASE=$phase} \
      node "suites/$s.mjs" "$br" 3>&-; echo $? > "$W/exit" ) 2>&1 | tee "$log" &
  local pipe=$!
  ( sleep "$SUITE_TIMEOUT"; pkill -f "suites/$s.mjs $br" 2>/dev/null; echo "FAIL 套件超过 ${SUITE_TIMEOUT}s 被终止" >> "$log" ) > /dev/null 2>&1 3>&- & WD=$!
  wait $pipe
  pkill -P "$WD" 2>/dev/null; kill "$WD" 2>/dev/null; wait "$WD" 2>/dev/null; WD=""
  rc=$(cat "$W/exit" 2>/dev/null || echo 1)
  pass=$(grep -c '^PASS' "$log"); fail=$(grep -c '^FAIL' "$log"); skip=$(grep -c '^SKIP' "$log")
  if [ "$skip" -gt 0 ] && [ "$fail" -eq 0 ]; then
    printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$s" "$br" 0 0 $((SECONDS - t0)) SKIP >> "$WORK/summary.tsv"; return 0
  fi
  if [ "$rc" != 0 ] && [ "$fail" -eq 0 ]; then fail=1; say "FAIL $s [$br] 脚本以退出码 $rc 结束且没有 FAIL 行（崩溃？）"; fi
  if [ "$pass" -eq 0 ] && [ "$fail" -eq 0 ] && [ -z "${ONLY:-}" ]; then fail=1; say "FAIL $s [$br] 没有任何检查输出"; fi
  printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$s" "$br" "$pass" "$fail" $((SECONDS - t0)) "$([ "$fail" -eq 0 ] && echo OK || echo FAIL)" >> "$WORK/summary.tsv"
}
record_fail() { printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$1" "$2" 0 1 0 "ENV-FAIL" >> "$WORK/summary.tsv"; }

# ---------- 主流程 ----------
: > "$WORK/summary.tsv"
T_ALL=$SECONDS
say "== 套件：$SUITES；内核：$BROWSERS；工作目录：$WORK"
case " $SUITES " in *" prod "*|*" shots "*) build_prod || exit 2 ;; esac

for s in $SUITES; do
  suite_cfg "$s"
  if [ "$S_MODEL" = real ] && { [ -z "${OT_KEY:-}" ] || [ -z "${OT_UPSTREAM:-}" ] || [ -z "${OT_MODEL:-}" ]; }; then
    say "SKIP $s：真模型套件，需要环境变量 OT_KEY、OT_UPSTREAM、OT_MODEL（见 README）"
    for br in $BROWSERS; do printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$s" "$br" 0 0 0 SKIP >> "$WORK/summary.tsv"; done
    continue
  fi
  if [ "$S_SHARE" != 1 ] && [ "$s" != setup ]; then
    for br in $BROWSERS; do
      start_env "$s" "$s-$br" || { record_fail "$s" "$br"; stop_env; continue; }
      run_browser "$s" "$br" "$s-$br"
      stop_env
    done
    continue
  fi
  {
    # 两个内核共用一套环境：真模型套件第二个内核只看界面、复用第一个留下的会话（PHASE=look）；
    # setup 套件第二遍重走一遍（PHASE=bare）：给文件选择器的那个 zip 在这套环境里用两条落定字节的路径
    # 重新填出来（见 suites/setup.mjs 的 makeBundle）。
    start_env "$s" "$s" || { record_fail "$s" "all"; stop_env; continue; }
    first=1
    for br in $BROWSERS; do
      if [ $first = 1 ]; then run_browser "$s" "$br" "$s-$br" real; first=0
      elif [ "$s" = setup ]; then run_browser "$s" "$br" "$s-$br" bare
      else run_browser "$s" "$br" "$s-$br" look; fi
    done
    stop_env
  }
done

# ---------- 汇总 ----------
say ""
say "================ 汇总（日志：$WORK/logs，截图：$WORK/run/<套件>-<内核>/shots）================"
printf '%-7s %-9s %6s %6s %7s  %s\n' 套件 内核 PASS FAIL 用时s 结果
TP=0; TF=0
while IFS=$'\t' read -r s br p f t r; do
  printf '%-7s %-9s %6s %6s %7s  %s\n' "$s" "$br" "$p" "$f" "$t" "$r"
  TP=$((TP + p)); TF=$((TF + f))
done < "$WORK/summary.tsv"
printf '%-17s %6s %6s %7s\n' 合计 "$TP" "$TF" $((SECONDS - T_ALL))
cp "$WORK/summary.tsv" "$WORK/last-summary.tsv"
[ "$TF" -gt 125 ] && TF=125
exit "$TF"
