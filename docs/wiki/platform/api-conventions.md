---
title: HTTP 接口约定
summary: 鉴权（X-Token、受限凭证）、CORS 放行头、错误响应的几种形状与错误码、流式（SSE、ndjson）、契约快照，以及加一个接口要做的清单。
code:
  - sidecar/internal/api/server.go
  - sidecar/internal/api/agent_cred.go
  - sidecar/internal/api/actor.go
  - sidecar/internal/api/tools_http.go
  - sidecar/internal/api/agent_http.go
  - sidecar/internal/api/mcp.go
  - sidecar/internal/api/mcp_agent.go
  - sidecar/internal/api/playlists.go
  - sidecar/internal/api/downloads.go
  - sidecar/internal/api/search.go
  - sidecar/internal/api/contract_test.go
  - sidecar/internal/api/cors_headers_test.go
  - sidecar/internal/tools/errors.go
  - sidecar/internal/sse/hub.go
  - app/src/api.ts
related: [00-overview.md, platform/architecture.md, platform/logging-security.md, platform/testing.md, agent/tools.md]
updated: 2026-12-17
---

# HTTP 接口约定

## 是什么 / 用户看到什么

sidecar 在 `127.0.0.1:<随机端口>` 上提供一个本地 HTTP 接口，前端、MCP 桥、命令行都通过它工作。用户看不到这一层；它出问题时用户看到的是「无法读取本地数据库」之类的提示。这页是**接口的公约**：你新写或修改接口时必须遵守，前端（`app/src/api.ts`）和测试（契约快照）都依赖它。

## 规则

### 鉴权

1. **主令牌 `X-Token`**：sidecar 启动时随机生成（16 字节的十六进制，`sidecar/internal/api/agent_cred.go:randomToken`），经 ready 行交给壳，壳交给前端。每个接口请求带 `X-Token` 头。**例外**：浏览器的 `<audio>`、`<img>`、`EventSource` 不能自带请求头，所以 `/api/stream`、`/api/cover`、`/api/events`、`/api/agent/events` 要用查询串 `?token=`（其实所有走 `auth` 的接口都认它，只有这几个会这样用；`sidecar/internal/api/server.go:Server.auth`；前端 `app/src/api.ts:streamUrl`、`eventsUrl`、`agentEventsUrl`）。令牌比较一律常量时间（`tokenEq`）。
2. **闸门分三档**（`sidecar/internal/api/server.go` 与 `sidecar/internal/api/agent_cred.go`）：

   | 闸 | 条件 | 用在 |
   |---|---|---|
   | 无 | 不要令牌 | `/healthz`；CORS 预检（OPTIONS） |
   | `auth` | 只验主令牌 | 其余全部业务接口 |
   | `toolAuth` | `auth`，**另外**接受外部 agent 受限凭证 | `/api/tools`、`/api/tools/call` |

3. **没有授权闸**：没有激活与功能分档，也就没有 402 / 403 的授权错误（[business/startup.md](../business/startup.md)）。
4. **外部 agent 受限凭证**（D-31）只被 `/mcp` 与 `/api/tools*` 接受；其它所有接口对它一律 401，也不接受它放在 `?token=`。用它调 `/api/tools/call` 时声明 `source:"app"` 会得到 403 `source_denied`；总开关「外部 agent」关闭时得到 403 `mcp_disabled`。详见 [logging-security.md](logging-security.md)。
5. **`/mcp` 不是浏览器接口**：带 `Origin` 头的请求一律 403，CORS 中间件对它**不回应预检**（`withCORS` 里 `/mcp` 直接放行到下游），所以网页不可能跨域调它。
6. **来源 `source`**：工具接口的调用者分 `app`、`mcp`、`cli`。带 `Origin` 的请求（浏览器）只能是 `app`，否则 403 `source_denied`（`sidecar/internal/api/tools_http.go:toolSource`）。

6a. **设置导入只给界面**（O1a）：`POST /api/setup/inspect` 与 `POST /api/setup/apply`（`sidecar/internal/api/setup.go:Server.setupRoutes`）只认主令牌，也不做成 agent 工具：改了模型服务或拿到 Key 就等于拿到了用户的账号，模型与外部 agent 都不许。两个接口的响应永远不含 Key（只有 `hasKey`），请求体从不记日志。见 [setup-import.md](setup-import.md)。同理，**会用 Key 的辅助接口只认主令牌**：`POST /api/agent/config/test`，以及列模型名的 `POST /api/agent/models`（它拿 Key 去问服务，响应与日志都不含 Key，见 [model-services.md](../agent/model-services.md)）。
6b. **隐藏参数只给测试**：`--plugin-allow-loopback`（插件能访问回环）只在 e2e 里打开，出厂的 sidecar 不带；启用时日志里有一行说明。不为测试在接口里加字段或路由。

### CORS

7. 放行的来源（`sidecar/internal/api/server.go:corsOriginAllowed`）：`tauri://localhost`、`http(s)://tauri.localhost`、`http://localhost:1420`、`http://127.0.0.1:1420`、`https://localhost`、`http://localhost`，以及任何以 `://localhost` 或 `://tauri.localhost` 结尾的来源。其余来源不回 `Access-Control-Allow-Origin`，浏览器自会拦下。**纯浏览器调试时 vite 必须开在 1420 端口**。
8. 放行的请求头：`X-Token, Range, Content-Type, X-OpenTone-Session, X-OpenTone-Actor`；放行的方法：`GET, POST, PUT, DELETE, OPTIONS`；暴露的响应头：`Content-Range, Accept-Ranges, Content-Length`。
9. **前端新增任何自定义请求头，必须同时加进 `withCORS` 的放行列表**，否则浏览器在预检时就拦掉请求，Go 的单测（直接调处理器）发现不了。D-42 就是这样：0.5.0 加了 `X-OpenTone-Session` / `X-OpenTone-Actor` 却漏了放行，助手建歌单整条链路被拦。现在 `sidecar/internal/api/cors_headers_test.go:TestCORSAllowsEveryXHeaderMentionedInFrontendSource` 会扫描 `app/src` 里写出的全部 `X-*` 头并要求预检放行。
10. **不要用 `PATCH`**：预检只放行上面五个方法，加宽会改契约快照。要“改一部分”就用 `PUT`（歌单改名、会话改名都这样：`agent_http.go` 同时注册了 `PATCH` 与 `PUT`，前端用 `PUT`）。

### 谁在写（`*_by`）

11. 会改库的接口用 `sidecar/internal/api/actor.go:actorOf` 取操作者：请求头 `X-OpenTone-Session`（合法会话 id，`^[A-Za-z0-9_-]{1,64}$`）优先，其次 `X-OpenTone-Actor`（`cli`、`system`、`mcp`、`mcp:<URL 转义的客户端名>`），都没有就是 `user`，写进行的 `created_by / updated_by / deleted_by`（[data-store.md](data-store.md)）。工具调用按来源取（`Server.actorFor`）。

### 错误响应的形状

接口的错误响应有四种形状，**调用方要按接口所属的族判断，不要假设统一**：

| 族 | 形状 | 例 |
|---|---|---|
| 业务接口（绝大多数） | 纯文本，`http.Error`，状态码表示类别 | 400 `missing q`、404 `没有这个歌单`、405 `method`、409 `默认歌单不能删除`、500 / 502 原因文本 |
| 鉴权与门禁 | JSON `{"error": "<代码>"}` | 401 纯文本 `unauthorized`；403 `mcp_disabled`；409 `mapping_required` |
| 工具与 agent 接口 | JSON `{ "ok": false, "error": {"code","message","hint"} }` | `/api/tools/call`、`/api/agent/*`、`/api/tools/songs`。**工具跑了但失败**仍是 HTTP 200 + `ok:false`；400 / 403 / 404 / 409 / 429 / 500 表示请求本身被拒（`sidecar/internal/api/tools_http.go:handleToolCall`、`sidecar/internal/api/agent_http.go:agentFailure`） |
| MCP | JSON-RPC 2.0；协议错误用 `-32xxx`，工具失败是成功的 result 加 `isError:true` | `sidecar/internal/api/mcp.go:rpcToolError` |

稳定错误码（`sidecar/internal/tools/errors.go`，**只增不改名**，客户端会按它分支）：`invalid_args`、`unknown_tool`、`permission_off`、`ref_expired`、`ui_offline`、`ui_timeout`、`rejected`、`mapping_required`、`not_found`、`unsupported`、`upstream_failed`、`rate_limited`、`too_many`、`invalid_state`、`internal`、`source_denied`。`message` 是给用户和模型看的一句中文，`hint` 是下一步；**两者都不得带上游原文、路径或密钥**，原文只进日志（`sidecar/internal/api/tool_errors.go:errUpstream`、`errInternal`）。模型服务的错误码另有一组 `model_*`（`sidecar/internal/agent/provider/errors.go`），以及 agent 的 `busy`、`no_turn`，见 [agent/model-services.md](../agent/model-services.md)。

下载失败还有一组 `errorCode`（`vip_required`、`ffmpeg_missing`……，`sidecar/internal/download/errorcode.go`），前端 `app/src/utils/downloadStatus.ts` 与工具侧 `downloadCodeText` 用同样的中文。

### 流式

12. **SSE `/api/events`**：下载与导出的唯一实时通道。先发 `snapshot {downloads, exports}`，再发 `task`（完整任务，`kind` 区分下载 / 导出）与 `removed {id}`，每 15 秒一条 `: keepalive`。订阅者落后 64 条被丢事件时，追上后补发一次新的 `snapshot`，保证最终一致（`sidecar/internal/sse/hub.go:ServeSSE`）。前端 `app/src/utils/events.ts:connectEvents` 指数退避重连，每次重连以 `snapshot` 起头，所以不需要另外拉列表。
13. **SSE `/api/agent/events`**：sidecar 向窗口下发“指令”（`command` 事件：`{id, op, args, source, session?, by?, idempotency_key?}`），窗口执行后 `POST /api/agent/ack {id, ok, result|error}` 回执。没有订阅者时指令直接失败 `ui_offline`；超时 10 秒（`playlist.delete`、`download.confirm`、`plugin.install`、`plugin.uninstall` 等要用户确认的 70 秒），超时返回 `ui_timeout` 并提示“可能已执行，先查询”（D-39；`sidecar/internal/api/mcp_agent.go:dispatchToUI`、`agentOpTimeout`）。命令带 `idempotency_key` 时按（key, op, 参数哈希）去重，同一个 key 的重试不会再下发一条（D-50；`sidecar/internal/api/mcp_command_key.go:commandJoin`）。
14. **ndjson 回合流**：`POST /api/agent/sessions/{id}/messages` 的响应是 `application/x-ndjson`，一行一个事件，回合结束即结束；断线不取消回合，`GET …/events` 从头重放并继续跟随（`sidecar/internal/api/agent_http.go:streamTurn`）。回合进行中再发消息返回 **202** `{ok, queued:true, text}`（排队，H1c），不是 409。
15. **ndjson 流式搜索** `GET /api/search?stream=1`：每个平台一行 `searchResult`（带累计 `rank`），最后一行 `{"done":true}`（`sidecar/internal/api/search.go:handleSearch`）。
16. 流式响应一律 `Cache-Control: no-store`，写完一行就 `Flush`。

### 契约快照

17. `sidecar/internal/api/contract_test.go:TestContractSnapshots` 用一台假平台的 sidecar 把约 120 个请求（含各种错误、预检、凭证矩阵）的**状态码、Content-Type 与响应体**逐一写进 `sidecar/internal/api/testdata/contract/<名>.golden`，每次测试对比。随机 id、时间戳、绝对路径会被抹成 `<id>`、`<createdAt>`、`<path>`。
18. **改了任何响应的字段、状态码、错误文案，这个测试必然失败。** 确认是有意的改动后：`cd sidecar && go test ./internal/api -run Contract -update`，再看 `git diff sidecar/internal/api/testdata/contract` 里的每一处是否都是你要的。这个 diff 就是对前端与外部调用者的契约变更说明。

## 流程：一个受保护请求

```mermaid
flowchart TD
  R["请求到 withCORS"] --> P{"是 /mcp?"}
  P -- 是 --> M["handleMCP：拒绝带 Origin；验受限凭证或主令牌；MCP 开关"]
  P -- 否 --> O{"预检 OPTIONS?"}
  O -- 是 --> N["204 + 放行头"]
  O -- 否 --> A{"auth：X-Token 或 ?token= 是主令牌?"}
  A -- 否 --> U["401 unauthorized"]
  A -- 是 --> H["处理器"]
```

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 路由表、CORS、闸 | `sidecar/internal/api/server.go` | `New`（路由）、`withCORS`、`corsOriginAllowed`、`Server.auth`、`writeJSON` |
| 受限凭证与 `toolAuth` | `sidecar/internal/api/agent_cred.go` | `Server.toolAuth`、`Server.isAgentToken`、`Server.rotateAgentToken` |
| 操作者 | `sidecar/internal/api/actor.go` | `actorOf`、`Server.actorFor`、`Server.putBy` |
| 工具 HTTP | `sidecar/internal/api/tools_http.go` | `Server.handleTools`、`Server.handleToolCall`、`toolSource` |
| 应用内 agent 接口 | `sidecar/internal/api/agent_http.go` | `Server.agentRoutes`、`agentFailure`、`streamTurn` |
| 向窗口下发指令 | `sidecar/internal/api/mcp_agent.go` | `Server.dispatchToUI`、`Server.handleAgentEvents`、`Server.handleAgentAck` |
| 歌单按操作接口 | `sidecar/internal/api/playlists.go` | `Server.registerPlaylistRoutes`、`writePlaylistErr` |
| SSE | `sidecar/internal/sse/hub.go` | `Hub`、`ServeSSE` |
| 契约快照与 CORS 预检测试 | `sidecar/internal/api/contract_test.go`、`sidecar/internal/api/cors_headers_test.go` | `TestContractSnapshots`、`TestCORSPreflightAllowsEveryCustomHeaderTheFrontendSends` |
| 前端出口 | `app/src/api.ts` | `req`、`ApiError`、`openAgentNdjson`、`searchStream` |

## 数据

接口层自己不存数据。小的 JSON 状态走 `GET/PUT /api/state/{key}`（键名 `^[a-z][a-z0-9_-]{0,63}$`，请求体上限 8 MB，落 `kv` 表，见 [data-store.md](data-store.md)）。请求体上限：歌曲类 1 MB、状态与歌单类 8 MB。

## 设计取舍

- **错误形状没有统一**：业务接口沿用早期的纯文本，改它们会动全部前端；工具与 agent 接口一开始就按 `{ok, error:{code,message,hint}}` 设计，因为模型需要稳定的代码和下一步提示。统一是代价很大的契约变更，要做就一次性改契约快照。
- **受限凭证而不是单一令牌**（D-31）：只有一种凭证时，所有“只给应用”的约束都只能靠请求自报的来源；窗口自己的请求又没有可信的 Origin，区分不开。
- **歌单改为按操作的接口，`PUT /api/library` 变 405**（D-41、R-43）：整表覆盖让前端内存里的旧副本盖掉助手刚写的内容。
- **回合进行中再发消息 202 排队而不是 409**（R-44）。

## 改动时注意：加一个接口的清单

1. **想清楚闸**：默认用 `auth`；要对外部 agent 开放就做成工具（见 [agent/tools.md](../agent/tools.md)），或挂在 `toolAuth` 下。
2. 在 `sidecar/internal/api` 里按域放文件（见 [architecture.md](architecture.md)），在 `New` 或该域的 `registerXxxRoutes` 里注册；写操作用 Go 1.22 的 `"METHOD /path/{id}"` 形式。
3. 会改库的：取 `actorOf(r)` 传给 store；删除走软删（[data-store.md](data-store.md)）。
4. 返回错误按所属的族写：业务接口用 `http.Error`，工具 / agent 接口用 `writeAgentErr` 与稳定错误码；**不要把上游原文塞进响应**。
5. 前端：在 `app/src/api.ts` 加一个函数（含类型），页面和 store 只调它。要新的请求头？先加进 `withCORS` 的放行列表。
6. 把典型请求和每种错误加进 `contractCase` 列表，`-update` 生成快照，审 diff。
7. 流式接口：设 `Content-Type`、`Cache-Control: no-store`，每行 `Flush`，监听 `r.Context().Done()`；不要因客户端断开就取消后台的长任务（agent 回合不取消）。
8. 跑 `cd sidecar && go vet ./... && go test -race ./...` 和 `cd app && npx vue-tsc --noEmit && npx vitest run`。
