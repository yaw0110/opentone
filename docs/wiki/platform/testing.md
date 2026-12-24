---
title: 测试体系
summary: Go 单测与 -race、vitest、契约快照、守卫测试、CORS 预检测试、wiki-check、浏览器 E2E（Playwright 双内核 + 临时目录 sidecar + 假模型）的写法与坑、真模型缓存基准。
code:
  - sidecar/internal/api/server_test.go
  - sidecar/internal/api/contract_test.go
  - sidecar/internal/api/cors_headers_test.go
  - sidecar/internal/api/agent_cred_test.go
  - sidecar/internal/api/downloaddir_guard_test.go
  - sidecar/internal/api/tools_http_test.go
  - sidecar/internal/api/cache_bench_test.go
  - sidecar/internal/api/d1_bench_test.go
  - sidecar/internal/store/softdelete_test.go
  - sidecar/internal/logsink/logsink_test.go
  - sidecar/internal/provider/fake.go
  - app/vite.config.ts
  - app/src/test/fakeLibraryApi.ts
  - scripts/cache-bench.sh
  - scripts/d1-token-bench.sh
  - scripts/wiki-check.sh
  - scripts/mcp-replay.sh
  - scripts/e2e/run.sh
  - scripts/e2e/README.md
  - scripts/e2e/fake/model.mjs
  - .github/workflows/ci.yml
related: [00-overview.md, platform/api-conventions.md, platform/data-store.md, platform/build-release.md]
updated: 2026-12-17
---

# 测试体系

## 是什么 / 用户看到什么

用户看不到测试，但每次升级能“东西一条不少”“助手建的歌单真的进了库”都靠它。OpenTone 的测试分五层，**从便宜到贵**：Go 与前端的单元测试、契约快照与守卫测试、浏览器端到端（E2E）、真模型基准、发版前的生产前端检查。**改完代码先跑前两层；改了界面行为必须跑第三层；发版跑全部。**

## 规则

1. **改完代码都要跑**（`CLAUDE.md`）：

   ```bash
   cd sidecar && go vet ./... && go test -race ./...
   cd app && npx vue-tsc --noEmit && npx vitest run
   scripts/wiki-check.sh
   ```

   CI（`.github/workflows/ci.yml`）只跑 `go vet` + `go test ./...`（**没有 `-race`**）与前端 `npm test` + `vue-tsc`；`-race` 与 `wiki-check` 靠本地。
2. **修缺陷先写能复现的测试**，再改代码，再记 `docs/DEFECTS.md`（硬规则）。测试在修之前必须失败。
3. **Go 单测直接调处理器（httptest），不经过浏览器**，所以**发现不了 CORS、预检、Cookie、渲染、时序类问题**（D-42 就是这样漏过去的）：涉及前端自定义请求头、流式、重连的改动，要靠 `cors_headers_test.go` 这类专门的测试和浏览器 E2E。
4. **测试不得写用户的真实目录**（下载目录、配置目录、`~/.workbuddy`），也不得使用真实的用户数据、真实的 Key：sidecar 一律 `--config` / `--data` 指到临时目录；**下载目录必须显式指到 `t.TempDir()`**——起测试 sidecar 的 config.toml 由 `sidecar/internal/api/tools_http_test.go:newTestConfig`（`api_test` 包的同一函数在 `sidecar/internal/api/server_test.go:newTestConfig`）写，缺了它 `downloadDir` 会回落到 `~/Music/OpenTone`（D-49），由 `sidecar/internal/api/downloaddir_guard_test.go:TestEveryTestServerGetsATempDownloadDir` 与 `sidecar/internal/api/downloaddir_guard_test.go:TestTestServerGetsATempDownloadDir` 守着；模型用假模型；需要真模型时 Key 只进环境变量（见「真模型基准」）。
5. **前端 vitest 是 node 环境**（`app/vite.config.ts` 的 `test.environment: "node"`，只收 `src/**/*.{test,spec}.ts`），**没有 DOM**，所以组件逻辑要抽成纯 `.ts` 再测（如 `app/src/ui/songRow.ts`、`app/src/ui/collapse.ts`）；组件的视觉与交互靠浏览器 E2E。

## 各层

### Go 单元测试

- 分布：`sidecar/internal/*` 每个包都有（`api` 最多），共约 90 个测试文件。`-race` 必开：回合、下载队列、SSE 中心都是并发代码。
- **替身**：`sidecar/internal/provider/fake.go:Fake` 是内存里的平台（可注入 `SearchFn`、`URLFn` 等），契约快照和绝大多数 API 测试用它。
- **起一个完整的 sidecar**：`sidecar/internal/api/server_test.go:newTestServer`、`sidecar/internal/api/tools_http_test.go:toolServer`；`t.TempDir()` 做配置与数据目录，config.toml 走 `newTestConfig(t, dir)`（它的 `downloadDir` 指向 `<dir>/downloads`，见 D-49，不要改回 `filepath.Join(dir, "config.toml")`）；`t.Cleanup` 关服务。
- **时间**：不要 `time.Sleep` 等到期。`Server` 有可注入的 `nowFn`（换源试用到期）。
- **下载测试**用本地 `httptest` 服务伺服假音频，不碰网络；ffmpeg 相关的在没有 ffmpeg 的环境里应跳过或走缺失分支。
- **有些测试会访问真实平台**（真实的搜索基准、`cache_bench`），默认用环境变量门控，不会在普通 `go test` 里跑。

### vitest

- 约 53 个测试文件，0.5.0 发版时 433 条，0.6.0 发版时 456 条。覆盖：store 的状态机（`player`、`library`、`agent`、`chat`）、纯逻辑工具（`utils/*`）、`api.ts` 的错误处理。
- **假接口** `app/src/test/fakeLibraryApi.ts` 照 sidecar 的规则写了一份假的歌单接口（软删、id 不重用、有效行内不重复，记录每次调用与操作者），用来在前端测“一次一个操作”“撤销是新行”。**sidecar 的规则变了，要同步这份假接口**。
- 平台相关（Android）的分支用设置 `navigator.userAgent` 来测（`app/src/platform.android.test.ts`），不需要真机。

### 契约快照

`sidecar/internal/api/contract_test.go:TestContractSnapshots` + `sidecar/internal/api/testdata/contract/*.golden`（约 120 个）。机制、`-update` 与“diff 就是契约变更说明”见 [api-conventions.md](api-conventions.md)。加了接口、改了响应，必然要更新它。

### 协议回放（`scripts/mcp-replay.sh`）

MCP 这条路由浏览器 E2E 覆盖不到（它走 stdio 桥，不开端口）。`scripts/mcp-replay.sh` 起一个一次性 sidecar（临时 config / data / HOME，不联网），把 `opentone-sidecar mcp` 接进去，用一份写死的 JSON-RPC 顺序扮演客户端跑 `initialize → tools/list → tools/call（成功两次）→ tools/call（故意把 song_refs 写成 song_ids）→ tools/call（缺 query）→ 不存在的工具`，再直接向 `/mcp` 问五种协议版本的协商。它检查的是**外部客户端看到的东西**：每个工具都有 `outputSchema`、`structuredContent` 与文本是同一份 JSON、出错时 `isError` + 文本 + `_meta["opentone.io/error"]` 里的 `code` / `fix`、未知工具是 `-32602` 且带 `unknown_tool`。改了 MCP 的信封（`sidecar/internal/api/mcp.go`、`mcp_errors.go`、`version.go`）就跑一遍，约 30 秒（含 `go build`）。

### 守卫测试

只要有人违反一条“全局规则”，这类测试就失败，**不是测某个功能**：

| 测试 | 守什么 |
|---|---|
| `sidecar/internal/store/softdelete_test.go:TestNoPhysicalDeletes` | 非测试源码里只许对 `source_maps`、`kv` 写 `DELETE FROM`（D-41） |
| `sidecar/internal/store/softdelete_test.go:TestOnlyKnownPlacesRemoveFiles` | 每个 `os.Remove` 所在文件必须登记并写明理由 |
| `sidecar/internal/api/cors_headers_test.go:TestCORSAllowsEveryXHeaderMentionedInFrontendSource` | 前端源码里出现的每个 `X-*` 头都要在预检放行（D-42） |
| `sidecar/internal/api/agent_cred_test.go:TestAgentCredentialMatrix` | 外部 agent 受限凭证的访问矩阵（D-31） |
| `sidecar/internal/logsink/logsink_test.go:TestRedact` | 脱敏规则（D-44 的三个用例在内） |
| `app/src/platformBoundary.test.ts` | `app/src` 里除 `platform.ts` 与测试外不得 `import @tauri-apps/*`（静态或动态，R-47） |
| `sidecar/internal/store/softdelete_test.go:TestUpgradeIsIdempotentAndAFreshDatabaseHasTheSameSchema` | 新库与升级库的列一致 |
| `sidecar/internal/api/downloaddir_guard_test.go:TestEveryTestServerGetsATempDownloadDir` | 测试里直接 `New(Options{...})` 的地方必须给 `downloadDir` 指到临时目录，否则回落到 `~/Music/OpenTone`（D-49） |
| `sidecar/internal/api/downloaddir_guard_test.go:TestTestServerGetsATempDownloadDir` | 共享辅助建出的 server 读回来的 `downloadDir` 确实在临时目录内（D-49） |
| `sidecar/internal/api/routes_auth_test.go:TestEveryRouteIsAuthenticated` | 新路由必须挂在 `s.auth` / `s.toolAuth` 下；缺令牌一律 401（列表里点名了设置导入的两个接口） |
| `sidecar/internal/api/setup_test.go:TestSetupRoutesAreAppOnly` | 设置导入只认主令牌：外部 agent 受限凭证与错误令牌都 401，也没有 agent 工具能调到它们（[setup-import.md](setup-import.md)） |
| `sidecar/internal/api/setup_test.go:TestSetupInspectNeverReturnsTheKey` | 设置导入的响应里永远没有 Key，只有 `hasKey`（对序列化后的响应做字符串断言） |
| `sidecar/internal/api/agent_models_test.go` | `POST /api/agent/models`：三个来源的 Key（导入暂存 / 已存服务 / 请求体）、几种 `/models` 写法的解析、服务拒绝时用模型客户端的错误码、超时、响应里没有 Key、只认主令牌 |
| `sidecar/internal/api/agent_models_test.go:TestAgentModelsLogsNoKey` | 列模型名时上游回显的 Key、地址查询串里的 Key 都不进日志 |
| `sidecar/internal/api/agent_models_site_test.go:TestAgentModelsListsALocalService` | 列模型名守的是模型服务自己的地址规则（`checkService`：https 任意、http 只许本机），不是插件的出口规则：本机的 Ollama / LM Studio 能列出模型 |
| `sidecar/internal/api/agent_models_site_test.go:TestAgentModelsRefusesRemoteHTTP` | 指向别处的 http 地址在发请求前就被拒；不跟随跳转，Key 只去用户给的地址 |
| `app/src/ui/setupImport.test.ts` | 导入确认框的纯函数：勾选与计数、降级默认不勾、`needsModel` 没填模型名不能勾也不能计数、结果怎么读（[setup-import.md](setup-import.md)「界面」） |
| `app/src/ui/SetupImportDialog.test.ts` | 真挂载确认框（jsdom）：标题、默认勾选、降级不勾、勾选框与「导入所选（N）」随点击变、`needsModel` 未填不能勾/不能导入、填名后可勾、取到的名单成为候选、设为当前使用随请求发出、测试结果 |
| `sidecar/internal/agent/discover/discover_test.go` | 本机模型探测：两端口并行、各自超时、垃圾响应不算、地址覆盖只换地址（R6） |
| `sidecar/internal/api/agent_models_test.go`、`sidecar/internal/api/agent_models_site_test.go` | 列模型名：三种 Key 来源、错误码、只认主令牌、超时、日志脱敏、出口规则（R6） |
| `sidecar/internal/agent/catalog/catalog_test.go` | 目录快照：可加载、体积、按环境变量反查、置顶顺序与模型 id 顺序、`tool_call`（R5） |
| `app/src/utils/agentConfigDraft.test.ts`、`app/src/utils/modelOptions.test.ts`、`app/src/components/agent/SetupGuide.test.ts` | 表单草稿卸载再挂载还在、保存后清空；模型列表优先级；`tool_call:false` 置灰；卡片顺序与地址（R5） |
| `app/src/stores/setup.test.ts` | 一次导入发出去的请求（文件走 base64、文本走 text、链接走 url、16 MB 先拦）、取消不 apply、结果与失败原因、设置页要提示的「还要填」 |
| `app/src/api.failure.test.ts` | 被拒的请求读得出原因：插件形状（`{message}`）与导入形状（`{ok:false,error:{message,hint}}`）都认 |

### wiki-check

`scripts/wiki-check.sh` 校验 `docs/wiki/**/*.md` 里的代码引用，只用 bash 3.2 + awk / grep / sed：

```bash
scripts/wiki-check.sh                 # 检查 docs/wiki 下全部 md；全部有效输出 OK、退出码 0
scripts/wiki-check.sh FILE.md …       # 只检查指定文件
scripts/wiki-check.sh --root DIR      # 指定仓库根（默认是脚本所在目录的上一级）
scripts/wiki-check.sh --selftest      # 自测：在临时目录造有效与失效的引用，期望全部放行 / 全部报出
```

它检查反引号包住的 `` `路径` ``、`` `路径:符号` ``（路径须以 `app/ sidecar/ scripts/ docs/ .github/` 开头）：路径必须存在；有符号时，符号（`Type.Method` 按点拆开，每一段）必须在该文件里作为完整单词出现；冒号后全是数字（行号）报错。**不检查**代码块里的、含空格或通配符的、不以上述前缀开头的片段，以及带 `<!-- wiki-check: skip -->` 的行。失效引用逐条输出 `文件:行号 → 引用 : 原因`，有失效时退出码 1。

### 浏览器 E2E

**为什么必须有**：Go 单测发现不了 CORS 预检（D-42）、WebKit 与 Chromium 的差异（D-36 只在 WebKit 出现）、真实的流式与重连时序、折叠与焦点这类界面行为。

**位置与入口**：`scripts/e2e/`（2026-12-14 收进仓库；用法、套件清单、端口与环境变量表、假模型关键字表见 `scripts/e2e/README.md`）。一条命令：

```bash
scripts/e2e/install.sh                 # 一次：npm ci（playwright 1.65.1）+ WebKit；下载浏览器可能要 HTTPS_PROXY
scripts/e2e/run.sh                     # 默认集合 × 两个内核，约 20 分钟（0.6.0：312 PASS / 0 FAIL，h1f 无真模型时 SKIP）；退出码 = 失败条数
scripts/e2e/run.sh h1c q1              # 只跑某几个套件；--browser chromium|webkit 只跑一个内核
scripts/e2e/run.sh prod                # 生产构建检查，不在默认集合
```

| 项 | 做法 |
|---|---|
| 编排 | `scripts/e2e/run.sh`：编 sidecar 到工作目录（默认 `${TMPDIR:-/tmp}/opentone-e2e`，`E2E_WORK` 可改，**在仓库外**）；每个「套件 × 内核」起一套全新环境 `run/<套件>-<内核>/{cfg,data,dl,shots,home}`；跑完结束全部进程；Ctrl-C 也会收尾（trap）。端口被占用时拒绝启动（`E2E_FORCE_KILL=1` 才杀占用者） |
| 浏览器 | Playwright 1.65.1。WebKit 用 Playwright 自带（`PLAYWRIGHT_BROWSERS_PATH`，默认在工作目录下）；Chromium 用本机 Chrome（`channel: "chrome"`）。**两个内核都要跑** |
| 前端 | vite dev 开在 **1420**（CORS 只放行它，所以套件只能串行），`VITE_SIDECAR_URL`、`VITE_SIDECAR_TOKEN` 指向测试 sidecar；`prod` 套件改用 `vite preview` 服务生产构建 |
| sidecar | 普通 `go build`，`--config <临时>/config.toml --data <临时>/data`，`downloadDir` 指临时目录；stdin 用 FIFO 撑住（不再用 `tail -f /dev/null`，不留 `tail`）；**`HOME` 指向 `run/<套件>-<内核>/home`（只给 sidecar 子进程），避免设置页写入 WorkBuddy 配置等 `os.UserHomeDir()` 操作碰真实用户主目录**。除 `welcome` 外，每个套件的 sidecar 都带隐藏参数 `--no-default-sources`（`run.sh` 的 `S_SEED=0`），保持「从零开始」的断言；`welcome` 设 `S_SEED=1`，走真实的首次启动自动装 Jamendo（O1f）。所有套件的 sidecar 还带隐藏参数 `--update-url`，检查更新指到假服务器的 `/update/latest`（默认 404，见 [update-check.md](update-check.md)），e2e 从不问 GitHub |
| 模型 | 一个假模型 `scripts/e2e/fake/model.mjs`（OpenAI 兼容流式，Node 无依赖），按用户消息里的关键字走剧情；`agent.toml` 只写占位 Key |
| 真模型 | `h1f` 套件经回环代理 `scripts/e2e/fake/keyproxy.mjs` 加 Key；`OT_KEY`、`OT_UPSTREAM`、`OT_MODEL` 只从环境变量读、无默认，缺一个就 SKIP |
| 端口 | vite 1420、sidecar 18951、假模型 18952、keyproxy 18996（固定） |
| 平台 | 真实平台的匿名搜索（`app`、`q1` 联网） |

**脚本结构**（新用例照这个写）：

- 公共库 `scripts/e2e/lib/`：`harness.mjs`（读 `OT_API`/`OT_TOKEN`/`OT_URL`/`SHOTS`/`DB`，启动浏览器、`check` 逐条输出 PASS/FAIL、`api()` 带令牌直接调测试 sidecar）、`agent-ui.mjs`（Agent 模式的 `open / say / waitIdle` 等）、`queue-seed.mjs`（造播放队列分组）。
- 套件 `scripts/e2e/suites/`：`app`、`agent`、`phone` 是 v0.3.0 起的界面用例（App 模式、Agent 模式、手机宽度；`phone` 在 2026-12-14 按 Fastctx 式外壳重写，见 [phone-shell.md](phone-shell.md)「测试」）；`q1`、`q1b`、`h1b`…`h1f` 是各期专项；`plugins` 是音源插件（P2，假数据插件 + 回环放行参数 `--plugin-allow-loopback`）；`models` 是模型表单（O1c：服务商卡片来自 `GET /api/agent/presets`、本机模型探测用隐藏参数指到假服务、一键「使用」后保存为在用；`S_MODEL=none`，没有 agent.toml）；`setup` 是设置导入的界面（O1b：从零开始——一个音源都没有，`S_SOURCES=0`，环境里只有一个假模型服务，导入的那些不是它；带回环放行——清单里的插件从本机假服务器下载；「从链接」只验 http 被拒与取不到）；`prod` 是生产前端检查。每个套件只打印 PASS/FAIL 行，`run.sh` 统计。
- `shots` 不是测试，是 README 截图的生成器（点名才跑，需要真模型的环境变量与 `SHOTS_PLUGINS`）：生产构建前端 + 真音源插件 + 真模型，在隔离的临时数据里截图到 `E2E_SHOTS_OUT`。每次真模型说法不同，截完要逐张看；不要整页截设置页（会露出下载目录的临时路径）。
- **交文件**：用 `page.waitForEvent("filechooser")` 拿到选择器，再 `FileChooser.setFiles({name, mimeType, buffer})`：字节原样到达页面（2026-12-17 两内核实测 zip 逐字节一致），走的是控件真实的读文件路径。
- **造状态**：用 `PUT /api/state/<键>` 直接写 `ui_mode`、`player`（队列分组种子）；用 `api("/api/agent/config", …)` 改审批模式；主题用 `context.addInitScript` 写 `localStorage["mh:theme"]`（`warm-white` / `ink-black` / `auto`；旧的 `feishu` / `feishu-dark` / `line` 已删除，写了等于跟随系统）；视口 1280×800、窄屏 390×844（手机断点 640px）。
- **查库**：直接 `sqlite3 "$DB" "SELECT …"` 验证落库与 `created_by` / `deleted_at`，比读界面可靠。
- **驱动 store**：dev 模式下可以 `page.evaluate(async () => { const { useLibraryStore } = await import("/src/stores/library.ts"); … })` 直接调 store 做连续快速操作（h1b）。
- **回归项**：每个界面用例都检查“无页面错误”（`page.on("pageerror")`）、“无横向滚动”（`document.documentElement.scrollWidth > window.innerWidth + 1`），截图存到 `$SHOTS`。

**已知的坑**（都踩过）：

1. **先等回合开始，再等回合结束。** 回合是异步的：发出消息后立刻查“停止”按钮是否还在，会误以为已结束。`waitIdle` 的写法：先轮询最多约 3 秒等“停止”按钮**出现**，再等它**消失**。
2. **步骤是折叠的。** 工具步骤组默认收起，断言里写在步骤里的文字会找不到；要么先点开（`.gtoggle`、步骤的 `.row`），要么直接查库里的 `agent_messages`（`json_extract(payload, '$.ui.name')`）。
3. **`$!` 不是目标进程的 PID。** `( tail -f /dev/null | sidecar ) &` 与 `nohup npx vite &` 里的 `$!` 是子 shell 或 `npx`，不是 sidecar / node 本身；收尾要按端口杀（`lsof -ti :18951 | xargs kill`），否则残留进程占着端口、`tail` 占着输出管道（脚本看起来“卡住”）。
4. **收尾要彻底**：关掉 sidecar、vite、假模型，不要留临时库在 `$TMPDIR` 以外的地方。
5. **WebKit 报错而 Chromium 静默**：D-42 里预检失败时 WebKit 抛 `Fetch API cannot load … access control checks`，Chromium 只是静默失败；所以“Chromium 过了”不代表过了。
6. **选择器优先用角色与可访问名**（`getByRole("textbox", { name: "消息" })`、`getByRole("button", { name: "停止" })`），界面文案改了才会立刻暴露；文案有变动时批量改脚本。
7. **等待用条件不用固定睡眠**，固定 `sleep` 只用于“动画结束”这类不可观察的事件（脚本里仍有不少，是首轮写法留下的）。
8. 假模型的脚本按**用户消息里的关键字**决定剧情（找歌 / 建歌单 / 播放 / 删除歌单 / 很多步骤 / 慢速 / 断流 / 报错，以及各期加的多步任务、无限任务、503 重试、卡片任务等）；**新功能需要新剧情就加新关键字**。

**收进仓库时（2026-12-14）顺带修掉的测试问题**：`app` A04/A10 与 `agent`/`phone` 的选择器跟着 U1/U2 的界面改名更新；`h1d` 读假模型回复要等回合结束、回合中点卡片按“下一步交给模型”判断；`q1` 删掉手机宽度的队列抽屉用例（手机上队列入口在全屏正在播放页，由 `q1b` 覆盖）；`prod` 不再把导航中断的请求与超过 5 MB 被拒的封面（`sidecar/internal/api/cover.go:maxCoverBytes`）算作失败。

### 真模型基准

`scripts/cache-bench.sh [基线提交]`：用真模型跑一个固定的 7 回合会话（找歌、展示、建歌单、加歌、查歌单），本地转发代理逐次记录 `prompt_tokens` 与缓存命中，输出整体命中率（不计第一次请求）；给了基线提交就在临时 worktree 里用同一份 `sidecar/internal/api/cache_bench_test.go` 再跑一遍作对比。只在设了 `OPENTONE_CACHE_BENCH=1` 时才跑（`TestCacheBench`）。**Key 只经环境变量传入**：`OPENTONE_BENCH_BASE_URL`、`OPENTONE_BENCH_MODEL`、`OPENTONE_BENCH_API_KEY`，不打印、不落盘；`agent.toml` 里只写占位 Key。0.5.0 的结果：v0.4.1 命中率 94% → 当前 95%。`scripts/d1-token-bench.sh` 是另一个不需要 Key 的对比（一轮对话发给模型的字符数，假模型回放，`d1_bench_test.go`）。

### 发版前

生产前端逐页检查（`scripts/e2e/run.sh prod`）见 [build-release.md](build-release.md)；能编过不等于能用，必须再点一遍页面。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 起测试 sidecar | `sidecar/internal/api/server_test.go` | `newTestServer`、`newTestConfig` |
| 带假平台的测试 sidecar | `sidecar/internal/api/tools_http_test.go` | `toolServer`、`newTestConfig` |
| 测试下载目录守卫 | `sidecar/internal/api/downloaddir_guard_test.go` | `TestEveryTestServerGetsATempDownloadDir`、`TestTestServerGetsATempDownloadDir` |
| 契约快照 | `sidecar/internal/api/contract_test.go` | `TestContractSnapshots`、`updateGoldens`、`formatContract` |
| CORS 预检 | `sidecar/internal/api/cors_headers_test.go` | `preflightAllowed` |
| 守卫 | `sidecar/internal/store/softdelete_test.go` | `physicalDeleteAllowed`、`removeAllowed` |
| 假平台 | `sidecar/internal/provider/fake.go` | `Fake` |
| 前端假接口 | `app/src/test/fakeLibraryApi.ts` | — |
| 真模型基准 | `scripts/cache-bench.sh`、`sidecar/internal/api/cache_bench_test.go` | `TestCacheBench` |
| wiki 引用校验 | `scripts/wiki-check.sh` | `check_ref`、`selftest_run` |

## 设计取舍

- **契约快照而不是逐接口断言**：快照让“任何响应变化都可见”，代价是更新时要审 diff；我们接受这个代价，因为前端、MCP、命令行都依赖这些形状。
- **守卫测试扫源码**：违反全局规则的往往是**别人新写的代码**，靠评审记不住；让测试扫 `DELETE FROM`、`os.Remove`、前端的 `X-*` 头，规则就跟着代码走。
- **测试的下载目录靠 `newTestConfig` + 扫源码守卫，而不是在 `TestMain` 里全局改 `HOME`**（D-49）：全局改 `HOME` 能让测试“不落进真实音乐库”，但缺陷被藏起来（测试照样不设 `downloadDir`，换个包或去掉 `TestMain` 就复发），也拦不住别处写 `~/.workbuddy`、配置目录；扫源码的守卫会把改法直接指到新增的那处 `New(Options{...})`。E2E 那边是子进程，仍然给 sidecar 单独的 `HOME`。
- **E2E 脚本进仓库、一条命令重跑**：以前散在临时目录，每期要重新发现上面那些坑；收进 `scripts/e2e/` 后端口、路径、令牌都参数化，假模型合成一个。代价是套件依赖界面文案，改文案要同步改脚本。
- **假模型而非真模型做回归**：快、免费、剧情可控、可注入 503 与断流；真模型只用来测缓存命中和质量，成本高且不稳定。

## 改动时注意

- 新增接口：加 `contractCase` 并 `-update`；新增前端请求头：先放行 CORS，`TestCORSAllowsEveryXHeaderMentionedInFrontendSource` 会提醒你。
- 新增会 `os.Remove` 的代码或 `DELETE FROM`：要先过守卫（[data-store.md](data-store.md)）。
- 新增会起 sidecar 的测试：config 用 `newTestConfig(t, dir)`，不要直接 `filepath.Join(dir, "config.toml")`；`downloaddir_guard_test.go` 的守卫会失败并提示改法（D-49）。
- 改了 `sidecar` 的歌单规则：同步 `app/src/test/fakeLibraryApi.ts`。
- 改了 wiki 页里的路径或符号名：跑 `scripts/wiki-check.sh`。
- 想加一个浏览器用例：放进 `scripts/e2e/suites/`，复用 `scripts/e2e/lib/` 的 `open / say / waitIdle`；需要新剧情就在 `scripts/e2e/fake/model.mjs` 加关键字并更新 README 的关键字表；在 `run.sh` 的套件表里登记；两个内核都要过。
