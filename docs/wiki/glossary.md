---
title: 术语表
summary: OpenTone 全项目术语：业务（换源、映射、试用、待映射、候选、来源组…）、数据（软删、*_by）、agent（会话、回合、轮、待处理输入、隐藏记录、审批模式、受限凭证…），每条指向详细页面。
code:
  - sidecar/internal/api/substitute.go
  - sidecar/internal/store/softdelete.go
  - sidecar/internal/agent/runtime.go
  - sidecar/internal/tools/tool.go
  - app/src/utils/queue.ts
related: [INDEX.md, business/playback-substitute.md, business/source-maps.md, business/queue.md, business/library.md, agent/turn-lifecycle.md]
updated: 2026-12-16
---

# 术语表

按主题分组；每条先给定义，再给出处。词条在 wiki 里的写法以这里为准。

## 产品与进程

- **sidecar**：本机 Go 服务，全部业务所在（平台适配、播放代理、下载、存储、agent 运行时）。只监听 `127.0.0.1`，用主口令（`X-Token`）鉴权。桌面由 Tauri 壳拉起为子进程，手机是进程内的 Go 库。见 [business/startup.md](business/startup.md)。
- **壳 / Tauri 壳**：`app/src-tauri` 的 Rust 薄壳：拉起并守护 sidecar、把地址和口令交给界面、提供系统能力（选目录、通知、在 Finder 显示）。
- **主口令 / token**：sidecar 每次启动随机生成的口令，只在内存里，重启即失效；界面凭它访问全部 `/api/*`。区别于**受限凭证**（见下）。
- **平台 / 音源**：音乐来源。OpenTone 只随包自带一个 Jamendo（首次启动自动装上），其它音源都来自用户导入的**音源插件**（一个插件可以带一个或多个音源）；清单、能力（`caps`）以 sidecar 的注册表为准（`/api/platforms`），每个音源是一个独立的 provider。歌曲、歌单、映射、`song_ref`、下载记录、`config.toml` 的 `platforms` / `platformOrder` 用的平台 id 都是**音源 id**。见 [platform/providers.md](platform/providers.md)、[platform/plugins.md](platform/plugins.md)。
- **启用平台 / 平台优先级**：用户在搜索框下或设置页勾选的平台，以及它们的先后顺序（`config.toml` 的 `platforms`、`platformOrder`）。搜索排序、换源候选的次序都按它。见 [business/settings-data.md](business/settings-data.md)。
- **App 模式 / Agent 模式**：界面的两种布局；Agent 模式是独立的全窗口助手界面，右侧有**音乐区**。存 kv `ui_mode`。
- **音乐区**：Agent 模式右侧的面板（代码标识符仍叫 workspace），标签：正在播放 / 歌单 / 榜单 / 下载 / 待确认；助手改动会在这里回显并可撤销。见 [agent/ui-integration.md](agent/ui-integration.md)。
- **窗口**：已打开的 OpenTone 界面。歌单与播放的写操作由窗口执行（sidecar 下发指令、窗口回执），因此「没有窗口」是一种错误状态（`ui_offline`）。
- **音源插件**：用户（或用户让 AI）安装的一个 JS 文件，里面有一个或多个音源（`@api 1` 一个、`@api 2` 多个），每个音源跑在 sidecar 的 goja 沙箱里、对上层是一个 provider。安装、升级、卸载、确认按插件；「停用」= 整个插件不运行；平台开关按音源 id，只管它参与搜索。单音源插件（`@api 1`）的音源 id 就是插件 id。见 [platform/plugins.md](platform/plugins.md)。
- **插件设置项**：插件声明、用户在「设置 → 音源」里填的值（可能是 Cookie），只存本机 `plugin-settings.json`，不给模型看。

## 搜索、播放与换源

- **rank / 排序视图**：sidecar 随搜索结果返回的 `{order, groups}`：`order` 是 `[平台, 该平台 songs 下标]` 的全局顺序，`groups` 是合并重复的分组。前端只按它取歌，不自己排。见 [business/search.md](business/search.md)。
- **合并重复**：同一首歌（规范化歌名 + 歌手）在不同平台的版本合成一行，组内第一个是主条目，可播的优先。
- **降权 / 隐藏**：过滤规则的两种动作。降权 = 排到未降权的歌之后（换源时分数压到 150 以下）；隐藏 = 从结果和候选里去掉。隐藏优先于降权。见 [business/filter-rules.md](business/filter-rules.md)。
- **过滤规则**：「条件 → 隐藏 / 降权」；关键词与歌曲黑名单被当作内置规则一起评估。
- **换源**：一首歌在原平台无权播放或取流失败时，到其它启用平台找同一首歌来播。**公开、可撤回、不静默**（硬规则）：每次都提示，用户可拒绝。见 [business/playback-substitute.md](business/playback-substitute.md)。
- **自动换源门槛 150**：标题相同（100）+ 至少一位共同歌手（50）的候选才会被自动选用；更弱的和非原版录音只留在候选里供手选（`sidecar/internal/provider/match.go:AutoSubstituteMinScore`）。
- **映射（正式映射）**：「原曲 → 目标版本」的确认关系，存 `source_maps`。以后播这首直接用目标；**下载只认正式映射**。见 [business/source-maps.md](business/source-maps.md)。
- **试用**：自动换源选用、尚未确认的版本，存 `source_map_trials`。试用期内每次都播同一版本；用户确认、或开了「自动确认」后到期，才转成映射。试用不算映射。
- **待映射 / 待确认**：播放时碰到无权或播不出、尚无确认版本的歌，存 `source_map_pending`。「待映射」页的三个标签是 试用中 / 待确认 / 已映射。
- **候选**：为某首原曲搜到的其它平台版本，原始结果存 `match_candidates`（7 天内新鲜），读出时再按规则、可播性、平台优先级过滤排序。
- **重新匹配**：强制重搜候选（无视新鲜度并覆盖），可批量，由后台 worker 逐首执行。
- **自动确认**：设置项（`autoConfirm`，默认关，`autoConfirmHours` 默认 24）。开启后到期的试用自动转映射；这是「不静默换源」唯一的例外，且必须用户明确打开。
- **换版本**：随处可用的弹层，给原曲手选一个版本并确认成映射。

## 队列与歌单

- **播放队列**：接下来要播的歌，三种模式（列表循环 / 单曲循环 / 随机）。见 [business/queue.md](business/queue.md)。
- **来源组 / `QueueOrigin`**：队列里一批歌的来源 `{key, kind, title}`；同一 `key` 的歌始终相邻，追加会接到该组末尾。`kind`：`session`、`toplist`、`playlist`、`album`、`library`、`recent`、`manual`。
- **追加 / 下一首播放 / 播放全部**：追加 = 接到来源组末尾（或新建组）；下一首播放 = 插在当前歌后并入其组；播放全部 = 替换整个队列，只剩一个组。
- **我的歌单 / 默认歌单**：用户自己的歌单；`id = default`、名「我的歌单」的那张不能删。见 [business/library.md](business/library.md)。
- **按操作写**：歌单的每次变更是一个操作（建、改名、删、加歌、移歌、重排），由前端排队按序发给 sidecar；不再整表覆盖。
- **排序方式**：歌单的显示顺序（默认 / 最近添加 / 歌名 / 歌手 / 时长），只影响显示，不改存储顺序。
- **重名编号**：新建或改名撞名时自动加「 2」「 3」。

## 数据

- **软删**：业务删除一律只标记 `deleted_at` / `deleted_by`，读取时只看存活行；级联（删歌单连带它的歌用同一个 `deleted_at`）。**软删的数据不恢复**：再加同一首歌、再建同名歌单都是新行，撤销也是「新建」。例外：`source_maps` 与内部 kv 物理删除；删下载时勾选「同时删除文件」会物理删文件。见 [business/library.md](business/library.md)、platform/data-store.md。
- **`*_by`（`created_by` / `updated_by` / `deleted_by`）**：记在业务行上的「谁改的」：用户 `user`、助手会话 id、外部 agent `mcp:<客户端>`、命令行 `cli`、系统（导入、迁移、后台）`system`。不建变更日志表。
- **kv / 状态键**：表 `kv` 里的小 JSON 状态（播放队列、界面模式、音乐区宽度等），经 `/api/state/{key}` 存取。
- **契约快照**：`sidecar/internal/api/testdata/contract` 下的接口响应基线，改响应后用 `-update` 重生成并检查 diff。

## agent

- **工具注册表**：`sidecar/internal/tools` 里每个工具只定义一次（名称、说明、手写 schema、风险、执行函数），应用内 agent、MCP、命令行共用。见 [agent/tools.md](agent/tools.md)。
- **来源（source）**：一次工具调用从哪来：`app`（应用内 agent）、`mcp`、`cli`。关卡 `tools.Decide` 按来源和设置过关。
- **风险**：工具的四档：`read`、`write`、`destructive`、`download`。
- **`song_ref`**：sidecar 对「平台 + 歌曲 id」哈希出的短引用（形如 `s_` + 12 位），模型只用它指代歌曲；内存在前、SQLite 表 `song_refs` 在后，30 天没被签发或解析过的清掉，最多 2 万条。过期返回 `ref_expired`。
- **给模型的 / 给界面的结果**：工具可返回两份结果，模型拿精简版，界面（`tool_result` 事件与存档）拿完整版。
- **会话（session）**：应用内助手的一段对话，存 `agent_sessions` / `agent_messages`；歌单行上的 `*_by` 可以是会话 id，让助手能回头读当时的对话。见 [agent/records-traceability.md](agent/records-traceability.md)。
- **回合（turn）**：从用户一条消息到助手终止（完成、步数用完、被截断、取消、失败）的整个过程。一个会话同一时刻只有一个回合；所有会话合计同时最多 3 个。见 [agent/turn-lifecycle.md](agent/turn-lifecycle.md)。
- **轮（round）**：模型的一次回复，可含多个并行工具调用。步数按轮计：每回合最多 8 轮、单轮最多 12 个调用、整回合最多 60 次调用（`sidecar/internal/agent/runtime.go:DefaultMaxRounds`）。
- **收尾（wrap-up）**：步数用完后，在历史末尾追加一条隐藏提示，再给一轮只许调 `show_songs`，之后 `tool_choice: none` 用文字收尾。
- **终止原因 `reason`**：`completed` / `limit`（步数用完，界面显示「继续」）/ `truncated`（回复被截断）/ `cancelled` / `failed`。
- **待处理输入 / 插话**：回合进行中用户再发的消息：不报错，进入该会话**唯一的一条待处理输入**（只在 sidecar 内存里），在模型下一轮请求前作为普通用户消息落库，或在回合结束时开启新回合；用户按停止则退回输入框。
- **隐藏记录**：写进对话但不在聊天界面显示的记录：收尾提示、用户在歌曲卡片上的操作（`card_action`）、用户撤销（`undo`）。模型下一次请求时读到，界面据此恢复卡片状态。
- **建议操作（`actions`）**：`show_songs` / `present_songs` 卡片上模型建议的按钮（存为歌单、加入歌单、播放、加入队列、下载，最多 4 个）；用户点击前什么都不执行，所以不走审批。`present_songs` 的按钮按调用来源的 `[mcp]` 开关过滤（`allowWrite` / `allowDownload`），被禁的不下发。
- **审批模式**：应用内助手的写操作策略：`readonly`（只给读工具）、`ask`（默认，改动都在对话里确认）、`auto`（写直接执行，删除类和大批下载仍确认）。5 分钟不答视为拒绝。
- **窗口执行与回执**：歌单与播放的写工具把指令经 `/api/agent/events` 下发给窗口，窗口执行后 `POST /api/agent/ack`。回执三态：成功、确定没执行（`ui_offline`）、可能已执行（`ui_timeout`，不要直接重做，D-39）。
- **幂等键**：写类工具可选入参 `idempotency_key`（1–64 个可见 ASCII）。同一个（来源, 工具名, key）10 分钟内只执行一次，重复调用返回第一次结果并带 `replayed: true`；窗口也不会收到第二条同样的命令。期内同一个 key 换了参数不执行也不重放，返回 `idempotency_conflict`。重试同一次操作带同一个 key，换操作换 key。不带 key 时与以前一样（D-50）。
- **呈现（`present_songs`）**：外部来源（`mcp` / `cli`）把一批歌作为清单卡投到 OpenTone 窗口的工具；窗口用与 `show_songs` 同款的卡片显示，不携带、不读写任何会话，按钮仍由用户点击（R-51）；`[mcp]` 开关关掉的建议按钮不下发，回执的 `dropped_actions` 说明。见 [agent/tools.md](agent/tools.md)。
- **受限凭证**：外部 agent（MCP 桥、命令行）用的凭证，每次启动随机、不是主口令；只能访问 `/mcp` 与 `/api/tools*`，来源固定为 `mcp` / `cli`，不能自称 `app`（D-31）。存在 `mcp-runtime.json`（0600）。见 [agent/mcp-cli.md](agent/mcp-cli.md)。
- **MCP 桥**：`opentone-sidecar mcp` 子命令，把外部 agent 的 stdio JSON-RPC 转给正在运行的 sidecar 的 `/mcp`。
- **上下文窗口 / 压缩（compaction）**：按模型上下文窗口把更早的历史成块压缩（预计输入超过窗口 75% 时压到 40% 以下；回合中超过 95% 紧急压缩），以 `role=compaction` 记录落库。历史只追加，系统提示和工具清单会话内固定，以最大化缓存命中。见 [agent/context-cache.md](agent/context-cache.md)。
- **模型服务**：用户保存的 OpenAI 兼容服务（接口地址、模型名、Key、可选上下文窗口），存 `agent.toml`，一个为当前使用；没有预置。见 [agent/model-services.md](agent/model-services.md)。
