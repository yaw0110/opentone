---
title: 总览：一页看懂 OpenTone
summary: 产品是什么、三个进程三层怎么分工、桌面与手机的差异、数据放在哪、硬规则摘要，以及接下来该读哪几页。
code:
  - app/src/api.ts
  - app/src/platform.ts
  - app/src/stores/sidecar.ts
  - app/src-tauri/src/lib.rs
  - app/src-tauri/src/desktop.rs
  - app/src-tauri/src/embedded.rs
  - sidecar/cmd/opentone-sidecar/main.go
  - sidecar/internal/boot/boot.go
  - sidecar/mobile/mobile.go
  - sidecar/internal/api/server.go
  - sidecar/internal/config/config.go
related: [platform/architecture.md, platform/api-conventions.md, platform/data-store.md, platform/build-release.md, glossary.md, agent/architecture.md]
updated: 2026-12-14（0.6.0）
---

# 总览：一页看懂 OpenTone

## 是什么 / 用户看到什么

OpenTone 是一个**本机运行的多平台音乐应用**：同时搜索用户导入的多个音源（JS 音源插件；主程序不自带任何商业音乐平台），播放、下载、转码导出，管理自己的歌单和播放队列。某个音源不能播的歌，会按规则找别的音源的同一首歌来替换（换源）。应用里还有一个**音乐 agent**：用户用自然语言让它找歌、建歌单、播放、下载；外部 agent（Claude Code、Codex 等）也能通过 MCP 或命令行控制同一个应用。

当前版本 1.4.1（GPL-3.0，1.0.0 为开源首发；1.1.0 加入一个文件配完音源与模型、首次启动引导、随包 Jamendo；1.2.0 加入订阅音源：每次启动重新获取、只放内存；1.3.0 首次启动自带 Jamendo、引导里一键接入外部 AI 客户端、一个插件可以带多个音源；1.3.1 修 WorkBuddy 等严格校验结果格式的客户端里卡片不显示、调用被判失败；1.3.2 卡片点一首整单入队、随包 Jamendo 默认排在用户音源之后；1.3.3 支持卡片的 AI 客户端里专辑/歌单/榜单曲目与播放队列直接画成卡片；1.3.4 修 Android 17 后台换歌后被系统静音；1.3.5 修封面加载慢或缺失；1.4.0 加入自动检查更新与 opentone:// 一键配置链接、剪贴板识别及配置码 OTC1_…；1.4.1 兼容代理 Fake-IP 198.18.0.0/15，修手机开梯子时订阅与境外音源被误拦）。界面有 跟随系统 / 暖白 / 墨黑 三种主题，手机是左侧抽屉导航（[platform/phone-shell.md](platform/phone-shell.md)）；没有授权与付费，装上就能用全部功能；主程序不内置任何商业音乐平台，音源是用户导入的插件（[platform/plugins.md](platform/plugins.md)），随包另附一个开源免费的 Jamendo（CC 音乐）音源（首次启动自动安装并启用，只做一次，卸载后不会装回）；内置的音源还有本地音乐（[business/local-library.md](business/local-library.md)）。

## 总体架构

```mermaid
flowchart LR
  subgraph W["窗口（WebView）"]
    FE["Vue3 + Pinia 前端<br/>app/src"]
  end
  subgraph S["Tauri v2 壳（Rust）"]
    SH["lib.rs 状态与命令<br/>desktop.rs 拉起子进程<br/>embedded.rs 进程内调用 Go 库"]
    MP["ot-media 插件<br/>（手机：前台服务 + MediaSession）"]
  end
  subgraph G["Go 本地服务 sidecar（只监听 127.0.0.1）"]
    API["internal/api<br/>HTTP + SSE + ndjson + /mcp"]
    CORE["tools · agent · rank · provider<br/>download · stream · transcode"]
    DB[("SQLite<br/>opentone.db")]
  end
  EXT["外部 agent<br/>MCP 桥 / 命令行"]
  NET["音乐平台<br/>模型服务（OpenAI 兼容）"]

  FE -- "invoke sidecar_info → url + token" --> SH
  FE -- "HTTP（X-Token）" --> API
  SH -. "桌面：stdout 第一行 ready / stdin 管道" .-> G
  SH -. "手机：OtStart(root) 同进程" .-> G
  MP --- FE
  EXT -- "受限凭证（mcp-runtime.json）" --> API
  API --> CORE --> DB
  CORE --> NET
```

要点：

- **前端只和 sidecar 说话**，用 HTTP；所有调用集中在 `app/src/api.ts`，Tauri 插件集中在 `app/src/platform.ts`。拿到 sidecar 地址和令牌的唯一途径是 Tauri 命令 `sidecar_info`（`app/src-tauri/src/lib.rs:sidecar_info`，前端在 `app/src/stores/sidecar.ts:useSidecarStore`）。
- **壳很薄**：桌面拉起并看守 sidecar 子进程，手机把同一套 Go 代码编成 `libopentone.so`、在同一进程里启动。业务不写在 Rust 里。
- **sidecar 是业务的全部**：搜索排序、换源决策、黑名单与过滤规则、下载与转码、数据库、agent 运行时与工具都在这里。

## 三个进程三层

| 层 | 在哪 | 职责 | 不做什么 |
|---|---|---|---|
| 前端 | `app/src` | 交互状态、展示、播放器（WebView 的 `<audio>`）、把用户操作翻译成接口调用 | 不决定「哪首歌、哪个版本、排第几」；不硬编码平台清单；不直接调用 Tauri 插件（走 `platform.ts`） |
| Tauri 壳 | `app/src-tauri` | 窗口与系统能力（对话框、通知、Finder 定位、MediaSession）；桌面拉起、看守、重启 sidecar；手机读系统音乐目录交给 Go | 不放业务规则 |
| sidecar | `sidecar` | 全部业务规则与数据；对外的 HTTP 接口、MCP、命令行 | 不画界面；不存平台 Cookie |

桌面是三个**进程**（窗口进程 + sidecar 子进程，外加外部 agent 另起的 MCP 桥进程）；手机只有一个进程，三层仍然分开。

## 桌面与手机的差异

| 方面 | 桌面（Mac） | Android |
|---|---|---|
| sidecar | 独立子进程 `opentone-sidecar --port 0`，stdout 第一行是 `{"event":"ready","url","token"}`；stdin 管道一断就退出 | 编成 `libopentone.so`，壳经 `OtStart` 在进程内启动，返回同样的 ready JSON |
| 看守 | `desktop.rs` 每秒检查子进程，退出后自动重启一次，并向前端发 `sidecar://restarted / error / exited` | 无子进程；退出由壳调 `OtStop` |
| 数据目录 | 配置、数据库在 `~/Library/Application Support/opentone/`；缓存与日志在 `~/Library/Caches/opentone/` | 全部在应用私有目录 `app_data_dir` 之下（`config.toml`、`data/`、`cache/`、`downloads/`） |
| 下载 | `~/Music/OpenTone`；有 ffmpeg 时转 MP3 / 转码导出 | `Music/OpenTone`（共享存储）；**没有 ffmpeg**，保存原始格式，不提供转码导出 |
| 外部 agent（MCP、命令行） | 可用 | 不可用（`embedded` 模式不写 `mcp-runtime.json`） |
| 界面 | 侧栏 + 播放条；Mac 标题栏 overlay | 640px 以下是 Fastctx 式外壳：左侧抽屉导航、粘顶页头、浮起播放卡片，主题（桌面与 Android）只有 跟随系统 / 暖白 / 墨黑（[platform/phone-shell.md](platform/phone-shell.md)）；`ot-media` 插件提供锁屏控制与前台服务 |

细节见 [platform/architecture.md](platform/architecture.md)、[platform/media.md](platform/media.md)。

## 数据放在哪

| 数据 | Mac 位置 | 说明 |
|---|---|---|
| 配置 `config.toml`、模型服务 `agent.toml` | `~/Library/Application Support/opentone/` | 权限 0600；`agent.toml` 含模型 Key，永不打印 |
| 数据库 `opentone.db` | 同上 | 歌单、历史、下载记录、映射、黑名单、规则、agent 会话……（[platform/data-store.md](platform/data-store.md)）。显式 `--data` 启动时库留在 data 目录 |
| 外部 agent 凭证 `mcp-runtime.json` | 同上 | 只在设置里打开「外部 agent」时存在 |
| 试听缓存、日志、下载暂存 | `~/Library/Caches/opentone/`（`stream-cache/`、`cover-cache/`、`logs/sidecar.log`） | 可随时清理；日志已脱敏 |
| 下载的音乐 | `~/Music/OpenTone`（可在设置里改） | 用户的文件，应用不会无故删除 |
| 前端的小偏好 | 浏览器 `localStorage`（主题 `mh:theme` 等）与库里的 `kv` 表（播放队列、模式、工作区布局） | |

Android 签名密钥**不在仓库也不在应用里**，由发布者保管，从不打印、不提交（[platform/build-release.md](platform/build-release.md)）。

## 分工原则

> 「哪首歌、哪个版本、排第几」的规则只写在 sidecar；前端只管交互状态与展示。

具体到代码：搜索打分与合并在 `sidecar/internal/rank`，换源门槛与优先级在 `sidecar/internal/api/substitute.go`，过滤规则在 `sidecar/internal/rules`，音源清单与能力在注册表 `sidecar/internal/provider/provider.go:Registry`（音源全部是用户导入的插件）。前端只按返回的 `rank`、`/api/platforms`、`/api/substitute` 的结果组装界面。这样 agent、MCP、命令行和窗口拿到的是同一套答案。

## 硬规则摘要

完整条文在仓库根的 `CLAUDE.md`（用户维护，不在 wiki 里改）。读代码前要记住：

1. 主程序不收集平台 Cookie 或账号；用户为音源插件填的凭证只存本机、不给模型看（见 [platform/plugins.md](platform/plugins.md)）。
2. 不静默换源：自动换源的版本先进**试用**、当场提示可拒绝；只有用户开启「自动确认」后试用到期才自动转为映射；下载必须有正式映射。
3. 平台清单与开关以 sidecar（`/api/platforms` + `config.toml`）为准，前端不硬编码。
4. Android 签名密钥永不提交、不打印。
5. 样式只用 `app/src/styles/tokens.css` 的令牌，不写死颜色。
6. 修缺陷先写能复现的测试，再记入 `docs/DEFECTS.md`；改掉的旧逻辑记入 `docs/REBUILD.md`。
7. **业务数据一律软删并级联，软删的数据不恢复（再添加是新行）；只有 `source_maps` 物理删除；谁改的记在行上**（见 [platform/data-store.md](platform/data-store.md)），由测试 `sidecar/internal/store/softdelete_test.go:TestNoPhysicalDeletes` 守着。
8. 接口只监听 `127.0.0.1`；外部 agent 只拿受限凭证，不拿主令牌（D-31，[platform/logging-security.md](platform/logging-security.md)）。

## 接下来读哪里

| 想了解 | 读 |
|---|---|
| 每个目录、每个包是干什么的，包之间怎么依赖 | [platform/architecture.md](platform/architecture.md) |
| 接口怎么鉴权、错误长什么样、怎么加接口 | [platform/api-conventions.md](platform/api-conventions.md) |
| 表结构、迁移、软删、`*_by` | [platform/data-store.md](platform/data-store.md) |
| 音源层（接口、注册表、换源打分、歌词回退） | [platform/providers.md](platform/providers.md) |
| 播放、缓存、转码 | [platform/media.md](platform/media.md) |
| 日志、令牌、本机监听 | [platform/logging-security.md](platform/logging-security.md) |
| 怎么打包、发版 | [platform/build-release.md](platform/build-release.md) |
| 怎么测 | [platform/testing.md](platform/testing.md) |
| 某个功能的规则与流程（搜索、换源、歌单、队列、下载……） | [INDEX.md](INDEX.md) 里的 `business/` |
| agent 怎么工作 | [agent/architecture.md](agent/architecture.md) |
| 术语 | [glossary.md](glossary.md) |

## 改动时注意

- 新增一类能力时先想清楚它属于哪一层：规则进 sidecar，展示进前端，系统能力进 `platform.ts` 与壳。
- 改了「数据放在哪」里的任何路径，要同时看 `sidecar/internal/config/config.go:DefaultConfigPath`、`sidecar/internal/config/config.go:DefaultDataDir`、`sidecar/internal/boot/boot.go:Start`，并更新 [business/settings-data.md](business/settings-data.md)。
