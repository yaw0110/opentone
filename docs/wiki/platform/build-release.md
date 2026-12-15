---
title: 构建与发版
summary: sidecar 与手机库的普通 go build、Tauri 打包的做法、生产前端的浏览器检查、zip / dmg / 签名 / SHA256SUMS、GitHub Release 与 CI、Android 构建与签名要点。
code:
  - scripts/build-sidecar.sh
  - scripts/build-mobile-lib.sh
  - scripts/sync-android-jni.sh
  - scripts/verify-sidecar-artifacts.sh
  - app/vite.config.ts
  - app/package.json
  - app/src-tauri/tauri.conf.json
  - app/src-tauri/tauri.macos.conf.json
  - app/src-tauri/tauri.android.conf.json
  - app/src-tauri/Cargo.toml
  - app/src-tauri/gen/android/app/build.gradle.kts
  - sidecar/internal/version/version.go
  - .github/workflows/ci.yml
  - .github/workflows/release.yml
  - CLAUDE.md
  - docs/MULTI-PLATFORM.md
related: [00-overview.md, platform/testing.md, platform/media.md, platform/architecture.md]
updated: 2026-12-15（开源首发 1.0.0）
---

# 构建与发版

## 是什么 / 用户看到什么

用户拿到的是 GitHub Release 里的：Apple 芯片 Mac 的 `OpenTone_<版本>_aarch64.dmg`（或 `.app.zip`）、Android 的 `OpenTone_<版本>_arm64.apk` 和 `SHA256SUMS.txt`。应用 **ad-hoc 签名、未公证**，别的机器首次打开要在「系统设置 → 隐私与安全性」里点「仍要打开」。这页写**怎么造出这些文件、怎么确认它们能用、怎么发出去**；`CLAUDE.md` 有要点速查。

## 规则

1. **不混淆**：没有授权要保护，sidecar 与手机库都是普通 `go build -trimpath -ldflags="-s -w"`，前端是普通 `vite build`。
2. **Go 版本**跟 `sidecar/go.mod`（CI 用 `go-version-file`）。
3. **版本号四处同改**：`app/package.json`、`app/src-tauri/tauri.conf.json`、`app/src-tauri/Cargo.toml`（及 `Cargo.lock` 里 `opentone` 那一项）、`sidecar/internal/version/version.go`（MCP 握手报告）。Android 的 `versionName` 取自 `tauri.conf.json` 的 `version`，`versionCode` 按 `major×1000000 + minor×1000 + patch` 自动算（1.0.0 → 1000000），**不要**再写进配置或开 `autoIncrementVersionCode`。
4. **发版前必须把生产前端在浏览器里逐页点一遍**（`scripts/e2e/run.sh prod`）：能编过不等于能用。
5. **Android 签名密钥永不进仓库、不打印、不重建**：换 keystore 后，装着旧包的手机无法覆盖升级（必须卸载重装、丢数据）。
6. **zip 必须去掉扩展属性**，否则别的机器解压后签名失效、提示「无权打开」。
7. **发完匿名下载一遍并 `shasum -a 256 -c SHA256SUMS.txt`**。
8. **本机打包要抹掉路径里的用户名**：Rust 会把源码与依赖的绝对路径（`/Users/<你>/.cargo/…`）写进二进制的 panic 信息里。本机打 Mac 包与 Android 包前设 `RUSTFLAGS="--remap-path-prefix=$HOME=/home/build"`（Go 部分已有 `-trimpath`），打完用 `strings -a <二进制> | grep -c "$USER"` 确认是 0。GitHub Actions 的路径是 runner 的，不用管。

## 流程

```mermaid
flowchart TD
  T["全量测试：go vet + go test -race；vue-tsc + vitest；wiki-check"] --> V["四处改版本号；提交；打 tag v<版本>"]
  V --> B["npm run tauri -- build --bundles app,dmg<br/>（先 go build 编 sidecar，再 vite build）"]
  B --> C["codesign --verify --deep --strict OpenTone.app"]
  C --> P["生产前端浏览器逐页检查（Chromium + WebKit）"]
  P --> Z["ditto 打 zip；dmg；SHA256SUMS.txt"]
  Z --> G["GitHub Release 附件"]
  G --> R["匿名下载 → shasum -a 256 -c"]
```

推 `v*` tag 时 `.github/workflows/release.yml` 会在 GitHub 上做 Mac 包与 Android 包并建 Release（见下「CI」）；也可以照下面的步骤在本机打包后手动上传。

### 构建细节

- **Mac 打包**：`cd app && npm run tauri -- build --bundles app,dmg`。`app/src-tauri/tauri.conf.json` 的 `beforeBuildCommand` 先 `npm run prepare:sidecar`（= `scripts/build-sidecar.sh host`：按本机三元组编 `opentone-sidecar`，放进 `app/src-tauri/binaries/`），再 `npm run build`（`vue-tsc --noEmit && vite build`）。产物在 `app/src-tauri/target/release/bundle/macos/OpenTone.app` 与 `dmg/`。`scripts/build-sidecar.sh desktop` 一次编 Mac arm64、Mac x86_64、Windows amd64 三个三元组。 <!-- wiki-check: skip -->
- **Rust 外壳**的 release 配置：`strip = true`、`lto = true`、`codegen-units = 1`、`panic = "abort"`（`app/src-tauri/Cargo.toml`）。
- **另起构建目录**要放在以 `target-` 开头的名字下（`.gitignore` 只忽略 `target/` 与 `target-*/`），免得把调试包误提交。

### 检查

- **生产前端的浏览器检查**：生产构建只从 Tauri 拿 sidecar 地址，所以在浏览器里用 Playwright 的 `addInitScript` 注入一个假的 `window.__TAURI_INTERNALS__`，让 `invoke("sidecar_info")` 返回临时 sidecar 的地址与令牌。**sidecar 用打包出来的那个**（`OpenTone.app/Contents/MacOS/` 里，`E2E_SIDECAR_BIN=…`），`--config` 与 `--data` 指临时目录（不要连真实的库）。页面用 `vite preview` 在 **1420 端口**服务 `app/dist`（CORS 只放行它）。`scripts/e2e/run.sh prod` 把这些都做了：逐页打开、检查无 `pageerror`、搜索、榜单追加队列、Agent 卡片。Chromium 与 WebKit 各跑一遍。写法见 [testing.md](testing.md)。 <!-- wiki-check: skip -->
- **签名**：`codesign --verify --deep --strict OpenTone.app`；zip 解压后再验一次；dmg 用 `hdiutil verify`。

### 打包文件

- zip：`ditto -c -k --norsrc --noextattr --noacl --keepParent OpenTone.app OpenTone_<版本>_aarch64.app.zip`。
- dmg：Tauri 的 `bundle_dmg.sh` 靠 Finder 的 AppleEvent，**屏幕锁定时会超时失败**；此时只打 `--bundles app`，用 `hdiutil create -volname OpenTone -srcfolder <含 OpenTone.app 与 /Applications 软链的目录> -format UDZO` 自己做。报 `hdiutil: couldn't unmount … 资源忙` 时先退出 OpenTone、`hdiutil detach` 残留的 `rw.*.dmg` 再重打。
- `SHA256SUMS.txt`：对 dmg、zip 和 APK 各一行。

### 发布与升级

1. `git tag v<版本>` 并推送；Release 的更新说明面向用户。
2. 打 tag 之前，桌面包与 APK 都要从**要打 tag 的那个提交**打，打包后不要再提交代码。
3. 替换本机 `/Applications/OpenTone.app` 之前，先备份数据库（含 `-wal` / `-shm`）、配置与旧版应用；升级可能迁移库，没有降级路径（[data-store.md](data-store.md)）。

## Android

环境：Android SDK 与 NDK `27.2.12479018`（不要让 AGP 自己去下）、JDK 17、Rust 与 `aarch64-linux-android` target（`PATH` 里 rustup 要在前，否则拿到别的 rustc）、Go。需要的环境变量：`ANDROID_HOME`、`ANDROID_NDK_HOME`、`JAVA_HOME`。流程：

```bash
./scripts/build-mobile-lib.sh android     # 编 libopentone.so（默认只 arm64-v8a）
./scripts/sync-android-jni.sh             # 拷进 gen/android 的 jniLibs
cd app && npm run tauri -- android build --target aarch64 --apk
apksigner verify --print-certs OpenTone_<版本>_arm64.apk
```

Gradle 产物 `app/src-tauri/gen/android/app/build/outputs/apk/universal/release/app-universal-release.apk`（`--target aarch64` 时文件名仍是 universal，包内只有 `arm64-v8a`），对外改名为 `OpenTone_<版本>_arm64.apk`。 <!-- wiki-check: skip -->

- **签名**：`app/src-tauri/gen/android/app/build.gradle.kts` 从环境变量 `OPENTONE_ANDROID_SIGNING` 指的 properties 文件读 release 签名（键名 `storeFile / storePassword / keyAlias / keyPassword`）；没设置就不签名，出的是未签名 APK，装不上，要自己用 `apksigner` 签。**keystore 与口令的内容永不打印、永不提交、永不重建。**
- **官方包的证书指纹**：官方发布的 APK 用同一把 release key 签名，证书 SHA-256 是 `53ceed0cae0d98229df8e8a1b4b9f86c62e5e316a02abc1c5b230def6898c968`（公开信息）；`apksigner verify --print-certs` 对不上就不是官方包。
- **release 只对 `127.0.0.1` / `localhost` 放行明文 HTTP**（[logging-security.md](logging-security.md)）。
- **壳的手写部分**：`gen/android` 里入库的 `MainActivity.kt`（返回键交给页面的 `__otBack`、`OpenToneWindow` 桥设系统栏图标深浅）与 `res/values*/ot_colors.xml`（启动底色），见 [phone-shell.md](phone-shell.md)。XML 注释里不能出现 `--`，否则 AGP 打包资源失败。release 开着 R8（`optimization.enable`），只被 JavaScript 调用的 `@JavascriptInterface` 方法要靠 `app/src-tauri/gen/android/app/proguard-rules.pro` 的 keep 规则保住，否则会被删掉（跟随系统会失灵）。
- Gradle 去拉 Maven 时经过系统代理会卡死：打包前 `unset http_proxy https_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY all_proxy`，或配可用的镜像。AGP 发现缺 SDK 组件会自己去下并经常卡住，缺包先用 `sdkmanager` 装好。模拟器用 `-gpu host`。**debug 与 release 签名不同**，切换要卸载重装。

## CI

- `.github/workflows/ci.yml`：`test`（ubuntu：`go vet` + `go test ./...`；`npm ci` + `npm test` + `vue-tsc --noEmit`；**没有 `-race`**，本地才跑）与 `sidecar-desktop`（macOS：按 go.mod 的 Go 版本编三个三元组，`verify-sidecar-artifacts.sh desktop`，上传 artifact）。**不跑 `wiki-check.sh` 与浏览器 e2e**。
- `.github/workflows/release.yml`：推 `v*` tag 时在 macOS arm64 上打 `.app` / dmg / zip，在 Linux 上打 Android APK（签名读 GitHub Secrets：`ANDROID_KEYSTORE_BASE64`、`ANDROID_KEYSTORE_PASSWORD`、`ANDROID_KEY_ALIAS`、`ANDROID_KEY_PASSWORD`；没配置就不出 APK），生成 `SHA256SUMS.txt` 并建 Release。
- Windows 安装包（NSIS）要在 Windows 机器上打，暂缓；Linux、macOS Intel 包也没出。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 桌面 sidecar 构建（三元组） | `scripts/build-sidecar.sh` | `build_one`、`triple_to_go` |
| 手机库构建 | `scripts/build-mobile-lib.sh`、`scripts/sync-android-jni.sh` | `build_android_abi` |
| sidecar 产物检查 | `scripts/verify-sidecar-artifacts.sh` | `expect_format` |
| 版本号 | `app/package.json`、`app/src-tauri/tauri.conf.json`、`app/src-tauri/Cargo.toml`、`sidecar/internal/version/version.go` | `App` |
| Android 签名读取 | `app/src-tauri/gen/android/app/build.gradle.kts` | `signingProperties` |

## 设计取舍

- **不混淆**：混淆只会拖慢构建、让排错变难；代码是开源的。
- **构建之外还要人眼点页面**：最容易出的事故是“能编过、运行起来白屏”，所以发版前要跑生产前端的浏览器检查。
- **只出 Apple 芯片 Mac 包**：其余平台待做（Windows NSIS，macOS Intel 与通用，Linux；ffmpeg 是否捆绑待评估）。

## 改动时注意

- 改了 `app/vite.config.ts`，一定要重新做“生产前端逐页检查”（`scripts/e2e/run.sh prod`）。
- 改了 `docs/MULTI-PLATFORM.md` 里的步骤要同步本页；注意那份文档里的窄屏断点写的是 720px，代码现状是 **640px**（`app/src/App.vue` 的 `@media (max-width: 640px)`）。
- 给 CI 加 `scripts/wiki-check.sh` 是个便宜的改进（见 [testing.md](testing.md)）。
