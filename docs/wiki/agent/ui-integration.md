---
title: 界面集成：事件协议与对话界面
summary: ndjson 事件类型全表与字段、断线重放、前端 reducer 怎么折成条目与块、步骤折叠与页脚（用量、重试过 N 次）、歌曲卡片与建议操作、待发送条与「继续」、音乐区回显与按操作撤销、Agent 与 App 两种模式。
code:
  - sidecar/internal/agent/events.go
  - sidecar/internal/api/agent_http.go
  - app/src/utils/agentStream.ts
  - app/src/utils/toolSteps.ts
  - app/src/utils/resultView.ts
  - app/src/utils/cardActions.ts
  - app/src/utils/showcase.ts
  - app/src/utils/composer.ts
  - app/src/utils/echo.ts
  - app/src/stores/chat.ts
  - app/src/stores/agent.ts
  - app/src/stores/workspace.ts
  - app/src/stores/present.ts
  - app/src/stores/ui.ts
  - app/src/components/agent/AgentMode.vue
  - app/src/components/agent/ChatThread.vue
  - app/src/components/agent/Composer.vue
  - app/src/components/agent/SongsCard.vue
  - app/src/components/PresentCard.vue
  - app/src/components/agent/ApprovalCard.vue
  - app/src/components/agent/Workspace.vue
related: [agent/architecture.md, agent/turn-lifecycle.md, agent/tools.md, agent/records-traceability.md, agent/context-cache.md, business/library.md, business/queue.md, platform/api-conventions.md]
updated: 2026-12-16
---

# 界面集成：事件协议与对话界面

## 是什么 / 用户看到什么

**Agent 模式**是整窗对话 + 右侧“音乐区”：左边是会话标签、对话流（用户气泡、助手文字、可展开的工具步骤、歌曲清单卡片、审批卡片）、输入框；右边音乐区回显 agent 的改动并提供**撤销**。**App 模式**是传统侧栏页面，同样的写命令在那里表现为 toast（带“查看 / 撤销”）。两种模式用同一套 store 与同一条窗口命令通道，侧栏底部的开关切换，默认 App 模式，选择记在 `ui_mode`；没有 `ui_mode` 且用户从没选过、又通过首次启动引导或导入配好了模型时，自动进入 Agent 并写入 `ui_mode`（O1d R9）。

前端只管交互状态与展示；“哪个调用要审批”“排队的话什么时候交给模型”“步数”都由 sidecar 决定，前端只把事件画出来。

## 规则

1. **事件流是 ndjson**（`Content-Type: application/x-ndjson`，`Cache-Control: no-store`，一行一个 JSON）。`POST …/messages` 的响应就是这个流；终止事件（`done` 或 `error`）之后流结束。
2. **关掉窗口不取消回合**。重新进入时：`GET /api/agent/sessions/{id}` 看 `running`，再 `GET …/events` **从该回合第一个事件开始重放**并跟随（`streamTurn` 每次从下标 0 起）；回合已结束（不在运行集合里）则 404 `no_turn`，前端改读已存的会话。
3. **前端不认识的事件类型忽略**；新增字段向后兼容（都是 `omitempty`）。
4. **工具结果以 call id 配对**，不依赖相邻顺序（并行读段的 `tool_result` 乱序完成，N5）。
5. **卡片的状态以会话记录为准**：「已存为歌单」「已加入下载」读 `notes`（隐藏记录），刷新、换设备打开同一份数据库都一致；不再存浏览器本地。
6. **撤销只反做这一次操作**（D-37），不整份还原歌单；撤销成功后写一条 `undo` 笔记告诉对话。
7. 样式只用令牌，暖白 / 墨黑两套主题、手机宽度（640px 单一断点）都要可用。

## 事件协议

`sidecar/internal/agent/events.go:Event`，只有该类型的字段会出现：

| `type` | 字段 | 含义 |
|---|---|---|
| `text` | `delta` | 助手文字增量 |
| `tool_call` | `id`、`name`、`arguments` | 模型发起了一个调用（一段开始时依次发出该段全部调用） |
| `approval` | `id`、`name`、`arguments`、`risk`、`summary` | 这个调用在等用户批准；`summary` 是审批卡片的中文摘要 |
| `tool_result` | `id`、`ok`、`result`（**给界面那份**）、`error{code,message,hint}`、`durationMs` | 调用结束；不带 `name`，靠 `id` 对应 `tool_call` |
| `compaction` | — | 刚压缩了更早的对话，界面在此处插分隔条 |
| `retry` | `code`、`attempt`（从 1 起）、`delayMs`、`message` | 模型请求瞬时失败，将自动重试；`message` 如「模型服务出错，2 秒后自动重试（1/2）」 |
| `user` | `text` | 回合中用户插话的那段话已交给模型（待发送条变成用户气泡） |
| `done` | `usage`（本回合合计）、`notice`、`reason`、`next`、`text` | 回合正常结束；`notice` 是非致命问题（压缩未完成、回复被截断…）；`next` + `text` 表示待处理输入已开了下一回合 |
| `error` | `code`、`message`、`hint`、`reason`、`text`、`next` | 回合出错或被停止；`reason: cancelled` 且有 `text`（无 `next`）= 等待中的输入退回输入框 |

`reason` 取值与含义见 [turn-lifecycle.md](turn-lifecycle.md)；错误码来自 `tools`、`agent` 与 `provider`（如 `model_not_configured`、`model_quota`、`model_rate_limited`、`internal`、`cancelled`）。

### HTTP 面

| 接口 | 作用 |
|---|---|
| `POST /api/agent/sessions` / `GET` / `GET …/{id}` / `PUT·PATCH …/{id}` / `DELETE …/{id}` | 新建、列表、详情、重命名、删除（软删） |
| `GET …/{id}` | `{…会话, running, pending[], queued?, messages[], notes[]?, usage?, contextWindow, lastPromptTokens?}`；`pending` 是等待审批的 `approval` 事件，`queued` 是在等的插话 |
| `POST …/{id}/messages {text}` | 回合空闲：200 + ndjson 流；回合在跑：**202** `{ok, queued, text}` |
| `DELETE …/{id}/pending` | 撤回待发送；`{ok, text}`；无回合 404 `no_turn` |
| `GET …/{id}/events` | 重放并跟随当前回合 |
| `POST …/{id}/cancel`、`POST …/{id}/approvals/{callId} {allow}` | 停止回合、回答审批 |
| `POST …/{id}/notes {kind, text, ref?, data?}` | 记录界面动作（卡片点击、撤销），不开回合 |
| `GET·POST …/{id}/export` | 导出会话 |
| `POST /api/tools/songs {song_refs}` | 把 `song_ref` 解析回整首歌（`null` = 已失效），供步骤卡片播放 / 加歌 |

## 前端怎么折

```mermaid
flowchart LR
  A["ndjson 字节流"] --> B["createLineParser<br/>按行切 JSON"]
  B --> C["createTurnReducer<br/>增量折成 ChatItem[]"]
  H["GET …/sessions/{id}<br/>messages"] --> M["messagesToItems"]
  M --> C
  C --> I["chat.items"]
  I --> K["buildBlocks<br/>块：用户 / 助手 / 步骤组 / 歌曲卡 / 页脚 / 停下提示"]
  K --> V["ChatThread.vue 渲染"]
```

- **`createTurnReducer`**（`app/src/utils/agentStream.ts`）：把事件增量折到已有条目上，没动到的条目保持对象身份（长对话只重绘变化的行）。条目种类：`user`（可带 `queued`）、`assistant`、`tool`（`phase`：running / approval / done）、`error`、`end`（回合的页脚数据：用量、`reason`、重试尝试）、`compaction`。
- **`messagesToItems`**：把已存消息折成同样的条目（刷新、打开旧会话走这条路）。带工具调用的一轮，它的用量挂在第一个步骤上，最后一轮的挂在回合 `end` 上——每个用量只在一处，会话合计不会重复计算。
- **`dropTurnTail`**：重新打开**运行中**的会话时，丢掉真正开回合的那条用户消息之后的内容（跳过 `queued` 的），其余由事件重放补齐，否则插话气泡会画两遍。
- **`buildBlocks`**（`app/src/utils/toolSteps.ts`）：连续的工具调用（中间没有文字）成一个**步骤组**；`show_songs` 单独成**歌曲卡片**、不算步骤；超出步数没执行的调用合并成一行灰字「已用满 8 轮，后面的 N 次调用没有执行」；每个回合结束出一个**页脚**；回合因 `limit` / `truncated` 停下时出 **`stopped`** 块；插话是回合中间的气泡，不另起回合（不出第二个页脚）。

### 步骤与页脚

- 步骤状态：`running` / `approval` / `ok` / `error` / `rejected` / `cancelled`（`stepStatus`）。步骤组默认折叠，**有未完成或等确认的步骤时自动展开**（`groupOpenByDefault`）；标题如「执行了 3 步」「等待确认 · 1/2 步」「执行了 5 步，1 步未完成」。每步一行：动词（`TOOL_ACTIONS`）+ 关键参数（`stepSummary`，如 `搜索歌曲 · 「晴天 周杰伦」`）+ 状态 + 耗时；展开看参数与结果，结果按 `RESULT_VIEWS` 选视图（歌曲列表、歌曲集合、下载、歌词、回执、键值摘要），**原始 JSON 只出现在「原始结果」折叠里**。
- 页脚：该回合步数与用量（`fmtUsage`），有失败重试时出一个原生 `<details>`「重试过 N 次」，展开每行「第 1 次：模型服务出错，等了 2.0 秒再试」；没有步骤、没有用量但有重试也出页脚。实时回合里 `retry` 事件被攒起来，`done` 时放进 `end`；刷新后由助手记录的 `ui.attempts` 恢复，两条路径显示一致。`retry` 事件另外弹一个 toast。
- 会话用量行（`app/src/components/agent/AgentMode.vue`）：「输入 N（缓存命中 x%）· 输出 M · 上下文 y%」，悬停显示“共 N 轮”；`y` 来自会话详情的 `lastPromptTokens / contextWindow`，每个回合结束后重新取。

### 歌曲卡片与建议操作

- `show_songs` 的结果画成 `app/src/components/agent/SongsCard.vue`：标题、说明、前 10 首（可展开）、标题栏里固定的「播放全部 / 加入队列 / 存为歌单」。若带 `actions`，标题栏下另起一行显示为主按钮并带「建议」小标，此时「播放全部」降为普通按钮（应用内这张卡保持这个样子）。列表行沿用 `SongList` 的手势：手机宽度点一下播、桌面双击播。
- 点击由 `runCardAction`（`app/src/utils/cardActions.ts`）执行，复用现有逻辑（`saveAsPlaylist`、`lib.addSong`、`playAll`、`appendToQueue`、`downloads.enqueue`），行记 `user`，**不碰审批**。下载多于 10 首先 `askConfirm`。
- 执行后返回 `{text, data}`，由 `chat.recordNote` 先在本地追加、再 `POST …/notes`（失败时 toast「没能把这一步告诉助手，它之后可能不知道」，但卡片状态保留）。
- 按钮的完成态读 `chat.notes`（`cardNote`、`savedPlaylistOf`）：「已存为歌单《X》」「已加入《通勤》」点开跳音乐区的该歌单，「已加入下载」禁用；播放 / 队列可重复点。歌单被删后「已存为歌单」自动恢复成「存为歌单」。
- 播放与队列带 `origin`（会话分组），歌曲按来源分组进播放队列（见 `business/queue.md`）。
- **外部来源的呈现卡（B1）**：`present_songs` 的 `songs.present` 命令把歌放进独立的 `app/src/stores/present.ts`，由 `app/src/components/PresentCard.vue` 用**同一个 `SongsCard`**（传 `present` 而不是 `step`）画在窗口右下角，App 与 Agent 两种模式都看得到，标题写「来自 外部 agent · <客户端名>」或「来自 命令行」，带关闭按钮。呈现模式不读 `chat.notes`、不调 `chat.recordNote`；按钮仍走 `runCardAction`，完成态存在组件本地，歌单行记 `by`（`mcp:<客户端名>` / `cli`），播放/队列进 `externalOrigin` 组。**按钮只有一排**：服务端（`cardButtons`）已经用模型具名的建议顶掉了卡片自带的「存为歌单」「加入歌单」，窗口只画 `actions`（模型给的，排在前、主按钮）+ `builtins`（卡片自带、模型没顶掉的），`play_button: false` 时不再补「播放全部」；载荷里没有 `builtins` 的老卡照旧画自己的三个。呈现卡自带的「存为歌单」用固定名「推荐歌曲」（`CARD_PLAYLIST_NAME`，载荷带 `actions_handle: "present_songs"` 时），不拿模型写的标题当歌单名。

### 输入框、待发送与「继续」

- 运行中也能回车发送：`chat.send` 在 `running` 时走 `queueInput`，`202` 后输入框上方出现「待发送：…（助手会在下一步看到）」和「撤回」。`user` 事件到达且文字相同时条消失、变成右侧气泡；撤回把文字放回输入框。若回合刚好结束、响应是 200 流，则当作新回合接上。
- 回合结束时仍有待发送：终止事件带 `next`，`readBody` 把 `text` 画成用户气泡并 `follow` 新回合（`hop` 序号保证条目 key 不重复）。
- **Esc 停止**（`app/src/utils/composer.ts:threadShortcut`，仅当前可见的对话页、无弹层时）；停止按钮同效。停止时若有待发送：`error` 带 `text` 且无 `next`，`chat.returnedText` 通知 `Composer` 把它追加到草稿并聚焦，**不发送**。
- `limit` / `truncated` 的 `stopped` 块只在**最后一块**（后面至多一个页脚）显示「继续」按钮，点击等于发一条可见的用户消息「继续」；刷新后仍在。
- 审批：`app/src/components/agent/ApprovalCard.vue` 列出将被影响的歌曲名，⌘↵ / Ctrl+↵ 允许（输入框里有草稿时不触发，D-35）。
- 断线：流中断但回合可能还在跑时，`running` 置假并显示「连接中断，点此重新载入」（`CODE_DISCONNECTED`），点击 `reload` 重新打开会话接上。发送没送达 sidecar 时，乐观气泡撤回、文字退回输入框（`unsent`）。

### 音乐区回显与撤销

- sidecar 下发写命令后，窗口 `runAgentOp` 用 `lib.as(来源, …)` 执行（行上记会话 id 或 `mcp:<客户端>` / `cli`），再 `report`：Agent 模式下交给 `workspace.echo`——按操作类型切到对应标签（正在播放 / 歌单 / 榜单 / 下载 / 待确认；用户 5 秒内刚操作过音乐区就只亮红点，不抢焦点），闪烁新增的行（新增项滚到可视区并高亮，`pickFocusKey`），顶部出一条带「撤销」的横幅（约 9 秒）；音乐区看不到时退回 toast。App 模式下是 toast，带「查看 / 撤销」。
- **撤销按操作反向**（D-37）：新建歌单 → 删它；加歌 → 按 key 删这几首（用户后来手动删掉的跳过）；移除 → 按原位置从小到大插回；重排 → 仍在歌单里的歌恢复原相对顺序；改名 → 当前名仍是新名才改回，否则提示「歌单已被修改，未撤销」；删除歌单 → 用**新 id** 插回原位置（旧行不复活，撤销两次第二次无效）。歌单已不存在提示「歌单已不存在」。撤销只针对最近一次。
- **撤销写进会话**（D-43）：`report` 把来源 app 且带会话 id 的改动的 `undo` 包一层，撤销**确实发生**才写 `undo` 笔记「用户撤销了：…」；MCP / 命令行 / 无会话 id 的、撤销没发生的不写。
- 歌单整体不再整表覆盖：前端每次变更排一个操作按序发给 `/api/library/playlists…`，连续加歌合并（见 `business/library.md`）。

### 会话列表与其它

- `app/src/components/agent/SessionsPane.vue`：会话列表、重命名、导出、删除（确认文案「删除「…」？删除后不能恢复」）；重载后 `restore()` 重新打开上次的会话（`ui.lastSession`）。
- `app/src/components/agent/ToolsPanel.vue`：按风险分组列出当前工具（含两个会话工具）；`app/src/components/agent/SetupGuide.vue`：模型服务设置与未配置时的引导。
- `app/src/stores/chat.ts:CHAT_ECHO`：下载、榜单工具的结果由对话页自己回显，歌单与播放工具由窗口执行器回显。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 事件类型与字段 | `sidecar/internal/agent/events.go` | `sidecar/internal/agent/events.go:Event`、`sidecar/internal/agent/events.go:Turn.Since` |
| ndjson 与重放、HTTP 路由 | `sidecar/internal/api/agent_http.go` | `sidecar/internal/api/agent_http.go:streamTurn`、`sidecar/internal/api/agent_http.go:handleAgentReplay` |
| 行解析、reducer、消息折叠 | `app/src/utils/agentStream.ts` | `app/src/utils/agentStream.ts:createLineParser`、`app/src/utils/agentStream.ts:createTurnReducer`、`app/src/utils/agentStream.ts:messagesToItems`、`app/src/utils/agentStream.ts:dropTurnTail` |
| 块、步骤状态、用量文案、重试文案 | `app/src/utils/toolSteps.ts` | `app/src/utils/toolSteps.ts:buildBlocks`、`app/src/utils/toolSteps.ts:stepSummary`、`app/src/utils/toolSteps.ts:fmtSessionUsageLine`、`app/src/utils/toolSteps.ts:fmtAttempt`、`app/src/utils/toolSteps.ts:continueBlockKey` |
| 结果视图 | `app/src/utils/resultView.ts` | `app/src/utils/resultView.ts:RESULT_VIEWS`、`app/src/utils/resultView.ts:resultView` |
| 卡片动作 | `app/src/utils/cardActions.ts`、`app/src/utils/showcase.ts` | `app/src/utils/cardActions.ts:runCardAction`、`app/src/utils/showcase.ts:showcaseOf` |
| 会话状态与流读取 | `app/src/stores/chat.ts` | `app/src/stores/chat.ts:readBody`、`app/src/stores/chat.ts:queueInput`、`app/src/stores/chat.ts:recordNote`、`app/src/stores/chat.ts:withdraw` |
| 窗口命令、撤销、记名 | `app/src/stores/agent.ts` | `app/src/stores/agent.ts:report`、`app/src/stores/agent.ts:writeBy`、`app/src/stores/agent.ts:changeSongs` |
| 音乐区回显 | `app/src/stores/workspace.ts`、`app/src/utils/echo.ts` | `app/src/stores/workspace.ts:echo`、`app/src/utils/echo.ts:decideEcho` |
| 模式 | `app/src/stores/ui.ts`、`app/src/components/ModeSwitch.vue` | `app/src/stores/ui.ts:useUiStore` |
| 输入与快捷键 | `app/src/utils/composer.ts`、`app/src/components/agent/Composer.vue` | `app/src/utils/composer.ts:threadShortcut`、`app/src/utils/composer.ts:appendReturned` |
| 组件 | `app/src/components/agent/` | 对话流（步骤、页脚、「继续」）`app/src/components/agent/ChatThread.vue`；输入框与待发送条 `app/src/components/agent/Composer.vue`；歌曲卡片 `app/src/components/agent/SongsCard.vue`；审批 `app/src/components/agent/ApprovalCard.vue`；音乐区 `app/src/components/agent/Workspace.vue`；会话列表 `app/src/components/agent/SessionsPane.vue`；步骤 `app/src/components/agent/ToolStep.vue`、`app/src/components/agent/StepGroup.vue`、`app/src/components/agent/ToolResult.vue` |

## 数据

- 界面布局状态存在 sidecar 的 kv：`ui_mode`、`agent_last_session`、`agent_workspace`（音乐区开合与宽度）。
- 对话与卡片状态在 `agent_messages`（见 [records-traceability.md](records-traceability.md)）。

## 设计取舍

- **事件流 + 可重放**，而不是 WebSocket 或轮询：回合独立于窗口，任何时候重新进入都能从第一个事件接上；代价是回合期间事件缓存在 sidecar 内存里（回合结束即释放）。
- **reducer 保持对象身份**：长对话（几十个步骤）不整表重绘。
- **步骤默认折叠、JSON 只在“原始结果”**：用户试用反馈“潦草、工具没暴露”，所以工具要可见、但不压过回答（R-40，C2）。
- **建议操作代替审批弹窗**、**卡片状态读会话记录**：见 [tools.md](tools.md) 与 R-45。
- **撤销按操作反向**而不是整份快照还原：整份还原会盖掉回显后用户的手动改动（D-37）。
- **Esc 停止不接续待发送**：停就是停（H1c）。

## 改动时注意

- 新增事件类型 / 字段：同时改 `sidecar/internal/agent/events.go`、`app/src/utils/agentStream.ts`（`AgentEvent`、reducer）、本页事件表；契约快照里没有运行中的回合，事件由 `sidecar/internal/api/h1c_test.go` 等断言。
- 新增工具：`TOOL_ACTIONS`、`RESULT_VIEWS`（`app/src/utils/resultView.test.ts` 对照 `sidecar/internal/api/testdata/contract/tools_list_app.golden`）。
- 新增前端自定义请求头：必须同步 sidecar CORS 放行表（`TestCORSAllowsEveryXHeaderMentionedInFrontendSource` 会扫描源码，D-42）。
- 改 `buildBlocks` 要跑 `app/src/utils/toolSteps.test.ts`（含 H1c 插话与「继续」、H1e 重试页脚）；项目 vitest 是 node 环境，组件样式要在浏览器里看，**Chromium 与 WebKit 各一次**，三套主题与 390px 宽度。
- 改撤销要保证“歌单已不存在 / 已被改过”时返回 `false`（否则会误写 `undo` 笔记）。
- 旧的 `showcaseSaved` / `/api/state/showcase_saved`（浏览器侧的“已存为歌单”状态）已删除，没有迁移；现行状态一律来自会话 `notes`（R-45）。
