---
title: 会话记录与可追溯
summary: agent_messages 里一条记录的结构（OpenAI 消息 + ui 部分各字段）、隐藏记录种类、模型与请求指纹、失败尝试、孤儿补齐、会话软删与导出，以及怎么从歌单上的 created_by 一路读回当时的对话。
code:
  - sidecar/internal/agent/record.go
  - sidecar/internal/agent/runtime.go
  - sidecar/internal/agent/orphans.go
  - sidecar/internal/agent/history.go
  - sidecar/internal/agent/compact.go
  - sidecar/internal/store/agent.go
  - sidecar/internal/store/softdelete.go
  - sidecar/internal/api/agent_http.go
  - sidecar/internal/api/actor.go
  - sidecar/internal/api/tool_sessions.go
  - app/src/utils/agentStream.ts
related: [agent/architecture.md, agent/turn-lifecycle.md, agent/tools.md, agent/context-cache.md, agent/ui-integration.md, platform/data-store.md, platform/logging-security.md, business/library.md, glossary.md]
updated: 2026-12-16
---

# 会话记录与可追溯

## 是什么 / 用户看到什么

每个对话是一个**会话**（`agent_sessions`），每条消息是一行**记录**（`agent_messages`）。记录是只追加的：已提交的记录不改写、不物理删除。用户能做的相关操作：重新打开会话、重命名、**导出**成 `.json`、删除（软删，“删除后不能恢复”）。

“可追溯”要回答的问题：这张歌单是哪次对话建的？这次回答是哪个模型、什么提示词与工具清单下产生的？用户在卡片上点过什么、撤销过什么？外部 agent 做过什么？答案分别记在：被改的数据行的 `*_by`、助手记录的 `ui.service / model / request`、隐藏的会话记录、`*_by = mcp:<客户端>`。**不建变更日志表**。

## 规则

1. **一条记录 = 一条 OpenAI 消息 + 一个 `ui` 部分**（`record`：内嵌 `provider.Message`，另有 `UI *recordUI`）。`ui` 部分永远不发给模型，只给界面与追溯用。
2. **`role` 有四种**：`user`、`assistant`、`tool`、`compaction`。压缩记录的载荷是 `compactionPayload`，不是消息。
3. **只追加**：`AppendAgentMessage` 在事务里取 `MAX(seq)+1`（软删的行也计入，所以 `(session_id, seq)` 永不重复）。回合、界面笔记、压缩都只往后写。
4. **隐藏记录不画成气泡**：`ui.hidden = true` 的记录在聊天消息列表里看不到，但会随历史发给模型（压缩记录除外，它是前缀）。
5. **会话与它的消息一起软删**（同一个 `deleted_at`，`deleted_by = user`），读取一律带 `deleted_at IS NULL`；软删的会话不恢复。删除前先取消正在跑的回合并停止接续。
6. **谁写的**（消息行的 `created_by`）：`role=user` 的记录一律记 `user`——用户输入、插话、界面笔记（卡片点击、撤销）都是，连运行时自己写的隐藏收尾提示也是（`AppendAgentMessage` 只看角色）；助手、工具、压缩记录记**会话 id**。
7. **不含密钥**：导出与记录里没有模型 Key；工具结果里也不含 token。

## 记录结构

`agent_messages.payload` 是 `record` 的 JSON：

```json
{
  "role": "assistant",
  "content": "…",
  "tool_calls": [ { "id": "call_…", "type": "function", "function": { "name": "…", "arguments": "{…}" } } ],
  "ui": { "usage": { }, "service": "s1a2b3c4", "model": "…", "request": { }, "attempts": [ ] }
}
```

`ui`（`recordUI`）字段，按出现在哪种记录上分：

| 字段 | 出现在 | 含义 |
|---|---|---|
| `usage` | assistant | **这一次请求**的用量（`prompt_tokens`、`completion_tokens`、`total_tokens`、`cached`、`cache_write`、`cacheReported`）；若该次请求没报用量但回合报过，终局记录里放回合合计 |
| `service`、`model` | assistant（**每条**，含被中断只存了一半的） | `agent.toml` 里服务的 id 与模型名；会话中途换服务后，各段历史能认出出自哪个模型 |
| `request` | assistant（回合里第一条真正落库的；其后只在发过 `tool_choice` 时带） | `RequestInfo`：`promptHash`、`toolsHash`（SHA-256 前 16 位十六进制，对的是**实际发出**的系统提示与 `json.Marshal(工具清单)`）、`toolChoice`（收尾最后一次是 `none`）、`contextWindow` |
| `attempts` | assistant | 这次请求前失败又重试的尝试 `[{code, delayMs}]`，不发给模型 |
| `reason` | assistant | 回合不是正常结束时：`limit` / `truncated` |
| `failed` | assistant | 把这条回复截短的模型错误（`provider.Error`） |
| `cancelled` | assistant、tool | 用户取消 |
| `name`、`arguments`、`ok`、`result`、`error`、`approval`、`durationMs` | tool | 工具名、参数、成败、**给界面的完整结果**、`ToolError`、审批结局（`none` / `approved` / `rejected` / `timeout`）、耗时（含审批等待） |
| `queued` | user | 回合中插话，被取走交给模型（H1c）；它没有开回合 |
| `hidden`、`kind`、`ref`、`data` | user（隐藏） | 见下 |

### 隐藏记录

| 来源 | `hidden` | `kind` | 写入者 | 内容 |
|---|---|---|---|---|
| 步数用尽的收尾提示 | 是 | （空；`read_session` 里标 `hint`） | 运行时 | 「（OpenTone 提示）本次回答的工具调用已到上限（…），本轮只能调用 show_songs …」 |
| 卡片点击 | 是 | `card_action` | 前端经 `POST …/notes` | 「用户在歌曲卡片上：存为歌单《夜跑》（12 首）」；`ref` = 该卡片 `show_songs` 步骤的 call id；`data` = 刷新后还原卡片状态所需（`action`、`playlistId`、`name`、`added`、`count`） |
| 撤销 | 是 | `undo` | 前端经 `POST …/notes` | 「用户撤销了：新建了歌单『夜跑』（3 首）」 |
| 压缩 | （`role=compaction`） | — | 运行时 | 替换后的前缀消息与 `upToSeq` |
| 插话 | 否 | — | 运行时 | 普通用户消息，`queued: true` |

- 笔记（`card_action` / `undo`）只能由 `Runtime.Note` 写：`text` 去多余空白、最长 300 字（超出截断不拒绝），`ref` ≤ 64 字符，`data` 必须是 JSON 对象且 ≤ 4 KB；会话不存在 `ErrNoSession`。**不开回合、不排队、不发事件、不走审批**，回合在跑时也能写。属于 `/api/agent/*`，外部 agent 的受限凭证访问不到（D-31）。
- 模型在下一次请求里读到它们（只追加，缓存前缀不变）；落在一轮工具调用**中间**的记录，拼历史时挪到这一轮结果之后，否则 user 消息夹在调用与结果之间各家接口都会 400（`modelMessages`）。
- 卡片与撤销的界面状态以这些记录为准，**不再存浏览器本地**（旧的 `showcase_saved` 状态已废弃，旧会话的卡片会重新显示“存为歌单”，R-45）。

### 用来还原请求的信息

给定一条助手记录，可以回答“当时发给模型的是什么”：`service`+`model`（谁答的）、`request.promptHash` / `toolsHash`（系统提示与工具清单是否和别的请求相同）、`request.toolChoice`、`request.contextWindow`（压缩用的窗口），加上之前的记录按 `modelMessages` 的规则拼出的历史。哈希只是指纹，不存系统提示与清单全文——要对照就拿对应版本的 `sidecar/internal/agent/prompt_zh.md` 与工具清单算（`shortHash`、`toolsHash`）。

## 流程

### 孤儿 tool_calls

回合先落助手的 `tool_calls`，再逐个落工具结果。中途进程被杀会留下没有结果的调用，OpenAI 兼容接口会因此对整个会话报 400。读的时候补（D-33）：

- 给模型：`fillOrphans` 在该轮结果之后补合成结果「这次调用没有完成（应用在执行中退出）」，码 `cancelled`；
- 给界面：`fillOrphansUI` 补一条 `cancelled` 的工具消息（界面显示“已取消”）；回合还在运行时，最后一条用户消息之后的调用仍在执行，**不补**。
- 库里的行不改。

### 导出

- `GET /api/agent/sessions/{id}/export` 返回 `{format: "opentone-session", version: 1, exportedAt, session, messages: [{seq, role, createdAt, createdBy, payload}]}`，`payload` 就是整条记录（含 `ui`、隐藏记录、压缩记录），不含 Key。
- 桌面应用没有 fs 插件，所以先用保存对话框选路径，再 `POST …/export {path}` 让 sidecar 写文件：只接受**绝对路径、`.json`、父目录已存在、不是目录**，权限 0600；浏览器和手机退回下载 blob。

### 从数据行追溯到对话

```mermaid
flowchart LR
  P["歌单 / 歌曲 / 下载 行<br/>created_by = 会话 id"] -->|"get_my_playlist 的 created_by、created_by_title、added_by"| A["助手"]
  A -->|"read_session(session_id)"| H["当时的对话<br/>用户原话、调用摘要、卡片点击、撤销"]
  U["用户问「那张歌单怎么来的」"] -->|"list_sessions(query)"| H
```

- `*_by` 的取值：助手 = 会话 id；用户手动 = `user`；外部 agent = `mcp:<客户端名>`（取最近一次 `initialize` 的 `clientInfo.name`，没有则 `mcp`）；命令行 = `cli`；导入 / 迁移 / 自动清理 = `system`。
- 给模型的 `list_my_playlists` / `get_my_playlist` 带 `created_by`（歌单与最近改的人不同时再带 `updated_by`），当它是还存在的会话 id 时附 `created_by_title`；歌曲上与歌单创建者不同时带 `added_by`（+`added_by_title`）。模型据此直接 `read_session`。
- `read_session` 把一页记录压成一行摘要：用户 ≤600 字、助手 ≤800 字、调用只给名字与参数摘要（`song_refs` 只写个数）、工具结果一行 ≤360 字（出错写「出错 code：message」；`show_songs` 给前 10 首歌名；`read_session` / `list_sessions` 的结果写“读了往期会话”不套娃）；隐藏记录标 `hidden` + `kind`；一次文字总量 ≤12000，超出给 `next_from`。song_ref 一律去掉。
- 搜索：`list_sessions` 用 `LIKE`（`%`、`_` 当字面量）预筛最多 200 个候选，再在 Go 里对解码后的文字复核，所以工具参数、工具结果、JSON 语法里的词不算命中；不含当前会话与已软删会话；收尾提示不算“谁说的话”，不进搜索与预览，而卡片点击 / 撤销记录可被搜到。

#### 卡片按钮点击的记名：`show_songs` 记 `user`，`present_songs` 记投卡来源（有意，不是 bug）

两种卡片的按钮都是用户点的，写进库的行却记法不同：

| 卡片 | 谁点的 | 行上的 `*_by` |
|---|---|---|
| `show_songs`（窗口里的对话） | 用户 | `user` |
| `present_songs`（外部 agent 投到窗口，没有对话） | 用户 | `mcp:<客户端名>` / `cli`（经 `X-OpenTone-Actor`） |
| 用户自己在音乐区手动增删改 | 用户 | `user` |

- `show_songs` 的点击是**对话里的用户动作**：它同时在会话里写一条隐藏的 `card_action` 记录（记 `user`，因为它就是用户说的话 —— 规则 6），行上的 `created_by` 与之一致，也回答「用户当时点了什么」。
- `present_songs` 没有会话，也不读写对话，所以没有隐藏记录可落；它是**某个外部 agent 递来的卡、由用户点击确认**。行上记 `mcp:<客户端名>` / `cli` 回答的是「哪个外部 agent 促成、谁在卡片上点的确认」，比只记 `user` 更有溯源价值：翻到这张歌单时能看出它是 WorkBuddy 或命令行递进来的，而不是用户在音乐区自己建的。
- **不要在以后把它当成不一致去“修”**：不要给 `present_songs` 的点击改记 `user`（会丢掉外部来源），也不要给 `show_songs` 的点击改记会话 id（它是用户的操作，且与隐藏记录一致）。两种记法各回答一个问题；用户自己的操作仍是 `user`。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 记录结构、请求指纹、笔记类型 | `sidecar/internal/agent/record.go` | `sidecar/internal/agent/record.go:record`、`sidecar/internal/agent/record.go:recordUI`、`sidecar/internal/agent/record.go:RequestInfo`、`sidecar/internal/agent/record.go:Attempt`、`sidecar/internal/agent/record.go:toUI`、`sidecar/internal/agent/record.go:toNotes` |
| 落库与 stamp（service / model / request） | `sidecar/internal/agent/runtime.go` | `sidecar/internal/agent/runtime.go:Runtime.save`、`sidecar/internal/agent/runtime.go:Runtime.Note`、`sidecar/internal/agent/runtime.go:Runtime.Export`、`sidecar/internal/agent/runtime.go:toolRecord` |
| 孤儿补齐 | `sidecar/internal/agent/orphans.go` | `sidecar/internal/agent/orphans.go:fillOrphans`、`sidecar/internal/agent/orphans.go:fillOrphansUI` |
| 拼历史（笔记挪后、压缩前缀） | `sidecar/internal/agent/compact.go` | `sidecar/internal/agent/compact.go:modelMessages` |
| 读往期会话 | `sidecar/internal/agent/history.go` | `sidecar/internal/agent/history.go:ListSessions`、`sidecar/internal/agent/history.go:ReadSession`、`sidecar/internal/agent/history.go:digestRow` |
| 存储：追加、软删、查找 | `sidecar/internal/store/agent.go` | `sidecar/internal/store/agent.go:DB.AppendAgentMessage`、`sidecar/internal/store/agent.go:DB.DeleteAgentSession`、`sidecar/internal/store/agent.go:DB.FindAgentSessions` |
| 软删唯一入口与守卫 | `sidecar/internal/store/softdelete.go` | `sidecar/internal/store/softdelete.go:softDelete` |
| 谁在写 | `sidecar/internal/api/actor.go` | `sidecar/internal/api/actor.go:actorFor`、`sidecar/internal/api/actor.go:putBy`、`sidecar/internal/api/actor.go:markSongAuthors` |
| 会话 / 导出 / 笔记 HTTP | `sidecar/internal/api/agent_http.go` | `sidecar/internal/api/agent_http.go:handleAgentSessionExport`、`sidecar/internal/api/agent_http.go:handleAgentSessionExportSave`、`sidecar/internal/api/agent_http.go:handleAgentNote` |
| 读会话的工具 | `sidecar/internal/api/tool_sessions.go` | `sidecar/internal/api/tool_sessions.go:toolListSessions`、`sidecar/internal/api/tool_sessions.go:toolReadSession` |
| 前端把记录折成界面条目 | `app/src/utils/agentStream.ts` | `app/src/utils/agentStream.ts:messagesToItems` |

## 数据

- `agent_sessions(id, title, created_at, updated_at, created_by, updated_by, deleted_at, deleted_by)`：标题取第一条用户消息的前 20 个字，可重命名。
- `agent_messages(session_id, seq, role, payload, created_at, created_by, updated_at, updated_by, deleted_at, deleted_by)`，主键 `(session_id, seq)`（不是自增 id，也没有外键级联；级联靠同一事务里的软删）。
- 所有业务表的软删规则、`*_by` 的取值与守卫测试（`TestNoPhysicalDeletes`：`DELETE FROM` 只许 `source_maps` 与 `kv`）见 `platform/data-store.md`。

## 设计取舍

- **不建变更日志表、调用记录表、记忆表**：每次写入再多写一行，数据与日志可能不一致；谁改的直接记在被改的行上，跨会话追溯靠让 AI 读会话（pi 的会话文件思路，D-41 方案 2 被否）。
- **指纹而不是全文**：每条请求都存系统提示与清单全文会成倍膨胀；哈希足以回答“和别的请求相同吗”，要全文对照对应版本即可（H1e）。
- **`request` 只在回合第一条记录上全量写**，后续只记 `toolChoice`：节省空间，同一回合内系统提示与清单不变。
- **界面动作写成会话里的隐藏用户记录**（dsh action-cards：用户的每次选择都被记录）：模型据此知道现状；没选“撤销时直接改旧结果”，那会改写已提交记录、破坏缓存前缀（D-43）。
- **同是用户点卡片，`show_songs` 的行记 `user`、`present_songs` 的行记投卡来源（`mcp:<客户端名>` / `cli`）**：前者属于对话，点击是用户在该对话里的动作，与隐藏的 `card_action` 记录（规则 6 记 `user`）一致；后者没有对话，记投卡来源才能追溯是哪个外部 agent 递来的（见「从数据行追溯到对话」下的小节）。这是有意的区别，不要统一成一个值。
- **失败尝试只记成功那次之前的**：重试用完仍失败没有助手记录，尝试不落库（错误本身已显示）——已知遗留。
- 出处：D-33、D-41、D-43、D-44、R-43、R-45。

## 改动时注意

- 新增 `ui` 字段：加在 `recordUI` 与（需要给界面时）`UIMessage` 与 `toUI`；`TestH1e*` 断言了这些字段**不出现**在模型请求与会话接口里（`request` 不在 `GET /api/agent/sessions/{id}`），别让它们漏给模型。
- 新增隐藏记录种类：只能追加；检查 `modelMessages` 的位置规则、`read_session` 的 `kind` 标注、`userRoundStarts`（隐藏记录算回合起点）、前缀不变式测试。
- 任何要删会话数据的代码都必须走 `softDelete`；新增 `os.Remove` 要进 `TestOnlyKnownPlacesRemoveFiles` 白名单并写理由。
- 日志脱敏与 Key 不出现在导出里有测试（`TestSessionExportHasEveryRecordAndNoKey`），导出改动要保留。
