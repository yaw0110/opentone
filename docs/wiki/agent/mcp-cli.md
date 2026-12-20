---
title: 外部 agent：MCP 与命令行
summary: 外部 agent 怎么接进来：opentone-sidecar mcp 桥与 /mcp、手写 JSON-RPC、受限凭证与 mcp-runtime.json（D-31）、总开关与写 / 下载权限、窗口内确认、命令行 tools / tool、MCP Apps 客户端内卡片（按能力分叉）、以及 *_by = mcp:<客户端名> 的记名。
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
  - sidecar/internal/api/mcp_apps.go
  - sidecar/internal/api/mcp_apps_songs.html
  - sidecar/internal/api/tools_http.go
  - sidecar/internal/tools/errors.go
  - sidecar/internal/tools/registry.go
  - sidecar/internal/api/actor.go
  - sidecar/internal/mcpbridge/bridge.go
  - sidecar/internal/clientsetup/clientsetup.go
  - sidecar/internal/clientsetup/merge.go
  - sidecar/internal/clientsetup/workbuddy.go
  - sidecar/internal/cli/cli.go
  - sidecar/internal/tools/policy.go
  - sidecar/internal/tools/idem.go
  - sidecar/internal/version/version.go
  - sidecar/internal/config/config.go
  - sidecar/cmd/opentone-sidecar/main.go
  - scripts/mcp-replay.sh
  - app/src/views/SettingsView.vue
  - app/src/ui/mcpSetup.ts
  - app/src/utils/mcpSetup.ts
  - app/src/stores/present.ts
  - app/src/utils/present.ts
  - app/src/components/PresentCard.vue
related: [agent/architecture.md, agent/tools.md, agent/records-traceability.md, platform/api-conventions.md, platform/logging-security.md, business/settings-data.md]
updated: 2026-12-18（W2c：卡片每行可点、按钮合成一排、UI 回执不再打包票，补「MCP Apps 排错」）
updated: 2026-12-19（O1e：一键接入扩到 Claude Desktop 与 Cursor、`GET /api/mcp/clients`、同一确认里可开总开关；审查修正：按客户端给提示、确认框按真实下载权限、符号链接与原权限、总开关失败上报、只留 3 份备份、官方出处；O1d：首次启动引导里的同一个一键接入）
updated: 2026-12-19（D-56：UI 会话里卡片工具的 structuredContent 是模型回执与卡片字段的合并，`present_songs` 的 outputSchema 随之按会话能力分叉；排错补这种「schema 不符」）
updated: 2026-12-19（D-56 第二轮：outputSchema 的 `required` 只列一定出现的键，`obj()` 按「省略/只在/才有」自动排除；严格校验与可选字段用例）
updated: 2026-12-20（D-57：卡片点一行改成整张清单进队列、从这一行开始播——`play` 的 `start`，与应用里点列表里一首一致）
updated: 2026-12-20（W3：整单读取工具与 `play` 也在客户端画卡，initialize 的 instructions 按 UI 能力分叉）
updated: 2026-12-17（B3 结构化错误码、B4 outputSchema 与 2026-07-28）
updated: 2026-12-17（B2 幂等键 D-50；B3 结构化错误码；B4 outputSchema 与 2026-07-28）
---

# 外部 agent：MCP 与命令行

## 是什么 / 用户看到什么

用户已经在用 Claude、Cursor、Codex 这类 agent 客户端。打开设置里的「外部 agent（MCP）」，把给出的配置复制进客户端，客户端就能用同一批工具操作本机的 OpenTone：搜索、读榜单与歌单、读写“我的歌单”、控制播放、发起下载。命令行（`opentone-sidecar tools` / `tool`）是同一批工具的另一个入口，方便脚本调用。

设置页还显示最近连接的客户端名与时间，三档权限开关，以及按客户端分页签的接入命令（`app/src/views/SettingsView.vue`、`GET /api/mcp/status`）；其中 Claude Desktop、Cursor、WorkBuddy 三个页签有「一键接入」：点一下先弹一个确认框，确认后把条目写进该客户端的配置文件（文件里别的条目原样保留）。首次启动引导在 `GET /api/mcp/clients` 探到至少一个「已安装、可写、还没接入」的客户端时**只问一次**（O1g）：列出这些客户端与各自的配置文件路径，点「全部接入」直接执行，不再弹每个客户端的确认框（这一节本身就是那次询问；不点什么都不改），逐个列出结果与重连、重启提示。设置页里逐个接入的确认框照旧。**默认关闭**；一键接入（设置页的确认框或引导里的「全部接入」）是这个总开关唯一会自己打开的地方——而且只在用户明确点了之后。

## 规则

1. **只在本机**：MCP 走 stdio 桥，不开额外端口；sidecar 仍只监听 `127.0.0.1`。手机（进程内运行，`embedded`）没有 MCP，也不写运行时文件。
2. **总开关 + 两档权限**（`config.toml` 的 `[mcp]`）：`enabled`（默认**关**）、`allowWrite`（歌单与播放，默认**开**）、`allowDownload`（下载，默认**关**）。总开关关时，外部来源看不到任何工具、`/mcp` 返回 403 `mcp_disabled`；`allowWrite` 关时写档与 `get_now_playing` 不出现在清单里；`allowDownload` 关时下载档不出现。判定在 `tools.Decide`，见 [tools.md](tools.md)。总开关只由用户在设置页打开，或在设置页一键接入的确认框里确认后打开，或在引导里点「全部接入」且至少一个客户端写入成功后打开（见下「一键接入」）；`allowDownload` 一键接入不会改。`present_songs` 是只读工具不受 `tools.Decide` 拦，但它的建议按钮同样受这两档约束（关掉的那档按钮从卡片上隐去，回执的 `dropped_actions` 说明；清单照常投到窗口）。
3. **不分档**：没有激活与功能检查；外部 agent 能调什么只由上面的开关决定。
4. **会话只属于窗口里的对话**：`list_sessions`、`read_session`、`show_songs` 只给 `app` 来源——外部 agent 没有对话，也不得读或写用户的对话；它们的清单里没有，调用等同 `unknown_tool`（MCP 里是 JSON-RPC `-32602`）。外部 agent 要**呈现**歌曲另有一个只给 `mcp` / `cli` 的工具 `present_songs`：经 `songs.present` 下发给窗口，用与 `show_songs` 同款的清单卡显示；它不携带、不读、不写任何会话记录，卡片上的按钮仍由用户点击才执行（点击写入的歌单行记 `mcp:<客户端名>` / `cli`，下载超过 10 首照旧确认）；卡片上**点某一行**与应用里点列表里一首一样：整张清单进队列、从这一行开始播（`play` 带整张卡片的 `song_refs` 与 `start`），同样受 `allowWrite` 管，与「播放全部」一致；`allowWrite` / `allowDownload` 关掉的建议按钮在投卡前被隐去，回执的 `dropped_actions` 列出被隐去的按钮。**声明了 MCP Apps UI 扩展的会话**（WorkBuddy 5.12.3 等）不吃窗口卡，改由 `present_songs` 在客户端自己的对话里画卡，见下节「MCP Apps」。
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

- 只支持**单条请求**（不支持批量，`-32600`）；带 `id` 才应答，通知（无 `id`）回 `202`；方法：`initialize`、`ping`、`tools/list`、`tools/call`、`resources/list`、`resources/read`、`resources/templates/list`，其它 `-32601`。
- `initialize` 按客户端的 `protocolVersion` 协商（`2025-03-26` / `2025-06-18` / `2025-11-25`，其它回 `2025-11-25`），声明 `tools`（`listChanged: false`）与 `resources`（`listChanged: false`、`subscribe: false`），`serverInfo` 是 `opentone` 加应用版本，`instructions` 提示“先用 search_songs 搜索，拿到 song_ref，再调用其它工具，不要编造”。`resources` 能力对所有客户端都声明，但只有声明了 UI 扩展的客户端才拿到 `_meta` 与卡片（见下节）。
- `tools/list` 是注册表对来源 `mcp` 的视图，`annotations` 由风险推出：`readOnlyHint`、`destructiveHint`、`openWorldHint`。带着 UI 能力头（`X-OpenTone-MCP-UI: 1`，见下节）的请求还会在卡片目录里的 5 个工具上看到 `_meta.ui.resourceUri = "ui://opentone/songs"`。
- `tools/call` 成功返回 `{content: [{type: "text", text: <紧凑 JSON>}], structuredContent}`——**给模型那份**（`tools.ForModel`）；失败 `isError: true`，文本是 `ToolError.Text()`（“message，hint”）。未知工具是 JSON-RPC 错误 `-32602`。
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
- 写法约定：`type: object`，键 `properties`；`required` **只列每次调用都一定出现的键**。描述里带「省略」「只在」「才有」的属性由 `obj()` 自动排除出 `required`，不靠测试放宽——严格的客户端会按 `required` 拒收缺键的结果（D-56）；个别实际会缺省但说明没标的键显式补标记或显式给 `required`。要从头挡掉拼错的键，可选键同样列进 `properties`；额外键一律 `additionalProperties: false`，无参数工具的输入是规范推荐的 `{type: object, additionalProperties: false}`。只用到 2020-12 里 `type`/`description`/`enum`/`items`/`required`/`properties`/`additionalProperties`/`anyOf`，不用 `format`、`pattern` 这类各家支持不一的东西。
- 窗口回执类工具（`create_playlist`、`play`、`get_now_playing` 等）由窗口决定实际字段，它们的 schema 只把 `tools/call` 保证有的键列为 `required`，并允许额外键——窗口多加字段不会让客户端的校验失败。
- 一致性有测试兜底：`sidecar/internal/api/mcp_output_test.go` 的 `TestOutputSchemasCoverEveryTool`（每个工具都得有、形状是对象）与 `TestOutputSchemasMatchResults`（把 34 个工具都真跑一遍，逐键比对类型、枚举和多余键）。校验按严格 JSON Schema 语义（`required` 缺一个就失败、`additionalProperties: false` 多一个就失败），不再按说明豁免；`TestOutputSchemaRequiredHasNoOptionalKeys` 递归守卫所有 schema（含 UI 合并形状与数组项），`TestOutputSchemaOptionalResults` 覆盖 play 三种 mode、download_songs 入队/重复/待映射、present_songs 有/无 actions 等字段时有时无的返回。结果的字段一改，这里就会红。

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

### 一键接入：Claude Desktop、Cursor、WorkBuddy

三个客户端的配置都是「一个 JSON 文件 + 顶层 `mcpServers` 对象」，所以写入是同一份实现（`sidecar/internal/clientsetup/clientsetup.go` 的 `Client.Install`，合并逻辑在 `merge.go`），只差路径：

| 客户端 | id | 配置文件 | 顶层键 | 生效方式 | 出处 |
|---|---|---|---|---|---|
| Claude Desktop | `claude-desktop` | macOS `~/Library/Application Support/Claude/claude_desktop_config.json`；Windows `%APPDATA%\Claude\claude_desktop_config.json`；Linux `~/.config/Claude/claude_desktop_config.json` | `mcpServers` | **重启 Claude Desktop**（完全退出再打开） | [Connect to local MCP servers](https://modelcontextprotocol.io/docs/develop/connect-local-servers)（2026-12-17 核对：路径写在「Edit Config」一段；「Restart Claude Desktop」：「completely quit Claude Desktop and restart it. The application needs to restart to load the new configuration and start the MCP server」；排错一节也写「Server not showing up in Claude → Restart Claude Desktop completely」） |
| Cursor | `cursor` | `~/.cursor/mcp.json`（全局）；项目里的 `.cursor/mcp.json` 不动 | `mcpServers` | 重新连接（Cursor 会重读 MCP 配置，文档没有要求重启） | [Cursor「Model context protocol (MCP)」](https://cursor.com/docs/context/mcp)（2026-12-17 核对：「Global Configuration: Create ~/.cursor/mcp.json in your home directory for tools in every project」；「Project Configuration: .cursor/mcp.json」） |
| WorkBuddy | `workbuddy` | `~/.workbuddy/mcp.json` | `mcpServers` | 在侧栏 插件 → MCP 服务器 里看到状态灯变绿 | WorkBuddy 5.12.3 实测（无公开文档） |

- **路径与键的核对方式**（2026-12-17）：三处都按官方页面的原文核对过——Claude Desktop 的三个平台路径与 `mcpServers` 键、Cursor 的 `~/.cursor/mcp.json` 与 `mcpServers` 键和本仓库写的一致；**Claude Desktop 需要重启**这一点原先漏了，现在设置页与命令行都按客户端给提示（见下「停用状态与生效方式」）。Cursor 的页面在我们核对时已经迁到 [docs.grok.com/build/agents-window/mcp](https://docs.grok.com/build/agents-window/mcp)（`cursor.com/docs/context/mcp` 308 跳过去），同一页里写的全局路径是 `~/.cursor/mcp.json`，项目级是 `.cursor/mcp.json`，与 `cursor.com` 时代一致。

- **条目**：`"opentone": { "command": "<sidecar 绝对路径>", "args": ["mcp"] }`（配置文件不在默认位置时 `args` 还带 `--config`）。写入只改这个条目的 `command` 与 `args`，条目里用户自己加的其它字段（`disabled`、`env`、`timeout` 以及以后的新键）保留不动；不替用户改 `disabled`。
- **合并与安全**：读原文件 → 只增改该客户端 `mcpServers.opentone` → **保留其它条目与设置**（其余服务器、所有顶层字段）；文件会被按 JSON 重新缩进写出，所以键的顺序与缩进不保证和原来逐字节相同，内容不变。幂等只看 `command` 与 `args`，两者都已一致才算 `unchanged`（此时不写文件也不产生新备份）。写入前把原文件复制成 `<文件名>.bak-<时间戳>`，**每个配置文件只留最近 3 份**（写新备份后删掉更早的）；目标文件是符号链接时写进链接指向的真实文件（链接本身保留），备份也放在真实文件旁边。权限：**已有文件保留它原来的权限，新文件才用 0600**（备份都是 0600）；目录不存在则新建（0700）。
- **哪种文件会被拒绝**：不是合法的 JSON 对象（「不是合法的 JSON 对象：读写失败」）与 `mcpServers` 不是对象（「mcpServers 不是对象，拒绝改写」）是**两条不同的错误**；0 字节或只有空白的配置文件当作 `{}`（客户端还没写过东西），直接补上条目；`mcpServers` 为 `null` 同样当作没有。
- **不写入的客户端**：Claude Code（`~/.claude.json` 里混着大量其它状态）与 Codex（TOML）只给复制文本。
- **停用状态与生效方式**（按客户端给提示，`clientsetup.Client` 的 `OffNote` / `Restart`）：合并后条目的 `disabled` 为 `true` 时，`Result` 带 `disabled: true`，设置页据此多显示一句提示，命令行 `mcp --install <客户端>` 也在结果行后打印同一句。这句**只对 WorkBuddy 说「去侧栏 插件 → MCP 服务器 里启用」**（`merge.go` 之外只有 `workbuddy.go:workBuddyOffNote` 存这句）；Claude Desktop / Cursor 没有这个开关，给的是通用说法「这条带着 disabled 字段，OpenTone 不替你改它；如果它不出现，删掉这个字段」。命令行结果行之后总是打印「在 X 里重新连接这个 MCP 服务」，Claude Desktop 另外加一句「它只在启动时读这份配置：完全退出再重新打开才会生效（重启 Claude Desktop）」。
- **命令行**（`opentone-sidecar mcp` 的另一个分支，不需要 OpenTone 正在运行）：

  | 命令 | 作用 |
  |---|---|
  | `opentone-sidecar mcp --install <客户端>` | 合并写入 `mcpServers.opentone`（只覆盖 `command` 与 `args`，条目内其它字段保留）；文件或目录不存在则新建 |
  | `opentone-sidecar mcp --uninstall <客户端>` | 只移除 `mcpServers.opentone`，其它条目与字段保留 |
  | `opentone-sidecar mcp --print <客户端>` | 只打印要粘贴的片段，不改文件 |
  | `--config-path <路径>` | 覆盖目标文件（测试用）；默认按上表 |

  `<客户端>` 是 `claude-desktop`、`cursor`、`workbuddy`，其它值退出码 2。命令行的 `--install` **不碰** `[mcp]` 总开关。

- **设置页（一键接入）**：三个可写客户端的页签都有「一键接入」。点下去先弹一个确认框（`app/src/ui/mcpSetup.ts` 的 `askMCPSetup` + `app/src/ui/MCPSetupDialog.vue`，全应用单例，与插件安装确认框同一个模式）：写明「接入后，X 可以搜索、播放和改歌单；不能下载」——**「不能下载」只在 `[mcp].allowDownload` 真的是关的时候才说**，下载已开时改为「也能发起下载」并说明「下载权限现在开着，保持不动」，对话框里那一行也按真实状态写；总开关关着时**同一条里**说明会一并打开；取消则什么都不改。**设置页的配置还没读到时「一键接入」是禁用的**（`mcpLoaded`），不会拿默认的 `false` 去决定要不要「一并打开」：读到了才允许点，点了也先重读一次。确认后 `POST /api/mcp/install`（body `{client, openMaster}`，走 `auth` 主令牌，外部 agent 凭证被拒），返回 `{client, path, status, backup?, disabled?, mcpEnabled?}`，`status` 是 `created` / `added` / `updated` / `unchanged`。成功后提示「在 X 里重新连接这个 MCP 服务」（Claude Desktop 是「重启 Claude Desktop（完全退出再打开）」）：升级后客户端不重连就拿不到新的工具目录（见下「MCP Apps 排错」）；这句话也写进对话框的说明里。
- **同一次请求里开总开关**：body 的 `openMaster: true` 让 `POST /api/mcp/install` 写完文件后把 `[mcp].enabled` 置为 `true`（与 `PUT /api/config` 同一把锁、同样写 `mcp-runtime.json`），`allowWrite` / `allowDownload` 不动（下载仍默认关）。不带 `openMaster` 时请求完全不碰 `config.toml`。**`config.toml` 写失败时不再假装成功**：接口返回 500 `{"error": "master_switch_failed", "message": "已写入 <路径>，但外部 agent 总开关没能打开（config.toml 写入失败）…", client, path, status, backup?}`，设置页把 message 原样显示——条目确实写进了客户端文件，但总开关还是关的，连接不通。
- **引导里的「全部接入」**（O1g）：`POST /api/mcp/install-all`，body `{openMaster}`，只认主令牌。它把 `GET /api/mcp/clients` 里每个 `installed` 且 `writable` 的客户端都写一遍（没装的跳过），每个客户端独立：一个失败不影响其它。返回始终是 200，`{results: [{client, name, path, status?, backup?, disabled?, error?}], mcpEnabled?, masterError?}`，前端据此逐个显示「已接入 / 内容已是最新 / 没接入：原因」。`openMaster` 为真时只在**至少一个写入成功**后才打开总开关；`config.toml` 写失败则给 `masterError` 而不是假装成功。下载权限不动。
- **`GET /api/mcp/clients`**：列出三个可写客户端 `{clients: [{id, name, path, installed, written, writable, restart?, note?}], enabled}`，`restart: true` 的只有 Claude Desktop，`note` 是它的重启说明。「已安装」只看该客户端的配置目录在不在（`~/Library/Application Support/Claude`、`~/.cursor`、`~/.workbuddy`），「已写入」看配置里该顶层键下有没有 `opentone`。设置页用它把没装的客户端排到后面、已写入的标「已接入」。只读，外部 agent 凭证被拒。
- **为什么走自定义 MCP 服务**：WorkBuddy 的三种扩展形态里，官方连接器目录（`~/.workbuddy/connectors/default/mcp.json`，多为 `streamableHttp` + 远程 `url`）要公网服务与上架审核，Skill（`~/.workbuddy/connectors/skills/`）本期不做；自定义 MCP 服务就是本机 stdio 桥，直接复用现成工具，不需要改架构。Claude Desktop 与 Cursor 的 `mcpServers` 本来就是这个形状，顺手接上。
- **测试不碰真实文件**：所有路径都由 `os.UserHomeDir()` 拼出来，Go 测试与 e2e 都把 `HOME` 指到临时目录（e2e：`<工作目录>/run/<套件>-<内核>/home`，见 `scripts/e2e/README.md`），断言写的是隔离 HOME 里的文件。会写客户端配置的测试（`bridge_test`、`contract_test`、`clients_test`、`workbuddy_test`、`mcp_clients_test` 及用外部凭证的那组）同时隔离 `HOME`、`USERPROFILE`、`APPDATA`、`XDG_CONFIG_HOME` 四个变量：Claude Desktop 的路径在 Windows 看 `APPDATA`、在 Linux 看 `XDG_CONFIG_HOME`。
- **真机实测（WorkBuddy 5.12.3 + OpenTone 1.0.0）**：三个开关全开时 `tools/list` 给出 **30 个**工具（33 减去 3 个只有 `app` 能看见的）；WorkBuddy 按一句「从某个歌单里挑一首放来听」自行调用 `list_my_playlists` → `get_my_playlist` → `play`，OpenTone 窗口真的开始播放并排好队列，`get_now_playing` / `get_recent_plays` 能读回同一状态。链路：客户端 → `mcp.json` → stdio 桥 → `/mcp`（受限凭证）→ 工具注册表 → `dispatchToUI` → 窗口。
- **已知现象**：外部 agent 直接 `play` 一批歌时，不能播的版本（会员曲、`playable:false`）也会进队列，要等播到才暴露——模型只看工具返回的字段，看不出能不能出声。先把候选摆给用户看再执行，比直接灌进队列更合适。

### MCP Apps：把卡片画在客户端里（W2）

支持 MCP Apps（SEP-1865）的客户端（实测 WorkBuddy 5.12.3；ChatGPT Apps 同源）能把歌曲清单卡画在**它自己的对话里**，卡片上的按钮回调现有工具并真正执行。画不了界面的客户端（Claude Code、Codex 等）照旧走 B1 的窗口卡，行为与以前逐字节相同。

```mermaid
flowchart TB
  subgraph H["支持 UI 扩展的客户端（实测 WorkBuddy）"]
    M["模型"]
    C["MCP 客户端：initialize 声明 io.modelcontextprotocol/ui"]
    CAT["MCP Apps catalog：只登记带 _meta.ui.resourceUri 的工具（升级后不重连就不刷新）"]
    IF["沙箱 iframe：卡片 = ui://opentone/songs 的 HTML，自包含、无外部请求、无用户数据"]
  end
  B["opentone-sidecar mcp（stdio 桥）：一个进程一个会话，本会话声明过就加 X-OpenTone-MCP-UI: 1"]
  subgraph S["sidecar（只监听 127.0.0.1）"]
    EP["/mcp：按请求头分叉，不存全局能力状态"]
    RES["resources/list 与 read：只暴露这一个 UI 资源"]
    REG["tools.Decide（[mcp] 三开关）与工具注册表"]
  end
  W["OpenTone 窗口：播放器、歌单、确认框"]
  M --> C
  C --> B
  B -->|POST /mcp，受限凭证| EP
  EP --> RES
  EP --> REG
  C --> CAT
  CAT --> IF
  IF -->|parent.postMessage 的 JSON-RPC，只在用户点击时| B
  REG -->|写操作仍下发窗口执行| W
```

```mermaid
sequenceDiagram
  participant U as 用户
  participant M as 模型
  participant Host as 宿主客户端
  participant Card as 卡片（沙箱 iframe）
  participant B as stdio 桥
  participant S as sidecar
  U->>M: 挑几首适合写代码的歌
  M->>B: tools/call present_songs
  B->>S: POST /mcp（X-OpenTone-MCP-UI: 1）
  S-->>M: 回执 + structuredContent + _meta 的 ui/resourceUri
  Host->>S: resources/read ui://opentone/songs
  S-->>Host: text/html;profile=mcp-app
  Host->>Card: 渲染进对话
  Card->>Host: ui/initialize
  Host-->>Card: hostCapabilities（tools/call、ui/message、updateModelContext 等）
  Card->>Host: ui/notifications/initialized
  Host-->>Card: ui/notifications/tool-result（初始数据，零额外往返）
  Card->>Host: ui/notifications/size（高度，不发会被压扁）
  U->>Card: 点存为歌单或点某一行
  Note over Card,Host: 自动发起的调用不会被转发，只认用户手势
  Card->>B: tools/call create_playlist 或 play（宿主新开一个会话）
  B->>S: POST /mcp
  S->>S: tools.Decide 过开关，执行，记名 mcp 客户端名
  S-->>Card: 结果
  Card->>Host: updateModelContext 与 ui/message
  Host-->>M: 模型下一句就知道发生了什么
```

**按能力分叉，且能力跟着会话走**（`sidecar/internal/mcpbridge/bridge.go:Run`、`sidecar/internal/version/version.go:DeclaresUI`、`sidecar/internal/api/mcp.go:handleMCP`、`sidecar/internal/api/mcp_apps.go:mcpUIRequest`）：

1. 客户端在 `initialize` 的 `capabilities.extensions["io.modelcontextprotocol/ui"] = { mimeTypes: ["text/html;profile=mcp-app"] }` 里声明扩展。**stdio 桥自己解析这条 `initialize`**（`sidecar/internal/mcpbridge/bridge.go:session.noteInitialize`，按 `sidecar/internal/version/version.go:DeclaresUI` 判定，看扩展 id 与 mime），把它记在这个桥进程（= 一个会话）上；此后该会话每次 POST `/mcp` 都带请求头 `X-OpenTone-MCP-UI: 1`，没声明就不带（桥重启 = 新会话，不继承上一次的判断；同一会话里再收到不带扩展的 `initialize` 会清掉）。**服务端没有全局能力状态**：`/mcp` 每次请求在入口按这个头决定走不走 UI 分支（`sidecar/internal/api/mcp.go:handleMCP` 把结果放进该请求的 ctx，`tools/list` 与 `mcpCall` 都只看 ctx），不再读「最近一次 initialize」，也不按自报的 `clientInfo.name` 猜——两个会话交错时互不影响。**安全默认**：没有这个头（或值不是 `1`）一律按「不支持 UI」：`tools/list` 没有 `_meta`、`present_songs` 结果没有 `_meta`，仍然经 `songs.present` 投到 OpenTone 窗口，回执仍是「已在 OpenTone 窗口向用户展示…」。这个头由本项目的桥添加，不是外部可信输入；它只决定「卡片画在客户端还是投到窗口」的呈现方式，不放宽任何权限（权限仍由 `tools.Decide` 与 `[mcp]` 开关判定，见下「权限照旧生效」）。
2. 会话带了 UI 能力头时：
   - `tools/list` 在 UI 会话给 9 个工具加 `_meta.ui.resourceUri = "ui://opentone/songs"`：动作工具 `present_songs`、`play`、`create_playlist`、`add_to_playlist`、`download_songs`，以及整单读取工具 `get_album_songs`、`get_playlist_songs`、`get_toplist_songs`、`get_my_playlist`（`sidecar/internal/api/mcp_apps.go:uiCatalogTools`）。宿主据此把它们登记进 catalog：前五个是卡片能调的动作，后四个是把结果直接画成卡片；卡片也能调用只读工具同属 read 风险、同一套 `tools.Decide`，没有放宽权限。
   - 宿主对 `resources/read` 取 `ui://opentone/songs`，mime 是 `text/html;profile=mcp-app`，`contents[0].text` 是内嵌的卡片 HTML（`sidecar/internal/api/mcp_apps_songs.html`，`go:embed` 进二进制）。`resources/list` 只有这一条资源；`resources/templates/list` 返回空；未知 uri 是 `-32002`。
   - **描述也分叉**（W2b）：卡片画在客户端对话里，`present_songs` 的说明不能再对 UI 会话说「投到 OpenTone 窗口」「窗口没打开时失败」——真机上 WorkBuddy 读到这句后**不调** `present_songs`，只用文字写了一大段推荐、没有卡片。所以 `tools/list` 里 `present_songs` 的 `description` 按 UI 能力给两份（`sidecar/internal/api/tool_present.go:presentSongsDescription`）：UI 版说「卡片直接画在你和用户的当前对话里…不需要 OpenTone 窗口开着」，非 UI 版保持原文（投窗口、窗口没开会失败）；两版都要求「回答正文只写挑选理由，不要再把歌名逐行写出来」「凡是向用户推荐、筛选、列举具体歌曲都用它」「一次回答可以调用多次（例如按风格分组）」，与 `show_songs` 对齐。卡片目录里其余工具的描述同样分叉（`sidecar/internal/api/tools_http.go:setMCPUIDescriptions`）：仓库里存的 `Description` 仍是非 UI 版（命令行、无 UI 扩展的客户端照旧），UI 会话看到的是把 `窗口确认` 那句改写后的副本（如 `download_songs` 的「一次超过 10 首会先请用户确认」）；`play` / `create_playlist` / `add_to_playlist` 的描述本来就不提窗口，两份相同。只改文案，不改行为、不改权限、不改卡片 HTML。
   - **整单读取直接画卡（W3）**：`get_album_songs`、`get_playlist_songs`、`get_toplist_songs`、`get_my_playlist` 在 UI 会话里也返回卡片：`content` 仍是模型原来那份 JSON（`songs` 带 `song_ref`，最多 50 首），`structuredContent` 在它上面加 `title`（我的歌单用真名；平台工具拿不到专辑 / 歌单 / 榜单真名时用「专辑曲目」「歌单」「榜单」加平台名）、`permissions`、`row_play`、`play_button`、`actions_handle`；**不重复放 `songs`**，卡片直接读模型那一份。没有模型建议，卡片画自己那排「播放全部 / 加入队列 / 存为歌单 / 加入歌单」，照 `[mcp]` 开关过滤；行点击仍是整单入队、从该行开始（D-57）。这些工具在 UI 会话的描述补一句「结果会自动画成卡片，不要再用 present_songs 展示同一份」；非 UI 会话的描述、结果、outputSchema 一个字节都不变。
   - `present_songs` **不投窗口**：返回卡片的 `structuredContent`（`songs`（每首带 `song_ref`、歌名、歌手、时长、音源）、`title`、`note`、过滤后的 `actions`（模型给的、并顶掉了卡片自带按钮的那些）、`builtins`（卡片还要自己画的按钮）、`play_button`、`row_play`、`actions_handle: "present_songs"`、`permissions: {write, download}`），`content` 里是给模型的回执（`已把清单发给客户端渲染「…」N 首` 加一句提示，**不打包票说卡片已经显示**，见下「回执不打包票」），结果 `_meta` 同时带 `ui.resourceUri` 与 `ui/resourceUri` 两种写法。窗口没开也不会 `ui_offline`，因为没有窗口的事。
   - **`play` 的卡列出这次排进队列的歌（W3）**：UI 会话里 `play` 的 `content` / 模型结果仍是原来的 `mode`、`count`、`now_playing`，`structuredContent` 另加 `songs`（`bindSong` 后的 `mcpSong`，按 `song_refs` 顺序）、`title`（mode now 为「正在播放」、next 为「已插到下一首」、append 为「已加入播放队列」，带首数）、`current`（mode now 时 `start` 或 0；其它 mode 省略）、`permissions`、`row_play`、`actions_handle`。刚播过，不再放「播放全部 / 加入队列」之类按钮：`builtins` 是显式空数组。行点击仍可从该行再播整单；卡片自己的 `play` 回调返回同一形状也不影响 `runAction` 的回执（它只读自己认识的键）。
   - **`structuredContent` 两面合一，`outputSchema` 随会话能力不同**（D-56）：UI 会话里卡片的 `structuredContent` 是模型那一面（`present_songs` 是回执 `shown`、`message`、`dropped_actions`；整单读取是原结果的 `platform`、`name`、`songs`、`total` 等；`play` 是 `mode`、`count`、`now_playing`）与卡片字段（`songs`、`title`、`note`、`actions`、`builtins`、`permissions`、`row_play`、`play_button`、`actions_handle`、`current`）合在一个对象里，两边的键不重叠（`sidecar/internal/api/mcp.go:toolCardSuccess`，冲突由 `TestUIOutputSchemasMatchResults` 断言）。宿主按 MCP 规范拿 `tools/list` 的 `outputSchema` 校验它，所以卡片工具在 UI 会话的 `tools/list` 里多一份合并 outputSchema（`sidecar/internal/api/mcp_output.go:uiOutputSchema`、`cardOutputProps`）：模型那一面照旧，卡片字段作为可选属性逐个列出（说明都写「卡片用，只在声明了 MCP Apps UI 扩展的会话里出现」），`required` 只留模型一定给的键。非 UI 会话的 `structuredContent` 与 `outputSchema` 一个字节都不变；卡片目录里的写 / 下载工具（`create_playlist`、`add_to_playlist`、`download_songs`）在 UI 会话里返回的仍是模型那一面，schema 也照旧。卡片 HTML 只读它认识的那几个键（`songs`/`title`/`note`/`actions`/`builtins`/`permissions`/`row_play`/`play_button`/`actions_handle`/`current`），多出来的模型字段不影响渲染。修之前 WorkBuddy 按旧的 outputSchema 判成 `Structured content does not match the tool's output schema`，整个调用算失败，卡片不画。
3. **资源只读、只暴露 UI 资源**：不要把用户数据做成 MCP 资源（那会绕过工具层的权限判定）。用户数据只经工具，受 `tools.Decide` 与 `[mcp]` 开关约束。
4. **initialize 的 instructions 也按能力分叉（W3）**：`sidecar/internal/version/version.go:InitializeResult` 收会话的 UI 能力（`/mcp` 用请求头，stdio 桥回退用自己解析的 `initialize`），由 `sidecar/internal/version/version.go:MCPInstructionsFor` 给出：UI 会话多一句「列举、推荐或展示具体歌曲时调用 present_songs，客户端会画成卡片；取专辑、歌单、榜单歌曲的工具结果会自动画成卡片，不用再 present 同一份；不要只用文字列歌名」；其它客户端多一句「可以用 present_songs 把清单投到 OpenTone 窗口」。判定与后续请求同一个会话能力，不另设全局状态。

**已知限制**：UI 能力只由 OpenTone 自己的 stdio 桥写进请求头。**直接打 `/mcp`（不经桥）的 UI 宿主拿不到卡片**——即使它在 `initialize` 里声明了扩展，因为请求没有 `X-OpenTone-MCP-UI` 头，一律按不支持的会话处理（走 B1 窗口卡）。这是有意的取舍：`/mcp` 的每个 POST 是独立请求，服务端没有会话 id，靠全局状态或客户端名猜正是 D-48 串台的原因；要么把能力绑在会话上（桥），要么保持安全的默认。

**卡片（`sidecar/internal/api/mcp_apps_songs.html`）** 是自包含 HTML（内联 CSS/JS，不外链、不加载封面图——宿主 CSP 对外部图片的放行未知，第一版纯文字：歌名 / 歌手 / 时长 / 音源），跑在宿主的沙箱 iframe 里，不注入任何全局对象，一切经 `parent.postMessage` 发 JSON-RPC：

- `ui/initialize`（`protocolVersion: "2026-01-26"`，带 `appInfo` / `appCapabilities`；宿主的 `hostCapabilities` 实测有 `tools/call`、`resources/*`、`ui/message`、`updateModelContext`、`openLinks`、`downloadFile`、`logging`），随后 `ui/notifications/initialized`。
- 收宿主通知：`ui/notifications/tool-result`（params 是标准 MCP 工具结果，卡片从 `structuredContent` 取初始数据）、`tool-input`、`tool-input-partial`、`tool-cancelled`、`host-context-changed`（主题）。
- 发 `ui/notifications/size`（实测方法名，带 `{height}`）与 `ui/notifications/size-changed`（规范名，带 `{width, height}`）让宿主调 iframe 高度；卡片内容变化时重发。
- 主题：跟随 URL query 的 `theme=light|dark` 与 `hostContext.theme` / `host-context-changed`，用 `color-scheme: light dark` + 少量语义变量，深浅两种皮都能看；不依赖 `tokens.css`。
- 按钮**只在用户点击时**发 `tools/call`（脚本自动发起的调用宿主不转发）：`play`/`queue` 调 `play`（`mode: now|append`），`save_playlist` 调 `create_playlist`，`add_to_playlist` 调 `add_to_playlist`，`download` 调 `download_songs`，`song_refs` 取自卡片自己的 `songs`。`tools/call` 全文只出现在 `runAction` 里一处，而 `runAction` 只由点击处理器调用——没有自动播放、没有任何在拿到结果时顺手执行的东西（`TestMCPAppsCardRowStartsWholeList`）。
- **一排按钮，同一个动作只出现一次**（W2c，`sidecar/internal/api/tool_show.go:cardButtons`）：服务端把模型给的 `actions` 与卡片自带的按钮合成一排再下发——具名的建议（`save_playlist` 带歌单名、`add_to_playlist`）**顶掉**卡片自带的「存为歌单」「加入歌单」；光秃秃的 `{kind:"play"}` / `{kind:"queue"}` 就是卡片自带的「播放全部」「加入队列」，不重复画；`download` 卡片本来没有，是纯建议，照常出现。顺序是模型的在前、卡片自带的在后，第一个是主按钮。载荷里拆成两半：`actions`（模型给的建议，每条带 `label` 按钮文案）与 `builtins`（卡片还要自己画的，只可能是 `save_playlist` / `add_to_playlist`；没有就是空，表示不用再补）；`play_button: false` 表示这一排已经有播放入口，不另加「播放全部」。**老载荷**（没有 `builtins`）卡片照旧画自己那三个。`sidecar/internal/api/mcp_apps_test.go:TestCardButtonsMerge` 是这张表：截图里「[播放全部][加入队列][存为歌单] + 建议：[存为歌单《写代码 BGM》][播放这些歌][加入播放队列]」合成一排两个按钮。
- **点一行 = 整单入队、从这一首开始**（W2c，D-57）：列表每一行是真正的 `<button>`（Tab 能走到，回车/空格触发），`aria-label` 是「从「<歌名>」开始播放整张清单」；悬停或键盘聚焦时行首的序号位置浮出播放图标——纯 CSS 三角，不加载图片、不用图标字体，触屏设备（`hover: none`）常显。点击调 `play`（`mode: "now"`，`song_refs` 是**整张卡片里所有带 `song_ref` 的歌、按卡片顺序**，`start` 是被点那首在其中的下标——没有 ref 的行被滤掉，所以不是行号），播放器整单替换队列后从这一首开始播、播完接着下一首，与应用里点列表里一首完全相同（`SongList` 的 `play(index)`）；与「播放全部」同一个工具、同一套 `tools.Decide` 与 `mcp:<客户端名>` 记名。回执写成「用户在歌曲卡片上：播放《X》（整张清单 N 首进入队列，从第 K 首开始）」，`structuredContent` 里 `count` 是整单、`start` 是 0 起的下标。`allowWrite` 关掉时 `row_play: false`，行变成不可点，服务端也会以 `permission_off` 拒绝旧卡片硬发的回调（`TestMCPAppsRowPlayQueuesWholeCard`、`TestMCPAppsRowPlayFollowsWriteSwitch`）。
- **`play` 的卡片**（W3）：有 `songs` 就照常画列表；`current` 是数字时，该行用已有的 `--accent` 令牌加粗并带 `aria-current="true"`（不引入新颜色），告诉用户正在播这一首；没有 `songs` 的旧回执照旧显示「这组歌已经不可用」。`builtins: []` 表示这一排没有按钮（刚播过，不再重复播放全部 / 加入队列）。
- **卡片自带的「加入歌单」不认卡片的标题**：客户端卡片列不出用户的歌单，所以它发 `add_to_playlist{card_default_playlist: "present_songs"}`，服务端按固定名「推荐歌曲」找/建歌单（`sidecar/internal/api/mcp_agent.go:cardDefaultPlaylist`）。标题是模型写的文字，不能当成把歌塞进哪个歌单的指令；模型自己给的 `add_to_playlist` 仍要真实的 `playlistId`。
- 成功后写回模型与对话：`ui/update-model-context`（`content` 文本 + `structuredContent`，如「用户在歌曲卡片上：存为歌单《夜跑》（2 首）」）与 `ui/message`（`{role: "user", content: [...]}` 的可见回执），让模型下一句知道发生了什么。宿主每次回调都会新起一个 stdio 会话（完整 initialize + tools/list），按钮适合一次性动作。
- **安全**：卡片 HTML 不含任何用户数据——令牌、文件路径、会话内容都不进卡片；数据由宿主推送，卡片用 `textContent` 渲染，不拼 `innerHTML`。

**回执不打包票（W2c）**：UI 那条路的回执原来是「已在客户端对话里向用户展示「…」N 首」，可服务端只是把结果交给了宿主，**看不到宿主画没画**。真机上出过：升级应用后 WorkBuddy 的 MCP Apps 目录里还没有 opentone（目录没刷新），卡片没画，模型照着回执告诉用户「清单卡已经摆出来了」。现在回执是：

> 已把清单发给客户端渲染「写代码 BGM」7 首。卡片上的按钮由用户点击才执行，点击结果会作为新消息告诉你；你不需要再复述清单，也不要说卡片已经显示，除非用户在界面上看到了它。如果用户说没看到卡片，请让他检查客户端的 MCP Apps 支持，并在客户端里把 opentone 这个 MCP 服务重连一次以刷新 MCP Apps 目录，然后重新调用 present_songs。

字段仍是 `shown` 与 `message`（不再有 `suggested_actions`：卡片上到底画了几个按钮服务端同样不知道；`dropped_actions` 照旧），`present_songs` 的 UI 版描述也写了这一点。窗口那条路（没有 UI 头）不变：它等的是窗口的回执。测试：`sidecar/internal/api/mcp_apps_test.go:TestMCPAppsCardReceiptDoesNotPromise`。

**权限照旧生效（方案 B）**：卡片回调的是**现有工具**（`play`、`create_playlist`、`add_to_playlist`、`download_songs`），不另造权限旁路——Risk 标注、`tools.Decide` 的 `[mcp]` 开关判定、>10 首下载在窗口的确认、记名 `mcp:<客户端名>` 全部沿用，卡片只是又一个触发入口。服务端在 `present_songs` 组装卡片数据时同样按 D-47 的规则过滤（`sidecar/internal/api/tool_present.go:filterPresentActions`）：`allowWrite` 关 → `actions` 去掉写类、`permissions.write=false`（卡片隐藏播放全部/加入队列/存为歌单与写类建议按钮）；`allowDownload` 关 → 去掉 `download`、`permissions.download=false`；回执的 `dropped_actions` 与 `message` 照旧说明被隐去的按钮；清单本身照常展示。即使旧卡片硬发回调，`tools.Decide` 也会以 `permission_off` 拒绝。

### 排错：升级 OpenTone 后卡片不出现

**现象**：`present_songs` 调用成功、模型也拿到了回执，客户端对话里却没有卡片；工具照常能用（搜索、播放都正常）。

**原因**：宿主把「哪个工具会画卡片」记在自己的 MCP Apps 目录里，这份目录是从 `tools/list` 的 `_meta.ui.resourceUri` 建的。**升级 OpenTone 后，宿主要在客户端里重连一次 MCP 服务，才会重新 `tools/list`，把带 `_meta.ui.resourceUri` 的工具重新登记进 MCP Apps 目录**。重连之前工具照常可调用（`tools/call` 不受影响），但结果不会被当作卡片渲染。

**证据**：WorkBuddy 的 `~/.workbuddy/logs/mcp-apps-diag.log` 里出现

```
openHostApp.unknownApp ... prefixedToolName=mcp__opentone__present_songs
```

即宿主在自己的 MCP Apps 应用表里找不到 `opentone` 这个 app（本轮实测：更新前建立的目录没刷新）。

**处理**：在客户端里把 `opentone` 这个 MCP 服务**重连一次**（WorkBuddy：侧栏「插件 → MCP 服务器」里把它关掉再打开，或重启客户端），宿主会重新 `tools/list` 并登记卡片，再让模型调一次 `present_songs` 即可。服务端不需要任何操作；`resources/read` 与 `_meta` 一直是对的。

**给模型的兜底**：UI 那条路的回执不再说卡片已经显示（见上「回执不打包票」），用户在客户端里说「没看到卡片」时，模型会转述上面这个重连步骤。

**另一种不出现**（D-56，已修）：客户端会话记录里 `present_songs` 是失败，报 `Structured content does not match the tool's output schema`。那是客户端拿**缓存的** `tools/list` 里旧版 `outputSchema` 去校验新的卡片结果——卡片工具的 `structuredContent` 现在是模型回执与卡片字段合并，`outputSchema` 也跟着会话能力变了。处理同样是**在客户端里把 opentone 重连一次**刷新 `tools/list`；重连前工具照常可调用，只是卡片判失败、不渲染。升级后要重连这一点没变。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| `/mcp` 入口与 JSON-RPC 分发 | `sidecar/internal/api/mcp.go` | `sidecar/internal/api/mcp.go:handleMCP`、`sidecar/internal/api/mcp.go:dispatchMCP`、`sidecar/internal/api/mcp.go:mcpCall`、`sidecar/internal/api/mcp.go:rememberClient`、`sidecar/internal/api/mcp.go:handleMCPStatus` |
| 客户端配置合并写入（参数化：路径 + 顶层键） | `sidecar/internal/clientsetup/clientsetup.go`、`sidecar/internal/clientsetup/merge.go`、`sidecar/internal/clientsetup/workbuddy.go`、`sidecar/internal/api/mcp_install.go` | `sidecar/internal/clientsetup/clientsetup.go:Client.Install`、`sidecar/internal/clientsetup/clientsetup.go:Client.Uninstall`、`sidecar/internal/clientsetup/clientsetup.go:States`、`sidecar/internal/clientsetup/clientsetup.go:Client.OffNoteText`、`sidecar/internal/clientsetup/merge.go:mergeEntry`、`sidecar/internal/clientsetup/merge.go:writeFileAtomic`、`sidecar/internal/clientsetup/merge.go:pruneBackups`、`sidecar/internal/clientsetup/merge.go:parseConfig`、`sidecar/internal/api/mcp_install.go:handleMCPInstall`、`sidecar/internal/api/mcp_install.go:handleMCPClients`、`sidecar/internal/api/mcp_install.go:enableMCPMaster` |
| 一键接入确认框 | `app/src/ui/mcpSetup.ts`、`app/src/ui/MCPSetupDialog.vue`、`app/src/utils/mcpSetup.ts` | `app/src/ui/mcpSetup.ts:askMCPSetup`、`app/src/utils/mcpSetup.ts:mcpSetupConfirmText`、`app/src/utils/mcpSetup.ts:mcpReconnectText`、`app/src/utils/mcpSetup.ts:mcpInstallText`、`app/src/utils/mcpSetup.ts:mcpDisabledNote`、`app/src/utils/mcpSetup.ts:mcpSetupDownloadText` |
| `tools/list` 与注解 | `sidecar/internal/api/mcp_tools.go` | `sidecar/internal/api/mcp_tools.go:mcpToolList` |
| `outputSchema`（手写；UI 会话的卡片工具多一份合并形状） | `sidecar/internal/api/mcp_output.go` | `sidecar/internal/api/mcp_output.go:outputSchemas`、`sidecar/internal/api/mcp_output.go:mcpOutputSchema`、`sidecar/internal/api/mcp_output.go:uiOutputSchema`、`sidecar/internal/api/mcp_output.go:cardOutputProps` |
| 失败结果的结构化码 | `sidecar/internal/api/mcp_errors.go`、`sidecar/internal/tools/errors.go` | `sidecar/internal/api/mcp_errors.go:mcpToolError`、`sidecar/internal/tools/errors.go:Fix`、`sidecar/internal/tools/errors.go:WithFix` |
| 参数校验与 `fix` | `sidecar/internal/tools/registry.go` | `sidecar/internal/tools/registry.go:Validate`、`sidecar/internal/tools/registry.go:unknownParam` |
| 协议版本协商 | `sidecar/internal/version/version.go` | `sidecar/internal/version/version.go:InitializeResult`、`sidecar/internal/version/version.go:Negotiate`、`sidecar/internal/version/version.go:Latest` |
| 协议回放脚本 | `scripts/mcp-replay.sh` | `scripts/mcp-replay.sh` |
| 受限凭证 | `sidecar/internal/api/agent_cred.go` | `sidecar/internal/api/agent_cred.go:toolAuth`、`sidecar/internal/api/agent_cred.go:isAgentToken`、`sidecar/internal/api/agent_cred.go:rotateAgentToken`、`sidecar/internal/api/agent_cred.go:mcpUsable` |
| 运行时文件 | `sidecar/internal/api/mcp_runtime.go` | `sidecar/internal/api/mcp_runtime.go:syncMCPFile`、`sidecar/internal/api/mcp_runtime.go:writeRuntime`、`sidecar/internal/api/mcp_runtime.go:removeRuntimeIfOurs` |
| 工具 HTTP 与来源检查 | `sidecar/internal/api/tools_http.go` | `sidecar/internal/api/tools_http.go:toolSource`、`sidecar/internal/api/tools_http.go:handleTools`、`sidecar/internal/api/tools_http.go:toolState` |
| 关卡 | `sidecar/internal/tools/policy.go` | `sidecar/internal/tools/policy.go:Decide` |
| `[mcp]` 配置 | `sidecar/internal/config/config.go` | `sidecar/internal/config/config.go:MCP` |
| 呈现工具（只给 mcp / cli） | `sidecar/internal/api/tool_present.go` | `sidecar/internal/api/tool_present.go:presentTools`、`sidecar/internal/api/tool_present.go:toolPresentSongs`、`sidecar/internal/api/tool_present.go:presentCard`、`sidecar/internal/api/tool_present.go:listCard`、`sidecar/internal/api/tool_present.go:playCard`、`sidecar/internal/api/tool_present.go:presentModelReply` |
| MCP Apps 资源与卡片目录 | `sidecar/internal/api/mcp_apps.go`、`sidecar/internal/api/mcp_apps_songs.html` | `sidecar/internal/api/mcp_apps.go:mcpUIRequest`、`sidecar/internal/api/mcp_apps.go:uiResourceList`、`sidecar/internal/api/mcp_apps.go:mcpResourceRead`、`sidecar/internal/api/mcp_apps.go:uiCatalogTools`、`sidecar/internal/api/mcp_apps.go:uiCardListTools`、`sidecar/internal/api/mcp_apps.go:uiCard` |
| 窗口里的呈现卡 | `app/src/stores/present.ts`、`app/src/components/PresentCard.vue`、`app/src/components/agent/SongsCard.vue` | `app/src/stores/present.ts:usePresentStore`、`app/src/components/PresentCard.vue` |
| 窗口命令按幂等键去重 | `sidecar/internal/api/mcp_command_key.go` | `sidecar/internal/api/mcp_command_key.go:commandKey`、`sidecar/internal/api/mcp_command_key.go:commandJoin`、`sidecar/internal/api/mcp_command_key.go:commandStart` |
| 幂等结果（工具层） | `sidecar/internal/tools/idem.go` | `sidecar/internal/tools/idem.go:Replays`、`sidecar/internal/tools/idem.go:Replays.Do` |
| 窗口命令与记名 | `sidecar/internal/api/mcp_agent.go`、`sidecar/internal/api/actor.go` | `sidecar/internal/api/mcp_agent.go:dispatchToUI`、`sidecar/internal/api/actor.go:actorFor`、`sidecar/internal/api/actor.go:actorHeaderValue` |
| 下载工具（>10 首窗口确认、限速） | `sidecar/internal/api/mcp_download.go` | `sidecar/internal/api/mcp_download.go:toolDownloadSongs`、`sidecar/internal/api/mcp_download.go:mcpDownloadRate` |
| stdio 桥 | `sidecar/internal/mcpbridge/bridge.go` | `sidecar/internal/mcpbridge/bridge.go:Run`、`sidecar/internal/mcpbridge/bridge.go:session.noteInitialize`、`sidecar/internal/mcpbridge/bridge.go:HTTPTimeout`、`sidecar/internal/mcpbridge/bridge.go:ReadRuntime` |
| MCP Apps 能力判定与请求头 | `sidecar/internal/version/version.go` | `sidecar/internal/version/version.go:DeclaresUI`、`sidecar/internal/version/version.go:UIHeader`、`sidecar/internal/version/version.go:MCPInstructionsFor` |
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
- 幂等键有测试：`sidecar/internal/tools/idem_test.go`（同 key 只跑一次、不同 key、过期、非法 key、并发、失败也算第一次结果（用户拒绝与没有窗口除外，D-54）、运行中的首次调用跨过窗口）、`sidecar/internal/api/idempotency_test.go`（走 `/mcp` 到窗口回执的整条路、超时后重试用同一 key 不再下发命令、用户越过窗口才点、应用内对话自己给 key 且清单里没有这个参数）；e2e `scripts/e2e/suites/idem.mjs`（真 stdio 桥：同 key 两次，库里只有一个歌单）。
- 新增工具时**必须**在 `mcp_output.go` 的 `outputSchemas` 里加一条 `outputSchema`，并给它一个 `Example` 调用：`TestOutputSchemasCoverEveryTool` 会拒绝没有 schema 的工具，`TestOutputSchemasMatchResults` 会拿真实返回逐键比对。改了某个工具的返回字段，同步改 schema，否则就是测试红了之后再说。
- 加了 `outputSchema`/`_meta` 之后，`tools/list` 与失败的 `tools/call` 都变大了：一个工具的 schema 是几十行文本，仍远小于描述。
- 错误码只能加不能改名；新增 `fix.action` 时同时更新 `internal/tools/errors.go` 的常量、本页「工具出错时的形状」与 `docs/TOOLS.md`「错误码」。
- 改了 `initialize` 返回的版本，要同时改发版四处版本号（`CLAUDE.md`「发 Release」）。
- MCP Apps 的卡片 HTML 必须自包含：不外链 CSS/JS/图片、不 `fetch`、不 `innerHTML`；新增的协议方法或按钮要同步 `sidecar/internal/api/mcp_apps_test.go` 的静态断言（`TestMCPAppsCardHTMLIsSelfContained`）。卡片的协议字符串（`ui/notifications/size` 等）是实测过的，不要按想象改名。`present_songs` 的两条路（窗口 / 卡片）都有测试（`TestMCPAppsPresentSongsCardVersusWindow`）；描述按能力分叉的测试是 `TestMCPAppsPresentSongsDescriptionForks` / `TestMCPUIDescriptions` / `TestMCPUIDescriptionsStayInSync`（新加会提「窗口确认」的卡片目录工具时，用 `windowConfirmation` 那句写，UI 版会自动改写）；UI 能力必须按会话判定（`X-OpenTone-MCP-UI` 头），不要改回服务端全局状态，回归测试是 `TestMCPAppsCapabilityIsPerSession`，桥侧是 `sidecar/internal/mcpbridge/bridge_test.go:TestBridgeForwardsUICapabilityHeaderPerSession`；`tools_list_app.golden` 不变，`mcp` 清单的工具数也不变。
- `mcp --install` 会写用户主目录下的客户端配置；测试一律用 `--config-path` 或临时 `HOME`，不要碰真实的 `~/.workbuddy/mcp.json`。
