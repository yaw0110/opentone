---
title: 模型服务
summary: agent.toml 的多服务配置（active、0600、非 https 只允许回环地址）、测试连接、手写 OpenAI 兼容流式客户端的行为、错误分类与可重试判断、思考模式的实测结论，以及 Key 永不回传、不进日志与导出。
code:
  - sidecar/internal/agent/config.go
  - sidecar/internal/agent/provider/client.go
  - sidecar/internal/agent/provider/errors.go
  - sidecar/internal/agent/provider/usage.go
  - sidecar/internal/agent/provider/types.go
  - sidecar/internal/agent/runtime.go
  - sidecar/internal/api/agent_http.go
  - sidecar/internal/agent/catalog/catalog.go
  - sidecar/internal/agent/discover/discover.go
  - sidecar/internal/api/agent_models.go
  - app/src/utils/modelOptions.ts
  - app/src/utils/agentConfigDraft.ts
  - sidecar/internal/logsink/logsink.go
  - app/src/components/agent/SetupGuide.vue
  - app/src/utils/agentConfigForm.ts
related: [agent/architecture.md, agent/turn-lifecycle.md, agent/context-cache.md, agent/records-traceability.md, platform/logging-security.md, platform/api-conventions.md]
updated: 2026-12-17
---

# 模型服务

## 是什么 / 用户看到什么

应用内 agent 需要一个模型：用户自带接口地址、Key 和模型名（OpenAI 兼容，`/chat/completions`，支持流式与工具调用），DeepSeek、通义、Kimi、本地 Ollama 都走同一个入口。**没有内置 Key，也不预填服务**：新建时列的是内置目录（models.dev 快照）里的服务商**卡片**（地址、环境变量名、文档链接），选了只是把地址填进表单；设置里列的是用户保存的服务，可以保存多个并切换“正在使用”的那个。点“测试连接”会发一个最小请求并给出分类后的中文错误。Key 只存在本机，**接口永不回传明文**，界面只知道“已设置 / 未设置”。

## 规则

### 配置文件 `agent.toml`

1. 位置：与 `config.toml` 同目录（`ConfigPath`），权限 **0600**，写入用“同目录临时文件 + `Sync` + `rename`”原子替换。文件坏了：记日志、按空配置用，不让 sidecar 起不来。
2. 结构：顶层 `approval`、`active`、步数 / 并发上限（`maxRounds`、`maxCallsPerRound`、`maxCalls`、`maxTurns`）、`cacheKey`，加若干 `[[services]]`（`id`、`baseURL`、`apiKey`、`model`、`contextWindow`）。**手改时顶层键要写在 `[[services]]` 之前**（TOML 规则）。
3. 顶层的 `baseURL / apiKey / model / contextWindow` 只是**当前服务的镜像**，运行时照旧读它们；落盘时只有 `[[services]]` 带这些字段，不存第二份 Key。旧的单服务 `agent.toml`（只有顶层字段）读入时自动迁成一个服务（`stableServiceID`，Key 保留）。
4. 切换服务走 `Activate` / `SaveService` / `DeleteService`，它们保持镜像一致；删掉正在用的服务则第一个剩下的变成当前，没有剩下的就是“未配置”。保存服务默认同时设为当前（`activate` 缺省为真）。
5. 校验（`normalized`）：`approval` 没写或不合法回 `auto`（O1d R9：只影响没写过 `approval` 的配置，显式 `ask` 原样保留）；`contextWindow` 非 0 时钳到 ≥16384；步数上限钳在 [1, 30 / 40 / 300]；`maxTurns` ≤20；`cacheKey` 非 `off` 一律 `auto`。
6. **非 https 的接口地址只允许回环地址**（`SecureBaseURL`：`https` 任意主机；`http` 仅 `localhost`、`127.0.0.1`、`::1`，给 Ollama 等本地模型用）。否则 Key 会明文走到别的机器：保存与测试都会被拒，`invalid_args`「请使用 https 地址」+ 提示（测试接口仍回 HTTP 200 + `{ok:false, error}`，保存回 400）。地址还必须以 `http://` 或 `https://` 开头。**手改 `agent.toml` 写入非回环的 http 地址时运行时不拦**，只管保存与测试。
7. “已配置”只要求有接口地址和模型名；**Key 可以为空**（本地模型），此时请求不带 `Authorization` 头。
8. **每个回合开头取一次当前配置**并据此建模型客户端；回合中改设置从下一回合起生效，所以同一个会话可以中途换服务。每条助手记录记着是哪个 `service` / `model` 产生的（见 [records-traceability.md](records-traceability.md)）。

### HTTP 接口

| 接口 | 作用 |
|---|---|
| `GET /api/agent/config` | `{baseURL, model, approval, hasKey, contextWindow, active, services[{id, baseURL, model, hasKey, contextWindow}]}`，**没有 apiKey** |
| `PUT /api/agent/config` | 改当前服务 / 审批档 / 窗口（缺省字段保持不变；`apiKey: ""` 清除 Key） |
| `POST /api/agent/services`、`PUT …/{id}`、`DELETE …/{id}`、`POST …/{id}/activate` | 保存、编辑、删除、切换；编辑时 `apiKey` 空表示**保持已存的 Key**，`clearKey: true` 才清除 |
| `POST /api/agent/config/test` | 测试连接；可带表单里还没保存的字段叠在当前服务上，`serviceId` 叠在某个已存服务上，`new: true` **不借用任何已存的 Key**（新服务不会拿别的服务的 Key 去测）；`stageId` + `index` 测一次导入（`POST /api/setup/inspect` 的暂存）里的服务，用它带来的 Key，**不消耗这次导入**，响应里没有 Key |
| `GET /api/agent/presets` | 模型表单的服务商卡片：`{pinned: [...], providers: [...], source, fetched}`。置顶名单是 sidecar 的 `catalog.TopPinned`（DeepSeek、通义、Kimi、智谱、硅基流动、OpenRouter、OpenAI、Ollama、LM Studio），其余按 id 排序；**卡片不含模型明细，也不含 Key** |
| `GET /api/agent/presets/{id}` | 一个服务商及其模型（`models[]` 按 id 排序，带 `tool_call` 与 `limit.context`）；不存在 404 |
| `GET /api/agent/detect` | 本机模型：并行问 Ollama（127.0.0.1:11434）与 LM Studio（127.0.0.1:1234）的 `/v1/models`，各 800 ms；`{found:[{id,name,baseURL,models}]}`。没在跑的不出现，不是错误；不做后台轮询 |
| `POST /api/agent/models` | 列出某个服务能用的模型名（`GET {baseURL}/models`）。请求三选一：`{baseURL, apiKey}`、`{serviceId}`（用已存的 Key）、`{stageId, index}`（用导入暂存里的 Key）；地址规则同上。超时 10 秒（`agentModelsTimeout`），最多回 500 个（`agentModelsMax`）。成功 `{ok: true, models: [...]}`，服务拒绝或没列出可读的名单时 `{ok: false, error: {code, message, hint}}`（码同下面的错误分类）；只认主令牌 |

测试用 `Runtime.Test`：不带工具、发一句“只回复两个字母：ok”，超时 45 秒；结果总是 HTTP 200，成功 `{ok: true}`，失败是 `{ok: false, error: {code, message, hint}}`。

列模型名的请求发往的就是助手自己带着同一把 Key 去对话的地址，所以它守的是模型服务的地址规则（`checkService`：https 任意，http 只许本机——本机的 Ollama / LM Studio 因此能列出模型），而不是插件的出口规则；不跟随跳转（`modelListClient`），Key 只去用户给的地址。`/models` 的几种写法都认：`{"data":[{"id"}]}`（OpenAI 兼容）、`{"models":[{"name"}|{"id"}|"名字"]}`、裸数组；名字去重、保持服务给的顺序。列名字用的是那把 Key，所以它和测试接口一样只认主令牌，**响应与日志里都没有 Key**（上游的错误正文只进日志、截断成一行，不回传）。

### 模型表单（R5 / R6）

- **服务商卡片来自 sidecar**：`GET /api/agent/presets` 的置顶顺序就是表单的顺序（「更多」可搜索）；前端不写死任何服务商。选中卡片填好地址、焦点落到 Key；卡片带 `doc` 时旁边是「去申请 Key」；本机条目（Ollama、LM Studio）不需要 Key。「其它（自己填地址）」始终在最后。
- **模型名不写死**：优先 `POST /api/agent/models`（`{baseURL, apiKey}`）取该账号真实可用的列表；取不到退回 `GET /api/agent/presets/{id}` 的目录；都没有就手填。目录里 `tool_call: false` 的模型在下拉里置灰，注明「不支持工具调用，助手用不了」。
- **本机模型**：只在表单「新建」时调 `GET /api/agent/detect`（引导页属 O1d）。探到时显示「本机有 Ollama，N 个模型」+ 下拉 +「使用」；点「使用」先照常测试连接，再保存为服务并设为在用。探测地址可由仅测试用的命令行参数 `--agent-detect-ollama` / `--agent-detect-lmstudio` 改写（同 `--plugin-allow-loopback`，只改行为，不加接口/字段）。
- **草稿只在内存**：表单内容（含 Key）放模块级内存（`app/src/utils/agentConfigDraft.ts`），不写磁盘、不写 localStorage；离开再回来还在，保存成功或点「清空」才清。

### 客户端 `provider.Client`

手写的，只用标准库：

- 请求 `POST {baseURL}/chat/completions`（`baseURL` 末尾斜杠无所谓），`stream: true`、`stream_options.include_usage: true`，带 `tools`；`tool_choice` 只在要发时才带；**不设 `max_tokens`**（用服务默认）；有 Key 才带 `Authorization: Bearer`。
- 空闲超时 **90 秒**（`DefaultIdle`）：连接、响应头、两行流之间任何一段超过都放弃，归为“连不上”（可重试）。推理模型可能安静一阵，所以不设总超时。
- 容错：缺 tool_call `id` 就生成 `call_…`；空参数补 `{}`；按 `index` 归并分片，缺 `index` 的接在上一个调用后（新 id 才另起）；`index` 超出 0–64 的调用丢弃并记一次日志，其余照常；只取 `choices[0]`；`reasoning_content` 等厂商私有字段**不声明、不解析、不回传**；流里出现 `error` 对象按错误分类；usage 可在任一 chunk，也容忍 `prompt_cache_hit_tokens`、`prompt_tokens_details.cached_tokens` 等写法（见 [context-cache.md](context-cache.md)）。
- `prompt_cache_key` 被拒（400 且正文提到该字段或“未知参数”）时去掉它重试一次，并按 endpoint 在本进程内记住，不再带。
- 被取消的 `ctx` 原样返回 `ctx.Err()`，其余失败一律是分类过的 `*provider.Error`。

### 错误分类（`provider.Error`）

| 码 | 来源 | 中文提示 | 重试 |
|---|---|---|---|
| `model_auth` | 401 / 403（正文没提余额） | Key 无效或无权限 | 否 |
| `model_not_found` | 404 | 接口地址或模型名不对 | 否 |
| `model_quota` | 402，或 4xx / 流内 error 正文含余额、额度、欠费、`insufficient_quota`、`billing` 等关键词 | 模型服务余额不足或额度已用完 | **否** |
| `model_rate_limited` | 普通 429（不是钱的问题） | 模型服务请求太频繁 | 是 |
| `model_server` | 5xx，或流内 error 对象 | 模型服务出错 | 是 |
| `model_unreachable` | 超时、拒绝连接、DNS、流空闲超时 | 连不上模型服务 | 是 |
| `model_bad_response` | 流中途断开（可重试）；不是 OpenAI 流 / 无法解析（不可重试） | 回复中途断开 / 回复无法解析 | 前者是 |
| `model_context_limit` | 400 且正文含 context length / maximum context / too long / 上下文 | 对话上下文已超过模型上限 | 否，但走“强制压缩后重试一次” |
| `model_bad_request` | 其它 4xx | 模型服务拒绝了请求（状态码），请检查模型名，或换一个支持工具调用的模型 | 否 |
| `model_not_configured` | 还没填接口地址或模型名 | 还没有设置模型 | 否（界面引导去设置） |

**余额类关键词先于“可重试”判断**：这类错误不会几秒后自己好，重试只让用户多等，也避免把 402 误导成“请检查模型名”（D-40）。上游原文只进日志，**不会**出现在给用户 / 模型的文案里。重试策略（2 次、2 秒 / 4 秒、未出字才重试）见 [turn-lifecycle.md](turn-lifecycle.md)。

### 思考模式（H1e 实测）

测试环境：一个 OpenAI 兼容网关上的 DeepSeek V4 flash 模型，非流式两步实验 + 真实流式客户端两轮工具历史。结果：思考参数不传（默认就在思考）/ `thinking: enabled` / `thinking: disabled` 三种情况下，**第二步不回传 `reasoning_content` 都返回 200**，工具循环不受影响。所以：

- 客户端**不解析也不回传** `reasoning_content`，没有实现 `replayReasoning`（有测试断言不泄漏）。
- **限制要说清楚**：官方 `api.deepseek.com` 没有测过（没有它的 Key）。pi 给 DeepSeek 设了 `requiresReasoningContentOnAssistantMessages`，说明官方端点在思考模式下**可能**要求回传。若有用户直连官方、思考模式下工具回合报 400 且文本提到 `reasoning_content`，再做：服务配置加 `replayReasoning`（按 baseURL 自动识别）、`Message` 加 `ReasoningContent` 并在流解析里读取、只在同一模型同一回合内回传、换模型丢弃——改动都在 provider 与 `sidecar/internal/agent/compact.go` 的历史组装里，不影响现有记录格式。
- 实验在默认跳过的测试 `sidecar/internal/agent/provider/p8_live_test.go`（`OT_P8_LIVE=1` 才联网，Key 只经环境变量，输出里替换为 `***`）。

### Key 不外泄

- `agent.toml` 0600；接口只回 `hasKey`；会话导出只含记录，不含 Key；工具结果、事件流里没有 Key。
- 日志：provider 在写日志前把当前服务的 Key 精确替换成 `***`（防上游回显）；整条日志出口再过 `logsink` 的脱敏（Bearer、`sk-…`、`token=` 等，规则见 `platform/logging-security.md`）。没把 `agent.toml` 的 Key 登记进 `AddSecret`（Key 会在运行中被改，登记会过期）。
- 测试与基准用的真实模型 Key **只经环境变量**或本机回环代理的内存传入；`agent.toml` 里只写占位 Key，不落盘不打印。

### 内置服务商目录（models.dev 快照）

`sidecar/internal/agent/catalog/` 是 [models.dev](https://models.dev) 的 `api.json` 的裁剪快照，`go:embed` 进 sidecar（`catalog.json` ≤ 1 MB），由 `scripts/gen-model-catalog.py` 生成（来源、抓取日期、表结构与 models.dev 的 LICENSE 原文都在该目录的 `README.md`）。

- **内容**：只留有 `api` 地址（OpenAI 兼容）的服务商，每个只留 `id` / `name` / `api` / `env` / `doc`，每个模型只留 `id` / `name` / `tool_call` / `limit.context`；models.dev 里没有 `api` 的一方服务商（OpenAI、xAI、Groq、Mistral、Together、DeepInfra）由脚本里的小表补上地址；另加两个本机条目 Ollama（`http://127.0.0.1:11434/v1`）与 LM Studio（`http://127.0.0.1:1234/v1`，`local: true`，不要 Key）。
- **用途**：① 模型表单的服务商选择（置顶名单 `catalog.TopPinned`：DeepSeek、通义、Kimi、智谱、硅基流动、OpenRouter、OpenAI、Ollama、LM Studio，其余进「更多」）；② 设置导入按环境变量名反查服务商与地址（`catalog.ByEnv`，`platform/setup-import.md`）；③ 上下文窗口与「是否支持工具调用」（`catalog.ContextWindow`）。
- **上下文窗口的查表顺序**：用户设置 → 目录里该服务商该模型的 `limit.context` → 按模型名的内置表（`sidecar/internal/agent/compact.go:builtinContextWindow`）→ 兜底 131072。
- **不联网**：目录是编译进去的只读数据；重新生成是开发时的动作，不是运行时的更新。
- **署名**：MIT，Copyright (c) 2025 models.dev，见仓库根 `README.md` 的「许可证」一节。
- **国内用户优先国内站**：models.dev 给国内服务商的地址是国际站（百炼 `dashscope-intl`、Kimi `api.moonshot.ai`、硅基流动 `.com`），API Key 两边不通用，脚本把它们换成官方文档上的国内站（`https://dashscope.aliyuncs.com/compatible-mode/v1`、`https://api.moonshot.cn/v1`、`https://api.siliconflow.cn/v1`；DeepSeek 本来就是 `https://api.deepseek.com`，智谱 `https://open.bigmodel.cn/api/paas/v4`）。每个地址与 `/models` 都用 `curl -x http://127.0.0.1:7890` 实测过（401 = 地址与接口都在），出处链接写在脚本头部的注释里。
- **Perplexity 不进目录**：它没有 `GET /models`（实测 404），目录里给不出模型列表，一个空的下拉只会让人以为坏了。
- **按地址认服务商**（`catalog.ProviderFor`）：先比完整地址（忽略末尾斜杠与大小写），再比主机名 + 同一路径。**本机服务必须连端口一起比**：`127.0.0.1`、`localhost`、`[::1]` 都是「本机」，只看主机名的话 `localhost:8080` 会被当成 Ollama；`127.0.0.1` 与 `localhost` 当同一个程序，`[::1]`、`127.0.0.2` 与任何别的端口都不算。远程的 `api.deepseek.com:443` 与 `api.openai.com/v1/x` 仍按主机认。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 配置结构、多服务、校验、原子写 | `sidecar/internal/agent/config.go` | `sidecar/internal/agent/config.go:Config`、`sidecar/internal/agent/config.go:Service`、`sidecar/internal/agent/config.go:Config.normalized`、`sidecar/internal/agent/config.go:ConfigStore.Put`、`sidecar/internal/agent/config.go:SecureBaseURL` |
| 切换服务 | `sidecar/internal/agent/config.go` | `sidecar/internal/agent/config.go:Config.Activate`、`sidecar/internal/agent/config.go:Config.SaveService`、`sidecar/internal/agent/config.go:Config.DeleteService` |
| 客户端、流解析、缓存 key 降级 | `sidecar/internal/agent/provider/client.go` | `sidecar/internal/agent/provider/client.go:Client.Chat`、`sidecar/internal/agent/provider/client.go:Client.readStream`、`sidecar/internal/agent/provider/client.go:pickCall`、`sidecar/internal/agent/provider/client.go:DefaultIdle` |
| 错误分类 | `sidecar/internal/agent/provider/errors.go` | `sidecar/internal/agent/provider/errors.go:Error`、`sidecar/internal/agent/provider/errors.go:Retryable`、`sidecar/internal/agent/provider/errors.go:ErrFor`、`sidecar/internal/agent/provider/errors.go:aboutQuota` |
| 用量归一 | `sidecar/internal/agent/provider/usage.go` | `sidecar/internal/agent/provider/usage.go:Usage.UnmarshalJSON` |
| 消息与工具类型 | `sidecar/internal/agent/provider/types.go` | `sidecar/internal/agent/provider/types.go:Message`、`sidecar/internal/agent/provider/types.go:ToolDef` |
| 测试连接 | `sidecar/internal/agent/runtime.go` | `sidecar/internal/agent/runtime.go:Runtime.Test` |
| HTTP 接口 | `sidecar/internal/api/agent_http.go` | `sidecar/internal/api/agent_http.go:handleAgentConfigPut`、`sidecar/internal/api/agent_http.go:handleAgentConfigTest`、`sidecar/internal/api/agent_http.go:saveService`、`sidecar/internal/api/agent_http.go:agentConfigView` |
| 日志脱敏 | `sidecar/internal/logsink/logsink.go` | `sidecar/internal/logsink/logsink.go:Redact` |
| 设置界面（服务列表、表单、草稿） | `app/src/components/agent/SetupGuide.vue`、`app/src/utils/agentConfigForm.ts`、`app/src/utils/agentConfigDraft.ts`、`app/src/utils/modelOptions.ts` | `app/src/utils/agentConfigDraft.ts:readModelDraft`、`app/src/utils/modelOptions.ts:modelOptions` |
| 服务商卡片与模型列表 | `sidecar/internal/api/agent_models.go` | `sidecar/internal/api/agent_models.go:handleAgentPresets`、`sidecar/internal/api/agent_models.go:handleAgentPreset` |
| 本机模型探测 | `sidecar/internal/agent/discover/discover.go` | `sidecar/internal/agent/discover/discover.go:Detector.Detect` |

## 数据

- `agent.toml`（见上）；`contextWindow` 在服务上，`cacheKey` 与步数上限在顶层。
- 助手记录的 `ui.service`（服务 id）、`ui.model`、`ui.attempts`（见 [records-traceability.md](records-traceability.md)）。
- 日志：`<数据目录>/logs/sidecar.log`（5 MB × 3 份，0600，脱敏）。

## 设计取舍

- **自写客户端、不用 SDK**：B1 任务书的约束是不新增第三方依赖、模型接口用标准库手写；手写也便于精确控制流式解析、供应商差异（缺 id、缺 index、私有字段）与错误分类。
- **不预置服务商/Key**（U2，2026-12-17 随 O1c 细化为「不预填、只给卡片」）：用户要求不预填 Key 与内容；用户保存什么就列什么，本地 Ollama 同样只是 Key 留空。目录只提供模板与模型元数据。表单从**内置目录**（models.dev 快照，见上）选服务商时，选的只是模板（地址、环境变量名、文档链接），不预填 Key、不保存任何东西；目录不含任何 Key。
- **目录用快照、不用运行时请求**：models.dev 是只读的公开数据，MIT；构建时裁剪入库可离线可用、可审计，也不必让应用一启动就访问外网。
- **镜像字段而不是改全部读取点**：运行时与老接口继续读顶层字段，多服务只在配置层处理。
- **非 https 只准回环**：既允许 Ollama，又不让 Key 明文走出本机（R1 F5）。
- **分类错误 + 白名单重试**，不做“所有错误都重试”（D-40）。
- **思考模式不回传**：实测不需要，不为没证据的需求加复杂度；条件写在上面，出现再做（P8）。
- 出处：D-40。

## 改动时注意

- 动 `errFor` / `aboutQuota` 要跑 `sidecar/internal/agent/provider/errors_test.go`（`TestD40ErrorClasses`）：402、带余额关键词的 429 / 403 必须是 `model_quota` 且不可重试。
- 新增服务商兼容开关（如 `replayReasoning`）：放在 `Service` 上并按 baseURL 自动识别，provider 与 `sidecar/internal/agent/compact.go` 的历史组装一起改，注意不改变已存记录的格式、不破坏缓存前缀。
- 新增配置项要加到 `normalized` 的钳制里，并决定是否出现在 `agentConfigView`（Key 永远不出现）。
- 任何会把 Key 写进日志或事件的新代码都要经过 `Redact` 或 provider 的 `redact`，并加测试。
