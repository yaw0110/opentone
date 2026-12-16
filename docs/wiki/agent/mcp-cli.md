---
title: 外部 agent：MCP 与命令行
summary: 外部 agent 怎么接进来：opentone-sidecar mcp 桥与 /mcp、手写 JSON-RPC、受限凭证与 mcp-runtime.json（D-31）、总开关与写 / 下载权限、窗口内确认、幂等键与重试（D-50）、命令行 tools / tool、以及 *_by = mcp:<客户端名> 的记名。
code:
  - sidecar/internal/api/mcp.go
  - sidecar/internal/api/mcp_errors.go
  - sidecar/internal/api/mcp_output.go
  - sidecar/internal/api/mcp_runtime.go
  - sidecar/internal/api/agent_cred.go
  - sidecar/internal/api/mcp_tools.go
  - sidecar/internal/api/mcp_agent.go
  - sidecar/internal/api/mcp_command_key.go
  - sidecar/internal/api/mcp_download.go
  - sidecar/internal/api/mcp_install.go
  - sidecar/internal/api/tool_present.go
  - sidecar/internal/api/tools_http.go
  - sidecar/internal/tools/errors.go
  - sidecar/internal/tools/registry.go
  - sidecar/internal/api/actor.go
  - sidecar/internal/mcpbridge/bridge.go
  - sidecar/internal/clientsetup/workbuddy.go
  - sidecar/internal/cli/cli.go
  - sidecar/internal/tools/policy.go
  - sidecar/internal/tools/idem.go
  - sidecar/internal/version/version.go
  - sidecar/internal/config/config.go
  - sidecar/cmd/opentone-sidecar/main.go
  - scripts/mcp-replay.sh
  - app/src/views/SettingsView.vue
  - app/src/utils/mcpSetup.ts
  - app/src/stores/present.ts
  - app/src/utils/present.ts
  - app/src/components/PresentCard.vue
related: [agent/architecture.md, agent/tools.md, agent/records-traceability.md, platform/api-conventions.md, platform/logging-security.md, business/settings-data.md]
updated: 2026-12-17（B2 幂等键 D-50；B3 结构化错误码；B4 outputSchema 与 2026-07-28）
---

# 外部 agent：MCP 与命令行

## 是什么 / 用户看到什么

用户已经在用 Claude、Cursor、Codex 这类 agent 客户端。打开设置里的「外部 agent（MCP）」，把给出的配置复制进客户端，客户端就能用同一批工具操作本机的 OpenTone：搜索、读榜单与歌单、读写“我的歌单”、控制播放、发起下载。命令行（`opentone-sidecar tools` / `tool`）是同一批工具的另一个入口，方便脚本调用。

设置页还显示最近连接的客户端名与时间，三档权限开关，以及按客户端分页签的接入命令（`app/src/views/SettingsView.vue`、`GET /api/mcp/status`）；其中 WorkBuddy 页签可以直接把条目写进 `~/.workbuddy/mcp.json`。**默认关闭**。

## 规则

1. **只在本机**：MCP 走 stdio 桥，不开额外端口；sidecar 仍只监听 `127.0.0.1`。手机（进程内运行，`embedded`）没有 MCP，也不写运行时文件。
2. **总开关 + 两档权限**（`config.toml` 的 `[mcp]`）：`enabled`（默认**关**）、`allowWrite`（歌单与播放，默认**开**）、`allowDownload`（下载，默认**关**）。总开关关时，外部来源看不到任何工具、`/mcp` 返回 403 `mcp_disabled`；`allowWrite` 关时写档与 `get_now_playing` 不出现在清单里；`allowDownload` 关时下载档不出现。判定在 `tools.Decide`，见 [tools.md](tools.md)。`present_songs` 是只读工具不受 `tools.Decide` 拦，但它的建议按钮同样受这两档约束（关掉的那档按钮从卡片上隐去，回执的 `dropped_actions` 说明；清单照常投到窗口）。
3. **不分档**：没有激活与功能检查；外部 agent 能调什么只由上面的开关决定。
4. **会话只属于窗口里的对话**：`list_sessions`、`read_session`、`show_songs` 只给 `app` 来源——外部 agent 没有对话，也不得读或写用户的对话；它们的清单里没有，调用等同 `unknown_tool`（MCP 里是 JSON-RPC `-32602`）。外部 agent 要**呈现**歌曲另有一个只给 `mcp` / `cli` 的工具 `present_songs`：经 `songs.present` 下发给窗口，用与 `show_songs` 同款的清单卡显示；它不携带、不读、不写任何会话记录，卡片上的按钮仍由用户点击才执行（点击写入的歌单行记 `mcp:<客户端名>` / `cli`，下载超过 10 首照旧确认）；`allowWrite` / `allowDownload` 关掉的建议按钮在投卡前被隐去，回执的 `dropped_actions` 列出被隐去的按钮。
5. **外部 agent 持受限凭证，不是主 token**（D-31）：见下。
6. **需要用户确认的操作在 OpenTone 窗口里确认**：`delete_playlist`（60 秒不操作视为拒绝）、一次超过 10 首的 `download_songs`。工具返回「用户没有确认…」或 `ui_timeout`。窗口没打开返回 `ui_offline`。
7. **重试同一次操作带同一个 `idempotency_key`**（D-50）：写类工具的入参多一个可选键，`ui_timeout`（「操作可能已经执行」）、连接中断、客户端自动重试时把它原样再带上，10 分钟内 sidecar 不会再执行，直接返回第一次的结果并带 `replayed: true`；窗口也不会收到第二条同样的命令。不同操作必须用不同 key：10 分钟内同一个 key 换了参数，sidecar 不执行也不重放，返回 `idempotency_conflict`（「这个 key 上一次用的参数不同」），换一个新的 key 再调即可；参数与上次一致的重试照旧拿到第一次的结果。1–64 个可见 ASCII，超长或含空格 / 中文是 `invalid_args`。不带 key 时与以前完全一样。机制见 [tools.md](tools.md)「幂等键」。
8. **记名**：外部 agent 对数据的改动，行上的 `created_by` / `updated_by` / `deleted_by` 写 `mcp:<客户端名>`（取最近一次 `initialize` 的 `clientInfo.name`，清理控制字符、最多 64 个字符；没有则 `mcp`），命令行写 `cli`。多个客户端同时连时可能记成最近那个。
9. 浏览器（带 `Origin`）调 `/mcp` 一律 403；调 `/api/tools*` 只能以 `app` 身份（`source_denied`）。`/mcp` 不应答 CORS 预检。
10. 下载限速（`download_songs` 工具本身的限制，各来源都适用）：每分钟最多 100 首（按本进程实际入队计，已存在与映射被拒的不占名额），一次最多 100 首；超出 `rate_limited` / `too_many`。
11. **出错时给机器可读的码**（B3）：`tools/call` 失败仍是 `isError: true` + 一句中文（**与以前逐字相同**），另在同一结果的 `_meta["opentone.io/error"]` 给出 `{ok:false, error:{code, message, hint, fix?}}`，字段与 `/api/tools/call` 的 `error` 相同。外部模型不必再读中文猜怎么改：`code` 直接分支，`fix` 给出要改的参数。见下「工具出错时的形状」。

## 流程

```mermaid
sequenceDiagram
  participant C as 外部 agent 客户端
  participant B as opentone-sidecar mcp（桥）
  participant S as sidecar /mcp
  participant R as tools.Registry
  participant W as OpenTone 窗口
  C->>B: stdio 一行一条 JSON-RPC
  B->>B: 读 mcp-runtime.json（url、token、pid），检查 pid 还活着
  B->>S: POST /mcp（X-Token = 受限凭证）
  S->>S: 拒 Origin；校验凭证；开关；非批量；通知回 202
  S->>R: tools/call → Invoke(Source=mcp)
  opt 写 / 播放 / 大批量下载
    R->>W: SSE command（带 by = mcp:客户端名）
    W-->>R: POST /api/agent/ack
  end
  R-->>S: 结果（Model 那份）
  S-->>B: JSON-RPC result（content 文本 + structuredContent；失败 isError + _meta 里的 code）
  B-->>C: stdout
```

### MCP 服务端（手写 JSON-RPC）

- 只支持**单条请求**（不支持批量，`-32600`）；带 `id` 才应答，通知（无 `id`）回 `202`；方法：`initialize`、`ping`、`tools/list`、`tools/call`，其它 `-32601`。
- `initialize` 按客户端的 `protocolVersion` 协商：认识的版本原样回显，不认识的回本机支持的最高版。支持的是 `2025-03-26`、`2025-06-18`、`2025-11-25`、`2026-07-28`（`sidecar/internal/version/version.go` 的 `supported` 表，最后一项就是回退值）。声明 `tools`（`listChanged: false`），`serverInfo` 是 `opentone` 加应用版本，`instructions` 提示“先用 search_songs 搜索，拿到 song_ref，再调用其它工具，不要编造”。
- `tools/list` 是注册表对来源 `mcp` 的视图，`annotations` 由风险推出：`readOnlyHint`、`destructiveHint`、`openWorldHint`；每个工具另带手写的 `outputSchema`（见下「outputSchema」）。
- `tools/call` 成功返回 `{content: [{type: "text", text: <紧凑 JSON>}], structuredContent}`——**给模型那份**（`tools.ForModel`），文本就是 `structuredContent` 的序列化；失败 `isError: true`，文本是 `ToolError.Text()`（“message，hint”），另有 `_meta["opentone.io/error"]`。未知工具是 JSON-RPC 错误 `-32602`。

### 工具出错时的形状（B3）

失败的结果长这样（`sidecar/internal/api/mcp_errors.go` 的 `mcpToolError`）：

```json
{
  "isError": true,
  "content": [{"type": "text", "text": "缺少参数 song_refs，按工具说明补上再调用"}],
  "_meta": {"opentone.io/error": {"ok": false, "error": {
    "code": "invalid_args",
    "message": "缺少参数 song_refs",
    "hint": "按工具说明补上再调用",
    "fix": {"action": "missing_param", "param": "song_refs", "values": []}
  }}}
}
```

- `content` 与 `isError` **和以前逐字相同**，只读文本的客户端（真机上的 WorkBuddy 就是）行为不变；`code` / `hint` 是新加的那份。
- `error` 的字段与 `POST /api/tools/call` 的 `error` 完全同形（`code`、`message`、`hint`，以及 `invalid_args` 时多出的 `fix`），两个入口给外部程序看到的是同一套错误码（`docs/TOOLS.md`「错误码」）。
- `fix` 要说改什么，`action` 是 `missing_param`（补 `param`，`other` 是疑似写错的写法）、`wrong_value`（`param` 只能是 `values`）、`unknown_param`（没有 `param`，`values` 是可用的参数名）、`drop_param`、`unknown_tool`（先重新 `tools/list`）。没给 `status` 表示就地改参数重试即可；`status` 是 `list`（先列出工具）或 `user`（只有用户能解开，例如窗口没开）。
- 未知工具仍是 JSON-RPC 错误 `-32602`（调用本身就不成立），但 `error.data["opentone.io/error"].error.code` 也是 `unknown_tool`，不必解析英文文本。
- 参数校验也收紧了：**schema 里没有的参数名现在会被拒**（`invalid_args`，`fix.action = unknown_param`），不再静默忽略。此前把 `song_refs` 写成 `song_ids` 只会得到「缺少参数 song_refs」，调用方不知道是自己拼错了。

**为什么放 `_meta` 而不放 `structuredContent`**：`outputSchema` 描述的是**成功**结果的形状，规范要求“给了 outputSchema 的服务端，`structuredContent` **MUST** 符合它”。错误结果的形状不同，塞进 `structuredContent` 就会让客户端刚校验过的 schema 当场失配；而 `_meta` 是规范给每条结果的附属信息留的位置（2026-07-28 版把身份、版本这些都搬进了 `_meta`），客户端不认识的键直接忽略。所以：认识它的客户端读 `_meta` 拿 `code`；不认识的照旧读文本。成功结果不带 `_meta`。

### outputSchema（B4）

- `tools/list` 里每个工具都带 `outputSchema`，手写在 `sidecar/internal/api/mcp_output.go` 的 `outputSchemas`（不引 schema 生成库），描述 `tools/call` 成功时 `structuredContent` 的形状——也就是模型那份。
- 写法约定：`type: object`，键 `properties`；必有的键进 `required`，**可能没有的键不进**（或单独在描述里写明“只在…时出现 / 没…时省略”）。要从头挡掉拼错的键，可选键同样列进 `properties`；额外键一律 `additionalProperties: false`，无参数工具的输入是规范推荐的 `{type: object, additionalProperties: false}`。只用到 2020-12 里 `type`/`description`/`enum`/`items`/`required`/`properties`/`additionalProperties`/`anyOf`，不用 `format`、`pattern` 这类各家支持不一的东西。
- 窗口回执类工具（`create_playlist`、`play`、`get_now_playing` 等）由窗口决定实际字段，它们的 schema 只把 `tools/call` 保证有的键列为 `required`，并允许额外键——窗口多加字段不会让客户端的校验失败。
- 一致性有测试兜底：`sidecar/internal/api/mcp_output_test.go` 的 `TestOutputSchemasCoverEveryTool`（每个工具都得有、形状是对象）与 `TestOutputSchemasMatchResults`（把 34 个工具都真跑一遍，逐键比对类型、枚举和多余键）。结果的字段一改，这里就会红。

### stdio 桥

- 命令：`opentone-sidecar mcp [--config config.toml 路径]`；设置页给出的配置里 `command` 是可执行文件绝对路径（解开符号链接），`args` 含 `mcp`，配置文件不在默认位置时再加 `--config`。
- 桥逐行读 stdin，每条 POST 到 `/mcp`，stdout 只写协议消息。HTTP 超时 **100 秒**（`HTTPTimeout`），要大于最长的窗口确认（70 秒），否则桥会在用户刚点下去时就放弃，报“没运行”。
- sidecar 没运行 / 开关关了 / pid 已死时，桥自己兜底应答：`initialize` 正常回、`tools/list` 回空清单、`tools/call` 回 `isError` 文本「OpenTone 没有运行，或没有在设置里打开『允许外部 agent』」（超时则「OpenTone 没有响应」）。这样客户端不会因为 OpenTone 没开而报协议错误。兜底应答**不带** `_meta`：没有工具跑过，也就没有工具错误码可给。
- 桥只转发 sidecar 的应答、不改写，所以 `tools/list` 的 `outputSchema` 与 `tools/call` 失败时的 `_meta` 原样到客户端。

### 受限凭证（D-31）与 `mcp-runtime.json`

- 外部 agent 拿到的**不是**应用的主 token，而是另一个随机生成的凭证（`agentToken`）。它写在 `mcp-runtime.json`（与 `config.toml` 同目录，权限 0600，原子写：`{url, token, pid}`）。桥与命令行读这个文件，**不含主 token**。
- 受限凭证**只被 `/mcp` 与 `/api/tools*` 接受**（`/api/tools*` 走 `toolAuth`），在其它所有 `/api/*` 上一律 401，也不接受 `?token=`；它的来源**不能是 `app`**（声明 `app` → 403 `source_denied`）。因此它订阅不到 `/api/agent/events`、不能替用户“确认”窗口命令、不能改 `/api/config` 把开关自己打开、也写不了 `/api/agent/sessions/{id}/notes`。
- 总开关关闭时：删除运行时文件（只删 pid 是自己的那份）并**换新凭证**，从旧文件抄走的凭证以后失效；开关关着时受限凭证的请求 403 `mcp_disabled`。
- 比较用常量时间比较；`/mcp` 另接受主 token（来源固定为 `mcp`）。
- 为什么要这样：原先只有一种凭证，外部 agent 能自报 `source:"app"` 跳过所有开关、冒用窗口的确认回执，整个“窗口内确认”形同虚设（D-31 方案 1，master 定）。

### 命令行

| 命令 | 作用 |
|---|---|
| `opentone-sidecar tools [--json]` | 列出当前可用工具（名称、风险、一句说明）；`GET /api/tools?source=cli` |
| `opentone-sidecar tool <名> [key=value …] [--args '<json>']` | 调用一个工具；`POST /api/tools/call`（`source: "cli"`） |
| `opentone-sidecar tool <名> --help` | 看参数 |

- `key=value` 按 schema 类型转换（整数、布尔、逗号分隔数组）；对象类型要用 `--args`；`--json` 原样输出 `{ok, result|error}`；`--config` 指向 `config.toml`（运行时文件在同目录）。
- 退出码：0 成功，1 工具失败（含超时），2 用法错误，3 没运行或没打开外部 agent。
- 找到 sidecar 的方式与桥相同（`ReadRuntime` + `PidAlive`），也用受限凭证；不发 `Origin`。命令行子命令**不写日志文件**（不经 `boot.Start`），留痕靠行上的 `created_by = cli`。
- 可执行文件链接成 `opentone` 后同样可用（分流只看子命令）。

### WorkBuddy

- **配置文件**：`~/.workbuddy/mcp.json` 的 `mcpServers.opentone`，条目是 `"opentone": { "command": "<sidecar 绝对路径>", "args": ["mcp"] }`（配置文件不在默认位置时 `args` 还带 `--config`）。写入只覆盖这个条目的 `command` 与 `args`，条目里用户自己加的其它字段（`disabled`、`env`、`timeout` 以及以后的新键）原样保留；不替用户改 `disabled`。WorkBuddy 侧栏「插件 → MCP 服务器」里看到状态灯变绿即接通。
- **一键命令**（`opentone-sidecar mcp` 的另一个分支，不需要 OpenTone 正在运行）：

  | 命令 | 作用 |
  |---|---|
  | `opentone-sidecar mcp --install workbuddy` | 合并写入 `mcpServers.opentone`（只覆盖 `command` 与 `args`，条目内其它字段保留）；文件或目录不存在则新建 |
  | `opentone-sidecar mcp --uninstall workbuddy` | 只移除 `mcpServers.opentone`，其它条目与字段保留 |
  | `opentone-sidecar mcp --print workbuddy` | 只打印要粘贴的片段，不改文件 |
  | `--config-path <路径>` | 覆盖目标文件（测试用）；默认按 `~/.workbuddy/mcp.json` |

- **合并与安全**：读原文件 → 只增改 `mcpServers.opentone` 里的 `command` 与 `args` → 其余条目（如用户已有的 `rhino`）和所有字段原样保留，**这个条目自己**的其它键（`disabled`、`env`、`timeout`、未知键）也原样保留；幂等只看 `command` 与 `args`，两者都已一致才算 `unchanged`（不参与比较的字段也不被改动），此时不写文件也不产生新备份；写入前把原文件复制成 `mcp.json.bak-<时间戳>`；目标文件与备份都是 0600；不是合法 JSON 对象或 `mcpServers` 不是对象时拒绝写入并给中文原因。退出码：0 成功、1 读写失败、2 用法或不支持的客户端。
- **停用状态**：不替用户改 `disabled`；合并后条目的 `disabled` 为 `true` 时，`Result` 带 `disabled: true`（JSON 里同名字段），设置页据此多显示一句提示，命令行 `mcp --install workbuddy` 也在结果行后打印同一句（`sidecar/internal/clientsetup/workbuddy.go:WorkBuddyDisabledNote`），让用户去 WorkBuddy 里启用。
- **设置页按钮**：WorkBuddy 页签的「写入 ~/.workbuddy/mcp.json」调 `POST /api/mcp/install`（body `{client: "workbuddy"}`，走 `auth` 主令牌，外部 agent 凭证被拒），与命令行调同一份实现 `sidecar/internal/clientsetup/workbuddy.go:InstallWorkBuddy`，返回 `{path, status, backup?, disabled?}`，`status` 是 `created` / `added` / `updated` / `unchanged`。
- **为什么走自定义 MCP 服务**：WorkBuddy 的三种扩展形态里，官方连接器目录（`~/.workbuddy/connectors/default/mcp.json`，多为 `streamableHttp` + 远程 `url`）要公网服务与上架审核，Skill（`~/.workbuddy/connectors/skills/`）本期不做；自定义 MCP 服务就是本机 stdio 桥，直接复用现成工具，不需要改架构。
- **真机实测（WorkBuddy 5.12.3 + OpenTone 1.0.0）**：三个开关全开时 `tools/list` 给出 **30 个**工具（33 减去 3 个只有 `app` 能看见的）；WorkBuddy 按一句「从某个歌单里挑一首放来听」自行调用 `list_my_playlists` → `get_my_playlist` → `play`，OpenTone 窗口真的开始播放并排好队列，`get_now_playing` / `get_recent_plays` 能读回同一状态。链路：客户端 → `mcp.json` → stdio 桥 → `/mcp`（受限凭证）→ 工具注册表 → `dispatchToUI` → 窗口。
- **已知现象**：外部 agent 直接 `play` 一批歌时，不能播的版本（会员曲、`playable:false`）也会进队列，要等播到才暴露——模型只看工具返回的字段，看不出能不能出声。先把候选摆给用户看再执行，比直接灌进队列更合适。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| `/mcp` 入口与 JSON-RPC 分发 | `sidecar/internal/api/mcp.go` | `sidecar/internal/api/mcp.go:handleMCP`、`sidecar/internal/api/mcp.go:dispatchMCP`、`sidecar/internal/api/mcp.go:mcpCall`、`sidecar/internal/api/mcp.go:rememberClient`、`sidecar/internal/api/mcp.go:handleMCPStatus` |
| WorkBuddy 配置合并写入 | `sidecar/internal/clientsetup/workbuddy.go`、`sidecar/internal/api/mcp_install.go` | `sidecar/internal/clientsetup/workbuddy.go:InstallWorkBuddy`、`sidecar/internal/clientsetup/workbuddy.go:UninstallWorkBuddy`、`sidecar/internal/api/mcp_install.go:handleMCPInstall` |
| `tools/list` 与注解 | `sidecar/internal/api/mcp_tools.go` | `sidecar/internal/api/mcp_tools.go:mcpToolList` |
| `outputSchema`（手写） | `sidecar/internal/api/mcp_output.go` | `sidecar/internal/api/mcp_output.go:outputSchemas`、`sidecar/internal/api/mcp_output.go:mcpOutputSchema` |
| 失败结果的结构化码 | `sidecar/internal/api/mcp_errors.go`、`sidecar/internal/tools/errors.go` | `sidecar/internal/api/mcp_errors.go:mcpToolError`、`sidecar/internal/tools/errors.go:Fix`、`sidecar/internal/tools/errors.go:WithFix` |
| 参数校验与 `fix` | `sidecar/internal/tools/registry.go` | `sidecar/internal/tools/registry.go:Validate`、`sidecar/internal/tools/registry.go:unknownParam` |
| 协议版本协商 | `sidecar/internal/version/version.go` | `sidecar/internal/version/version.go:InitializeResult`、`sidecar/internal/version/version.go:Negotiate`、`sidecar/internal/version/version.go:Latest` |
| 协议回放脚本 | `scripts/mcp-replay.sh` | `scripts/mcp-replay.sh` |
| 受限凭证 | `sidecar/internal/api/agent_cred.go` | `sidecar/internal/api/agent_cred.go:toolAuth`、`sidecar/internal/api/agent_cred.go:isAgentToken`、`sidecar/internal/api/agent_cred.go:rotateAgentToken`、`sidecar/internal/api/agent_cred.go:mcpUsable` |
| 运行时文件 | `sidecar/internal/api/mcp_runtime.go` | `sidecar/internal/api/mcp_runtime.go:syncMCPFile`、`sidecar/internal/api/mcp_runtime.go:writeRuntime`、`sidecar/internal/api/mcp_runtime.go:removeRuntimeIfOurs` |
| 工具 HTTP 与来源检查 | `sidecar/internal/api/tools_http.go` | `sidecar/internal/api/tools_http.go:toolSource`、`sidecar/internal/api/tools_http.go:handleTools`、`sidecar/internal/api/tools_http.go:toolState` |
| 关卡 | `sidecar/internal/tools/policy.go` | `sidecar/internal/tools/policy.go:Decide` |
| `[mcp]` 配置 | `sidecar/internal/config/config.go` | `sidecar/internal/config/config.go:MCP` |
| 呈现工具（只给 mcp / cli） | `sidecar/internal/api/tool_present.go` | `sidecar/internal/api/tool_present.go:presentTools`、`sidecar/internal/api/tool_present.go:toolPresentSongs` |
| 窗口里的呈现卡 | `app/src/stores/present.ts`、`app/src/components/PresentCard.vue`、`app/src/components/agent/SongsCard.vue` | `app/src/stores/present.ts:usePresentStore`、`app/src/components/PresentCard.vue` |
| 窗口命令按幂等键去重 | `sidecar/internal/api/mcp_command_key.go` | `sidecar/internal/api/mcp_command_key.go:commandKey`、`sidecar/internal/api/mcp_command_key.go:commandJoin`、`sidecar/internal/api/mcp_command_key.go:commandStart` |
| 幂等结果（工具层） | `sidecar/internal/tools/idem.go` | `sidecar/internal/tools/idem.go:Replays`、`sidecar/internal/tools/idem.go:Replays.Do` |
| 窗口命令与记名 | `sidecar/internal/api/mcp_agent.go`、`sidecar/internal/api/actor.go` | `sidecar/internal/api/mcp_agent.go:dispatchToUI`、`sidecar/internal/api/actor.go:actorFor`、`sidecar/internal/api/actor.go:actorHeaderValue` |
| 下载工具（>10 首窗口确认、限速） | `sidecar/internal/api/mcp_download.go` | `sidecar/internal/api/mcp_download.go:toolDownloadSongs`、`sidecar/internal/api/mcp_download.go:mcpDownloadRate` |
| stdio 桥 | `sidecar/internal/mcpbridge/bridge.go` | `sidecar/internal/mcpbridge/bridge.go:Run`、`sidecar/internal/mcpbridge/bridge.go:HTTPTimeout`、`sidecar/internal/mcpbridge/bridge.go:ReadRuntime` |
| 命令行 | `sidecar/internal/cli/cli.go` | `sidecar/internal/cli/cli.go:Run`、`sidecar/internal/cli/cli.go:mergeArgs` |
| 子命令分流 | `sidecar/cmd/opentone-sidecar/main.go` | `sidecar/cmd/opentone-sidecar/main.go:subcommand` |
| 设置页 | `app/src/views/SettingsView.vue`、`app/src/utils/mcpSetup.ts` | `app/src/utils/mcpSetup.ts:mcpSnippet`、`app/src/utils/mcpSetup.ts:workbuddySnippet` |

## 数据

- `config.toml [mcp]`：`enabled`、`allowWrite`、`allowDownload`。
- `mcp-runtime.json`：`{url, token（受限凭证）, pid}`，0600；开关关闭时删除。
- kv `mcp_last_client`：最近一次连接的客户端 `{name, version, at}`，设置页显示，也用于 `mcp:<客户端名>` 的记名。
- 行上的 `*_by`：`mcp:<客户端名>` / `cli`，见 [records-traceability.md](records-traceability.md)。
- 幂等记录只在内存（不落盘、不进数据库）：`(来源, 工具名, idempotency_key)` → 第一次的结果，10 分钟；窗口命令 `(key, op, 参数哈希)` 在窗口回答后同样保留 10 分钟。各有 1024 的上限，过期即清；重启后同一 key 视为没执行过。
- `~/.workbuddy/mcp.json`：WorkBuddy 自己的配置，只有 `mcpServers.opentone` 的 `command` 与 `args` 由 OpenTone 增改，条目里的其它字段（如 `disabled`、`env`）不动；写前备份为 `mcp.json.bak-<时间戳>`。

## 设计取舍

- **MCP 协议手写、只用标准库、只做 tools**：官方 Go SDK 依赖 jwt、oauth2 等，靠反射推导 schema；范围小，兼容性缺口靠官方 MCP Inspector 做一致性检查，另加 `scripts/mcp-replay.sh` 用脚本扮演客户端跑一遍协议（initialize → tools/list → tools/call，含一次故意的参数错误）。
- **错误码放 `_meta`，不放 `structuredContent`**：`outputSchema` 描述成功结果、`structuredContent` 必须符合它；错误另行放在 `_meta["opentone.io/error"]`，认识它的客户端直接拿 `code`，不认识的照旧读文本。代价是：只认 `structuredContent` 的客户端看不到码——但它能看到的仍然是一句能读、且本来就写得清楚的文本。
- **`2026-07-28` 只对握手、不实现新特性**：它是现行规范，客户端会先 `initialize` 报这个版本；不认就会回退到 `2025-11-25`，客户端按老版本走。这一版的新东西（去掉 `initialize`、`server/discover`、每条请求带 `_meta`、`resultType`、`subscriptions/listen`）一个都没做——本机 stdio 单客户端用不上，真要做是另一件事。老客户端（WorkBuddy 报 `2025-11-25`）不受影响，五种版本的协商有测试和回放脚本两头覆盖。
- **MCP 只服务外部 agent，应用内 agent 不走 MCP**：窗口内确认、撤销、前端执行都依赖 OpenTone 自己掌握窗口；外部 agent 与应用内 agent 共用工具层而不共用入口（ 开头）。
- **受限凭证而不是主 token / 不是按客户端签发**：方案 3（给每个客户端单独签发并可撤销）需要配对界面，范围过大，留待以后；方案 2（无 Origin 的 app 降级）区分不出应用自己的请求，也堵不住 ack 冒用（D-31）。
- **桥在 OpenTone 没开时仍答 `initialize`、回空 `tools/list`**：客户端不会把“应用没开”当成协议错误。
- **外部 agent 看不到会话工具，但能把歌摆到窗口**：`list_sessions` / `read_session` / `show_songs` 只给 `app`，外部程序读不到也写不了对话；只想让用户看到一批歌时用 `present_songs`，窗口画同款清单卡，点击与记名照旧（R-51）；`allowWrite` / `allowDownload` 关掉的建议按钮不下发（`filterPresentActions`），清单照常投到窗口。
- **重试的保护放在工具层、而不是让客户端自己判断**：`ui_timeout` 的提示（D-39）要求模型先查再决定，但自动重试的客户端不会看提示；key 由调用方给，sidecar 只负责「同一个 key 只执行一次」，不猜哪两次是同一次；同 key 换参数报冲突而不是静默重放，也是同一个取舍：它只能判断 key 相同，判断不了是不是「同一次」的是调用方（D-50）。结果也记失败：第一次可能已经改了东西才报错。
- **窗口确认而不是客户端确认**：确认发生在用户真正看着的 OpenTone 窗口里；60 秒不点视为拒绝（MCP-PRD）。
- 出处：D-31、D-39、D-50、R-37、R-39。

## 改动时注意

- 受限凭证的访问矩阵有测试（`sidecar/internal/api/agent_cred_test.go` 的 `TestAgentCredentialMatrix`，含 14 个其它接口都 401）：新增 `/api/*` 路由默认就是 401，不要为外部 agent 放开；新增只给应用的 `/api/agent/*` 能力同理。
- 窗口命令的 `op` 超时必须小于 `mcpbridge.HTTPTimeout`（100 秒）；新增需要用户确认的 op 时一并检查。
- 给应用独有的工具设 `Sources`，外部来源的清单与数量就不会变；契约快照里只有 `sidecar/internal/api/testdata/contract/tools_list_app.golden`（应用内清单）随之变化，别的 `tools_*` 快照出现 diff 说明改到了外部来源能看到的东西。
- 新增工具后外部 agent 的数量断言：`TestMCPProtocol`、`TestToolsListVisibility`。
- 幂等键有测试：`sidecar/internal/tools/idem_test.go`（同 key 只跑一次、不同 key、过期、非法 key、并发、失败也算第一次结果、运行中的首次调用跨过窗口）、`sidecar/internal/api/idempotency_test.go`（走 `/mcp` 到窗口回执的整条路、超时后重试用同一 key 不再下发命令、用户越过窗口才点、应用内对话自己给 key 且清单里没有这个参数）；e2e `scripts/e2e/suites/idem.mjs`（真 stdio 桥：同 key 两次，库里只有一个歌单）。
- 新增工具时**必须**在 `mcp_output.go` 的 `outputSchemas` 里加一条 `outputSchema`，并给它一个 `Example` 调用：`TestOutputSchemasCoverEveryTool` 会拒绝没有 schema 的工具，`TestOutputSchemasMatchResults` 会拿真实返回逐键比对。改了某个工具的返回字段，同步改 schema，否则就是测试红了之后再说。
- 加了 `outputSchema`/`_meta` 之后，`tools/list` 与失败的 `tools/call` 都变大了：一个工具的 schema 是几十行文本，仍远小于描述。
- 错误码只能加不能改名；新增 `fix.action` 时同时更新 `internal/tools/errors.go` 的常量、本页「工具出错时的形状」与 `docs/TOOLS.md`「错误码」。
- 改了 `initialize` 返回的版本，要同时改发版四处版本号（`CLAUDE.md`「发 Release」）。
- `mcp --install` 会写用户主目录下的客户端配置；测试一律用 `--config-path` 或临时 `HOME`，不要碰真实的 `~/.workbuddy/mcp.json`。
