---
title: 日志与安全边界
summary: 日志落盘位置、5 MB × 3 轮转与脱敏规则（含 D-44）、主令牌与外部 agent 受限凭证（D-31）、只监听 127.0.0.1、手机 release 只放行回环明文、不存 Cookie、模型 Key 的保管。
code:
  - sidecar/internal/logsink/logsink.go
  - sidecar/internal/boot/boot.go
  - sidecar/internal/api/server.go
  - sidecar/internal/api/agent_cred.go
  - sidecar/internal/api/mcp.go
  - sidecar/internal/api/mcp_runtime.go
  - sidecar/internal/api/agent_http.go
  - sidecar/internal/api/tool_errors.go
  - sidecar/internal/agent/config.go
  - sidecar/internal/config/config.go
  - sidecar/internal/store/softdelete_test.go
  - app/src-tauri/tauri.conf.json
  - app/src-tauri/capabilities/desktop.json
  - app/src-tauri/gen/android/app/src/release/res/xml/network_security_config.xml
related: [00-overview.md, platform/api-conventions.md, platform/data-store.md, agent/mcp-cli.md, agent/model-services.md]
updated: 2026-12-14
---

# 日志与安全边界

## 是什么 / 用户看到什么

用户可能在报问题时把日志文件发给开发者；用户也可能打开「外部 agent」让 Claude Code 之类的程序控制音乐应用。这页回答：**日志里会不会有密钥**、**谁能连上本机的接口、连上能做什么**、**我们保存了哪些敏感信息、放在哪**。结论：日志脱敏后可以直接附在问题里；接口只对本机开放，应用和外部 agent 各用各的凭证；平台 Cookie 一概不收。

## 规则

### 日志

1. **日志有两个去处**：stderr（桌面里由壳转成自己的 stderr 行，前缀 `[sidecar]`）和文件 `<数据目录>/logs/sidecar.log`。Mac 默认是 `~/Library/Caches/opentone/logs/sidecar.log`；显式 `--data` 时在该目录下；手机在 `<app_data_dir>/data/logs/`。目录 0700、文件 0600。
2. **轮转**：单个文件到 **5 MB**（`logsink.MaxBytes`）就换文件，总共 **3 个**（`logsink.Keep`）：`sidecar.log`（正在写）、`.1`、`.2`。轮转用改名，最旧的被新的覆盖——**从不删除**文件；一行日志不会被拆到两个文件里。
3. **所有输出先脱敏再写**（`sidecar/internal/logsink/logsink.go:Redact`，stderr 与文件两条路都套了 `scrub`）。顺序：
   1. 已登记的精确密文（`AddSecret`）：目前只登记了**本次启动的主令牌**（`sidecar/internal/boot/boot.go:Start` 里 `logsink.AddSecret(srv.Token())`）；短于 6 个字符的忽略，免得误伤普通文字；
   2. `Bearer <任何非空白、非引号、非逗号/分号/右括号的串>` → `Bearer ***`。**包含 `*`**：模型服务的错误回显有时已经把 Key 前半打成 `***` 而留下后半（`Bearer ***-echo-123456`），旧规则不认 `*`，后半段原样进了日志（**D-44**，`TestRedact` 里有三个用例）；
   3. OpenAI 风格的 `sk-…`；
   5. `X-Token: …`、`Authorization: <非 Bearer 方案> …`；
   6. URL 里的 `?token=…`、`&api_key=…`、`&key=…`、`&secret=…`、`&password=…`；
   7. 形如 `apiKey: "…"`、`api_key=…`、`token: …`、`secret=…`、`password=…` 的键值。
4. **写日志的人要自觉**：脱敏是最后一道网，不是许可证。**外部 agent 的受限凭证没有登记成精确密文**（只靠 `X-Token`、`token=` 这类规则兜）；**模型 Key 只在形如 `sk-…` / `Bearer …` / `apiKey=…` 时才被认出**，别的写法（裸 Key 文本）不会被认出。所以：不要把 Key、令牌、请求头整体拼进日志；上游错误原文先清洗再记，对外的错误只给固定句子（`sidecar/internal/api/tool_errors.go:errUpstream` 把原文记日志、给调用者一句固定话）。
5. 文件打不开（磁盘满、权限）时日志仍然写 stderr（脱敏后），`Setup` 返回错误但不阻止启动。

### 令牌与凭证

6. **主令牌**：每次启动随机 16 字节（32 位十六进制），经 ready 行只交给壳，壳交给前端（内存里）；不落盘、不进配置。接受方式：请求头 `X-Token`；为了让 `<audio>`、`<img>`、`EventSource` 能用，也接受 `?token=`。比较是常量时间。**前端地址栏里的 `?token=` 会出现在 sidecar 的访问路径里，所以日志规则 6 要拦它。**
7. **外部 agent 受限凭证**（D-31，`sidecar/internal/api/agent_cred.go`）：
   - 另一个随机令牌，**只**写进 `mcp-runtime.json`（`{url, token, pid}`，原子写、0600，与 `config.toml` 同目录），MCP 桥与命令行读它；**主令牌永远不进这个文件**。
   - 只被 `/mcp` 与 `/api/tools*` 接受；**只认请求头，不认 `?token=`**；其它所有接口对它一律 401。
   - 用它调工具时来源不得是 `app`（否则 403 `source_denied`）；工具的 `Decide` 对 `mcp` / `cli` 来源遵守「外部 agent」总开关、「允许写」「允许下载」三个开关（`sidecar/internal/tools/policy.go:Decide`）。
   - **总开关关闭时，它被换成新的随机值**（`Server.rotateAgentToken`，在 `syncMCPFile` 里），旧文件里的副本即使被人保存下来也失效；文件由进程退出或开关关闭时删除，且**只删 pid 是自己的文件**（`removeRuntimeIfOurs`）。
   - 为什么需要：之前外部 agent 拿到主令牌，可以自称 `app` 绕过开关，还能订阅 `/api/agent/events` 用 `ack` 替用户“确认”删除歌单与下载。受限凭证堵住这些（`TestAgentCredentialMatrix`）。
8. **`/mcp` 与浏览器隔离**：带 `Origin` 的请求一律 403；CORS 中间件不回应它的预检。**网页无法调 `/mcp`**。
9. **外部 agent 的开关**（`config.toml` 的 `[mcp]`）：`enabled` 默认**关**，`allowWrite`（歌单与播放）默认开，`allowDownload` 默认关。手机（embedded 模式）不提供 MCP。破坏性操作（删歌单、批量下载）仍要窗口里的用户确认。
10. **模型服务的 Key**：保存在 `agent.toml`（与 `config.toml` 同目录，原子写、0600）。接口只返回 `hasKey`，永远不返回 Key 本身；会话导出里也没有 Key。**接口地址不是 `https://` 时只允许回环地址**（`127.0.0.1`、`localhost`、`::1`，如本机 Ollama），防止 Key 以明文发到别的机器（`agent.SecureBaseURL`，`sidecar/internal/api/agent_http.go:checkService`）。

### 网络与平台

11. **只监听 `127.0.0.1`**：`net.Listen("tcp", "127.0.0.1:<端口>")`（`sidecar/internal/api/server.go:Server.ListenAndServe`），没有 TLS，没有对外监听的选项。端口默认随机。
12. **CORS** 只放行 Tauri 的来源与本机开发来源（[api-conventions.md](api-conventions.md)）。Tauri 的 CSP：`connect-src 'self' http://127.0.0.1:* ipc: http://ipc.localhost`，`media-src` 只放本机与 `blob:`，`script-src 'self'`（`app/src-tauri/tauri.conf.json`）；桌面壳的权限只允许启动 `binaries/opentone-sidecar` 这一个 sidecar（`app/src-tauri/capabilities/desktop.json`）。
13. **Android release 只放行回环明文**：`network_security_config.xml` 里 `base-config cleartextTrafficPermitted="false"`，只对 `127.0.0.1`、`localhost` 开 true（debug 构建放开）。没有这条 release 包里所有 API 调用都会 `Failed to fetch`；放宽它就等于让整个 WebView 能明文上网。
14. **主程序不收集 Cookie**：主程序自己不带平台、也不向任何平台登录（硬规则）。**音源插件的设置项**是唯一的例外：用户可以为插件填 Cookie、token，存在 `plugin-settings.json`（0600，与 `agent.toml` 同等对待）；`password` 类的值登记进日志脱敏（`logsink.AddSecret`，`sidecar/internal/plugin/manager.go:Manager.PutSettings`）；接口只回「填了没有」，AI 工具既读不到也改不了（`sidecar/internal/api/tool_plugins.go:pluginForModel`）。
15. **封面代理**只接受 `http/https` 的图片、5 MB 上限，不转发任何自定义请求头，不访问本机与内网地址；音频代理带的 `Referer` / `User-Agent` 等请求头来自音源插件的声明（`stream.headers` 与 `url()` 返回的 `headers`），不来自前端。
16. **替音源插件发的请求不碰本机与内网**：插件的 `ot.http`、插件歌曲的播放 / 缓存 / 下载、所有封面，都在实际拨号的地址上拒绝回环与私网（`sidecar/internal/netguard/netguard.go:CheckAddr`，防 DNS 重绑定）。插件因此无法访问 sidecar 自己的接口或局域网设备。详见 [plugins.md](plugins.md)。

### 用户的文件

17. **应用不会无故删用户的文件**：`TestOnlyKnownPlacesRemoveFiles` 把每个会 `os.Remove` 的文件登记在案并写明理由；业务数据库行全是软删（[data-store.md](data-store.md)）。下载的音乐只有在用户删除记录时勾选「同时删除文件」才会被删。

## 流程：外部 agent 打开与关闭

```mermaid
sequenceDiagram
  participant U as 用户（设置页）
  participant S as sidecar
  participant F as mcp-runtime.json
  participant E as 外部 agent（MCP 桥 / 命令行）
  U->>S: PUT /api/config {mcp:{enabled:true}}
  S->>F: 写 {url, token = 受限凭证, pid}（0600）
  E->>F: 读取
  E->>S: /mcp 或 /api/tools*（X-Token: 受限凭证）
  U->>S: PUT /api/config {mcp:{enabled:false}}
  S->>S: 受限凭证换成新随机值
  S->>F: 删除（仅当 pid 是自己）
  E->>S: 旧凭证 → 403 mcp_disabled / 401
```

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 日志、轮转、脱敏 | `sidecar/internal/logsink/logsink.go` | `Setup`、`Rotator`、`Redact`、`AddSecret`、`rules`、`MaxBytes`、`Keep` |
| 启动时装日志 | `sidecar/internal/boot/boot.go` | `Start` |
| 令牌与闸 | `sidecar/internal/api/server.go`、`sidecar/internal/api/agent_cred.go` | `Server.auth`、`Server.toolAuth`、`tokenEq`、`Server.AgentToken` |
| runtime 文件 | `sidecar/internal/api/mcp_runtime.go` | `Server.syncMCPFile`、`writeRuntime`、`removeRuntimeIfOurs` |
| MCP 入口 | `sidecar/internal/api/mcp.go` | `Server.handleMCP`、`Server.mcpUsable` |
| 模型 Key 与 https 约束 | `sidecar/internal/agent/config.go`、`sidecar/internal/api/agent_http.go` | `ConfigStore.Put`、`SecureBaseURL`、`checkService`、`agentServiceView` |
| 工具关卡 | `sidecar/internal/tools/policy.go` | `Decide` |
| 手机明文限制 | `app/src-tauri/gen/android/app/src/release/res/xml/network_security_config.xml` | — |

## 数据

| 文件 | 内容 | 权限 / 位置 |
|---|---|---|
| `sidecar.log`、`.1`、`.2` | 脱敏后的运行日志 | 0600，`<数据目录>/logs/`（Mac：`~/Library/Caches/opentone/logs/`） |
| `mcp-runtime.json` | 受限凭证、sidecar 地址、pid | 0600，配置目录；开关关闭时不存在 |
| `agent.toml` | 模型服务列表与 Key | 0600，配置目录 |

## 设计取舍

- **受限凭证而非单令牌**（D-31 方案 1）：让“只给应用”的约束由凭证种类保证，而不是靠请求自报的来源；没有选“为每个外部客户端单独签发可撤销凭证”（方案 3，范围过大，留待以后）。
- **脱敏在输出端而不是写日志处**：任何包里的 `log.Printf` 都被覆盖，不依赖每个作者记得清洗；代价是它只认已知形状，所以仍要求不把密钥拼进日志。
- **日志放缓存目录**：已知遗留：系统清理缓存会带走日志，将来可能移到配置目录。

## 改动时注意

- 新增任何带密钥的外部调用（新的模型接口、新平台）：先想它的错误文本会不会带回 Key；错误经 `errUpstream` 之类只给固定句子，原文记日志之前确认能被 `Redact` 认出。必要时给 `rules` 加一条并在 `TestRedact` 里补用例。
- 新增一种会放进日志的令牌：用 `logsink.AddSecret` 登记。
- 新增放行的 CORS 来源或请求头：同时更新 [api-conventions.md](api-conventions.md) 与测试。
- 想让接口监听非回环地址、或放宽 Android 的明文白名单：这是**安全模型的改变**，先问用户。
- 改动 `mcp-runtime.json` 的内容或位置，要同步 `sidecar/internal/mcpbridge/bridge.go` 与 `sidecar/internal/cli/cli.go` 找 sidecar 的方式。
