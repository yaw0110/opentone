# OpenTone

本机运行的开源音乐播放器（桌面 Mac + Android）：统一搜索、播放、下载，按规则自动找替代版本，还带一个能用自然语言帮你找歌、建歌单的音乐 agent。

- **不带任何在线音乐平台。** 在线音源由你自己导入的 **JS 音源插件** 提供（一个插件就是一个 `.js` 文件，跑在沙箱里）；唯一内置的音源是**本地音乐**（你电脑上的音乐文件夹）。
- **本地优先**：播放、下载、歌单、播放队列、最近播放都在本机（SQLite）；服务只监听 `127.0.0.1`；不做云账号。
- **没有授权、激活与付费。** GPL-3.0。

> A local-first open-source music player for macOS (Apple silicon) and Android. It ships **no** online music platform: online sources are JS plugins you import yourself (sandboxed, see [`docs/PLUGIN-API.md`](docs/PLUGIN-API.md)); the only built-in source is your local music folders. GPL-3.0.

## 功能

- **搜索**：多个音源并发搜索，谁先返回谁先显示；结果去重合并，按标题匹配 / 原唱倾向 / 音源优先级排序；歌单、专辑、榜单浏览（取决于音源插件提供的能力）。
- **播放**：队列、循环 / 单曲 / 随机、全屏歌词（无词时到别的音源找）、最近播放；队列按来源分组。
- **换源**：某个音源播不了的歌，先在别的音源里找同一首并提示「以后都用这个 / 不是这首 / 换一个」，不静默替换；所有候选在「待映射」页确认。
- **本地音乐**：添加音乐文件夹，扫描标签、时长、封面与 `.lrc` 歌词，和在线音源一起参与搜索、排序与换源，且优先使用。
- **下载与导出**：队列、校验、失败重试，可转码 / 写标签 / 内嵌歌词（需要本机 ffmpeg；手机保存原格式）。
- **过滤规则与黑名单**：关键词、单曲、按时长 / 平台等条件隐藏或降权。
- **音乐 agent**：接入任何 OpenAI 兼容的模型服务（你自己填地址与 Key，Key 只存本机），用自然语言找歌、建歌单、播放、下载；写操作会在窗口里确认，可撤销。外部 agent（Claude Code、Codex 等）也可通过本机 MCP 或命令行控制同一个应用。
- **主题**：跟随系统 / 暖白 / 墨黑。

## 安装

到 [Releases](../../releases) 下载：

- **Mac（Apple 芯片）**：`OpenTone_<版本>_aarch64.dmg`（或 `.app.zip`）。应用是 ad-hoc 签名、未公证，首次打开要在「系统设置 → 隐私与安全性」里点「仍要打开」。
- **Android**：`OpenTone_<版本>_arm64.apk`。
- `SHA256SUMS.txt`：下载后用 `shasum -a 256 -c SHA256SUMS.txt` 校验。

## 开始用

1. **加音源**：设置 → 音源 → 添加音源（从文件或链接导入一个 `.js` 插件）。确认框会列出插件要访问的网站和需要你填的设置项。一个音源都没有时，搜索页会引导你来这里。
2. **或者加本地音乐**：设置 → 本地音乐 → 添加文件夹。
3. **（可选）配音乐 agent**：设置 → 助手模型，填模型服务的地址、模型名与 Key。

### 关于音源插件

**本仓库不附带任何商业音乐平台的插件，OpenTone 也不提供、不审核、不推荐任何第三方插件。** 插件是第三方代码，请只安装你信任的、并且你有权使用其访问的接口与内容的插件。OpenTone 对插件做了限制（只能访问它声明的网站、拒绝本机与内网地址、资源与时间上限），但这不能代替你的判断。你需要为插件填写的 Cookie / token 只保存在本机，不进日志，不给模型看。写插件见 [`docs/PLUGIN-API.md`](docs/PLUGIN-API.md)，示例在 [`docs/plugin-examples/`](docs/plugin-examples/)。

请遵守所在地法律与各平台的服务条款；不要用于破解、绕过或削弱任何平台的登录、付费、地区、版权或其它访问限制。

## 架构

```text
┌─────────────────────────────────────────────┐
│  OpenTone.app (Tauri v2)                    │
│  Vue3 + Pinia + Vite                        │
│  搜索 / 歌单 / 播放器 / 下载 / agent / 设置   │
└──────────────────┬──────────────────────────┘
                   │ invoke + 本地 HTTP (X-Token)
┌──────────────────▼──────────────────────────┐
│  opentone-sidecar (Go)                      │
│  音源插件（goja 沙箱）· 本地音乐库            │
│  搜索排序 / 换源 / 规则 / agent / MCP         │
│  /api/stream 播放代理 · 下载队列 · SQLite     │
└─────────────────────────────────────────────┘
```

| 层 | 技术 | 职责 |
|----|------|------|
| 壳 | Tauri v2 (Rust) | 拉起 / 守护 sidecar，窗口与系统能力（手机上 Go 库在进程内运行） |
| 前端 | Vue3 + TypeScript + Pinia | 界面、播放器、主题、本地状态同步 |
| 后端 | Go sidecar | 音源插件运行时、本地音乐、搜索与换源规则、agent、流媒体代理、下载、用户数据 API |
| 存储 | SQLite (`opentone.db`) | 歌单、播放历史、下载任务、映射、会话、插件与本地音乐索引 |

```text
app/                 # Tauri + Vue3（src/ 前端，src-tauri/ Rust 壳与 Android 工程）
sidecar/             # Go HTTP API（127.0.0.1）
scripts/             # 构建脚本、浏览器端到端测试（scripts/e2e/）、wiki 引用检查
docs/                # wiki/（现状的活文档）、插件指南与规格、工具清单、缺陷台账、重构记录
```

文档入口：[`docs/wiki/README.md`](docs/wiki/README.md)（怎么读）与 [`docs/wiki/INDEX.md`](docs/wiki/INDEX.md)（每页摘要，「改 X 读哪页」）。sidecar 的接口见 [`sidecar/README.md`](sidecar/README.md)。

## 开发

```bash
# 依赖
cd app && npm ci

# 桌面开发（会先编 sidecar + 起 Vite）
npm run tauri dev

# 测试
cd sidecar && go vet ./... && go test -race ./...
cd app && npx vue-tsc --noEmit && npx vitest run
scripts/e2e/run.sh        # 浏览器端到端，Chromium + WebKit，约 20 分钟，不联网

# 打包（Mac）
cd app && npm run tauri -- build --bundles app,dmg
```

纯浏览器调界面、sidecar 单独调试、Android 构建与签名、发版步骤见 [`CLAUDE.md`](CLAUDE.md) 与 [`docs/wiki/platform/build-release.md`](docs/wiki/platform/build-release.md)。参与贡献见 [`CONTRIBUTING.md`](CONTRIBUTING.md)。

## 数据在哪

- 配置：`~/Library/Application Support/opentone/config.toml`（0600）；模型服务 `agent.toml`、插件设置项 `plugin-settings.json` 也在这里。
- 数据库与插件文件：同目录下的 `opentone.db` 与 `plugins/`。
- 试听缓存与日志：`~/Library/Caches/opentone/`。
- 下载：`~/Music/OpenTone`（Android：`/sdcard/Music/OpenTone`）。

## 许可证

[GPL-3.0](LICENSE)。第三方依赖各自的许可证见各自的包；内置字体 IBM Plex Serif 为 OFL-1.1。
