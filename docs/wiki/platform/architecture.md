---
title: 进程与模块
summary: 前端分层、Tauri 壳、sidecar 各包的职责与依赖方向、手机进程内运行；改代码前先看一眼这页，知道东西该放哪层。
code:
  - app/src/api.ts
  - app/src/platform.ts
  - app/src/platforms.ts
  - app/src/router/index.ts
  - app/src/stores/sidecar.ts
  - app/src-tauri/src/lib.rs
  - app/src-tauri/src/desktop.rs
  - app/src-tauri/src/embedded.rs
  - app/src-tauri/src/android_sys.rs
  - app/src-tauri/tauri.conf.json
  - app/src-tauri/plugins/ot-media/src/lib.rs
  - sidecar/cmd/opentone-sidecar/main.go
  - sidecar/internal/boot/boot.go
  - sidecar/internal/api/server.go
  - sidecar/mobile/mobile.go
related: [00-overview.md, platform/api-conventions.md, platform/data-store.md, platform/build-release.md, agent/architecture.md]
updated: 2026-12-16
---

# 进程与模块

## 是什么 / 用户看到什么

用户看到的是一个窗口。窗口里跑的是 Vue 前端；前端的所有数据、所有规则都来自本机的 Go 服务 sidecar；Rust 的 Tauri 壳只负责把两者连起来。读这页是为了回答三个问题：**这段代码该写在哪一层**、**这个包依赖谁、被谁依赖**、**手机上同样的东西是怎么跑的**。

## 规则

1. **前端只通过 `app/src/api.ts` 调后端。** 页面、store、组件里不得自己 `fetch` sidecar。拿 sidecar 的地址与令牌是壳的事：`app/src/stores/sidecar.ts` 经 `platform.ts` 的 `sidecarInfo` 读 `sidecar_info`、经 `onSidecarEvents` 监听 sidecar 事件，再用 `setSidecar` 交给 `api.ts`。
2. **Tauri 插件只通过 `app/src/platform.ts` 调。** 它按需 `import()`，在浏览器里自动退化（`openExternal` 退到 `window.open`，`pickDirectory` 返回 `null`）。**没有例外**：`app/src` 里除 `platform.ts` 与测试文件外不得出现 `@tauri-apps/`（静态或动态 `import` 都算），由 `app/src/platformBoundary.test.ts` 守着（R-47）。
3. **规则只在 sidecar。** 前端不打分、不排序、不决定换源、不维护平台清单（`app/src/platforms.ts:platformInfos` 只是 `/api/platforms` 的镜像）。
4. **壳不放业务。** `app/src-tauri/src` 只有：保存 sidecar 的地址与令牌、拉起和看守子进程、手机上的系统调用（系统音乐目录、媒体库扫描）。
5. **sidecar 内部分层单向依赖**：`cmd` → `boot` → `api` → 领域包 → 叶子包。领域包不得反向依赖 `api`。`internal/tools` 与 `internal/agent` 完全不知道 `api.Server` 的存在，工具的执行函数由 `api` 在启动时注册进去（`sidecar/internal/api/tools_http.go:Server.registerTools`）。
6. **所有 sidecar 包放在 `sidecar/internal` 下**（外部不可导入）；`cmd/*` 与 `mobile` 是仅有的入口。

## 流程：一次启动

```mermaid
sequenceDiagram
  participant FE as 前端 (WebView)
  participant SH as Tauri 壳
  participant SC as sidecar
  SH->>SC: 桌面：spawn opentone-sidecar --port 0（stdin 管道保持打开）
  SC-->>SH: stdout 第一行 {"event":"ready","url","token"}
  Note over SH,SC: 手机：embedded.rs 调 OtStart(root)，同进程返回同样的 ready JSON
  FE->>SH: invoke("sidecar_info")
  SH-->>FE: {url, token, alive}
  FE->>SC: 读平台、歌单、队列、映射……（X-Token，App.vue:bootstrapApp）
```

- sidecar 的 `main` 先看 `argv[1]`：`mcp`、`tools`、`tool` 是子命令（MCP 桥、命令行），否则按服务启动（`sidecar/cmd/opentone-sidecar/main.go:subcommand`）。同一个二进制既是服务也是外部 agent 的入口。
- 服务启动后立刻 `api.WatchStdin()`：stdin 一关（父进程退出）就 `os.Exit(0)`，所以手动调试时要用 `tail -f /dev/null | opentone-sidecar …`。
- 壳每秒检查一次子进程（`app/src-tauri/src/desktop.rs:watch_child`）；意外退出时自动重启**一次**（`restart_used`），并向前端发 `sidecar://restarted`；再失败发 `sidecar://error` / `sidecar://exited`，前端 `useSidecarStore` 把 `alive` 置 false。
- 前端的 `bootstrapApp`（`app/src/App.vue:bootstrapApp`）拿到 sidecar 地址后加载一次业务数据；没有激活步骤。

## 代码地图

### 前端 `app/src`

| 层 | 目录 / 文件 | 职责 |
|---|---|---|
| 入口 | `app/src/main.ts`、`app/src/App.vue` | 装 Pinia 与路由；`App.vue` 是壳：加载 → App 模式（侧栏 + 页面）或 Agent 模式；常驻播放条、队列抽屉、正在播放、全局菜单 |
| 路由 | `app/src/router/index.ts` | hash 路由（`#/search` 等）；`/chat` 是旧链接，重定向到搜索并切到 Agent 模式 |
| 页面 | `app/src/views/` | 搜索、歌单广场、榜单、我的歌单与详情、最近播放、下载、待映射、设置，一页一个文件 |
| 组件 | `app/src/components/`、`app/src/components/agent/` | 与具体页面无关的块：播放条、队列、正在播放、Toast；agent 模式的对话、步骤、卡片、会话栏、音乐区（`ws/` 下六个面板） |
| 通用 UI | `app/src/ui/` | `SongList.vue`（**全应用唯一的歌曲列表**）、`VersionPicker.vue`（换版本弹层）、`Collapse.vue`、`Icon.vue`、`ConfirmBar.vue`、`PlaylistSortSelect.vue`；同名 `.ts` 是它们的纯逻辑，便于单测 |
| 状态 | `app/src/stores/` | Pinia：`player`（播放与队列）、`library`（我的歌单）、`downloads`、`sourceMap`、`blacklist`、`settings`、`sidecar`、`toast`、`ui`（App/Agent 模式）、`agent` / `chat` / `workspace`（助手） |
| 纯逻辑 | `app/src/utils/` | 队列分组（`queue.ts`）、SSE 与 ndjson 的客户端（`events.ts`、`agentChannel.ts`、`agentStream.ts`）、歌词解析、Markdown、折叠、撤销与卡片动作…… 不依赖 Vue 组件，大多有 `.test.ts` |
| 组合式 | `app/src/composables/` | 跨组件的小钩子（锚定弹层、对话框焦点、榜单缓存、当前时间） |
| 后端出口 | `app/src/api.ts` | **唯一**的 HTTP 出口：`req` 加 `X-Token`、非 2xx 抛 `ApiError`；还有流式搜索、ndjson 打开器、SSE 地址、`streamUrl` / `coverSrc`（带 `?token=` 给 `<audio>` / `<img>`） |
| 系统出口 | `app/src/platform.ts` | **唯一**的 Tauri 出口（插件与自定义命令、事件）：打开链接、定位文件、选目录 / 文件 / 保存路径、全屏、系统通知、MediaSession、Mac 标题栏；`sidecarInfo`（`sidecar_info`）、`onSidecarEvents`（`sidecar://restarted|error|exited`）、`scanMediaFile`（`scan_media_file`）、`requestLegacyStorage`（`request_legacy_storage`） |
| 令牌 | `app/src/styles/tokens.css`、`app/src/styles/base.css`、`app/src/styles/fonts.css` | 主题只是几组变量（Fastctx 的暖白、墨黑两套，桌面与 Android 相同）；组件样式只用令牌 |
| 手机外壳 | `app/src/components/PhoneDrawer.vue`、`app/src/composables/usePhoneShell.ts` | 640px 以下的抽屉导航、拉动与返回键，见 [phone-shell.md](phone-shell.md) |

浏览器里直接开前端（不经 Tauri）时，`useSidecarStore.load` 会在 `import.meta.env.DEV` 且设了 `VITE_SIDECAR_URL` / `VITE_SIDECAR_TOKEN` 时指向手动起的 sidecar；生产构建**只**走 `sidecar_info`。

### Tauri 壳 `app/src-tauri`

| 文件 | 职责 |
|---|---|
| `app/src-tauri/src/main.rs` | 只调 `opentone_lib::run()` |
| `app/src-tauri/src/lib.rs` | `SidecarInfo`、`SidecarState`；命令 `sidecar_info`、`request_legacy_storage`、`scan_media_file`；注册插件（opener、dialog、notification、`ot-media`，桌面再加 shell）；退出时 `stop_backend` |
| `app/src-tauri/src/desktop.rs` | 仅桌面：先用 shell 插件的 sidecar 机制拉起，失败退到 `std::process::Command`；解析 ready 行（20 秒超时）；`watch_child` 看守与重启 |
| `app/src-tauri/src/embedded.rs` | 仅手机：`extern "C"` 绑定 Go 导出的 `OtSetPublicMusicDir`、`OtStart`、`OtStop`、`OtFreeString` |
| `app/src-tauri/src/android_sys.rs` | 仅 Android：经 JNI 读系统音乐目录；Android 7–9 申请存储权限；通知媒体库扫描文件 |
| `app/src-tauri/plugins/ot-media/` | 本地插件：Rust 侧 `update` / `stop` / `register_listener` 转发给 Kotlin 的 `MediaPlugin`；`MediaPlaybackService` 是前台服务 + MediaSession（锁屏控制、通知）。**播放本身仍是 WebView 的 `<audio>`**。Android 17 会把「从后台启动的」媒体前台服务的声音静音（AudioHardening），所以前台身份一旦拿到就不轻易交出：暂停后仍留在前台 10 分钟（`app/src-tauri/plugins/ot-media/android/src/main/java/io/github/yaw0110/otmedia/MediaPlaybackService.kt:leaveForeground`），一首播完换下一首不报暂停（`app/src/stores/player.ts:ended`），见 DEFECTS D-59 |
| `app/src-tauri/tauri.conf.json` | 窗口、`externalBin`（sidecar）、CSP（`connect-src` 只放 `'self'` 与 `http://127.0.0.1:*`）、macOS ad-hoc 签名；`tauri.macos.conf.json` 加标题栏 overlay，`tauri.android.conf.json` 把 `externalBin` 置空 |
| `app/src-tauri/capabilities/` | 权限：`default.json`（窗口、opener、dialog、notification）、`desktop.json`（只允许 spawn `binaries/opentone-sidecar`）、`mobile.json`（`ot-media`） |

### sidecar `sidecar`

| 包 | 职责 |
|---|---|
| `sidecar/cmd/opentone-sidecar` | 服务入口，另有子命令 `mcp`（MCP stdio 桥）、`tools` / `tool`（命令行） |
| `sidecar/mobile` | `package main`，编成 c-shared 库 `libopentone.so`，导出 `OtStart` 等 C 函数，内部调 `boot` |
| `sidecar/internal/boot` | `Start` / `Stop`：解析配置与数据目录、装日志、建 `api.Server`、监听、返回 ready；手机与桌面共用 |
| `sidecar/internal/api` | **全部 HTTP 路由与业务编排**，按域分文件（见下表）。是唯一同时依赖大多数领域包的包 |
| `sidecar/internal/agent` | 应用内 agent 的运行时：回合循环、历史与压缩、事件流、模型配置；`agent/provider` 是 OpenAI 兼容的流式客户端与错误分类；`agent/catalog` 是内置的服务商目录（models.dev 快照，纯数据 + 查表）。只依赖 `store`、`tools` |
| `sidecar/internal/setup` | **设置导入的识别器**：一个文件或一段文本 → 插件、插件清单、模型服务与没认出的项；纯函数，不联网、不执行插件代码，另带导入的暂存（含模型的 Key，只在内存）。接口在 `sidecar/internal/api/setup.go`，规则见 [setup-import.md](setup-import.md) |
| `sidecar/internal/tools` | 与协议无关的**工具注册表**：定义、风险、来源关卡 `Decide`、稳定错误码。HTTP、MCP、命令行、应用内 agent 共用 |
| `sidecar/internal/mcpbridge`、`sidecar/internal/cli` | 外部 agent 的入口：找到运行中的 sidecar（读 `mcp-runtime.json`），转发 JSON-RPC 或工具调用 |
| `sidecar/internal/provider` | 音源层：`Provider` 接口与注册表、播放策略、换源候选打分 `match.go`、歌词回退（音源本身都是插件，见 `sidecar/internal/plugin`） |
| `sidecar/internal/model` | 歌曲、榜单、歌单分类的形状（JSON 键是存储格式，不改名） |
| `sidecar/internal/rank` | 搜索结果打分、排序、去重合并、版本偏好 |
| `sidecar/internal/rules` | 过滤规则的纯计算（不碰数据库、不碰 HTTP） |
| `sidecar/internal/store` | SQLite：迁移、全部表的读写、软删、`*_by` |
| `sidecar/internal/download` | 下载与导出共用的队列、校验、错误码、整理文件 |
| `sidecar/internal/stream`、`sidecar/internal/transcode`、`sidecar/internal/cache` | 播放代理与试听缓存、ffmpeg 封装、带 TTL 的小缓存 |
| `sidecar/internal/config` | `config.toml` 读写与各目录的默认位置 |
| `sidecar/internal/logsink` | 日志落盘、轮转、脱敏 |
| `sidecar/internal/sse` | SSE 广播中心，下载事件与 agent 指令共用 |
| `sidecar/internal/util`、`sidecar/internal/version` | 歌曲类型与规范化、文件名；版本号（MCP 握手用） |

`sidecar/internal/api` 按域分文件：

| 域 | 文件 |
|---|---|
| 服务骨架：路由、CORS、鉴权闸 | `sidecar/internal/api/server.go` |
| 搜索与候选 | `sidecar/internal/api/search.go`、`sidecar/internal/api/substitute.go`（换源决策、候选缓存、后台补齐与到期转正） |
| 映射与试用 | `sidecar/internal/api/sourcemap.go`、`sidecar/internal/api/trials.go` |
| 发现（榜单、歌单、专辑） | `sidecar/internal/api/catalog.go`（泛型） |
| 播放媒体 | `sidecar/internal/api/media.go`、`sidecar/internal/api/cover.go` |
| 下载与导出 | `sidecar/internal/api/downloads.go`（含 `/api/events`） |
| 用户数据 | `sidecar/internal/api/userdata.go`（历史、`kv` 状态、配置）、`sidecar/internal/api/playlists.go`、`sidecar/internal/api/blacklist.go`、`sidecar/internal/api/rules.go` |
| 凭证与来源 | `sidecar/internal/api/agent_cred.go`（受限凭证）、`sidecar/internal/api/actor.go`（谁在写） |
| 工具与 MCP | `sidecar/internal/api/tools_http.go`（注册与 `/api/tools*`）、`sidecar/internal/api/mcp.go`、`sidecar/internal/api/mcp_runtime.go`、`sidecar/internal/api/mcp_agent.go`（向窗口下发指令、等回执）、`sidecar/internal/api/mcp_tools.go`、`sidecar/internal/api/mcp_download.go`、`sidecar/internal/api/tool_*.go` |
| 应用内 agent | `sidecar/internal/api/agent_http.go` |
| 音源插件 | `sidecar/internal/api/plugins.go`、`sidecar/internal/api/tool_plugins.go` |
| 设置导入 | `sidecar/internal/api/setup.go`（`/api/setup/inspect`、`/api/setup/apply`，只认主令牌） |

### 包依赖

```mermaid
flowchart TD
  main["cmd/opentone-sidecar"] --> boot
  main --> api
  main --> cli
  main --> mcpbridge
  mobile --> boot
  boot --> api
  boot --> logsink
  api --> agent
  api --> tools
  api --> provider
  api --> download
  api --> stream
  api --> store
  api --> rank
  api --> rules
  agent --> store
  agent --> tools
  agent --> aprov["agent/provider"]
  cli --> mcpbridge
  cli --> tools
  download --> provider
  download --> store
  download --> transcode
  stream --> provider
  stream --> transcode
  provider --> rank
  store --> rules
```

省略了叶子包：`config`、`util`、`sse`、`cache`、`version` 几乎被所有包使用，`mcpbridge` 依赖 `config` 与 `version`。看图的重点：**`agent` 不依赖 `api`**，所以 agent 能在没有 HTTP 的单测里跑；**`rank` 不依赖 `provider`**，`provider` 反过来用它给换源候选打分；`store` 只依赖 `rules`（为了种下预置规则）。

## 手机上怎么跑

- 同一份 Go 代码：`sidecar/mobile/mobile.go` 用 cgo 导出 C 函数，`scripts/build-mobile-lib.sh android` 编成 `libopentone.so`，`scripts/sync-android-jni.sh` 拷进 Gradle 的 `jniLibs`。
- 壳在 `cfg(mobile)` 下调 `OtSetPublicMusicDir` / `OtStart(app_data_dir, 0)`（`app/src-tauri/src/embedded.rs:start`），返回的 ready JSON 与桌面 stdout 的一模一样，前端无差别地走 `sidecar_info`。
- `boot.Options.RootDir` 非空就是手机模式：`config.SetRootDir` 把配置和数据都放到该目录下（[00-overview.md](../00-overview.md) 的「数据放在哪」），`Server.embedded` 为真——MCP 不可用、不写 `mcp-runtime.json`。
- Go 不写死任何 Android 路径：系统音乐目录由壳经 JNI 读出、通过 `OtSetPublicMusicDir` 传入。
- 手机没有 ffmpeg：下载保存原始格式，不提供转码导出（[media.md](media.md)）。

## 设计取舍

- **为什么桌面用子进程而不是把 Go 编进壳**：sidecar 要同时服务窗口、MCP 桥和命令行，必须是一个独立可寻址的 HTTP 服务；崩溃也只影响它自己（D-32 的两层 recover 之外，壳还会重启一次）。手机不能起子进程，所以才有 `libopentone.so`；两端共用同一个 `boot.Start`。
- **为什么 `tools` 与 `agent` 不依赖 `api`**：工具注册表要被四种入口共用，依赖反转后 `api` 只是注册者。
- **为什么前端有 `rank` 视图而无排序**：旧的前端 `rank.ts` 已移除（R-30），改为 sidecar 返回 `rank` 视图，前端只组装。

## 改动时注意

- 新增一个 Tauri 插件、自定义命令或事件的调用：先在 `app/src/platform.ts` 加封装并让它在浏览器里可退化，再在 `app/src-tauri/capabilities/` 里放权限；store、组件只调 `platform.ts` 的函数。直接 `import("@tauri-apps/…")` 会被 `platformBoundary.test.ts` 拦下。
- 新增 sidecar 包：放 `sidecar/internal/<名字>`，依赖方向照上图；会被 `api` 之外的入口（`cli`、`mcpbridge`）用到的，不要引用 `api`。
- 改了壳的命令名（`sidecar_info` 等）要同步改前端调用、测试里注入的假 `__TAURI_INTERNALS__`（见 [testing.md](testing.md)）与 `capabilities`。
- 改了 CSP（`app/src-tauri/tauri.conf.json`）要确认封面 `<img>`、`<audio>`、`connect-src` 仍能访问 `http://127.0.0.1:*`；Android release 只放行回环明文（见 [logging-security.md](logging-security.md)）。
