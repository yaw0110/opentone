---
title: agent 架构：三层与三个入口
summary: 工具注册表、agent 运行时、模型客户端三层，应用内 / MCP / 命令行三个入口，一次回合各组件怎么协作，以及“规则在 sidecar、歌单与播放由窗口执行”的分工。
code:
  - sidecar/internal/tools/registry.go
  - sidecar/internal/tools/tool.go
  - sidecar/internal/tools/policy.go
  - sidecar/internal/agent/runtime.go
  - sidecar/internal/agent/parallel.go
  - sidecar/internal/agent/events.go
  - sidecar/internal/agent/provider/client.go
  - sidecar/internal/api/agent_http.go
  - sidecar/internal/api/tools_http.go
  - sidecar/internal/api/mcp.go
  - sidecar/internal/api/mcp_agent.go
  - sidecar/internal/mcpbridge/bridge.go
  - sidecar/internal/cli/cli.go
  - app/src/stores/chat.ts
  - app/src/stores/agent.ts
  - app/src/utils/agentChannel.ts
related: [agent/turn-lifecycle.md, agent/tools.md, agent/context-cache.md, agent/records-traceability.md, agent/ui-integration.md, agent/mcp-cli.md, agent/model-services.md, agent/design-decisions.md, platform/architecture.md, glossary.md]
updated: 2026-12-16
---

# agent 架构：三层与三个入口

## 是什么 / 用户看到什么

OpenTone 内置一个音乐 agent：用户在 Agent 模式里用一句话让它找歌、建歌单、播放、下载。它不是外挂框架，而是 Go sidecar 里**自己写的一个模型循环**（不换框架的理由见 [design-decisions.md](design-decisions.md)）。同一份工具定义也供外部 agent（MCP）和命令行使用。

用户能看到的部分：会话标签、可展开的工具步骤、歌曲清单卡片、审批卡片、右侧“音乐区”对每次改动的回显与撤销（界面细节见 [ui-integration.md](ui-integration.md)）。

## 规则

1. **工具只定义一次**。每个工具在 `sidecar/internal/tools` 的注册表里有唯一的定义（名称、说明、手写 schema、风险等级、执行函数）；应用内 agent、`/mcp`、`/api/tools*`、命令行拿到的是同一份。
2. **调用必须带来源**：`app` / `mcp` / `cli`。关卡（总开关、写权限、下载权限）只在 `tools.Decide` 一处判断；应用内 agent 另有自己的审批（见 [turn-lifecycle.md](turn-lifecycle.md)）。
3. **规则与密钥都不进前端**：“哪首歌、哪个版本、排第几”“哪个调用要审批”“模型 Key”只在 sidecar。前端只管交互状态、展示与执行窗口命令。
4. **歌单与播放由前端窗口执行**：sidecar 的写工具（建歌单、加歌、播放…）不直接改数据，而是把命令下发给打开的 OpenTone 窗口，窗口用现有的 store 逻辑执行并回执。这样撤销、确认条、播放队列分组、换源提示都沿用 App 模式同一套代码。
5. **外部 agent 不能自称 app**：外部凭证只能访问 `/mcp` 与 `/api/tools*`，来源只能是 `mcp` / `cli`（D-31，见 [mcp-cli.md](mcp-cli.md)）。
6. **会话只追加**：对话记录写进 `agent_messages`，已写入的记录不改写（压缩也是追加一条新记录），这是上下文缓存与可追溯的共同基础（见 [context-cache.md](context-cache.md)、[records-traceability.md](records-traceability.md)）。

## 三层

```mermaid
flowchart TB
  subgraph E[入口]
    A[应用内聊天<br/>Agent 模式]
    M[外部 MCP 客户端<br/>opentone-sidecar mcp 桥]
    C[命令行<br/>opentone-sidecar tool]
  end
  subgraph R[运行时 sidecar/internal/agent]
    L[回合循环 run<br/>审批 / 并行 / 重试 / 压缩]
    S[(agent_messages<br/>会话记录)]
  end
  P[模型客户端<br/>agent/provider<br/>OpenAI 兼容流式]
  subgraph T[工具层 sidecar/internal/tools]
    G[注册表 Registry<br/>Decide 关卡 · Validate · Invoke]
  end
  subgraph X[能力 sidecar/internal/api]
    X1[搜索 / 榜单 / 歌词 / 歌单读取]
    X2[下载队列]
    X3[窗口命令 dispatchToUI]
  end
  W[OpenTone 窗口<br/>stores/agent.ts]
  A --> L
  L <--> P
  L <--> S
  L --> G
  M --> G
  C --> G
  G --> X1
  G --> X2
  G --> X3
  X3 -. SSE command / POST ack .-> W
```

| 层 | 职责 | 位置 |
|---|---|---|
| 工具层 | 工具定义、来源与风险、关卡、参数校验、错误码、结果的两个面（给模型 / 给界面） | `sidecar/internal/tools` |
| 运行时 | 回合循环、步数与审批、重试、压缩、会话存储、事件流、取消、并发上限 | `sidecar/internal/agent` |
| 模型客户端 | 手写的 OpenAI 兼容流式客户端、错误分类、用量归一 | `sidecar/internal/agent/provider` |
| 工具实现 | 各工具的执行函数（搜索、歌单读取、下载、窗口命令…），由 api 包在启动时注册 | `sidecar/internal/api/tool_*.go`、`sidecar/internal/api/mcp_tools.go`、`sidecar/internal/api/mcp_agent.go`、`sidecar/internal/api/mcp_download.go` |
| HTTP 面 | agent 会话接口、工具接口、`/mcp`、窗口命令通道 | `sidecar/internal/api/agent_http.go`、`sidecar/internal/api/tools_http.go`、`sidecar/internal/api/mcp.go`、`sidecar/internal/api/mcp_agent.go` |

`tools` 包不依赖 `api.Server`；`agent` 包不知道 HTTP（`api` 包把它接到路由上）。

## 三个入口

| 入口 | 怎么进来 | 来源 | 关卡 |
|---|---|---|---|
| 应用内 agent | 前端 `POST /api/agent/sessions/{id}/messages`（ndjson 流） | `app` | 不看 `[mcp]` 开关；由运行时的审批模式（只读 / 每次询问 / 自动）决定要不要问用户 |
| MCP | 客户端拉起 `opentone-sidecar mcp`（stdio 桥）→ `POST /mcp` | `mcp` | `[mcp]` 总开关、`allowWrite`、`allowDownload`；删歌单、>10 首下载在窗口里确认 |
| 命令行 | `opentone-sidecar tools` / `tool <名> k=v` → `GET /api/tools?source=cli`、`POST /api/tools/call` | `cli` | 同 MCP |

三者共用 `Registry.Invoke`，所以“同一个工具从三处调用结果一致”（A1 的验收）。应用内 agent 额外有只给 `app` 的工具：`show_songs`、`list_sessions`、`read_session`；外部来源额外有只给 `mcp` / `cli` 的 `present_songs`（把清单卡投到窗口，不碰会话）。`Tool.Sources` 限定，其它来源看不到、调用等同不存在。

## 流程：一次回合的组件协作

```mermaid
sequenceDiagram
  participant UI as 前端 stores/chat.ts
  participant H as api/agent_http.go
  participant RT as agent.Runtime.run
  participant DB as agent_messages
  participant LLM as provider.Client
  participant REG as tools.Registry
  participant WIN as 窗口 stores/agent.ts
  UI->>H: POST …/messages {text}
  H->>RT: Submit（回合在跑则 202 排队）
  RT->>DB: 存用户消息，按需压缩，读历史
  loop 每一轮
    RT->>LLM: Chat(system + tools + history，流式)
    LLM-->>UI: text 事件（经 ndjson）
    RT->>DB: 存助手记录（含用量、模型、请求指纹）
    RT-->>UI: tool_call 事件
    opt 需要审批
      RT-->>UI: approval 事件
      UI->>H: POST …/approvals/{callId}
    end
    RT->>REG: Invoke(caller=app, session)
    alt 写工具 / 播放
      REG->>WIN: SSE command（op, args, session）
      WIN->>H: POST /api/agent/ack
    end
    RT->>DB: 存工具记录
    RT-->>UI: tool_result 事件
  end
  RT-->>UI: done / error 事件（reason）
```

要点：

- 回合在独立 goroutine 里跑，**浏览器关掉不会取消**回合；重新打开会话时 `GET …/events` 从第一个事件开始重放（见 [ui-integration.md](ui-integration.md)）。
- 工具结果有两个面：给模型的是紧凑 JSON，给界面的是完整结构（整首歌、封面），见 [tools.md](tools.md)。
- 同一回合的所有写入只追加到 `agent_messages`；下一次请求的历史由 `modelMessages` 从记录拼出。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 注册表、调用入口 | `sidecar/internal/tools/registry.go` | `sidecar/internal/tools/registry.go:Registry`、`sidecar/internal/tools/registry.go:Registry.Invoke`、`sidecar/internal/tools/registry.go:Validate` |
| 工具类型、来源、两个面 | `sidecar/internal/tools/tool.go` | `sidecar/internal/tools/tool.go:Tool`、`sidecar/internal/tools/tool.go:Caller`、`sidecar/internal/tools/tool.go:Shown` |
| 关卡 | `sidecar/internal/tools/policy.go` | `sidecar/internal/tools/policy.go:Decide` |
| 错误码 | `sidecar/internal/tools/errors.go` | `sidecar/internal/tools/errors.go:ToolError` |
| 回合循环 | `sidecar/internal/agent/runtime.go` | `sidecar/internal/agent/runtime.go:Runtime.Submit`、`sidecar/internal/agent/runtime.go:Runtime.run`、`sidecar/internal/agent/runtime.go:Runtime.execCall`、`sidecar/internal/agent/runtime.go:Runtime.finish` |
| 工具轮：分段、并行、截断 | `sidecar/internal/agent/parallel.go` | `sidecar/internal/agent/parallel.go:planToolCalls`、`sidecar/internal/agent/parallel.go:segmentToolCalls`、`sidecar/internal/agent/parallel.go:Runtime.runToolRound` |
| 事件与回合对象 | `sidecar/internal/agent/events.go` | `sidecar/internal/agent/events.go:Event`、`sidecar/internal/agent/events.go:Turn` |
| 历史拼装、压缩 | `sidecar/internal/agent/compact.go`、`sidecar/internal/agent/compaction.go` | `sidecar/internal/agent/compact.go:modelMessages`、`sidecar/internal/agent/compaction.go:Runtime.maybeCompact` |
| 会话记录结构 | `sidecar/internal/agent/record.go` | `sidecar/internal/agent/record.go:recordUI`、`sidecar/internal/agent/record.go:toUI` |
| 模型客户端 | `sidecar/internal/agent/provider/client.go` | `sidecar/internal/agent/provider/client.go:Client.Chat` |
| agent HTTP 接口 | `sidecar/internal/api/agent_http.go` | `sidecar/internal/api/agent_http.go:agentRoutes`、`sidecar/internal/api/agent_http.go:streamTurn` |
| 工具注册与 HTTP | `sidecar/internal/api/tools_http.go` | `sidecar/internal/api/tools_http.go:registerTools`、`sidecar/internal/api/tools_http.go:handleToolCall` |
| 窗口命令通道 | `sidecar/internal/api/mcp_agent.go` | `sidecar/internal/api/mcp_agent.go:dispatchToUI`、`sidecar/internal/api/mcp_agent.go:handleAgentAck` |
| MCP 服务端、桥、命令行 | `sidecar/internal/api/mcp.go`、`sidecar/internal/mcpbridge/bridge.go`、`sidecar/internal/cli/cli.go` | `sidecar/internal/api/mcp.go:handleMCP`、`sidecar/internal/mcpbridge/bridge.go:Run`、`sidecar/internal/cli/cli.go:Run` |
| 前端会话状态 | `app/src/stores/chat.ts` | `app/src/stores/chat.ts:useChatStore` |
| 前端窗口命令执行 | `app/src/stores/agent.ts`、`app/src/utils/agentChannel.ts` | `app/src/stores/agent.ts:runAgentOp`、`app/src/utils/agentChannel.ts:connectAgent` |

## 数据

| 位置 | 内容 |
|---|---|
| SQLite `agent_sessions`、`agent_messages` | 会话与消息（软删，见 [records-traceability.md](records-traceability.md)） |
| SQLite `song_refs` | `song_ref` → 歌曲，30 天 / 2 万条（见 [tools.md](tools.md)） |
| `agent.toml`（与 `config.toml` 同目录，0600） | 模型服务、审批模式、步数上限等（见 [model-services.md](model-services.md)） |
| `mcp-runtime.json`（同目录，0600） | 外部 agent 的地址与受限凭证（见 [mcp-cli.md](mcp-cli.md)） |
| `<数据目录>/logs/sidecar.log` | 脱敏日志（见 `platform/logging-security.md`） |

## 设计取舍

- 不换框架、自写循环：Android 进程内运行、窗口内确认 / 撤销 / 前端执行都要求 OpenTone 自己掌握窗口；MCP 只服务外部 agent。出处： 开头、[design-decisions.md](design-decisions.md)。
- 工具层与运行时分包：MCP、HTTP、命令行不应为了接入而依赖 agent 运行时。
- 写工具走窗口而不是 sidecar 直接写库：保持撤销、确认、换源提示只有一份实现（R-40）。

## 改动时注意

- 加工具先读 [tools.md](tools.md) 的清单；工具清单一变，所有会话的缓存前缀都会变（[context-cache.md](context-cache.md)）。
- 事件类型、字段、`reason` 的任何变化要同时改 `sidecar/internal/agent/events.go`、前端 `app/src/utils/agentStream.ts` 和 [ui-integration.md](ui-integration.md)。
-  是 v0.3 时期的目标草案，审批模式、步数、压缩等已被后续各期改写；以本 wiki 和代码为准。
