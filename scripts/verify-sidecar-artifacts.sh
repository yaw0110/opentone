#!/usr/bin/env bash
# Verify Tauri externalBin sidecar artifacts (existence + rough format).
# Usage:
#   ./scripts/verify-sidecar-artifacts.sh              # desktop triples
#   ./scripts/verify-sidecar-artifacts.sh host
#   ./scripts/verify-sidecar-artifacts.sh <triple>[,triple...]
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MODE="${1:-desktop}"
TAURI_DIR="${ROOT}/app/src-tauri/binaries"
SIDECAR_BIN="${ROOT}/sidecar/bin"
HOST=""
if [[ "$MODE" == "host" ]]; then
  HOST="$(rustc -vV | sed -n 's/host: //p')"
fi

out_name() {
  local triple="$1"
  case "$triple" in
    *-pc-windows-*) echo "opentone-sidecar-${triple}.exe" ;;
    *) echo "opentone-sidecar-${triple}" ;;
  esac
}

expect_format() {
  local triple="$1"
  case "$triple" in
    *-apple-darwin) echo "macho" ;;
    *-pc-windows-*) echo "pe" ;;
    *-linux-gnu) echo "elf" ;;
    *)
      echo "unknown triple: $triple" >&2
      return 1
      ;;
  esac
}

check_file_format() {
  local path="$1"
  local kind="$2"
  local desc magic
  desc="$(file -b "$path" 2>/dev/null || true)"
  magic="$(head -c 2 "$path" 2>/dev/null | od -An -tx1 | tr -d ' \n' || true)"

  case "$kind" in
    macho)
      if [[ "$desc" != *"Mach-O"* ]]; then
        echo "  FAIL: expected Mach-O, file(1) says: ${desc:-<empty>}"
        return 1
      fi
      ;;
    pe)
      if [[ "$magic" != "4d5a" ]] && [[ "$desc" != *"PE32"* ]] && [[ "$desc" != *"PE32+"* ]]; then
        echo "  FAIL: expected PE (MZ), magic=${magic:-?} file(1)=${desc:-<empty>}"
        return 1
      fi
      ;;
    elf)
      if [[ "$desc" != *"ELF"* ]]; then
        echo "  FAIL: expected ELF, file(1) says: ${desc:-<empty>}"
        return 1
      fi
      ;;
  esac
  echo "  OK format ($kind): $desc"
}

check_one() {
  local triple="$1"
  local out kind path size
  out="$(out_name "$triple")"
  kind="$(expect_format "$triple")"
  path="${TAURI_DIR}/${out}"

  echo "== ${out} (${triple}) =="
  if [[ ! -f "$path" ]]; then
    echo "  FAIL: missing ${path}"
    return 1
  fi
  ls -la "$path"
  size="$(stat -f%z "$path" 2>/dev/null || stat -c%s "$path")"
  if [[ "$size" -lt 1024 ]]; then
    echo "  FAIL: suspicious size ${size} bytes"
    return 1
  fi
  check_file_format "$path" "$kind"

  local mirror="${SIDECAR_BIN}/${out}"
  if [[ -f "$mirror" ]]; then
    echo "  mirror: ${mirror}"
  else
    echo "  WARN: no copy in sidecar/bin (non-fatal)"
  fi
  echo ""
}

triples=()
case "$MODE" in
  host)
    triples=("$HOST")
    ;;
  desktop)
    triples=(
      aarch64-apple-darwin
      x86_64-apple-darwin
      x86_64-pc-windows-msvc
    )
    ;;
  *)
    IFS=',' read -r -a triples <<<"$MODE"
    ;;
esac

fail=0
for t in "${triples[@]}"; do
  if ! check_one "$t"; then
    fail=1
  fi
done

if [[ "$fail" -ne 0 ]]; then
  echo "verify-sidecar-artifacts: FAILED" >&2
  exit 1
fi
echo "verify-sidecar-artifacts: OK (${#triples[@]} artifact(s))"