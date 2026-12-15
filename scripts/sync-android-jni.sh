#!/usr/bin/env bash
# Copy libopentone.so into the Tauri Android jniLibs tree (after `tauri android init`).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SRC="${ROOT}/app/src-tauri/mobile-libs/android"
DST="${ROOT}/app/src-tauri/gen/android/app/src/main/jniLibs"

if [[ ! -d "$SRC" ]]; then
  echo "missing ${SRC}; run: ./scripts/build-mobile-lib.sh android" >&2
  exit 1
fi
if [[ ! -d "${ROOT}/app/src-tauri/gen/android" ]]; then
  echo "missing Android project; run: cd app && npm run tauri -- android init" >&2
  exit 1
fi

mkdir -p "$DST"
synced=0
for abi in arm64-v8a armeabi-v7a x86_64 x86; do
  if [[ -f "${SRC}/${abi}/libopentone.so" ]]; then
    mkdir -p "${DST}/${abi}"
    cp "${SRC}/${abi}/libopentone.so" "${DST}/${abi}/libopentone.so"
    echo "synced ${abi}"
    synced=1
  elif [[ -d "${DST}/${abi}" ]]; then
    rm -rf "${DST}/${abi}"
    echo "removed stale ${abi}"
  fi
done
if [[ "$synced" -ne 1 ]]; then
  echo "no libopentone.so under ${SRC}" >&2
  exit 1
fi
