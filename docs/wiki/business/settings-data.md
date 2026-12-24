---
title: 设置项与数据位置
summary: 设置页每一节、每个设置存在哪里（config.toml / agent.toml / 数据库 kv / localStorage）、何时生效，以及数据目录一览（桌面与手机）。
code:
  - app/src/views/SettingsView.vue
  - app/src/stores/settings.ts
  - app/src/stores/ui.ts
  - app/src/stores/workspace.ts
  - sidecar/internal/config/config.go
  - sidecar/internal/api/userdata.go
  - sidecar/internal/api/mcp_runtime.go
  - sidecar/internal/api/mcp_install.go
  - sidecar/internal/clientsetup/clientsetup.go
  - sidecar/internal/clientsetup/workbuddy.go
  - sidecar/internal/boot/boot.go
  - sidecar/internal/logsink/logsink.go
  - sidecar/internal/stream/cache.go
related: [business/startup.md, business/source-maps.md, business/downloads-export.md, business/filter-rules.md, platform/data-store.md, platform/logging-security.md, agent/model-services.md, agent/mcp-cli.md]
updated: 2026-12-19（O1e：一键接入的 Claude Desktop / Cursor 配置文件位置；保留 3 份备份、符号链接与原权限、Claude Desktop 需重启；O1d：`welcome_done`、`ui_mode` 自动切换与审批默认 `auto`）
---

# 设置项与数据位置

## 是什么 / 用户看到什么

「设置」页自上而下是：界面风格、音源（插件）、本地音乐、平台、下载、替代版本、助手模型、外部 agent（MCP）、过滤规则（含关键词、歌曲黑名单）、后台服务。每一项的值存在不同的地方，生效时机也不同；这页把它们对齐。

## 规则

1. **存哪里取决于「是不是 sidecar 的业务」**：影响 sidecar 行为的（平台、下载、自动确认、MCP 开关）存 `config.toml`；助手的模型服务存 `agent.toml`；规则与黑名单存数据库表；界面状态（模式、音乐区宽度、最后打开的会话、播放队列）存数据库 kv；纯外观偏好存浏览器 localStorage。
2. **平台与优先级以 sidecar 为准**（硬规则）：`/api/platforms` + `config.toml`，前端不硬编码。`platforms` 为空表示全部启用（每个音源的 `defaultEnabled` 都是 true，新装的插件也追加进 `platforms`）。
3. **`PUT /api/config` 是合并写**：body 里没写的字段保持现值（`sidecar/internal/api/userdata.go:handleConfig`），所以调用方可以只存自己改的那部分。写入前会规范化（`sidecar/internal/config/config.go:normalize`）：格式只认 `mp3` / `original`（手机强制 `original`）、码率只认 128/192/320（默认 320）、`autoConfirmHours` 夹在 1–720（默认 24）、`writeLrc` / `embedLyrics` 默认真、MCP 开关缺省为总开关关 / 写开 / 下载关。
4. **设置页的两种保存方式**：
   - **平台开关与优先级**：改动后 0.3 秒自动保存，且**只发平台字段**（`app/src/stores/settings.ts:savePlatformPrefs`），所以没点「保存」的下载表单改动不会被连带写入。搜索用的就是这份顺序，拖完约 0.3 秒后写入；这之前开搜会用上一份顺序。
   - **下载、替代版本两节**：改完点「保存」（`saveConfig`）才写，对**下一个**任务 / 下一次检查生效。
5. **MCP 三个开关**（总开关、允许歌单与播放、允许下载）立即写 `config.toml` 并重写运行时文件 `mcp-runtime.json`（`sidecar/internal/api/mcp_runtime.go:syncMCPFile`）；总开关关时 `/mcp` 返回 403。**手机端没有这一入口**（嵌入模式 `embedded`，不写运行时文件）。
6. **自动确认**（`autoConfirm` 默认关、`autoConfirmHours` 默认 24）：sidecar 启动时以及之后每 10 分钟检查一次，开启后把超过该时长的试用转为正式映射；未开启则一直留在试用里（见 [source-maps.md](source-maps.md)）。
7. **没有任何数据离开本机**；主程序不收集平台 Cookie 或账号（硬规则）。音源插件声明的设置项（可能是用户自己填的 Cookie）只存在本机 `plugin-settings.json`，只交给那个插件用（插件拿它去访问它声明的网站），不进日志、会话导出，也不给模型看。唯一的出网是平台公开接口与用户自己配的模型服务（助手对话内容、歌单名、搜索词会发给用户填的模型服务，设置页有说明）。
8. 后台服务一节显示 sidecar 地址与健康检查（`alive`）。

## 设置项一览

| 设置 | 存在哪 | 何时生效 |
|---|---|---|
| 界面风格（跟随系统 / 暖白 / 墨黑，桌面与 Android 相同；默认跟随系统；原来的飞书浅色 / 飞书深色 / 量化线场已删除、不迁移，存过的落回跟随系统，见 [phone-shell.md](../platform/phone-shell.md)） | 浏览器 localStorage `mh:theme` | 立即；样式只用 `app/src/styles/tokens.css` 的变量，主题只是几组变量 |
| 歌词页布局（歌词 / 封面） | localStorage `mh:lyricsLayout` | 立即 |
| 启用的平台、平台优先级 | `config.toml` 的 `platforms`、`platformOrder` | 0.3 秒后自动保存；下一次搜索 / 排序 / 换源 |
| 下载目录、格式、码率、写 `.lrc`、嵌入歌词 | `config.toml` 的 `downloadDir`、`downloadFormat`、`mp3Bitrate`、`writeLrc`、`embedLyrics` | 点「保存」；下一个下载任务 |
| 自动确认替代版本、小时数 | `config.toml` 的 `autoConfirm`、`autoConfirmHours` | 点「保存」；启动与每 10 分钟 |
| 助手模型服务（多服务）、审批模式 | `agent.toml`（与 `config.toml` 同目录，0600） | 保存即生效；审批默认 `auto`（没写过 `approval` 的配置），显式写着 `ask` 的不变；见 agent/model-services.md |
| 音源插件：安装、启用 / 停用 | 表 `plugins` + 文件 `<库所在目录>/plugins/<id>.js` | 立即（见 [plugins.md](../platform/plugins.md)）；装好默认启用，`platforms` 不为空时自动加进去 |
| 音源插件的设置项（插件自己声明，如 Cookie、地区） | `plugin-settings.json`（与 `config.toml` 同目录，0600）；**不进数据库、日志、会话导出，不给模型看** | 立即；插件下一次调用就读到新值 |
| 外部 agent（MCP）三个开关 | `config.toml` 的 `[mcp]`（`enabled`、`allowWrite`、`allowDownload`） | 立即 |
| 自动检查更新 | `config.toml` 的 `checkUpdates`（缺省开）；上次检查结果 kv `update.last`、跳过的版本 kv `update.skip` | 立即；见 [update-check.md](../platform/update-check.md) |
| 外部客户端一键接入（Claude Desktop / Cursor / WorkBuddy） | 各客户端**自己的**配置文件：`~/Library/Application Support/Claude/claude_desktop_config.json`、`~/.cursor/mcp.json`、`~/.workbuddy/mcp.json`。只改 `mcpServers.opentone` 的 `command` 与 `args`，保留其它条目与设置（条目内其它字段 `disabled`、`env`、`timeout`、未知键，以及所有顶层字段）；文件按 JSON 重新缩进写出，不承诺逐字节不变。写前备份成 `<文件名>.bak-<时间戳>`，每个文件只留最近 3 份；目标文件是符号链接时写进它指向的真实文件；已有文件保留原权限，新文件才 0600 | 点设置页该页签的「一键接入」并在确认框里确认（确认框按真实的 `allowDownload` 写下载权限；总开关关时同一条里一并打开），或 `opentone-sidecar mcp --install <客户端>`；之后**在该客户端里重新连接这个 MCP 服务**——Claude Desktop 要**重启 Claude Desktop**（它只在启动时读配置）。WorkBuddy 另在侧栏「插件 → MCP 服务器」确认状态灯变绿（条目是停用状态时设置页与命令行都会提示去 WorkBuddy 里启用；别的客户端给通用说法） |
| 过滤规则、关键词与歌曲黑名单 | 表 `filter_rules`、`blacklist_keywords`、`blacklist_songs` | 立即（见 [filter-rules.md](filter-rules.md)） |
| 界面模式（App / Agent） | kv `ui_mode` | 立即；没记录时默认 App，但若用户从没手动选过、又通过首次启动引导或导入配好了模型，则自动进入 Agent 并写入 `ui_mode`（`useUiStore().adoptAgentMode()`）；用户手动选过（写过的 `ui_mode`）就不再自动改 |
| 首次启动引导是否已关闭 | kv `welcome_done` | 首次启动时读；「跳过」或「进入」写 `true`。设置 →「后台服务 → 重新打开首次启动引导」只重开，不改这个值 |
| 首启默认音源是否处理过 | kv `defaults_seeded` | 第一次启动时装随包的 Jamendo 后写（值记时间与装了哪些）；写过不再清，卸载后也不会装回。只在 `plugins` 表从没有过行、也没有订阅时才装（`sidecar/internal/api/seed.go`） |
| 最后打开的助手会话 | kv `agent_last_session` | 整页刷新后自动打开 |
| 音乐区是否展开与宽度（300–640px） | kv `agent_workspace` | 立即 |
| 播放队列、模式 / 音量 | kv `player`、`player-prefs` | 改动后 0.4 秒防抖写入（见 [queue.md](queue.md)） |

kv 键的格式 `^[a-z][a-z0-9_-]{0,63}$`（`sidecar/internal/api/userdata.go:stateKey`），读未设置的键得到 `null`，写入必须是合法 JSON。

## 数据目录一览

| 数据 | 桌面（macOS） | 手机（Android / 嵌入） |
|---|---|---|
| `config.toml`、`agent.toml`、`plugin-settings.json`、`mcp-runtime.json` | `~/Library/Application Support/opentone/` | 应用数据目录根 |
| 音源插件文件 `plugins/<id>.js` | 与数据库同目录（默认同上） | `<根>/data/plugins/` |
| 数据库 `opentone.db`（下载记录、歌单、播放历史、播放器状态、映射、规则、黑名单、助手会话） | 同上（`config.DesktopDBPath`）；显式 `--data` 时在 data 目录 | `<根>/data/` |
| 播放缓存 `stream-cache/`（上限 1 GiB）、封面缓存 `cover-cache/`（上限 200 MB） | `~/Library/Caches/opentone/`（`DefaultDataDir`） | `<根>/data/` |
| 日志 `logs/sidecar.log` | `~/Library/Caches/opentone/logs/`；超过 5 MB 轮转，共 3 份（`.1`、`.2`），写出前脱敏 | `<根>/data/logs/` |
| 下载的音乐 | `~/Music/OpenTone` | 系统音乐目录 `…/OpenTone`；无权限时退到 `<根>/downloads` |

- 日志位置与脱敏规则见 platform/logging-security.md；命令行子命令（`tool`、`mcp`）不写这个文件。
- `~/Library/Application Support/Claude/claude_desktop_config.json`、`~/.cursor/mcp.json`、`~/.workbuddy/mcp.json` 属于各自的客户端，不在 OpenTone 的数据目录里；OpenTone 只负责合并写入其中的 `mcpServers.opentone`，且只改 `command` 与 `args`，条目内其它字段（`disabled`、`env` 等）保留，不替用户改 `disabled`。Claude Code（`~/.claude.json`）与 Codex（`~/.codex/config.toml`）**不写**，只给复制文本。
- 清缓存目录只会清掉播放缓存与日志，不会清掉映射和播放记录（数据库在配置目录，R-31）。

## 流程

```mermaid
flowchart LR
  UI[设置页] -- 平台：0.3s 自动 --> CFG[PUT /api/config 合并写]
  UI -- 下载/替代版本：点保存 --> CFG
  CFG --> TOML[(config.toml)]
  CFG --> SYNC[syncMCPFile → mcp-runtime.json]
  UI -- 助手模型 --> AG[/api/agent/config…/] --> ATOML[(agent.toml 0600)]
  UI -- 规则/黑名单 --> DB[(opentone.db)]
  UI -- 模式/队列/宽度 --> KV[PUT /api/state/key → kv]
  UI -- 主题 --> LS[(localStorage)]
```

## 代码地图

| 职责 | 文件 | 关键函数 / 类型 |
|---|---|---|
| 设置页 | `app/src/views/SettingsView.vue` | 组件本身 |
| 设置状态、主题、平台保存 | `app/src/stores/settings.ts` | `app/src/stores/settings.ts:useSettingsStore`、`app/src/stores/settings.ts:THEMES`、`app/src/stores/settings.ts:savePlatformPrefs`、`app/src/stores/settings.ts:saveConfig` |
| 界面模式与会话 id 存取 | `app/src/stores/ui.ts` | `app/src/stores/ui.ts:useUiStore` |
| 音乐区布局存取 | `app/src/stores/workspace.ts` | `app/src/stores/workspace.ts:useWorkspaceStore` |
| 配置结构、规范化、路径 | `sidecar/internal/config/config.go` | `sidecar/internal/config/config.go:File`、`sidecar/internal/config/config.go:MCP`、`sidecar/internal/config/config.go:normalize`、`sidecar/internal/config/config.go:DefaultConfigPath`、`sidecar/internal/config/config.go:DefaultDataDir`、`sidecar/internal/config/config.go:DefaultDownloadDir`、`sidecar/internal/config/config.go:DesktopDBPath` |
| 配置与 kv 接口 | `sidecar/internal/api/userdata.go` | `sidecar/internal/api/userdata.go:handleConfig`、`sidecar/internal/api/userdata.go:handleState` |
| MCP 运行时文件 | `sidecar/internal/api/mcp_runtime.go` | `sidecar/internal/api/mcp_runtime.go:syncMCPFile` |
| 启动时决定数据库与日志位置 | `sidecar/internal/boot/boot.go` | `sidecar/internal/boot/boot.go:Start`、`sidecar/internal/boot/boot.go:Options` |
| 日志轮转与脱敏 | `sidecar/internal/logsink/logsink.go` | `sidecar/internal/logsink/logsink.go:NewRotator`、`sidecar/internal/logsink/logsink.go:Setup` |
| 播放缓存目录 | `sidecar/internal/stream/cache.go` | `sidecar/internal/stream/cache.go:NewCache` |

## 设计取舍

- 数据库放配置目录而不是缓存目录（R-31）：清缓存不该丢映射、歌单、播放记录；配置与数据库同处，备份一个目录即可。
- 平台偏好单独、防抖保存：切平台开关要即时手感，而下载表单要显式保存；二者分开，互不牵连（保存时只发平台字段）。
- 播放队列、歌单、平台勾选早已从 localStorage 搬进 SQLite / `config.toml`，旧的一次性导入代码已删除；浏览器里只剩纯外观偏好（主题、歌词页布局）（R-16）。
- 配置合并写：没传的字段保持原值，窄调用方（如 MCP 开关、平台偏好）不必先读后写（R-13）。
- 音量与队列分键存（R-17），拖音量条不会重写整个队列。

## 改动时注意

- 新增设置项：先决定它是业务（`config.File`，注意 `normalize` 的默认与夹取，并补 `sidecar/internal/config/config_test.go`）、助手（`agent.toml`）、还是界面状态（kv）；不要往 localStorage 放需要跨窗口 / 跨重装保留的东西。
- 改 `GET/PUT /api/config` 响应：跑契约快照。
- 手机端新设置要考虑 `normalize` 对手机的强制值（下载格式固定 `original`）。
- 新增 kv 键名遵守 `stateKey` 正则；小写、下划线或连字符。
- 任何会写密钥的设置（模型 Key）只能放 `agent.toml`（0600），不得进 `config.toml`、日志或前端状态（`GET /api/agent/config` 只回 `hasKey`）。
