---
title: 回合生命周期
summary: 一个回合怎么跑：轮与步数上限、收尾轮、只读并行与写操作按序、三档审批、回合中插话的排队与接续、重试白名单、截断、取消与“可能已经执行”、done 的 reason、并发上限。
code:
  - sidecar/internal/agent/runtime.go
  - sidecar/internal/agent/parallel.go
  - sidecar/internal/agent/events.go
  - sidecar/internal/agent/compaction.go
  - sidecar/internal/agent/compact.go
  - sidecar/internal/agent/orphans.go
  - sidecar/internal/agent/config.go
  - sidecar/internal/agent/provider/errors.go
  - sidecar/internal/api/agent_http.go
  - sidecar/internal/api/mcp_agent.go
related: [agent/architecture.md, agent/tools.md, agent/context-cache.md, agent/records-traceability.md, agent/ui-integration.md, agent/model-services.md, agent/design-decisions.md, glossary.md]
updated: 2026-12-13
---

# 回合生命周期

## 是什么 / 用户看到什么

用户发一句话，agent 就开一个**回合**（turn）：模型回复若干次（每次回复叫一**轮**，round），每轮里可以带多个工具调用；没有工具调用的那次回复就是最终回答。回合在 sidecar 的 goroutine 里跑，窗口只是订阅事件流；关掉窗口不取消回合，用户点“停止”或按 Esc 才取消。

回合结束时发 `done`（正常结束）或 `error`（出错或被停止），都带 `reason`（见下表）。

## 规则

### 步数

1. 每个回合**最多 8 轮**（`DefaultMaxRounds`）、**单轮最多 12 个调用**（`DefaultMaxCallsPerRound`）、**总共最多 60 个调用**（`DefaultMaxCalls`）。`agent.toml` 的 `maxRounds` / `maxCallsPerRound` / `maxCalls` 可改，钳在 1 到 30 / 40 / 300（`MaxRoundsBound` 等）。
2. 步数按**轮**计而不是按调用计：DeepSeek 一次回复常并行发十个调用，按调用计两三轮就用光（R-42）。
3. 轮数或总调用数用满后进入**收尾轮**：再给模型一轮，前面追加一条隐藏用户消息说明“已到上限，本轮只能调用 `show_songs` 展示、然后直接回答”（`wrapUpUserNote`）。收尾轮里**工具清单不变**（不改前缀，见 [context-cache.md](context-cache.md)），但除 `show_songs` 外的调用在执行前就被拒绝，回执 `step_limit`（`planToolCalls` 的 `outcomeWrapDeny`）。
4. 收尾轮若仍带了调用（执行了 `show_songs`，或别的调用被拒），再多给一次**纯文字轮**：请求带 `tool_choice: "none"`，模型即使仍返回调用也被丢弃（`phaseNone`）；收尾轮里模型直接给出文字回答则回合就此结束。
5. 超出单轮上限的调用不执行，回执 `step_limit`「一轮最多 12 个调用」；总数用满后的调用同理（「已用满 60 次调用」）。界面把这些调用合并成一行灰字，不画成失败步骤。
6. 因步数用尽而收尾的回合，`reason` 是 `limit`，界面显示「这一轮步数用完了，已先停下」和「继续」按钮。

```mermaid
flowchart TD
  S["Submit / Send"] --> U["存用户消息，标题取前 20 字"]
  U --> C0{"回合开始前压缩？<br/>估算超过窗口 75%"}
  C0 --> Q
  subgraph L["轮循环"]
    Q["取走待处理输入<br/>仅 phaseTools"] --> E{"估算超过窗口 95%？<br/>仅第 2 轮起"}
    E -->|是| C1["紧急压缩"]
    E -->|否| R
    C1 --> R["请求模型<br/>含重试"]
    R -->|出错| ERR["error：failed 或 cancelled"]
    R --> D{"finish_reason 与调用"}
    D -->|无调用| FIN["done"]
    D -->|length 且有调用| TR["failTruncated<br/>一个都不执行"]
    D -->|有调用| T["runToolRound<br/>分段、审批、执行"]
    TR --> N
    T --> N{"用满轮数或总调用？"}
    N -->|否| Q
    N -->|是，当前是 phaseTools| W["设为 phaseWrapUp<br/>下一轮只许 show_songs"]
    N -->|当前已是收尾轮| Z["设为 phaseNone<br/>下一次请求 tool_choice none"]
    W --> Q
    Z --> Q
  end
  FIN --> F["finish：接续待处理输入<br/>或离开运行集合"]
  ERR --> F
```

### 一轮里的工具调用

1. 模型在一轮里给出的调用按**顺序**切段（`segmentToolCalls`）：**连续的只读调用组成一段并发执行，最多 4 个同时**（`maxParallelRead`）；写、删除、下载以及未知工具各自单独成段、按顺序执行。
2. 额度（单轮 12、总 60）在执行前按调用顺序一次算好（`planToolCalls`），结果与串行执行一致；用 `ran` / `used` 计数，被拒的调用不占额度。
3. 一段开始时按调用顺序依次发出该段全部 `tool_call` 事件；段内并发的 `tool_result` 按**完成先后**发出，前端按 call id 归并。
4. **落库与回放给模型的顺序始终是模型给出的调用顺序**（并发段先收齐、再按序写入），所以 tool 消息总是紧跟 assistant、前缀可重放。
5. 取消后不再启动后续调用：每个调用开始前检查 `ctx`，已取消就直接记“已取消”，不执行（N5 验收修过：自动审批下读段执行中取消，后面的写调用曾照样执行）。

### 审批

三档（`agent.toml` 的 `approval`，默认 `auto`；没写过 `approval` 的配置取默认，显式写着 `ask` 的不变。界面上叫“只读 / 每次询问 / 自动”）：

| 档 | 行为（`NeedsApproval`、`execCall`） |
|---|---|
| `readonly` | 工具清单**照样完整给模型**，但非只读调用在执行前被拒绝：`permission_off`「当前是只读模式，不能执行改动」 |
| `ask` | 所有非只读调用（写、删除、下载）都先发 `approval` 事件，等用户在对话里点“允许 / 拒绝” |
| `auto`（默认） | 写操作直接执行；删除类（destructive，如删歌单）总是要问；下载在**本回合累计**会超过 10 首（`BigDownload`）时要问——拆成小批量也拦得住（F3） |

审批的细节：

- 审批**fail-closed**：用户拒绝 → `rejected`「用户拒绝了这次操作」；**5 分钟**没人答（`DefaultApprovalTimeout`）→ 视为拒绝，记 `approval: "timeout"`、提示“5 分钟内没有确认，视为拒绝”；回合被取消 → 已取消。拒绝或超时都不执行。
- 用户批准后，运行时以 `Caller{Source: app, Confirmed: true}` 执行，所以 `delete_playlist`（下发给窗口的指令带 `confirmed`）与超过 10 首的下载**不会再在窗口里弹第二次确认**。
- 审批等待发生在工具轮内部，所以等待期间**不会**取走待处理输入（见下）。
- 模型建议的操作（`show_songs` 的 `actions`）不走审批：用户在卡片上点了才执行，点击本身就是批准（H1d，见 [tools.md](tools.md)）。

### 待处理输入（回合中插话）

回合在跑时用户再发消息，不再被拒绝（409），而是排队（R-44，H1c）：

1. `POST …/messages` 在回合运行中返回 **202** `{ok, queued, text}`；`text` 是此刻所有在等的话（多条用换行合并成一条）。`Runtime.Submit` 的返回值里 Turn 为 nil 就是排队。
2. **每一轮请求模型之前**，若处于工具阶段（`phaseTools`），运行时取走待处理输入：存成一条普通用户记录（`ui.queued: true`）、追加到内存里的历史末尾、发 `user` 事件。只追加，所以缓存前缀不变。收尾轮与纯文字轮**不取**。
3. 用户可以 `DELETE …/pending` **撤回**：返回被撤回的文字；若已被模型取走则返回空文字；没有回合时 404 `no_turn`。
4. **回合结束时**若还有待处理输入（`Runtime.finish`）：在持有 `Runtime.mu` 的同一把锁内**原地开新回合**（步数预算重置），终止事件带 `next: true` 和 `text`，前端跟着 `GET …/events` 接上新回合——会话从不在两个回合之间显示为空闲，也不会让别的 `Send` 钻进缝里。接续对 completed / limit / truncated / failed 都生效；模型没配置时不接续，改在 `done.notice` 说明。
5. **停就是停**：回合因用户停止（`reason: cancelled`）结束时**不接续**，待处理输入放进终止事件的 `text`（不带 `next`），前端把它放回输入框；这段话不落库、不发给模型。
6. 删除会话时先 `stopChaining`（清空并拒绝再排队）再取消回合，已删除的会话不会被排队输入拉起新回合。
7. 待处理输入只在 sidecar 内存里，重启即丢。

### 模型请求的重试（D-40）

- 只重试**瞬时失败**：5xx、普通 429、连不上（含空闲超时）、尚未结束就断流（`provider.Error.Transient` / `provider.Retryable`）。余额 / 额度（`model_quota`）、Key 无效、地址或模型不对、其它 4xx、上下文超长都**不重试**。
- **最多 2 次，等 2 秒、4 秒**（`DefaultRetryDelays`）；等待可被停止打断。
- **已经向界面输出过文字就不重试**（重试会让文字重复）。
- 每次重试发 `retry` 事件（`attempt`、`delayMs`、`code`、`message`「…，2 秒后自动重试（1/2）」）；失败的尝试记在随后那条助手记录的 `ui.attempts`（`code`、`delayMs`），**不发给模型**，界面页脚显示“重试过 N 次”。重试用完仍失败则没有助手记录，失败尝试不落库（已知遗留）。
- 上下文超长（`model_context_limit`）是另一条路：本回合内先强制压缩再重试**一次**（见 [context-cache.md](context-cache.md)）。

### 截断（D-38）

模型因输出上限被截断（`finish_reason == "length"`）时：

- 若带工具调用：**一个都不执行**（参数可能只写了一半），每个调用回执 `truncated`「回复被截断，这次调用的参数可能不完整，没有执行」，提示“请分批、缩短参数后重新调用”，调用数计入本回合额度（`failTruncated`）。
- 若只是文字被截断：`done.notice`「回复太长，被截断了」。
- 两种情况终止事件的 `reason` 都是 `truncated`（优先于 `limit`），界面显示「回复被截断」和「继续」。
- 组装下一次请求时，参数不是 JSON 对象的调用在**内存里**改写成 `{}`（`replayableArgs`），库里的记录不变、每次读到的结果相同，所以不破坏缓存前缀，也避免厂商因坏 JSON 对整个会话报 400。

### 取消与“可能已经执行”（D-39）

- 用户停止（`POST …/cancel` → `Runtime.Cancel`）取消回合的 `ctx`。正在请求模型：已出的文字存成 `cancelled` 的助手记录；正在等审批：回执“已取消”；工具未启动：回执“已取消”。
- **写工具由窗口执行**，所以取消时要分清：命令还没发给窗口 → 确定没执行；命令已发出但没等到回执（`ui_timeout`）→ **可能已经执行**。后者记为「用户取消了这次对话；这个操作已发给 OpenTone 窗口，可能已经执行」（`maybeDoneRecord`，码是 `cancelled`），提示模型“先查询结果，不要直接重做”。
- 同理，不带取消的 `ui_timeout`（窗口 10 秒没回执，删歌单 / 下载确认 70 秒）的提示是「操作可能已经执行；请先查询结果（例如 get_my_playlist），不要直接重做」。`ui_offline`（没有窗口订阅）才是确定没执行。
- 一个**已经成功**的调用，即使取消紧随其后，也保留成功结果（改动确实发生了，模型不能以为没做成）。
- 提示词里有对应的两句：写操作“没有响应 / 可能已经执行”时先查再决定；新建歌单前先看有没有同名。

### `reason` 取值（`done` 与 `error` 都带）

| `reason` | 含义 | 界面 |
|---|---|---|
| `completed` | 模型给出了最终回答 | 正常页脚 |
| `limit` | 步数用尽后的收尾回答（`spent != nil`） | 「这一轮步数用完了，已先停下」+「继续」 |
| `truncated` | 最后一次回复被输出上限截断 | 「回复被截断」+「继续」 |
| `cancelled` | 用户停止 | 不接续待处理输入，文字退回输入框 |
| `failed` | 出错（模型失败、保存失败、panic 等） | 错误卡片，可重试 |

`limit` 与 `truncated` 还记在最后一条助手记录的 `ui.reason`，重新打开会话仍能看到；“继续”就是发一条可见的用户消息“继续”。

### 并发与故障边界

- **全局最多同时 3 个回合**（`DefaultMaxTurns`，`agent.toml` 的 `maxTurns` 可改，上限 20）；第 4 个新回合返回 429 `busy`「同时进行的对话太多」。接续（chain）出来的回合不再检查这个上限。
- 回合 goroutine 有 recover 边界（`runSafe`）：panic 只结束该回合，发 `error`「助手内部出错，已停止本轮」，不拖垮 sidecar（D-32）；工具自身 panic 在 `Registry.Invoke` 里被拦成 `internal` 错误结果，回合继续。
- 回合中途进程被杀可能留下没有结果的 tool_calls：**读的时候补齐**（`fillOrphans`，合成结果「这次调用没有完成（应用在执行中退出）」），库里的行不改（D-33）。
- `Runtime.Close` 取消所有回合并等它们把已有的东西存好。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 步数、阈值、重试延迟常量 | `sidecar/internal/agent/runtime.go` | `sidecar/internal/agent/runtime.go:DefaultMaxRounds`、`sidecar/internal/agent/runtime.go:DefaultMaxCalls`、`sidecar/internal/agent/runtime.go:DefaultRetryDelays`、`sidecar/internal/agent/runtime.go:DefaultApprovalTimeout`、`sidecar/internal/agent/runtime.go:DefaultMaxTurns` |
| 回合入口与排队、撤回 | `sidecar/internal/agent/runtime.go` | `sidecar/internal/agent/runtime.go:Runtime.Submit`、`sidecar/internal/agent/runtime.go:Runtime.Withdraw`、`sidecar/internal/agent/runtime.go:Runtime.launchLocked`、`sidecar/internal/agent/runtime.go:Runtime.finish` |
| 主循环（阶段、重试、取走待处理输入） | `sidecar/internal/agent/runtime.go` | `sidecar/internal/agent/runtime.go:Runtime.run`、`sidecar/internal/agent/runtime.go:phaseWrapUp`、`sidecar/internal/agent/runtime.go:Runtime.runSafe` |
| 单个调用：关卡、审批、执行 | `sidecar/internal/agent/runtime.go` | `sidecar/internal/agent/runtime.go:Runtime.execCall`、`sidecar/internal/agent/runtime.go:NeedsApproval`、`sidecar/internal/agent/runtime.go:maybeDoneRecord` |
| 额度规划、分段、并行、截断 | `sidecar/internal/agent/parallel.go` | `sidecar/internal/agent/parallel.go:planToolCalls`、`sidecar/internal/agent/parallel.go:segmentToolCalls`、`sidecar/internal/agent/parallel.go:Runtime.finishReadBatch`、`sidecar/internal/agent/parallel.go:Runtime.failTruncated` |
| 事件、reason、待处理输入字段 | `sidecar/internal/agent/events.go` | `sidecar/internal/agent/events.go:ReasonCompleted`、`sidecar/internal/agent/events.go:Turn.enqueue`、`sidecar/internal/agent/events.go:Turn.takeQueued`、`sidecar/internal/agent/events.go:retryEvent` |
| 收尾提示 | `sidecar/internal/agent/compaction.go` | `sidecar/internal/agent/compaction.go:wrapUpUserNote` |
| 截断回放、孤儿补齐 | `sidecar/internal/agent/compact.go`、`sidecar/internal/agent/orphans.go` | `sidecar/internal/agent/compact.go:replayableArgs`、`sidecar/internal/agent/orphans.go:fillOrphans` |
| 错误分类与可重试判断 | `sidecar/internal/agent/provider/errors.go` | `sidecar/internal/agent/provider/errors.go:Retryable`、`sidecar/internal/agent/provider/errors.go:errFor` |
| 窗口回执与超时 | `sidecar/internal/api/mcp_agent.go` | `sidecar/internal/api/mcp_agent.go:errUITimeout`、`sidecar/internal/api/mcp_agent.go:agentOpTimeout` |
| HTTP：202 排队、撤回、取消、审批 | `sidecar/internal/api/agent_http.go` | `sidecar/internal/api/agent_http.go:handleAgentSend`、`sidecar/internal/api/agent_http.go:handleAgentWithdraw`、`sidecar/internal/api/agent_http.go:handleAgentApproval`、`sidecar/internal/api/agent_http.go:handleAgentCancel` |
| 步数与并发配置 | `sidecar/internal/agent/config.go` | `sidecar/internal/agent/config.go:Config.Limits`、`sidecar/internal/agent/config.go:Config.TurnLimit` |

## 数据

- 步数：`agent.toml` 的 `maxRounds`、`maxCallsPerRound`、`maxCalls`、`maxTurns`（只能手改配置文件，设置页没有入口）。
- 审批：`agent.toml` 的 `approval`；输入框旁的审批菜单（`app/src/components/agent/Composer.vue`，调 `app/src/stores/chat.ts:setApproval`）与 `PUT /api/agent/config` 可改。
- 每个回合写入的记录种类见 [records-traceability.md](records-traceability.md)。

## 设计取舍

- **按轮计步数、留一轮收尾**：避免“撞上限后没机会展示歌曲”（R-42）。
- **收尾不删工具、不改系统提示**：改任何一个都会让整段前缀变化、缓存全部失效，所以改成“末尾追加提示 + 执行前拒绝 + 最后一次 `tool_choice: none`”（N4，[context-cache.md](context-cache.md)）。
- **截断不执行**（pi 的做法，方案 1）；没选“只拦非法 JSON”，因为无法区分“完整”与“被截断但碰巧合法”（D-38）。
- **回执三态**：确定没执行（`ui_offline`）/ 成功 / **未知**（`ui_timeout`，提示先查询）；没有新增 `ui_unknown` 码，因为码一经发布不改名，且语义与 `ui_timeout` 重合（D-39）。
- **重试白名单**而不是“所有错误都重试”：余额、Key、地址错误重试只会让人多等（D-40）。
- **回合中插话排队而不是 409 / 打断**：借鉴 pi 的 steer / followUp；**停就是停**是有意的，因为用户按停止时不希望排队的话被悄悄发出去。
- 出处：D-32、D-33、D-38、D-39、D-40、R-42、R-44。

## 改动时注意

- 改循环要同时跑 `go test -race ./internal/agent ./internal/api`，尤其是 `sidecar/internal/agent/prefix_invariant_test.go`（前缀不变式）、`sidecar/internal/api/h1a_test.go`（截断 / 回执 / 重试）、`sidecar/internal/api/h1c_test.go`（排队与接续）、`sidecar/internal/agent/parallel_test.go`。
- 新增会让前缀变化的步骤（往 system 或 tools 里插东西、改写已发出的消息）都会让缓存失效，见 [context-cache.md](context-cache.md)。
- 新增事件类型或 `reason`：同步 `app/src/utils/agentStream.ts` 的 reducer 与 [ui-integration.md](ui-integration.md)。
- 并行段里不得执行写操作；`t.downloaded` 只在顺序执行的下载调用里更新。
