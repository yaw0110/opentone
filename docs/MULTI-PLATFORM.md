# OpenTone 多端构建

架构：Vue3 UI + Tauri 壳 + Go 本地 API。桌面仍用 sidecar 子进程；Android 把同一套 API 编成 `libopentone` 进程内启动。

## Mac

```bash
cd app
npm run prepare:sidecar          # 当前 host 三元组
npm run tauri -- build --bundles app
```

产物：`app/src-tauri/target/release/bundle/macos/OpenTone.app`

## Windows

在 macOS 上可先交叉编译 sidecar：

```bash
./scripts/build-sidecar.sh desktop
npm run verify:sidecar:desktop   # 在 app/ 下；检查 Mach-O / PE 与命名
# 含 opentone-sidecar-x86_64-pc-windows-msvc.exe
```

在 **Windows** 机器上完成壳打包（需 VS Build Tools + WebView2）：

```bash
cd app
npm install
npm run prepare:sidecar
npm run tauri -- build --bundles nsis
# 或: npm run tauri -- build --bundles msi
```

产物大致在：`app/src-tauri/target/release/bundle/nsis/` 或 `msi/`。

配置目录：`os.UserConfigDir()/opentone`（Windows 为 `%AppData%\opentone`）。首次启动会从旧 `~/.config/opentone` / MusicHub 路径迁移。

## Android

正式包只出 `arm64-v8a`。`libopentone.so` 是普通 `go build -buildmode=c-shared`。环境、签名、versionCode 和对外文件名见 `CLAUDE.md`「Android 发版」。工程已经 `android init` 过，不要再 init 一遍。

```bash
./scripts/build-mobile-lib.sh android
./scripts/sync-android-jni.sh
cd app && npm run tauri -- android build --target aarch64 --apk
```

`versionName` 来自 `tauri.conf.json` 的 `version`，Tauri 写到 `app/src-tauri/gen/android/app/tauri.properties`。`versionCode` 不另配：`major*1000000 + minor*1000 + patch`（0.2.1 → 2001）。

Gradle 产物：`app/src-tauri/gen/android/app/build/outputs/apk/universal/release/app-universal-release.apk`（只有 `arm64-v8a`）。发布文件名用 `OpenTone_<ver>_arm64.apk`，发版前用 `apksigner verify --print-certs` 核对签名证书。release 只对 `127.0.0.1` / `localhost` 放行明文。

调试：`cd app && npm run tauri -- android dev`。`ANDROID_ABIS` 可以临时加回别的 ABI，默认没有 32 位。

壳在 `cfg(mobile)` 下调用 `OtStart(app_data_dir)`，前端仍走 `sidecar_info` → HTTP。`OtStart` 之前壳经 JNI 读 `Environment.getExternalStoragePublicDirectory(DIRECTORY_MUSIC)`（失败则用 `/storage/emulated/0/Music`）交给 Go，**Go 不写死 Android 路径**。

下载默认落在该目录下的 `OpenTone/`（模拟器上即 `/storage/emulated/0/Music/OpenTone/`），系统媒体库和其它播放器能看到。以前存进应用私有 `downloads/` 的默认值会改到这里；设置里另外指定的路径保留。Android 上设置页只读显示目录，没有「选择下载目录」（系统选择器返回的 `content://` Go 用不了）。下载页和歌曲菜单都不提供「在文件夹中显示」。

`Music/` 拒绝 `.part`、图片和普通文本。`.part` 写在应用缓存，完成后复制进 `Music/OpenTone/` 再删掉临时文件（私有目录和共享存储不是同一个文件系统，`rename` 会 `EXDEV`）。`.mp3` / `.flac` / `.m4a` / `.wav` / `.ogg` 和 `.lrc` 可以直接写。封面仍留在缓存。写完后扫描媒体库。

权限：Android 7–9（API 24–28）首次下载请求 `WRITE_EXTERNAL_STORAGE`（manifest `maxSdkVersion=28`）。拒绝则改存应用私有 `downloads/` 并提示。Android 10 及以上不申请存储权限；在 API 35 上，不带任何存储权限也能直接创建上述音频和 `.lrc`。

手机没有 ffmpeg。格式固定为原始文件，设置和下载页不提供转码、导出。相关失败文案是「手机版保存原始格式」，不出现 `ffmpeg_missing`，也不提示缺 ffprobe。封面写在应用缓存，不写进 `Music/`。

正式发布必须固定签名密钥：换了密钥，装着旧包的手机无法覆盖升级。

## 前端平台能力

所有 Tauri 插件调用经 [`app/src/platform.ts`](../app/src/platform.ts) 封装；窄屏（≤640px，全应用唯一断点，见 `app/src/styles/base.css`）改为手机布局，窗口 `minWidth` 为 360。

## 与 go-music-dl 打包对照

完整差距表见 [`PRODUCT.md`](PRODUCT.md)。OpenTone **不做**公开 Web/Cookie/扫码。Android arm64 正式包已能在本机打出，见上面。还没做的：

1. Windows NSIS（真机打包）
2. CI 产出 Mac arm/amd + Windows sidecar 三元组 artifact

