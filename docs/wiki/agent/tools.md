---
title: 工具层
summary: 工具怎么定义（手写 schema、风险、来源）、关卡 Decide、幂等键（写工具重试不重复执行、同 key 换参数报错，D-50）、错误码、给模型与给界面两份结果、song_ref、窗口执行与回执三态、show_songs 的建议操作、读历史会话的两个工具、工具清单对缓存的影响，以及加一个工具的清单。
code:
  - sidecar/internal/tools/tool.go
  - sidecar/internal/tools/registry.go
  - sidecar/internal/tools/idem.go
  - sidecar/internal/api/mcp_command_key.go
  - sidecar/internal/tools/policy.go
  - sidecar/internal/tools/errors.go
  - sidecar/internal/api/tools_http.go
  - sidecar/internal/api/mcp_tools.go
  - sidecar/internal/api/mcp_agent.go
  - sidecar/internal/api/mcp_download.go
  - sidecar/internal/api/tool_show.go
  - sidecar/internal/api/tool_present.go
  - sidecar/internal/api/tool_sessions.go
  - sidecar/internal/api/tool_summary.go
  - sidecar/internal/api/tool_errors.go
  - sidecar/internal/api/songref.go
  - sidecar/internal/api/actor.go
  - app/src/stores/agent.ts
  - app/src/utils/agentChannel.ts
  - app/src/utils/agentStream.ts
  - app/src/utils/resultView.ts
  - app/src/stores/present.ts
  - app/src/components/PresentCard.vue
  - app/src/components/agent/SongsCard.vue
related: [agent/architecture.md, agent/turn-lifecycle.md, agent/context-cache.md, agent/records-traceability.md, agent/mcp-cli.md, agent/ui-integration.md, platform/api-conventions.md, platform/data-store.md, business/library.md]
updated: 2026-12-17（B2 幂等键与同 key 冲突检测，D-50）
updated: 2026-12-20（D-57：`play` 多一个可选 `start`，mode=now 时整单入队后从这一首开始；`player.play` 的窗口载荷随之带 `start`）
---

# 工具层

## 是什么 / 用户看到什么

工具是 agent（以及外部 agent、命令行）能做的每一件事：搜索、读榜单、读写“我的歌单”、播放、下载、展示歌曲清单、读往期对话。用户在对话里看到的“步骤”就是工具调用，歌曲清单卡片是 `show_songs` 的结果。**完整工具表（app 33 个工具、mcp / cli 最多 31 个，参数与返回要点）在 [`docs/TOOLS.md`](../../TOOLS.md)**，本页只讲机制与约定。

## 规则

### 定义

1. 每个工具是一个 `tools.Tool`（`sidecar/internal/tools/tool.go:Tool`）：`Name`（小写下划线、动词开头）、`Description`（中文，写清何时用、参数从哪来、返回什么）、**手写**的 `Schema`（JSON Schema 对象）、`Risk`、`Call`，以及可选的 `Gate`、`Summary`、`Sources`、`OpenWorld`。
2. `Registry.Register` 只接受：名字唯一且小写无空格 / 连字符 / 点、风险合法、有执行函数、schema 是 `type: object`。静态工具写错是 bug，所以启动时 `MustRegister` 直接 panic。
3. **注册顺序即清单顺序**：`registerTools` 依次注册读工具、写工具、下载工具、仅 app 工具、会话工具（见 `sidecar/internal/api/tools_http.go:registerTools`）。`tools/list`、`GET /api/tools`、发给模型的 `tools` 都是这个顺序（影响缓存，见下）。
4. 约定（仍有效）：同一个概念用同一个参数名（`playlist_id`、`song_refs`、`platform`、`limit`）；歌曲只用 `song_ref` 传递，写类工具**不收自由文本歌名**；返回精简稳定、列表带 `total`；不出现 token、本机绝对路径；出错是“一句中文 + 下一步该怎么做”。

### 风险与来源

| 风险（`Risk`） | 含义 | 权限档（`Perm`） | 应用内审批（ask / auto） |
|---|---|---|---|
| `read` | 只读 | 总开关 | 不问 / 不问 |
| `write` | 可撤销的改动 | 总开关 + `allowWrite` | 问 / 不问 |
| `destructive` | 删除类 | 总开关 + `allowWrite` | 问 / 问 |
| `download` | 占磁盘、访问平台 | 总开关 + `allowDownload` | 问 / 本回合累计 >10 首才问 |

特例：`get_now_playing` 风险是 `read`，但要经窗口取状态，`Gate` 设成 `write`（`allowWrite` 关时它也不出现）。

来源（`Source`）：`app`（应用内 agent，持主 token）、`mcp`、`cli`。`Tool.Sources` 非空时只对列出的来源存在：`show_songs`、`list_sessions`、`read_session` 只给 `app`，其它来源**看不到、调用等同 `unknown_tool`**（`Registry.Decide`、`Registry.LookupFor`）；`present_songs` 反过来只给 `mcp` / `cli`，`app` 的清单里没有它（外面的大脑要「摆清单」走这个，见 [mcp-cli.md](mcp-cli.md)）。

### 关卡 `tools.Decide`

`sidecar/internal/tools/policy.go:Decide` 是总开关、写权限、下载权限在同一处相遇的地方：

| 来源 | 总开关 `[mcp]` | `allowWrite` | `allowDownload` |
|---|---|---|---|
| `app` | 不适用 | 不适用 | 不适用 |
| `mcp` / `cli` | 关：清单隐藏，调用 `permission_off` | 关：写档隐藏 | 关：下载档隐藏 |

被隐藏的工具若仍被调用，返回 `permission_off` 与原因，而不是沉默。没有激活与功能档的判断。`Registry.Invoke` 的顺序是：找工具 → 来源检查 → `Decide` → `Validate`（schema）→ 读 `idempotency_key`（写类工具）→ 查 `/ 记本次（`Replays.Do`，见下）→ `callSafe` 执行（panic 变 `internal`，D-32）。

### 幂等键（D-50）

窗口回执超时之后，工具返回 `ui_timeout` 并提示「操作可能已经执行」；外部客户端（WorkBuddy、Claude Code 这类会自动重试）把同一调用重发一次，就会多建一张歌单、把同一批歌下载两遍（真机联调里卡片按钮连点四次，四次都到了服务端）。**幂等键**把「同一次操作」与「重试」对上号：

- **哪些工具**：改动类工具设 `Tool.Idempotent: true`（`create_playlist`、`add_to_playlist`、`remove_from_playlist`、`reorder_playlist`、`rename_playlist`、`delete_playlist`、`play`、`playback_control`、`download_songs`、`retry_download`、`install_plugin`、`set_plugin_enabled`、`uninstall_plugin`）。注册表自动给这些工具的 schema 加可选的 `idempotency_key`（`addIdemKey`），**执行函数看不到它**。
- **校验**（`idemKey`）：string，1–64 个可见 ASCII（0x21–0x7E），超长或含其它字符是 `invalid_args`；空串视同没给。校验在「查表」之前，所以非法的 key 不会命中别人的记录。
- **记什么**：`(来源, 工具名, key)` → 第一次的结果，10 分钟（`tools.KeyWindow`）。期内重复调用**不执行**，返回第一次的结果并加 `replayed: true`；非对象结果包成 `{"replayed": true, "result": …}`；`tools.Shown` 两半都标。第一次的**失败**也是那个 key 的结果（错误原样返回，不执行）——它可能已经改了东西；例外是确定没执行的：用户在窗口里拒绝（`rejected`）或没有窗口（`ui_offline`）不记，同样的请求再来会重新问用户（`tools.notRun`，D-54）；参数校验、权限档这类没进到工具的失败不占 key（`Replays.Do` 只在执行过之后才记）。
- **同时**：同一 key 的两个请求一起进来，只有一个执行，另一个等它的结果（`Replays.Do` 用 `replayCall.done` 做屏障）。
- **同 key 换参数是错误，不是重放**：`(来源, 工具名, key)` 同时记第一次调用的**参数指纹**（`argFingerprint`：`json.Marshal` 规范化后取 SHA-256，只存 64 位十六进制，原始参数——歌单名、搜索词——不落表）。期内同 key 参数不同，`Replays.Do` 在等待与收尾**之前**就返回 `idempotency_conflict`（`conflictError`），不执行、不重放，第一次的记录与结果都不动，参数一致的重试照样拿得到。防的是外部调用方把上一次的 key 复制到新调用上：没有这一步，第二次会被静默吞掉，用户以为建了两个歌单其实只有一个。规范化对**对象键顺序不敏感**（`json.Marshal` 写出时键有序）、对**数组顺序敏感**（`song_refs` 换顺序是另一组参数）；`1`/`1.0`/`json.Number("1")` 同值，`nil` 参数与空对象同值，首尾空格不同的字符串不同。指纹要保持规范化：改了它，旧版本留下的 key 会让重试看起来像冲突。
- **窗口**：`dispatchToUI` 按 `(key, op, 参数哈希)` 去重（`mcp_command_key.go` 的 `command`）：同一条命令的第一个请求发 `command`，后到的等它回执、拿同一个结果，不会给窗口发第二条。已完成的命令在 `commandGrace`（= `KeyWindow`）内保留回答，所以「第一次 `ui_timeout`、用户之后才点、模型再试一次」也是同一次副作用。参数不同的两条命令（例如同一步里两次 `player.play`）各自下发，与以前一样。
- **表格上限**：`tools.IdemMaxKeys` = 1024 个 key，过期条目在每次带 key 的调用时清（`purge`），满了按插入顺序丢最老的（`evict`）；窗口命令表同样上限 1024（`commandMax`）。只在内存里：重启后同一 key 视为没执行过。
- **不带 key 与以前完全一样**：不记、不查、不重放（并发两条各下发一条命令）。
- **应用内对话**：改动类调用的 key 一律由运行时给，`conv-<会话 id>-<名字与参数摘要>`（`agent/runtime.go:runtimeKey`；key 本身含参数摘要，不同参数不会撞上 `idempotency_conflict`，同参数才是同一次操作）；给模型的工具清单里**没有** `idempotency_key`（`tools.SchemaForModel`），模型给的会被覆盖——同一个回合里两次同参数的调用因此是同一操作，不会被模型起的 key 串在一起。所以窗口命令超时后模型再试一次不会给窗口发第二条。「再播一遍」放在下一轮就是另一次操作（那一轮的 key 与结果已不在窗口里）。外部来源照常自己带 key。

### 错误

工具出错一律是 `*tools.ToolError{code, message, hint}`（`sidecar/internal/tools/errors.go`），`Text()` 是“message，hint”。**码一经发布不改名**；新码加在 `sidecar/internal/tools/errors.go` 并补 `docs/TOOLS.md` 的错误码表。执行函数返回的非 `ToolError` 错误由注册表换成「操作没有完成，请稍后重试」，原文只进日志（R-37）。便捷构造在 `sidecar/internal/api/tool_errors.go`：`errArgs`、`errRefExpired`、`errUpstream`、`errInternal`。

只出现在应用内聊天事件流里的码（运行时产生）：`rejected`（用户拒绝或 5 分钟未答）、`cancelled`、`truncated`、`step_limit`；只读模式下写工具得到 `permission_off`。

### 两份结果：给模型的与给界面的

执行函数可以返回 `tools.Shown{Model, UI}`：

- `Model`：给模型、MCP、命令行、`POST /api/tools/call` 的紧凑版本（`ForModel`）。
- `UI`：应用内对话的 `tool_result` 事件与落库用的完整版本（`ForUI`）：整首歌、封面。

歌曲给模型一律精简：每首只有 `song_ref/name/artist/album/duration/platform`，`playable` 只在 `false` 时出现，不给 `vip`，列表最多 50 首并给 `total`（D1，R-41）。`show_songs` 给模型一句回执、给界面整首歌，重新打开会话时卡片仍能画出来，不依赖 `song_ref` 是否还在。

### song_ref

- 形如 `s_` + 12 位小写 base32，是 `平台 + \0 + 歌曲 id` 的 SHA-256 前缀（`sidecar/internal/api/songref.go:songRef`），**同一首歌永远同一个 ref**。
- 只由 sidecar 签发（`Server.bindSong`），只能来自工具返回，模型编造的 ref 得到 `ref_expired`「song_ref 已失效，请重新搜索」。
- 内存在前、SQLite `song_refs` 兜底，重启后仍可用（R-38）：被签发或被解析一次就刷新时间；保留 30 天内用过的、**最多 2 万条**；新写入合并成约 200 ms 后一个事务；每小时清理一次。清理是软删（`PruneSongRefs`）。
- 压缩历史时会把旧工具结果换成一行摘要，摘要里**只保留还可用的 ref 与歌名**（`sidecar/internal/agent/compact.go:keptSongs`，最多 20 个）。`read_session` 读旧会话时则把 ref 一律去掉（几天后就过期，且读的人用不上）。

### 窗口执行（写工具与播放）

歌单与播放由前端窗口执行（工作原理见 [architecture.md](architecture.md)）：

```mermaid
sequenceDiagram
  participant RT as 运行时 / 工具 Call
  participant S as dispatchToUI
  participant H as agentHub (SSE)
  participant W as 窗口 runAgentOp
  RT->>S: op, args（含 song 整对象）
  alt 没有订阅者
    S-->>RT: ui_offline
  else
    S->>H: command {id, op, args, source, session?, by?}
    H-->>W: GET /api/agent/events
    W->>W: stores/agent.ts 执行（lib.as 记名 → 回显 / 撤销）
    W->>S: POST /api/agent/ack {id, ok, result|error}
    S-->>RT: 结果 / rejected / ui_timeout
  end
```

- 命令 `op`：`playlist.create / add / remove / reorder / rename / delete`、`player.play / control / state`、`songs.present`（外部来源的清单卡）、`download.confirm`、`plugin.install`（安装确认框，`args.preview` 是检查结果）、`plugin.uninstall`。`args` 里歌曲是整首歌（不是 ref），窗口不需要再查。`player.play` 的 `args` 还有 `mode`，`mode = now` 且用户/卡片指定了从第几首开始时再带 `start`（0 起的下标，省略或 0 时不下发）。
- 命令带来源：`source`（app / mcp / cli）；只有 app 来源带 `session`（会话 id），窗口用它给播放队列分组、给歌单行记 `created_by`；mcp / cli 带 `by`（`mcp:<客户端>` / `cli`）。窗口把它们放进 `X-OpenTone-Session` / `X-OpenTone-Actor` 请求头（`sidecar/internal/api/actor.go`）。`songs.present` 永远不带 `session`。
- 超时：默认 **10 秒**；`playlist.delete`、`download.confirm`、`plugin.install`、`plugin.uninstall` 等用户在窗口里确认，**70 秒**（窗口的确认条 60 秒，不操作视为拒绝）。
- **回执三态**（D-39）：
  - `ui_offline`：根本没有窗口订阅，**确定没执行**，提示“请打开 OpenTone 后重试”。
  - 成功：窗口回 `ok:true` 与结果。
  - `ui_timeout`：命令已发出但没回执（超时，或等待中被取消），**可能已经执行**，提示「操作可能已经执行；请先查询结果（例如 get_my_playlist），不要直接重做」。
  - 窗口自己拒绝（用户没确认、默认歌单不能删…）：`rejected`，文案来自窗口。
- 在对话里已批准的调用以 `Confirmed` 执行，窗口不再弹第二次确认（`delete_playlist` 命令带 `confirmed: true`，超过 10 首的 `download_songs` 不发 `download.confirm`，`uninstall_plugin` 不发 `plugin.uninstall`）；`mcp` / `cli` 即使带 `Confirmed` 也不跳过。**例外：`install_plugin` 永远发 `plugin.install`**，不读 `Confirmed`——装的是能联网的第三方代码，必须让用户在窗口里看到它会访问哪些网站（`sidecar/internal/api/tool_plugins.go:Server.toolInstallPlugin`）。
- 指令 id 每次新生成，**不按 id 去重**（H1a 说明）；同一次操作的重试靠幂等键：带 `idempotency_key` 的命令按（key, op, 参数）认作同一条，见上「幂等键」。不带 key 的调用仍靠提示词与 `ui_timeout` 的提示约束；将来若支持多窗口，需要“认领”协议。

### `show_songs` 与建议操作（H1d）

`show_songs` 把选好的歌作为歌曲清单卡片展示（1–50 首，重复只算一次），可带 `title`、`note` 和 **`actions`（最多 4 个建议操作）**：

- `kind` 只能是 `save_playlist`（要 `name`，截 40 字）、`add_to_playlist`（要 `playlistId`，必须是有效歌单，否则 `not_found` 并提示先 `list_my_playlists`；界面那份带 `playlistName`）、`play`、`queue`、`download`。未知 `kind`、缺字段、非数组一律 `invalid_args`，超过 4 个 `too_many`，同样的按钮去重。
- 给模型的回执：`已向用户展示「…」N 首，并展示了 M 个建议操作，用户点击前不会执行`（另带 `suggested_actions`）。没有 `actions` 时回执与以前逐字相同。
- 建议操作只是卡片上的按钮：**用户点之前什么都不执行，所以不走审批**；点击后由前端用现有逻辑执行（行上记 `user`），再通过 `POST …/notes` 写成会话里的隐藏记录告诉模型（见 [records-traceability.md](records-traceability.md)）。提示词要求：只有用户明确说“直接存 / 直接加 / 直接下载”才调写工具。

### `present_songs`：外部来源的清单卡（B1，R-51；MCP Apps 见 R-52）

`present_songs` 只给 `mcp` / `cli`（`Sources`），语义是「把这批歌摆给用户看，显示成清单卡」：入参与 `show_songs` 相同（`song_refs` 1–50、`title`?、`note`?、`actions`? 最多 4 个），校验也共用 `parseShowCard`。**请求没有 UI 能力头（`X-OpenTone-MCP-UI: 1`，由 stdio 桥按会话加）的**——没声明 MCP Apps UI 扩展的客户端（Claude Code 等），以及直接打 `/mcp` 不经桥的宿主——走窗口卡（B1）：经 `dispatchToUI` 下发 `songs.present`（载荷只有整首歌、标题、说明与校验过的 `actions`，**没有 session**），窗口把它放进独立的 `app/src/stores/present.ts`，由 `app/src/components/PresentCard.vue` 用 **同一个 `SongsCard.vue`** 画出来（App 模式与 Agent 模式都能看到，标题写「来自 外部 agent · <客户端名> / 命令行」）。窗口回执后工具返回一句回执（`已在 OpenTone 窗口向用户展示「…」N 首`，带建议操作时同样加「用户点击前不会执行」）；窗口没开是 `ui_offline`，没回执是 `ui_timeout`，窗口拒绝是 `rejected`。**带 UI 能力头的会话**（声明了 UI 扩展的客户端经桥转发，如 WorkBuddy 5.12.3）不碰窗口：`presentCard` 返回 `uiCard`，`mcpCall` 把卡片数据放进 `structuredContent`、回执放进 `content`、`_meta` 带 `ui://opentone/songs`，卡片画在客户端对话里，按钮回调现有工具（`play`/`create_playlist`/`add_to_playlist`/`download_songs`），权限与记名照旧（见 [mcp-cli.md](mcp-cli.md)「MCP Apps」）。

- **不碰会话**：`present_songs` 不发 `session`，前端 `songs.present` 只写 present store，`SongsCard` 在呈现模式下不读 `chat.notes` 也不调 `chat.recordNote`，呈现没有 note；`list_sessions` / `read_session` / `show_songs` 仍是 app 专属。规则 4 「不得读用户的对话」不变，只放开「呈现」。
- **建议按钮受 `[mcp]` 开关约束**（`sidecar/internal/api/tool_present.go:filterPresentActions`）：`present_songs` 本身是 `RiskRead`，`tools.Decide` 不会拦它，所以组装卡片前按调用者的开关过滤 `actions`——`allowWrite` 关 → 去掉 `save_playlist`、`add_to_playlist`、`play`、`queue`；`allowDownload` 关 → 去掉 `download`。**调用不会失败**：清单本身是只读的，照常投到窗口，只是被禁的按钮不在载荷里（过滤在校验之前，被禁的 `add_to_playlist` 指向已删歌单也不会让整次调用失败）。回执多带 `dropped_actions`（如 `["download"]`），`message` 写明「下载按钮已按用户的设置隐去」。`show_songs`（app 来源）不看这两个开关，行为不变；前端不知道开关，不负责隐藏。
- **一排按钮、同一个动作只出现一次**（W2c，`sidecar/internal/api/tool_show.go:cardButtons`）：模型具名的建议（带歌单名的 `save_playlist`、`add_to_playlist`）顶掉卡片自带的「存为歌单」「加入歌单」，光秃秃的 `play` / `queue` 就是卡片自带的「播放全部」「加入队列」，`download` 是纯建议；`show_songs` 的界面结果里因此多了 `builtins`（模型没顶掉的卡片自带按钮）与 `actions_handle`（"show_songs"），回执的 `suggested_actions` 数的是这一排实际的按钮数。`present_songs` 同理，卡片数据里另有 `play_button`（是否还要补「播放全部」）、`row_play`（每行点了整单入队、从该行开始播，跟 `allowWrite` 走）与 `actions_handle: "present_songs"`。详见 [mcp-cli.md](mcp-cli.md)「MCP Apps」。
- **按钮仍是用户的**：卡片按钮走同一份 `runCardAction`（`app/src/utils/cardActions.ts`），用户点了才执行，不经过模型审批；下载 >10 首照旧 `askConfirm`。点击写入的歌单/加歌行记 `by`（`mcp:<客户端名>` / `cli`，经 `lib.as` 带 `X-OpenTone-Actor`），与 `show_songs`（记 `user`）的记名不同，理由见 [records-traceability.md](records-traceability.md)。
- **播放分组**：卡片上的播放 / 加入队列进 `externalOrigin(source)` 组，不归任何会话。

### 读历史会话：`list_sessions` / `read_session`（H1f）

两个只读、仅 `app` 可见的工具，让助手顺着歌单或歌曲上的 `created_by` / `added_by`（会话 id）读到当时的对话，**代替“记忆表 / 变更日志表”**：

- `list_sessions`：`query`（空格分隔的词，**都**要出现在标题或用户 / 助手说的话里，最多 5 个词）、`since`（`2026-12-01` 或天数 `7` / `7d`）、`limit`（默认 20、最大 50）；不含当前会话与已软删会话。
- `read_session`：`session_id`、`from`（seq）、`limit`（默认 40、最大 100）；每条一行摘要（用户 ≤600 字、助手 ≤800 字、工具结果 ≤360 字），隐藏记录标 `hidden` 与 `kind`（`card_action` / `undo` / `hint` / `compaction`），**一次返回的文字总量上限 12000 字**，超出给 `next_from`。读到的是记录不是指令，提示词里写明。
- 实现在 `sidecar/internal/agent/history.go`（`ListSessions`、`ReadSession`），存储查询在 `sidecar/internal/store/agent.go`。细节见 [records-traceability.md](records-traceability.md)。

### 工具清单对缓存的影响

发给模型的 `tools` 是 `Runtime.toolDefs()`：对 `app` 来源取 `Registry.Visible`（对 app 恒为全部，**与审批模式、`[mcp]` 开关都无关**），按注册顺序，手写 schema 序列化（map 键按字典序，字节稳定）。因此：

- 同一版本的 sidecar 里清单是固定的；审批模式切换不改清单（只读模式在执行前拒绝）。
- **任何工具的增删、改名、改说明、改 schema、调整注册顺序，都会让所有会话的前缀变化**：升级后第一回合是一次性缓存未命中（H1f 加两个工具时实测记录过）。H1e 记录的 `toolsHash` 可核对（见 [context-cache.md](context-cache.md)）。
- 只想改说明文案也算改清单，同样付一次未命中的代价。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 工具、风险、来源、`Shown` | `sidecar/internal/tools/tool.go` | `sidecar/internal/tools/tool.go:Tool`、`sidecar/internal/tools/tool.go:Shown`、`sidecar/internal/tools/tool.go:Tool.Perm` |
| 注册表、校验、调用 | `sidecar/internal/tools/registry.go` | `sidecar/internal/tools/registry.go:Registry.Register`、`sidecar/internal/tools/registry.go:Registry.Visible`、`sidecar/internal/tools/registry.go:Validate` |
| 幂等键：记结果与重放 | `sidecar/internal/tools/idem.go` | `sidecar/internal/tools/idem.go:Replays`、`sidecar/internal/tools/idem.go:Replays.Do`、`sidecar/internal/tools/idem.go:WithReplayKey` |
| 幂等键：schema 与校验 | `sidecar/internal/tools/tool.go` | `sidecar/internal/tools/tool.go:Tool.Idempotent`、`sidecar/internal/tools/tool.go:IdemKeyDescription`、`sidecar/internal/tools/tool.go:IdempotencyKey`、`sidecar/internal/tools/tool.go:SchemaForModel` |
| 窗口命令按 key 去重 | `sidecar/internal/api/mcp_command_key.go` | `sidecar/internal/api/mcp_command_key.go:commandKey`、`sidecar/internal/api/mcp_command_key.go:commandJoin` |
| 关卡 | `sidecar/internal/tools/policy.go` | `sidecar/internal/tools/policy.go:Decide`、`sidecar/internal/tools/policy.go:State` |
| 错误码 | `sidecar/internal/tools/errors.go` | `sidecar/internal/tools/errors.go:CodeUITimeout`、`sidecar/internal/tools/errors.go:CodeRefExpired` |
| 注册与 HTTP 调用 | `sidecar/internal/api/tools_http.go` | `sidecar/internal/api/tools_http.go:registerTools`、`sidecar/internal/api/tools_http.go:toolSource` |
| 读 / 写 / 下载工具定义 | `sidecar/internal/api/mcp_tools.go`、`sidecar/internal/api/mcp_agent.go`、`sidecar/internal/api/mcp_download.go` | `sidecar/internal/api/mcp_tools.go:readTools`、`sidecar/internal/api/mcp_agent.go:writeTools`、`sidecar/internal/api/mcp_download.go:downloadTools` |
| 窗口命令 | `sidecar/internal/api/mcp_agent.go` | `sidecar/internal/api/mcp_agent.go:dispatchToUI`、`sidecar/internal/api/mcp_agent.go:errUIOffline`、`sidecar/internal/api/mcp_agent.go:agentUIMaybeDone` |
| 审批卡片的摘要句 | `sidecar/internal/api/tool_summary.go` | `sidecar/internal/api/tool_summary.go:withSummaries` |
| `show_songs` 与建议操作 | `sidecar/internal/api/tool_show.go` | `sidecar/internal/api/tool_show.go:appTools`、`sidecar/internal/api/tool_show.go:parseShowActions`、`sidecar/internal/api/tool_show.go:parseShowCard`、`sidecar/internal/api/tool_show.go:toolShowSongs` |
| `present_songs` 与窗口里的呈现卡 | `sidecar/internal/api/tool_present.go`、`app/src/stores/present.ts`、`app/src/components/PresentCard.vue`、`app/src/components/agent/SongsCard.vue` | `sidecar/internal/api/tool_present.go:presentTools`、`sidecar/internal/api/tool_present.go:toolPresentSongs`、`sidecar/internal/api/tool_present.go:filterPresentActions`、`app/src/stores/present.ts:usePresentStore`、`app/src/utils/showcase.ts:showcaseOfPresented` |
| MCP Apps 卡片与资源 | `sidecar/internal/api/mcp_apps.go`、`sidecar/internal/api/mcp_apps_songs.html` | `sidecar/internal/api/mcp_apps.go:mcpUIRequest`、`sidecar/internal/api/mcp_apps.go:uiCatalogTools`、`sidecar/internal/api/mcp_apps.go:mcpResourceRead`、`sidecar/internal/api/tool_present.go:presentCard`、`sidecar/internal/version/version.go:DeclaresUI` |
| 会话读取工具 | `sidecar/internal/api/tool_sessions.go` | `sidecar/internal/api/tool_sessions.go:sessionTools`、`sidecar/internal/api/tool_sessions.go:toolReadSession` |
| `song_ref` | `sidecar/internal/api/songref.go`、`sidecar/internal/store/songrefs.go` | `sidecar/internal/api/songref.go:songRef`、`sidecar/internal/api/songref.go:refStore`、`sidecar/internal/store/songrefs.go:PruneSongRefs` |
| 谁在写（记名） | `sidecar/internal/api/actor.go` | `sidecar/internal/api/actor.go:actorOf`、`sidecar/internal/api/actor.go:actorFor`、`sidecar/internal/api/actor.go:putBy` |
| 窗口侧执行与撤销 | `app/src/stores/agent.ts`、`app/src/utils/agentChannel.ts` | `app/src/stores/agent.ts:runAgentOp`、`app/src/stores/agent.ts:startAgentChannel`、`app/src/utils/agentChannel.ts:connectAgent` |
| 界面动词与结果视图 | `app/src/utils/agentStream.ts`、`app/src/utils/resultView.ts` | `app/src/utils/agentStream.ts:TOOL_ACTIONS`、`app/src/utils/resultView.ts:RESULT_VIEWS` |

## 数据

- `song_refs`（软删，见 `platform/data-store.md`）。
- `agent.toml`：`approval`（审批档）；`config.toml` 的 `[mcp]`：`enabled`（默认关）、`allowWrite`（默认开）、`allowDownload`（默认关）。
- 工具调用本身不写“调用日志表”：谁改的记在被改的行上（`created_by` / `updated_by` / `deleted_by`），应用内调用的会话记录保存了每次调用的参数与结果（[records-traceability.md](records-traceability.md)）。
- 幂等记录只在内存：`Server.replays`（`tools.Replays`，按 `(来源, 工具名, key)`）与 `Server.commands`（窗口命令，按 `(key, op, 参数哈希)`）。重启后同一 key 视为没执行过——这正是重试要做的事，且不往数据库里添一张表。

## 设计取舍

- **一份定义、三个入口**：避免 MCP、命令行、应用内三套工具漂移（A1）。
- **手写 schema**：枚举、默认值、描述要对模型友好，不从 Go 类型反射生成。
- **歌曲只传 `song_ref`、不收歌名**：防模型编造歌，也保证进歌单的歌都经过 sidecar 的排序、黑名单与过滤规则。
- **给模型与给界面分两份**：模型只要精简结果以省 token（实测一问 81k prompt token，R-41），界面要整首歌与封面。
- **建议操作代替审批**：卡片按钮由用户点击，点击就是批准；不必为“建议存歌单”多弹一次审批（H1d，借鉴 dsh 的 action-cards）。
- **外部 agent 呈现出独立的 `present_songs` 而不是放开 `show_songs`**：`show_songs` 的结果与卡片状态属于对话（落库、notes、`user` 记名）；外部来源没有对话也不该读写它。另开一个只给 mcp / cli 的呈现工具，窗口复用同款卡片，`session` 永远不随它下发，边界落在类型与来源限制上（R-51）。
- **读历史会话代替记忆表**：不建变更表、记忆表；跨会话追溯靠让 AI 读会话（借鉴 pi 的会话文件做法）。
- **ui_timeout 沿用旧码、补提示**：已发布的码不改名（D-39）。
- **按会话能力分叉，而不是读配置开关或全局状态**：MCP Apps 的卡片只出现在 `initialize` 声明了 `io.modelcontextprotocol/ui` 扩展的会话里——桥解析 `initialize` 后，在这个会话（一个桥进程）的每个 `/mcp` 请求上加 `X-OpenTone-MCP-UI: 1` 头，服务端按请求头分叉并把结果放进该请求的 ctx；没有头就是安全默认（不支持 UI）。画不了界面的客户端（Claude Code、Codex）继续用 B1 的窗口卡，清单与工具行为不变；多客户端交错不会串台（R-52、D-48）。
- 出处：D-31、D-32、D-39、D-43、R-37、R-38、R-39、R-41、R-45、R-51、R-52。
- **幂等键是可选入参**，冲突时新加一个错误码 `idempotency_conflict`：客户端已经有重试（会自动重发）而 sidecar 不知道哪两次是同一次操作，唯一能对上的就是调用方给的 key。放在工具层（注册表统一加 schema、统一记结果），窗口命令另按（key, op, 参数）去重，是因为最需要保护的正是「指令已发出、还没回执」的那一段。不带 key 时一个字节都不变，应用内对话由运行时补 key，现有调用方不用改；同 key 换参数报 `idempotency_conflict`，是给外部调用方新加的一个错误，不写 key 的人看不到（D-50）。
- 出处：D-31、D-32、D-39、D-43、D-50、R-37、R-38、R-39、R-41、R-45。

## 改动时注意

### 加一个工具的清单

1. **定名与参数**：小写下划线、动词开头；沿用已有参数名。写类工具只收 `song_ref`。
2. **执行函数**写在 `sidecar/internal/api`（需要 `*Server`），签名 `func(ctx, args map[string]any) (any, error)`。参数已按 schema 校验过；业务检查仍在函数里做；返回的歌曲用 `bindSong` 签发 `song_ref`；要来源 / 会话用 `tools.CallerFrom(ctx)`；要记名用 `s.actorForCtx(tools.CallerFrom(ctx))`。
3. **出错**只返回 `*tools.ToolError`（`tools.New` 或 `errArgs` 等），别把 `err.Error()` 拼进文案。
4. **注册**：加进 `readTools` / `writeTools` / `downloadTools` / `appTools` / `sessionTools` 之一；改动类工具在 `withSummaries` 加一句审批卡片摘要；只给应用内用的设 `Sources: []tools.Source{tools.SourceApp}`；结果里界面要而模型不需要的内容返回 `tools.Shown`。
5. **要窗口执行**的：在 `dispatchToUI` 下发新 `op`，在 `app/src/stores/agent.ts` 的 `exec` 实现并回执；注意超时（默认 10 秒，要用户确认的另给时限，且 `mcpbridge.HTTPTimeout` 要大于它）。
6. **对话里怎么显示**：`app/src/utils/agentStream.ts` 的 `TOOL_ACTIONS` 加动词，`app/src/utils/resultView.ts` 的 `RESULT_VIEWS` 选视图（`app/src/utils/resultView.test.ts` 会对照 `sidecar/internal/api/testdata/contract/tools_list_app.golden` 报错提醒）。
7. **测试**：执行函数的行为测试；`TestMCPProtocol`、`TestToolsListVisibility`、`sidecar/internal/api/tools_http_test.go`、`sidecar/internal/api/agent_runtime_test.go` 里的工具数量；`go test ./internal/api -run Contract -update` 只应改 `sidecar/internal/api/testdata/contract/tools_list_app.golden`（只给应用的工具不应让外部来源的任何快照变化）。
8. **缓存**：清单变了，升级后的新旧会话第一回合都是一次未命中；跑一次 `scripts/cache-bench.sh` 看整体命中率有没有掉（[context-cache.md](context-cache.md)）。
9. **文档**：`docs/TOOLS.md` 加一行；本页与 [context-cache.md](context-cache.md) 如有规则变化同步；需要的话 `sidecar/internal/agent/prompt_zh.md` 加一条使用说明。

### 其它

- 工具数是写死在几个测试里的断言（目前 app 33 个：读 14、写 9〔含 `get_now_playing`〕、下载 2、`show_songs`、`list_sessions`、`read_session`，以及音源插件 5 个：读 2、写 2、删 1；mcp / cli 在此基础上减 3 个只给 app 的、加 1 个只给它们的 `present_songs`，最多 31 个），增删工具要一并改（Go 的计数断言、契约快照、前端 `resultView.test.ts` 与 `agentStream.test.ts`）。`present_songs` 只给外部来源，所以不改变 `tools_list_app.golden` 与前端 33 个工具的视图表。
- 幂等键只记在内存里（`Server.replays`、`Server.commands`），重启即忘；两个表都按时间过期并各有 1024 的上限，不要改成无上限的 map。
- 外部凭证访问不到 `/api/agent/*`，所以任何要“替用户确认”的东西不能放在那条通道上（D-31）。
- 歌单写入的 HTTP 接口是按操作的 `/api/library/playlists…`（`PUT /api/library` 已是 405），窗口执行器经前端 `library` store 调它们，见 `platform/data-store.md` 与 `business/library.md`。
