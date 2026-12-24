<p align="center">
  <img src="app/src-tauri/icons/128x128@2x.png" width="96" alt="OpenTone">
</p>

<h1 align="center">OpenTone</h1>

<p align="center">
  <b>对它说一句话，它去你的音源里找歌、建歌单、播放、下载。</b><br>
  本机运行的开源音乐播放器，内置一个真正能干活的音乐 agent。
</p>

<p align="center">
  <a href="https://github.com/yaw0110/opentone/releases/latest"><img alt="release" src="https://img.shields.io/github/v/release/yaw0110/opentone?color=c05b3a"></a>
  <a href="LICENSE"><img alt="license" src="https://img.shields.io/github/license/yaw0110/opentone"></a>
  <img alt="platform" src="https://img.shields.io/badge/platform-macOS%20(Apple%20silicon)%20%7C%20Android-555">
  <a href="https://github.com/yaw0110/opentone/actions/workflows/ci.yml"><img alt="ci" src="https://github.com/yaw0110/opentone/actions/workflows/ci.yml/badge.svg"></a>
</p>

<p align="center">
  <a href="#音乐-agent">音乐 Agent</a> ·
  <a href="#下载">下载</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#音源插件">音源插件</a> ·
  <a href="#外部-agent-与-mcp">MCP</a> ·
  <a href="#从源码构建">从源码构建</a> ·
  <a href="#english">English</a>
</p>

<p align="center">
  <img src="docs/images/agent-find.png" alt="音乐 Agent：一句话找歌，结果以清单卡呈现">
</p>

> 本页所有截图都是真实运行的结果，不是示意图：生产构建的应用 + 真实的音源（[Jamendo](https://www.jamendo.com/) 上知识共享授权的音乐）+ 真实的模型（DeepSeek），在隔离的临时数据里截取。生成方法见 [`scripts/e2e/README.md`](scripts/e2e/README.md) 的 `shots` 套件。

## 它是什么

- **一个会用工具的音乐 agent。** 你说「帮我找几首适合夜跑的电子音乐」，它自己去搜、筛、比较，把结果整理成一张可以播放 / 存歌单 / 下载的清单；你说「存成歌单」，它先问你，再去做，做完还能撤销。
- **不附带任何商业音乐平台。** 在线音源是 **JS 插件**（一个插件就是一个 `.js` 文件，跑在沙箱里），可以自己导入或让别人给你；安装包另带一个 Jamendo（CC 授权音乐）音源，首次启动时自动安装并启用（只做一次，卸载后不会装回），也可以换成自己申请的 `client_id`。唯一内置的音源是你电脑上的**本地音乐**文件夹。
- **本地优先。** 歌单、播放队列、下载、会话、设置都在本机（SQLite）；服务只监听 `127.0.0.1`；没有账号、没有云同步、没有遥测、没有自动更新检查。
- **规则在后端。** 「哪首歌、哪个版本、排第几」由本机的 Go 服务统一决定（搜索排序、去重合并、换源），所以界面、手机和 agent 看到的结果一致。
- **免费、开源。** GPL-3.0，没有授权、激活与付费。

## 音乐 Agent

侧栏底部在 **App**（常规界面）和 **Agent**（对话）两种模式之间切换。Agent 模式左边是对话，右边是「音乐区」：正在播放、队列、歌单、榜单、下载、待确认，随时能看到 agent 在做什么、做成了什么。

### 一句话找歌

它不是把你的话丢给搜索框：模型会自己拆需求、调用搜索工具（一轮里连续的只读工具并行执行）、对比结果，最后把挑好的歌放进一张清单卡，并给出理由和下一步建议。清单卡上的按钮（播放这些歌 / 存为歌单 / 下载这些歌）是 agent 针对这次结果建议的操作，点了才会执行。

### 写操作先问你，做完能撤销

<table>
  <tr>
    <td width="50%"><img src="docs/images/agent-approval.png" alt="写操作的确认卡"></td>
    <td width="50%"><img src="docs/images/agent-done.png" alt="完成后可撤销"></td>
  </tr>
  <tr>
    <td align="center">建歌单、改歌单、下载这类操作会弹确认卡：写明<b>要对哪些歌做什么</b>，你点「允许」才执行</td>
    <td align="center">做完右侧同步出现新歌单，并给出<b>「撤销」</b>；撤销按操作反向进行，不是整体回滚</td>
  </tr>
</table>

审批有三档（设置或输入框旁可切）：**只读**（写操作一律拒绝）、**每次询问**、**自动**（默认）。不管哪一档，**删除歌单、一次下载超过 10 首、安装或升级音源插件**都一定会让你确认。

### 它能做什么

agent 用的是和 MCP、命令行同一份工具定义（共 33 个，见 [`docs/TOOLS.md`](docs/TOOLS.md)）：

| 方面 | 能做的事 |
|---|---|
| 找歌 | 探索式搜索、已知歌名的批量精确查找（一次最多 20 首，可偏好录音室 / 现场版）、查榜单 / 歌单广场 / 专辑、取歌词 |
| 歌单 | 新建、改名、增删歌、重排、删除（需确认）、查看；重名自动加编号 |
| 播放 | 立即播放 / 下一首播放 / 追加到队列、暂停 / 继续 / 切歌、读取当前播放与队列 |
| 下载 | 批量下载、查看进度、失败重试 |
| 记忆 | 搜索和读取往期会话（「那个歌单是怎么来的？」它会去翻当时的对话） |
| 音源 | 列出、检查、安装、启停音源插件（安装与升级必弹确认框） |

### 为长对话和真实使用做的设计

- **不会半途而废。** 一个回合按轮计步数并设上限，用完时会留一轮让模型把结果交代清楚，你点「继续」就能接着做；模型接口抖动会自动重试，页脚如实写「重试过 N 次」。
- **回合中可以插话。** agent 正在干活时发的新消息会排队，在合适的时机并入；按 Esc 停止，没发出去的文字会退回输入框。
- **上下文自己管。** 按模型的上下文窗口自动压缩历史，并利用前缀缓存省 token：顶栏随时显示这个会话的输入 / 输出 token 与**缓存命中率**（上图里是 87%）。
- **数据是软删的、可追溯的。** 每个改动都记着是哪个会话 / 来源做的；会话可以导出；断线后能续接未完成的回合。
- **工具结果精简。** 给模型的歌曲只带必要字段；给界面的结果另一份（封面、完整元数据），不浪费 token。
- **你的 Key 只在你机器上。** 模型服务的地址和 Key 只保存在本机，不进日志、不进会话记录。

### 换你的模型

设置 → 助手模型里添加任意 **OpenAI 兼容**的服务（官方 API、各家网关、本机 Ollama 都行），可以存多个并随时切换。上面的截图用的是 DeepSeek。

### 深色与手机

<table>
  <tr>
    <td width="68%"><img src="docs/images/agent-dark.png" alt="Agent（深色）"></td>
    <td width="32%" align="center"><img src="docs/images/phone-agent-dark.png" alt="Agent（手机，深色）"></td>
  </tr>
  <tr>
    <td align="center">桌面（深色）：「找五首适合写代码的纯音乐，放进播放队列」</td>
    <td align="center">手机：同一个 agent，全屏对话</td>
  </tr>
</table>

## 外部 Agent 与 MCP

你常用的 agent（Claude Code、Codex、Cursor、Claude Desktop……）也能控制同一个 OpenTone：设置 → 外部 agent（MCP）里打开开关，会生成各家的接入命令，复制即用（以设置页生成的为准），形如：

```bash
claude mcp add opentone -- "/Applications/OpenTone.app/Contents/MacOS/opentone-sidecar" mcp
```

也可以直接用命令行：`opentone-sidecar tools`、`opentone-sidecar tool <名称> key=value`。外部 agent 用的是**受限凭证**：只能访问 MCP 与工具接口，拿不到主令牌，不能冒充应用内 agent；写、下载各有独立开关，默认写入开、下载关。

Claude Desktop、Cursor、WorkBuddy 也用同一个本机 MCP 服务，可以**一键接入**：设置 → 外部 agent（MCP）里选对应页签点「一键接入」，确认框里写明接到哪个客户端、能做什么（搜索、播放、改歌单；下载权限按真实开关写）；首次启动引导里如果检测到这些客户端，只问一次，点「全部接入」就把它们一起写好（不点什么都不改，也没有逐个的确认框）。外部 agent 总开关关着时同一个确认里说明并一并打开；下载权限按你现在的真实设置写明（默认是关的，接入不会替你打开）。OpenTone 只改该客户端配置里的 `opentone` 条目，保留其它条目与设置，改之前备份原文件（每个文件只留最近 3 份）。写的是各客户端自己的配置文件：Claude Desktop `~/Library/Application Support/Claude/claude_desktop_config.json`、Cursor `~/.cursor/mcp.json`、WorkBuddy `~/.workbuddy/mcp.json`；写好后要在那个客户端里**重新连接**这个 MCP 服务；Claude Desktop 只在启动时读配置，要**完全退出再重新打开**。Claude Code 与 Codex 只给复制文本（前者把状态混在 `~/.claude.json`，后者是 TOML）。终端命令是 `opentone-sidecar mcp --install <claude-desktop|cursor|workbuddy>`。片段形如：

```json
"opentone": { "command": "<sidecar 可执行文件绝对路径>", "args": ["mcp"] }
```

## 播放器本身

<table>
  <tr>
    <td><img src="docs/images/search-light.png" alt="搜索（浅色）"></td>
    <td><img src="docs/images/search-dark.png" alt="搜索（深色）"></td>
  </tr>
</table>

- **搜索**：多个音源并发搜索，谁先返回谁先显示；结果去重合并，按标题匹配 / 原唱倾向 / 音源优先级排序；歌单、专辑、榜单浏览（取决于音源插件提供的能力）。
- **播放**：队列（按来源分组）、循环 / 单曲 / 随机、全屏歌词（没有歌词时到别的音源找）、最近播放；Android 有前台服务与锁屏控制。
- **换源**：某个音源播不了的歌，先在别的音源里找同一首并提示「以后都用这个 / 不是这首 / 换一个」，**不会静默替换**；所有候选在「待映射」里统一处理。
- **本地音乐**：添加音乐文件夹，扫描标签、时长、封面与 `.lrc` 歌词，和在线音源一起参与搜索、排序与换源，并且优先使用。
- **下载与导出**：队列、校验、失败重试，可转码 / 写标签 / 内嵌歌词（需要本机装 ffmpeg；手机保存原格式）。
- **过滤规则与黑名单**：按关键词、单曲、时长、音源等条件隐藏或降权（预置「时长不足 60 秒降权」）。
- **界面**：跟随系统 / 暖白 / 墨黑；手机是左侧抽屉导航、浮起的播放卡片。

<p align="center"><img src="docs/images/phone-search.png" width="260" alt="手机搜索"></p>

## 下载

到 [Releases](https://github.com/yaw0110/opentone/releases/latest) 下载：

| 平台 | 文件 | 说明 |
|---|---|---|
| macOS（Apple 芯片） | `OpenTone_<版本>_aarch64.dmg` 或 `.app.zip` | ad-hoc 签名、未公证：首次打开在「系统设置 → 隐私与安全性」里点「仍要打开」。 |
| Android 7.0+（arm64） | `OpenTone_<版本>_arm64.apk` | 需要允许安装来自浏览器 / 文件管理器的应用。 |
| 校验 | `SHA256SUMS.txt` | `shasum -a 256 -c SHA256SUMS.txt` |

**macOS 也可以用 Homebrew 安装**（Apple 芯片）：

```sh
brew trust --cask yaw0110/tap/opentone   # Homebrew 7 起第三方 tap 要先信任
brew install --cask yaw0110/tap/opentone
```

会装到 `/Applications/OpenTone.app`，并把 `opentone-sidecar` 链到 PATH；安装后自动去掉隔离属性，不用再去「隐私与安全性」里点「仍要打开」。升级 `brew upgrade --cask opentone`，卸载 `brew uninstall --cask opentone`（加 `--zap` 连歌单库与设置一起删，下载的歌不删）。

官方 APK 的签名证书 SHA-256 是 `53ceed0cae0d98229df8e8a1b4b9f86c62e5e316a02abc1c5b230def6898c968`（`apksigner verify --print-certs` 对不上就不是官方包）。

暂时没有 Windows、Linux 和 Intel Mac 的安装包，欢迎贡献（见 [`CONTRIBUTING.md`](CONTRIBUTING.md)）。

## 快速开始

1. **有别人给的配置文件？直接导入**：设置 → 导入配置，选文件、粘贴一段文本或贴一个链接。应用自己认出里面的音源插件与模型服务，一个确认框逐项列出（插件要访问的网站、需要你填的设置项、哪个模型带 Key），勾选后一次装好。认的格式都是现成的：单个插件 `.js`、插件清单 `.json`（见下）、`zip`（里面可以同时放插件与模型配置）、`.env`、LiteLLM 的 `model_list`、OpenTone 自己的 `agent.toml`。细节见 [`docs/PLUGIN-SPEC.md`](docs/PLUGIN-SPEC.md) §7.6。
2. **没有配置文件，就一个一个加**：设置 → 音源 → 添加音源，从文件或链接导入一个 `.js` 插件；设置 → 助手模型，选服务商、填模型名与 Key。**或者**设置 → 本地音乐 → 添加文件夹。
3. 切到 **Agent** 模式，说一句「帮我找几首适合夜跑的歌」。或者回到 App 模式，搜一首歌，双击播放。

插件清单最短的样子（一个地址列出多个插件，形状沿用 MusicFree 的订阅清单）：

```json
{
  "desc": "我的一套音源",
  "plugins": [
    { "name": "示例 A", "url": "https://example.com/a.js", "version": "1.0.0" },
    { "name": "示例 B", "url": "https://example.com/b.js" }
  ]
}
```

模型服务的一段 `.env`（服务商与地址按变量名认，`DEEPSEEK_API_KEY` 就知道是 DeepSeek）：

```bash
# 也可以写成 OPENAI_API_KEY=… 加 OPENAI_BASE_URL=https://…/v1
DEEPSEEK_API_KEY=sk-…
# OPENAI_MODEL=deepseek-chat   # 可选：不写就在确认框里选模型
```

### 把配置做成一条链接

要把一套音源或模型配置分享给别人，可以做成 `opentone://` 链接。对方点一下（或复制后回到 OpenTone），应用直接弹出确认框，不用进设置页：

```text
opentone://subscribe?url=<插件清单的地址>              订阅音源（每次启动重新获取）
opentone://import?url=<配置文件的地址>                 导入配置（模型服务的 .env 等）
opentone://setup?subscribe=<清单地址>&import=<配置地址>  两样一起
```

**没有地方放文件，就做成一串配置码**：把音源订阅、模型配置（或两样一起）加密进一串 `OTC1_…`，整段发给对方，对方复制后打开 OpenTone 就能导入。准备一个 `.env`（见上），用应用自带的命令生成：

```sh
alias ot=/Applications/OpenTone.app/Contents/MacOS/opentone-sidecar   # Homebrew 安装的直接用 opentone-sidecar
ot share models.env                                  # 只配模型
ot share --subscribe https://…/plugins.json          # 只配音源
ot share --subscribe https://…/plugins.json models.env   # 音源 + 模型
```

它会打印配置码，和同样内容的 `opentone://setup?code=…` 链接。

- 地址要做百分号编码（`https://example.com/a.json` → `https%3A%2F%2Fexample.com%2Fa.json`），必须是 https。
- 链接只是把地址送到确认框：要访问哪些网站、有哪些模型服务照常逐项列出，不点确认什么也不装。
- **配置码防一眼看穿，不防有心人**：聊天记录里看不出 Key，但为了让对方不用输密码，解密钥匙就在应用里，而 OpenTone 是开源的，懂行的人能解开。发出去也收不回来，所以给每个人单独的、有额度限制、随时能作废的 Key。
- 聊天软件里点不动这种链接时，让对方复制它（配置码也一样，连同整段消息一起复制也行）再打开 OpenTone，会有一条提示；也可以粘贴到「导入配置 → 粘贴文本」。不想让应用看剪贴板，在设置 → 后台服务里关掉「识别剪贴板里的 OpenTone 链接」。
- 对方要先装好 OpenTone；macOS 上要用安装好的应用（`tauri dev` 下系统不认这个前缀）。

## 音源插件

<p align="center"><img src="docs/images/sources.png" alt="音源设置"></p>

插件是一个带头部注释的 JS 文件，一个插件可以带一个或多个音源（音源才是歌里的平台 id）。多音源插件写成 `@api 2`：

```js
// ==OpenTonePlugin==
// @id          hello-pack
// @name        Hello 音源包
// @version     1.0.0
// @api         2
// ==/OpenTonePlugin==

// ==OpenToneSource==
// @id          alpha
// @name        甲音源
// @hosts       api.alpha.example
// ==/OpenToneSource==
module.exports = {
  async search(q, page) { return { songs: [/* … */], hasMore: false }; },
  async url(song)       { return { url: "https://…", ext: "mp3" }; },
};

// ==OpenToneSource==
// @id          beta
// @name        乙音源
// @hosts       beta.example
// ==/OpenToneSource==
module.exports = { /* 同上 */ };
```

只有一个音源时照旧用 `@api 1`（音源 id = 插件 id），已有插件不用改。

- 写插件：[`docs/PLUGIN-API.md`](docs/PLUGIN-API.md)（给作者的指南）、[`docs/PLUGIN-SPEC.md`](docs/PLUGIN-SPEC.md)（规格）、[`docs/plugin-examples/`](docs/plugin-examples/)（示例）。`jamendo-cc.js` 现在只留一份，位于 [`sidecar/internal/plugin/examples/`](sidecar/internal/plugin/examples/)（随包编译进 sidecar）。
- 写完后可以用 `opentone-plugin-check` 对真实接口逐项检查：`cd sidecar && go run ./cmd/opentone-plugin-check -q <关键词> /path/to/plugin.js`。
- **安全边界**：插件在沙箱（[goja](https://github.com/dop251/goja)）里运行，只能访问它在 `@hosts` 里声明的网站，拒绝本机与内网地址，有时间与资源上限；你为插件填的 Cookie / token 只存在本机，不进日志、不给模型看。安装与升级一定会弹确认框，AI 也不例外。

**批量导入的注意事项**：插件清单里的 `integrity`（可选，`sha256-<base64>`，与网页子资源完整性同一个写法）给了就必须相符，否则那一项不导入；zip 里的 `.env` 或 YAML 如果你填了 Key，就等于把 Key 给了拿到这个文件的人——分享前把它去掉。导入只做一次安装，**不会**替你检查或拉取插件的新版本；插件头里的 `@updateURL` / `@downloadURL` 只是记下来。

**本仓库不附带任何商业音乐平台的插件，唯一的例外是随安装包附带的 Jamendo（CC 授权音乐）示例（首次启动自动安装并启用，只做一次，卸载后不会装回；公开一个可被限流的公用 `client_id`，可换成自己的）；OpenTone 也不提供、不审核、不推荐任何第三方插件。** 插件是第三方代码，请只安装你信任的、并且你有权使用其访问的接口与内容的插件。请遵守所在地法律与各平台的服务条款；不要用于破解、绕过或削弱任何平台的登录、付费、地区、版权或其它访问限制。

## 常见问题

**搜不到歌 / 一个音源都没有？** OpenTone 只随包自带 Jamendo（CC 音乐，首次启动自动装上）；卸掉它之后要先导入音源插件或添加本地音乐文件夹（见上）。agent 也一样：它只能在你启用的音源里找。

**agent 说「做不到」或乱挑？** 它的能力取决于你的模型和你启用的音源。换一个更强的模型，或者多装几个音源试试；每一步用了什么工具、返回了什么，都能在对话里展开看。

**会不会偷偷做我没同意的事？** 默认「自动」：写操作直接执行；随时可切到「每次询问」或「只读」。无论哪一档，删除歌单、一次下载超过 10 首、安装或升级音源插件都会先给你看要做什么，点「允许」才执行；「只读」档下它什么都改不了。

**Mac 提示「无法打开」？** 应用没有 Apple 开发者签名与公证。在「系统设置 → 隐私与安全性」里点「仍要打开」即可。

**下载的歌是什么格式？** 默认转成 mp3（320 kbps），需要本机装好 `ffmpeg`；没装就保存原格式。手机上不转码，保存原格式到 `/sdcard/Music/OpenTone`。

**从旧版本升级？** 1.0.0 起应用标识是 `io.github.yaw0110.opentone`，更早的私有版本不能原地升级。

**数据在哪、怎么备份？** 见下面「数据在哪」，复制整个目录即可。

## 从源码构建

需要：Go（版本见 `sidecar/go.mod`）、Node 20+、Rust 与 [Tauri v2 的系统依赖](https://v2.tauri.app/start/prerequisites/)。

```bash
cd app && npm ci
npm run tauri dev                        # 桌面开发（会先编 sidecar + 起 Vite）
npm run tauri -- build --bundles app,dmg # Mac 打包

cd sidecar && go vet ./... && go test -race ./...
cd app && npx vue-tsc --noEmit && npx vitest run
scripts/e2e/run.sh                       # 浏览器端到端，Chromium + WebKit，约 20 分钟，不联网
```

纯浏览器调界面、Android 构建与签名、发版步骤见 [`CLAUDE.md`](CLAUDE.md) 与 [`docs/wiki/platform/build-release.md`](docs/wiki/platform/build-release.md)。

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
| 壳 | Tauri v2 (Rust) | 拉起并守护 sidecar，窗口与系统能力（手机上 Go 库在进程内运行） |
| 前端 | Vue 3 + TypeScript + Pinia | 界面、播放器、主题、本地状态同步 |
| 后端 | Go sidecar | 音源插件运行时、本地音乐、搜索与换源规则、agent（工具注册表、审批、会话）、MCP、流媒体代理、下载、用户数据 API |
| 存储 | SQLite（`opentone.db`） | 歌单、播放历史、下载任务、映射、会话、插件与本地音乐索引 |

```text
app/       Tauri + Vue3（src/ 前端，src-tauri/ Rust 壳与 Android 工程）
sidecar/   Go HTTP API（127.0.0.1）
scripts/   构建脚本、浏览器端到端测试（scripts/e2e/）、wiki 引用检查
docs/      wiki/（现状的活文档）、插件指南与规格、工具清单、缺陷台账、重构记录
```

agent 的设计（工具注册表、审批与来源关卡、会话与续接、上下文压缩与缓存）见 [`docs/wiki/agent/`](docs/wiki/agent/)。文档入口：[`docs/wiki/README.md`](docs/wiki/README.md)（怎么读）与 [`docs/wiki/INDEX.md`](docs/wiki/INDEX.md)（每页摘要，「改 X 读哪页」）。sidecar 的接口见 [`sidecar/README.md`](sidecar/README.md)。

## 数据在哪

| 内容 | macOS | Android |
|---|---|---|
| 配置、模型服务、插件设置项 | `~/Library/Application Support/opentone/`（`config.toml`、`agent.toml`、`plugin-settings.json`，权限 0600） | 应用私有目录 |
| 数据库与插件文件 | 同目录下的 `opentone.db`、`plugins/` | 应用私有目录 |
| 试听缓存与日志 | `~/Library/Caches/opentone/` | 应用私有目录 |
| 下载的音乐 | `~/Music/OpenTone`（可在设置里改） | `/sdcard/Music/OpenTone` |

## 参与

欢迎 issue 和 PR：[`CONTRIBUTING.md`](CONTRIBUTING.md)。改代码的同一个提交里要同步改 wiki，提交前跑 `scripts/wiki-check.sh`。

## 许可证

[GPL-3.0](LICENSE)。第三方依赖各自的许可证见各自的包；内置字体 IBM Plex Serif 为 OFL-1.1。

**内置的模型服务商目录**（`sidecar/internal/agent/catalog/`）是 [models.dev](https://models.dev) 的 `api.json` 的裁剪快照，按 [MIT 许可证](sidecar/internal/agent/catalog/LICENSE-models.dev) 使用：Copyright (c) 2025 models.dev。快照由 `scripts/gen-model-catalog.py` 生成，来源地址与抓取日期见该目录的 `README.md`。

主要依赖：[Tauri](https://tauri.app/)、[Vue](https://vuejs.org/)、[goja](https://github.com/dop251/goja)、[modernc.org/sqlite](https://gitlab.com/cznic/sqlite)、[dhowden/tag](https://github.com/dhowden/tag)。手机界面的风格参考了 [Fastctx](https://github.com/yc-duan/fastctx)。

音源接入的做法（各平台怎么搜索、怎么取歌词与播放地址）参考了 [guohuiyuan/music-lib](https://github.com/guohuiyuan/music-lib)（AGPL-3.0）：OpenTone 开源之前的闭源版本内置过这个库，本仓库**不包含它的任何代码**（`go list -deps ./...` 里没有它），只是歌曲与榜单的 JSON 字段名仍沿用它的约定，以便老数据能直接读。由它改写而来的各平台插件是独立的 AGPL-3.0 文件，不随本仓库分发。

---

## English

**OpenTone** is a local-first, open-source music player for macOS (Apple silicon) and Android with a built-in **music agent**: tell it "find me some steady electronic tracks for a night run" and it searches your sources, compares results, presents a card of picks, and — after you approve — builds the playlist (with undo).

- **Agent that actually does things.** 33 tools shared with MCP and the CLI; three approval levels (read-only / ask each time / auto), and deleting playlists, bulk downloads and plugin installs always ask; interjecting mid-turn, auto-retry, context compaction with prefix-cache hit rate shown in the title bar. Works with any OpenAI-compatible model service.
- **No commercial music service shipped.** Online sources are **sandboxed JS plugins** (see [`docs/PLUGIN-API.md`](docs/PLUGIN-API.md)); the app also bundles one Jamendo (CC-licensed music) source, installed and enabled on the first start (once; uninstalling it does not bring it back). The only built-in source is your local music folders.
- **Everything stays on your machine.** SQLite for playlists/queue/downloads/sessions, the backend listens on `127.0.0.1` only; no account, sync, telemetry or update check.
- **Drive it from your own agent.** Claude Code, Codex, Cursor… can control the app through a local MCP server or CLI with restricted credentials; the first-start guide can connect every detected client in one click.

Download from [Releases](https://github.com/yaw0110/opentone/releases/latest); build from source with the commands above. The UI is currently Chinese only. Licensed under GPL-3.0. Credits: the phone UI style follows [Fastctx](https://github.com/yc-duan/fastctx), and the way sources are accessed (how each platform is searched, how lyrics and stream URLs are obtained) draws on [guohuiyuan/music-lib](https://github.com/guohuiyuan/music-lib) (AGPL-3.0), which earlier closed-source versions embedded — this repository contains none of its code; only the song/chart JSON field names still follow its convention. We do not provide, review or endorse any third-party plugin: install only what you trust and are entitled to use, and follow local law and the terms of the services you access. The built-in model service catalog is a trimmed snapshot of [models.dev](https://models.dev)'s `api.json`, used under the MIT licence, Copyright (c) 2025 models.dev.
