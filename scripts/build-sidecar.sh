#!/usr/bin/env bash
# Build opentone-sidecar for Tauri externalBin triples.
# Usage:
#   ./scripts/build-sidecar.sh              # host triple only
#   ./scripts/build-sidecar.sh host
#   ./scripts/build-sidecar.sh desktop      # mac arm/amd + windows amd64
#   ./scripts/build-sidecar.sh <triple>[,triple...]
set -euo pipefail
case "${TAURI_ENV_PLATFORM:-}" in
  android|ios)
    echo "skip desktop sidecar: TAURI_ENV_PLATFORM=${TAURI_ENV_PLATFORM}"
    exit 0
    ;;
esac
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MODE="${1:-host}"
TAURI_DIR="${ROOT}/app/src-tauri/binaries"
SIDECAR_BIN="${ROOT}/sidecar/bin"
HOST=""
if [[ "$MODE" == "host" ]]; then
  HOST="$(rustc -vV | sed -n 's/host: //p')"
fi

mkdir -p "${TAURI_DIR}" "${SIDECAR_BIN}"
cd "${ROOT}/sidecar"

triple_to_go() {
  case "$1" in
    aarch64-apple-darwin) echo "darwin arm64" ;;
    x86_64-apple-darwin) echo "darwin amd64" ;;
    x86_64-pc-windows-msvc|x86_64-pc-windows-gnu) echo "windows amd64" ;;
    aarch64-pc-windows-msvc) echo "windows arm64" ;;
    x86_64-unknown-linux-gnu) echo "linux amd64" ;;
    aarch64-unknown-linux-gnu) echo "linux arm64" ;;
    *)
      echo "unsupported triple: $1" >&2
      return 1
      ;;
  esac
}

out_name() {
  local triple="$1"
  case "$triple" in
    *-pc-windows-*) echo "opentone-sidecar-${triple}.exe" ;;
    *) echo "opentone-sidecar-${triple}" ;;
  esac
}

build_one() {
  local triple="$1"
  local goenv out
  goenv="$(triple_to_go "$triple")"
  # shellcheck disable=SC2086
  set -- $goenv
  local goos="$1" goarch="$2"
  out="$(out_name "$triple")"
  echo "building ${out} (GOOS=${goos} GOARCH=${goarch})"
  GOOS="${goos}" GOARCH="${goarch}" CGO_ENABLED=0 \
    go build -trimpath -ldflags="-s -w" \
    -o "${TAURI_DIR}/${out}" ./cmd/opentone-sidecar
  cp "${TAURI_DIR}/${out}" "${SIDECAR_BIN}/${out}"
  echo "built ${TAURI_DIR}/${out}"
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

for t in "${triples[@]}"; do
  build_one "$t"
done
