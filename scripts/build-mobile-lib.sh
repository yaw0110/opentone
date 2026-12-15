#!/usr/bin/env bash
# Build libopentone as c-shared for host smoke or Android NDK ABIs.
# Host smoke builds are not release artifacts.
# Default Android ABI is arm64-v8a (no 32-bit). ANDROID_ABIS still overrides.
# Usage:
#   ./scripts/build-mobile-lib.sh              # host .dylib/.so/.dll
#   ./scripts/build-mobile-lib.sh android      # NDK from ANDROID_NDK_HOME, else newest SDK ndk/<ver>
#   ANDROID_ABIS="arm64-v8a armeabi-v7a" ./scripts/build-mobile-lib.sh android
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT_DIR="${ROOT}/app/src-tauri/mobile-libs"
mkdir -p "${OUT_DIR}"
cd "${ROOT}/sidecar"

need_c_compiler() {
  if command -v cc >/dev/null 2>&1 || command -v clang >/dev/null 2>&1; then
    return 0
  fi
  echo "cgo build requires a C compiler (cc or clang); install Xcode CLT / build-essential" >&2
  exit 1
}

build_host() {
  need_c_compiler
  local ext="so"
  case "$(uname -s)" in
    Darwin) ext="dylib" ;;
    MINGW*|MSYS*|CYGWIN*|Windows_NT) ext="dll" ;;
  esac
  local out="${OUT_DIR}/libopentone.${ext}"
  echo "building host ${out}"
  CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -o "${out}" ./mobile
  echo "built ${out}"
}

build_android_abi() {
  local abi="$1" goarch="$2" cc="$3"
  if [[ ! -x "${cc}" ]]; then
    echo "NDK clang not found or not executable: ${cc}" >&2
    echo "set ANDROID_NDK_HOME to a full NDK install (with toolchains/llvm/prebuilt)" >&2
    exit 1
  fi
  local dir="${OUT_DIR}/android/${abi}"
  mkdir -p "${dir}"
  local out="${dir}/libopentone.so"
  echo "building android ${abi} → ${out}"
  CGO_ENABLED=1 GOOS=android GOARCH="${goarch}" CC="${cc}" \
    go build -trimpath -buildmode=c-shared \
    -ldflags="-s -w -extldflags=-Wl,-soname,libopentone.so" \
    -o "${out}" ./mobile
  echo "built ${out}"
}

MODE="${1:-host}"
case "$MODE" in
  host)
    build_host
    ;;
  android)
    if [[ -z "${ANDROID_NDK_HOME:-}" ]]; then
      ndk_root="${ANDROID_HOME:-${HOME}/Library/Android/sdk}/ndk"
      if [[ ! -d "${ndk_root}" ]]; then
        echo "ANDROID_NDK_HOME is required for android builds (no ${ndk_root})" >&2
        exit 1
      fi
      best="$(find "${ndk_root}" -mindepth 1 -maxdepth 1 -type d -exec basename {} ';' | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1)"
      if [[ -z "${best}" ]]; then
        echo "ANDROID_NDK_HOME is required for android builds (empty ${ndk_root})" >&2
        exit 1
      fi
      ANDROID_NDK_HOME="${ndk_root}/${best}"
      echo "using ANDROID_NDK_HOME=${ANDROID_NDK_HOME}"
    fi
    API="${ANDROID_API:-24}"
    HOST_TAG="$(uname -s | tr '[:upper:]' '[:lower:]')-x86_64"
    if [[ "$(uname -s)" == "Darwin" ]]; then
      HOST_TAG="darwin-x86_64"
    fi
    TOOLCHAIN="${ANDROID_NDK_HOME}/toolchains/llvm/prebuilt/${HOST_TAG}/bin"
    abis="${ANDROID_ABIS:-arm64-v8a}"
    for abi in ${abis}; do
      case "${abi}" in
        arm64-v8a) goarch=arm64; prefix="aarch64-linux-android" ;;
        armeabi-v7a) goarch=arm; prefix="armv7a-linux-androideabi" ;;
        x86_64) goarch=amd64; prefix="x86_64-linux-android" ;;
        *)
          echo "unsupported ABI: ${abi}" >&2
          exit 1
          ;;
      esac
      build_android_abi "${abi}" "${goarch}" "${TOOLCHAIN}/${prefix}${API}-clang"
    done
    ;;
  *)
    echo "usage: $0 [host|android]" >&2
    exit 1
    ;;
esac
