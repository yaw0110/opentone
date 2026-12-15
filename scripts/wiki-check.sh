#!/usr/bin/env bash
# wiki-check.sh — 校验 docs/wiki 里的代码引用是否还有效。
#
# 扫描 docs/wiki/**/*.md 里用反引号包住的引用：
#     `路径`           文件或目录必须存在
#     `路径:符号`      文件里必须能找到这个符号
# 路径必须以 app/ sidecar/ scripts/ docs/ .github/ 开头（相对仓库根）。
#
# 符号规则（有意做得简单，只回答「改名或删除后这条引用是否已经失效」）：
#   - `Type.Method` 按点拆开，每一段都要在文件里作为完整单词出现
#     （Go 的 `Runtime.Submit` 对应 `func (r *Runtime) Submit`，两段都在文件里即可）。
#   - 含 `-` 之类的符号（CSS 变量等）按整串字面量查找。
#   - 冒号后全是数字（行号）一律报错：行号会随改动漂移，请改用符号。
# 不检查的内容：
#   - 代码块（```）里的反引号；
#   - 含空格、通配符 * ? < > { } 的反引号片段（那是示例或命令，不是引用）；
#   - 不以上面几个前缀开头的片段；
#   - 带 `<!-- wiki-check: skip -->` 的行。
#
# 用法：
#   scripts/wiki-check.sh                 检查 docs/wiki 下全部 md
#   scripts/wiki-check.sh FILE.md ...     只检查指定文件
#   scripts/wiki-check.sh --root DIR      仓库根（默认是本脚本所在目录的上一级）
#   scripts/wiki-check.sh --selftest      跑自测（临时目录里造有效和失效的引用）
# 退出码：0 全部有效；1 有失效引用；2 用法错误。
# 只用 bash（3.2 可以）+ awk / grep / sed，macOS 自带环境直接可跑。
set -u

PREFIX_RE='^(app|sidecar|scripts|docs|\.github)/'

script_dir="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$script_dir/.." && pwd)"
files=()
selftest=0

while [ $# -gt 0 ]; do
  case "$1" in
    --root) root="$(cd "$2" && pwd)" || exit 2; shift 2 ;;
    --selftest) selftest=1; shift ;;
    -h|--help) sed -n '2,26p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    -*) echo "未知参数：$1" >&2; exit 2 ;;
    *) files+=("$1"); shift ;;
  esac
done

# extract_refs FILE → 每行 "行号<TAB>反引号片段"（跳过代码块和带 skip 标记的行）
extract_refs() {
  awk '
    /^[ \t]*```/ { fence = !fence; next }
    fence { next }
    /wiki-check: skip/ { next }
    {
      line = $0
      while (match(line, /`[^`]+`/)) {
        span = substr(line, RSTART + 1, RLENGTH - 2)
        printf "%d\t%s\n", NR, span
        line = substr(line, RSTART + RLENGTH)
      }
    }
  ' "$1"
}

has_word() { # has_word FILE WORD
  grep -qE "(^|[^A-Za-z0-9_])$2([^A-Za-z0-9_]|\$)" "$1" 2>/dev/null
}

# check_ref REF → 通过则无输出，失败则输出原因
check_ref() {
  local ref="$1" path sym part rest
  case "$ref" in
    *:*) path="${ref%%:*}"; sym="${ref#*:}" ;;
    *) path="$ref"; sym="" ;;
  esac
  if [ ! -e "$root/$path" ]; then
    echo "路径不存在"
    return
  fi
  [ -z "$sym" ] && return
  if [ ! -f "$root/$path" ]; then
    echo "是目录，不能带符号"
    return
  fi
  case "$sym" in
    *[!0-9]*) ;;
    *) echo "用行号引用会漂移，请改用符号"; return ;;
  esac
  case "$sym" in
    *[!A-Za-z0-9_.]*)
      grep -qF -- "$sym" "$root/$path" || echo "文件里找不到 $sym"
      return ;;
  esac
  rest="$sym"
  while [ -n "$rest" ]; do
    case "$rest" in
      *.*) part="${rest%%.*}"; rest="${rest#*.}" ;;
      *) part="$rest"; rest="" ;;
    esac
    [ -z "$part" ] && { echo "符号写法不对：$sym"; return; }
    if ! has_word "$root/$path" "$part"; then
      echo "文件里找不到 $part"
      return
    fi
  done
}

run_check() {
  local list=("$@") md n_refs=0 n_bad=0 n_files=0 lineno span reason rel
  for md in "${list[@]}"; do
    [ -f "$md" ] || { echo "没有这个文件：$md" >&2; return 2; }
    n_files=$((n_files + 1))
    rel="${md#$root/}"
    while IFS="$(printf '\t')" read -r lineno span; do
      [ -z "$span" ] && continue
      if ! [[ "$span" =~ $PREFIX_RE ]]; then continue; fi
      case "$span" in
        *[\ \*\?\<\>\{\}]*) continue ;;
      esac
      n_refs=$((n_refs + 1))
      reason="$(check_ref "$span")"
      if [ -n "$reason" ]; then
        n_bad=$((n_bad + 1))
        printf '%s:%s → `%s` : %s\n' "$rel" "$lineno" "$span" "$reason"
      fi
    done < <(extract_refs "$md")
  done
  if [ "$n_bad" -eq 0 ]; then
    echo "OK（$n_files 个文件，$n_refs 条引用全部有效）"
    return 0
  fi
  echo "失效引用 $n_bad 条（共检查 $n_refs 条）" >&2
  return 1
}

selftest_run() {
  local rc out tmp
  tmp="$(mktemp -d "${TMPDIR:-/tmp}/wikicheck.XXXXXX")" || exit 2
  trap "rm -rf '$tmp'" EXIT
  mkdir -p "$tmp/sidecar/internal/x" "$tmp/app/src" "$tmp/docs/wiki"
  cat >"$tmp/sidecar/internal/x/a.go" <<'GO'
package x

type Runtime struct{}

func (r *Runtime) Submit() {}

func helper() {}
GO
  printf 'export const queueInput = 1;\n:root { --bg: #fff; }\n' >"$tmp/app/src/s.ts"

  # 1) 全部有效
  cat >"$tmp/docs/wiki/good.md" <<'MD'
# ok
文件 `sidecar/internal/x/a.go`，目录 `sidecar/internal/x/`，函数 `sidecar/internal/x/a.go:helper`，
方法 `sidecar/internal/x/a.go:Runtime.Submit`，前端 `app/src/s.ts:queueInput`，变量 `app/src/s.ts:--bg`。
通配符 `docs/wiki/*.md`、命令 `cd sidecar && go test` 和不带前缀的 `foo/bar.go` 不检查。
```
代码块里的 `sidecar/nope.go` 不检查
```
这一行的 `sidecar/nope.go` 带标记 <!-- wiki-check: skip -->
MD
  out="$("$0" --root "$tmp" "$tmp/docs/wiki/good.md" 2>&1)"; rc=$?
  if [ $rc -ne 0 ] || [ "${out#OK}" = "$out" ]; then
    echo "自测失败：有效引用被判为失效（rc=$rc）：$out" >&2; return 1
  fi

  # 2) 5 种失效：文件没了、符号没了、方法名没了、行号、目录带符号
  cat >"$tmp/docs/wiki/bad.md" <<'MD'
# bad
1 `sidecar/internal/x/gone.go`
2 `sidecar/internal/x/a.go:NoSuchFunc`
3 `sidecar/internal/x/a.go:Runtime.Cancel`
4 `sidecar/internal/x/a.go:12`
5 `sidecar/internal/x:helper`
6 `sidecar/internal/x/a.go:Runtime.Submit` 这条是有效的
MD
  out="$("$0" --root "$tmp" "$tmp/docs/wiki/bad.md" 2>&1)"; rc=$?
  local n; n="$(printf '%s\n' "$out" | grep -c ' → ')"
  if [ $rc -ne 1 ] || [ "$n" -ne 5 ]; then
    echo "自测失败：应当报 5 条失效并以 1 退出，实际 rc=$rc，报了 $n 条：" >&2
    printf '%s\n' "$out" >&2
    return 1
  fi
  printf '%s\n' "$out"
  echo "自测通过：有效引用全部放行，5 种失效写法全部报出，退出码 0 / 1 正确。"
}

if [ "$selftest" -eq 1 ]; then
  selftest_run
  exit $?
fi

if [ ${#files[@]} -eq 0 ]; then
  while IFS= read -r f; do files+=("$f"); done < <(find "$root/docs/wiki" -name '*.md' | sort)
fi
if [ ${#files[@]} -eq 0 ]; then
  echo "docs/wiki 下没有 md 文件" >&2
  exit 2
fi
run_check "${files[@]}"
exit $?
