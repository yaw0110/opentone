#!/usr/bin/env bash
# 安装 E2E 依赖：npm 包 playwright（钉死版本）与 Playwright 自带的 WebKit。
# 浏览器装到 PLAYWRIGHT_BROWSERS_PATH（默认 $E2E_WORK/browsers，在仓库外）。
# 本机下载浏览器要走代理时：HTTPS_PROXY=<代理地址> scripts/e2e/install.sh
# Chromium 默认用本机 Chrome（channel "chrome"），不需要下载；
# 想用 Playwright 自带的 Chromium：E2E_CHROMIUM_CHANNEL= INSTALL_CHROMIUM=1 scripts/e2e/install.sh
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
_T=${TMPDIR:-/tmp}; WORK=${E2E_WORK:-${_T%/}/opentone-e2e}
export PLAYWRIGHT_BROWSERS_PATH=${PLAYWRIGHT_BROWSERS_PATH:-$WORK/browsers}
mkdir -p "$PLAYWRIGHT_BROWSERS_PATH"
cd "$HERE"
echo "== npm ci（playwright 1.65.1）"
npm ci --no-audit --no-fund
echo "== playwright install webkit → $PLAYWRIGHT_BROWSERS_PATH"
npx playwright install webkit
if [ "${INSTALL_CHROMIUM:-0}" = 1 ]; then npx playwright install chromium; fi
echo INSTALL_OK
