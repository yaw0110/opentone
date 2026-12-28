---
title: 设置导入（识别、检查、确认）
summary: 一个文件或一段文本怎么认成音源插件与模型服务（沿用 MusicFree 清单、W3C SRI、LiteLLM、.env 等公开约定），以及随包 Jamendo 的 {"builtin":"jamendo-cc"} 输入；插件项带它的音源清单（一个插件可以带多个音源）；两个只认主令牌的接口 POST /api/setup/inspect 与 /api/setup/apply，暂存与上限；界面上的可复用导入控件、全应用唯一的导入确认框与结果，以及 Key 不出 sidecar 的规则。
code:
  - sidecar/internal/plugin/builtin.go
  - sidecar/internal/setup/setup.go
  - sidecar/internal/setup/models.go
  - sidecar/internal/setup/stage.go
  - sidecar/internal/api/setup.go
  - sidecar/internal/plugin/manager.go
  - sidecar/internal/agent/config.go
  - sidecar/internal/agent/catalog/catalog.go
  - app/src/api.ts
  - app/src/stores/setup.ts
  - app/src/ui/setupImport.ts
  - app/src/ui/SetupImportDialog.vue
  - app/src/ui/SetupImportControl.vue
  - app/src/components/settings/PluginSection.vue
  - app/src/components/NoSources.vue
related: [platform/plugins.md, agent/model-services.md, platform/api-conventions.md, platform/logging-security.md]
updated: 2026-12-19（一个插件多个音源：插件项带 sources）
---

# 设置导入（识别、检查、确认）

## 是什么 / 用户看到什么

用户把别人给的一个文件（`.js`、`.json`、`.zip`、`.toml`、`.yaml`、`.env`、`.txt`）或一段文本、一个 https 链接交给应用，应用自己认出里面是什么——音源插件、插件清单、模型服务——然后**一个确认框逐项列出**，用户勾选后一次装好，结果逐项写明成功或失败的原因。没有这个文件的用户照常逐个添加。随包的 Jamendo 也走这一条：`{"builtin":"jamendo-cc"}` 读取 sidecar 里 `go:embed` 的源码，`origin` 为 `builtin`，来源显示「随 OpenTone 附带」。规格（对外承诺的形状与规则）在 `docs/PLUGIN-SPEC.md` §7.6；这页讲实现，界面部分在「界面」一节（O1b）。

输入也可以是一串加密的配置码（`OTC1_…`，`sidecar/internal/setup/code.go:OpenCode`）：先解开，再按里面的文本识别，见 platform/open-link.md。

两个接口：

| 接口 | 作用 |
|---|---|
| `POST /api/setup/inspect` | 识别 + 逐个检查插件；结果放进暂存，返回确认框要显示的一切。输入四选一：`{text}` / `{data, filename}` / `{url}` / `{builtin}` |
| `POST /api/setup/apply` | 只装/存勾选的项，逐项给结果；暂存用掉即失效 |

**只有界面能调**：两个接口都是 `s.auth`（只认主令牌，外部 agent 的受限凭证 401，`routes_auth_test.go` 的守卫盯着），而且**不是 agent 工具**：AI 与外部 agent 都不能通过导入改模型服务或拿到 Key（密钥只存在本机、只给界面看的硬规则）。

## 规则

### 认出什么（`sidecar/internal/setup/setup.go`、`sidecar/internal/setup/models.go`）

1. **纯函数**：输入字节 + 文件名，输出「插件源码若干 / 待下载的链接若干 / 模型服务若干 / 没认出的项（带原因）」。不联网、不执行插件代码；文件名只用于显示。
2. **插件**：一个文本里有一个 `// ==OpenTonePlugin==` 头 = 一个插件；多个头 = 多个插件合并在一个文件（按**开始注释头、且上一行不是结束注释头**的行切段；第一个头之前的内容归第一段）。每段用 `plugin.ParseFile` 校验——`@api 1`（一个音源）或带 `// ==OpenToneSource==` 段的 `@api 2`（一个插件多个音源）都认；插件项的 `Sources` 是它带的音源，`Hosts` 是各音源 hosts 的并集。每段单独校验、单独算 sha256——段的 sha256 等于该段单独成文件时的 sha256。`builtin` 输入不经过识别器，直接取 `plugin.BuiltinSource(id)`（目前只有 `jamendo-cc`），未知 id 返回 400「没有这个随 OpenTone 附带的音源」。
3. **zip**：以 `PK\x03\x04` 开头。包内 `.js` 按上一条处理；`.json` / `.yaml` / `.yml` / `.toml` / `.env` / `.txt` / `.properties` / `.conf` / `.cfg` / `.ini` 按清单、再按模型服务的规则处理；其余计「没认出」，不递归解包。
4. **插件清单**：顶层有 `plugins` 数组（形状来自 MusicFree 的订阅清单，见 `docs/PLUGIN-SPEC.md` §7.6）。`desc` 是这次导入的名字；每项 `name` / `version` 只用于显示（以插件文件自己的头为准），`integrity` 是可选、本项目的 W3C SRI 写法。链接只收 https；**zip 里的清单可以用包内相对路径**指向包内的 `.js`（只在包内解析，绝不写文件），并核对那一项的 `integrity`。
5. **模型服务**：`.env` 风格的环境变量（可带 `export`、引号、注释行、README 式的 `# OPENAI_API_KEY=…`）→ 1 个服务，服务商与地址按变量名到目录里反查（`DEEPSEEK_API_KEY` → `https://api.deepseek.com`），没有通行的模型名变量所以通常「待选模型」；LiteLLM 的 `model_list` → 每项 1 个，`openai/` 之类前缀去掉，`os.environ/XXX` 视为没带 Key；本项目的 `agent.toml`（`[[services]]`）→ 每项 1 个；另认几种松散 JSON（`base_url` / `apiKey` / `model`、这种对象的数组、`{"providers":{…}}`），字段名不分大小写与下划线。
6. **上限按实际字节算**，不信压缩包头部的声明：条目数先读文件末尾的 end-of-central-directory 记录（EOCD，`zipEntryCount`），超过 64 个就**在解析中央目录之前**拒绝；然后逐个解压，`io.LimitReader` 截到「1 MB + 1 字节」与「16 MB 减去已读的」两者的较小值——单条实际超过 1 MB、或这一条会让总量超过 16 MB，都在解压途中就停住，不把整条读进内存（`readEntry` 的 `budget` 参数，测试 `TestZipBombStopsAtTheByteBudget`）。所以声明大小撒谎的 zip 与高压缩比的 zip 炸弹都一样被截住。输入 ≤ 16 MB；插件 ≤ 32 个、模型服务 ≤ 32 个，超了整包拒绝并说明。非 UTF-8 文本拒绝（带 BOM 的照常认）。认不出时说人话并列出认得的形态。
7. **地址**：`http` 只许回环（与 `agent.SecureBaseURL` 同一条规则），地址里不能带用户名口令；一条坏项进 `skipped` 并给原因，同一批的其余项照常。

### 检查插件（`sidecar/internal/plugin/manager.go:Manager.InspectBatch`）

8. 每个插件仍走现有的检查（整份文件解析、**逐音源**沙箱加载、算每个音源的能力与要访问的网站、判断 install / upgrade / reinstall / downgrade 与升级增删 / 接管），各自有自己的 `stageId`。**一批单独占暂存**：单个检查（手动装、AI 工具）最多 20 个（`maxStages`）、超了丢最旧——只丢单个检查；批量导入的一批既挤不掉也挤不掉别人，检查过程中也从不删自己的，所以 32 个一批能整批装。同时最多留 4 批（`MaxBatches`）；**再来一批整批拒绝**（`ErrTooManyBatches`，「还有几次导入没有确认，先确认或等它们过期」），任何时候都不会用新的一批淘汰还没过期的旧批：确认框里列着的必须还能装（D-51）。
9. 清单里的 https 链接先取回再检查。插件文件 ≤ 1 MB；链接指向 zip 时 ≤ 16 MB，下回来按上面第 3～4 条的规则再认一遍（里面的插件、清单、模型都算）。下载走 `Manager.FetchMany`：规则同插件下载（10 秒、≤ 3 次跳转、不许本机与内网），**最多 4 个并发**，一个一个清单的全部下载共用一个 60 秒的时限；`integrity` 不符的、下载失败的进 `skipped`，各自只影响自己那一项。下载到的插件**保留来源链接**（`origin=url`、`sourceUrl` 与 `updateURL` 都是那个链接，头部写了 `@updateURL` 时更新地址以头部为准），zip 与清单里的也一样。
10. 一次导入里同一个插件 id 出现两次：保留版本高的（`CompareVersions`），另一个进 `skipped` 并写明保留了哪个版本。
10a. **来源**：`origin` 取 `file` / `url` / `text` / `builtin`（随包），插件表原样保存；确认框的来源文字与导入结果都按它显示。

### 暂存与 Key（`sidecar/internal/setup/stage.go`、`sidecar/internal/api/setup.go`）

11. 识别结果的暂存（`StageRegistry`）只在内存里：含模型的 Key，**不落盘、不进日志**；10 分钟过期（`setup.StageTTL`，与 `plugin.StageTTL` 一致），**用过即删**：`apply` 先取出暂存，同一次导入的第二次确认一律「已过期或已经用过」。
12. 响应里**永远没有 Key**，只有 `hasKey`；`duplicateOf` 给出地址与模型名都相同的已存服务的 id（地址比较忽略末尾斜杠与大小写），确认框据此标「将更新已有服务」。
13. `apply` 逐项执行、互不影响：插件经 `Manager.Install(stageId, actor)` 装（操作人取请求的 actor，界面即 `user`；装好默认启用走 `enableNewPlatform`），模型经现有的 `checkService` 校验后 `Config.SaveService` 保存。已存服务被更新时**导入没带 Key 就保留旧 Key**；不带 `activate` 时只有原本没有任何在用服务才把第一个设为在用。
14. 插件的 `settingsToFill` 列出仍然空着、也没有默认值的设置项（要填 Cookie、client id 的插件），界面提示去「设置 → 音源」填。它把插件**每个音源**的待填设置都算上；多音源时标签带上音源名（`甲音源：Cookie`），单音源仍是原来的纯标签。设置页每张卡的「待填写」标记与它一致。
14a. **确认框里可选的「测试」与「从服务取模型名」用的是这次导入带来的 Key**：`POST /api/agent/config/test` 与 `POST /api/agent/models` 认 `{stageId, index}`（`Server.stagedModel` 读暂存，不取走，所以之后照样能 `apply`），Key 只用一次、不出 sidecar。见 [model-services.md](../agent/model-services.md)。
15. 装完发**一次** `plugins` 事件（`action: imported`），窗口刷新一次列表。
16. 日志只记「导入了几个插件、几个模型、谁确认的」（`setup: imported 3/3 plugins, 1/1 models by user`），不记地址里的凭证与 Key，请求体从不记录；日志出口的 `logsink.Redact` 兜底。

## 流程

```mermaid
sequenceDiagram
  participant W as 窗口
  participant S as sidecar
  participant P as plugin.Manager
  participant A as agent.ConfigStore
  W->>S: POST /api/setup/inspect {text | data | url, filename}
  S->>S: setup.RecognizeWith（纯函数）
  S->>P: FetchPlugin（清单里的 https 链接）
  S->>P: InspectBatch（逐个沙箱检查，各自 stageId）
  S->>S: StageRegistry.Put（模型含 Key，10 分钟）
  S-->>W: {stageId, name, plugins[], models[]（hasKey / duplicateOf）, skipped[]}
  W->>W: 确认框：逐项勾选
  W->>S: POST /api/setup/apply {stageId, plugins[stageId], models[{index, model}], activate?}
  S->>S: StageRegistry.Take（用过即删）
  S->>P: Install(stageId, user) × N
  S->>A: checkService + SaveService × M
  S-->>W: {plugins[{id, ok, message, settingsToFill}], models[{index, ok, id}]}
  S-->>W: 事件 plugins {action: imported}
  W->>W: 结果：toast 一句 + 设置页列出失败原因与还要填的设置项
```

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 识别文本、zip、清单、插件切段 | `sidecar/internal/setup/setup.go` | `RecognizeWith`、`ParseManifest`、`Result.readZip`、`Result.splitPlugins`、`Result.addManifest` |
| 识别模型服务 | `sidecar/internal/setup/models.go` | `Result.readModelText`、`Result.readEnv`、`Result.readLiteLLM`、`Result.readAgentToml`、`Result.readLooseJSON`、`newModel` |
| SRI 校验 | `sidecar/internal/setup/models.go` | `IntegrityOK`、`integrityAlg` |
| 暂存 | `sidecar/internal/setup/stage.go` | `StageRegistry`、`Staged`、`StageTTL` |
| 两个接口 | `sidecar/internal/api/setup.go` | `Server.setupRoutes`、`Server.handleSetupInspect`、`Server.handleSetupApply`、`setupInspectView`、`Server.setupModels` |
| 批量检查与暂存上限 | `sidecar/internal/plugin/manager.go` | `Manager.InspectBatch`、`Manager.InBatch`、`Manager.pruneStagesLocked`、`MaxBatches`、`ErrTooManyBatches` |
| 链接下载 | `sidecar/internal/plugin/manager.go` | `Manager.FetchFile`、`Manager.FetchMany`、`MaxZipBytes`、`manifestDownloads`、`manifestTimeout` |
| 链接加进来之后的识别 | `sidecar/internal/api/setup.go` | `Server.recognizeWithLinks`、`Server.readZipLink` |
| 保存模型服务 | `sidecar/internal/agent/config.go` | `Config.SaveService`、`Config.Activate`、`agent.Service` |
| 服务商与地址 | `sidecar/internal/agent/catalog/catalog.go` | `ByEnv`、`ProviderFor`、`ContextWindow` |
| 前端接口与形状 | `app/src/api.ts` | `inspectSetup`、`applySetup`、`listStageModels`、`SetupInspectResult`、`SetupApplyRequest`、`SetupResult` |
| 一次导入的流程 | `app/src/stores/setup.ts` | `useSetupStore`、`useSetupStore.inspectFile`、`useSetupStore.inspectText`、`useSetupStore.inspectURL`、`useSetupStore.listModels`、`MAX_IMPORT_BYTES` |
| 确认框的状态（纯函数，有单测） | `app/src/ui/setupImport.ts` | `askSetupImport`、`setupImportRequest`、`importTitle`、`initialPicks`、`togglePick`、`selectedCount`、`selectedModels`、`isBlocked`、`setupSummary` |
| 确认框与结果 | `app/src/ui/SetupImportDialog.vue` | 勾选框、设为当前使用、没认出的项 |
| 导入控件（选文件 / 粘贴文本 / 从链接） | `app/src/ui/SetupImportControl.vue` | `IMPORT_ACCEPT`、`settle` |
| 入口 | `app/src/components/settings/PluginSection.vue`、`app/src/components/NoSources.vue` | `add`、`addKey`、`openImportFromHash`、`onImportClose` |
| 确认框里的「测试」与「从服务取模型名」 | `sidecar/internal/api/agent_http.go` | `Server.handleAgentConfigTest`、`Server.handleAgentModels`、`Server.stagedModel`、`listModelNames`、`modelNamesFrom` |

## 数据

- 不新建表。装好的插件写 `plugins` 表（含 `@updateURL` / `@downloadURL` 两列，迁移 12；`sources` 列，迁移 13）；模型服务写 `agent.toml` 的 `[[services]]`（0600）。
- 暂存只在内存：插件的 stage 在 `plugin.Manager.stages`，导入的暂存在 `Server.setupStages`，都在 10 分钟后消失。

## 设计取舍

- **不自创「配置包」格式**：能认现成格式就认（MusicFree 订阅清单、W3C SRI、LiteLLM `model_list`、OpenAI SDK 的环境变量名、models.dev 目录），OpenTone 不定义信封格式。压缩包只是「一堆普通文件」；「多个插件合并成一个文件」只为容错，不写进对外文档当推荐格式。
- **识别不执行代码、不联网**：只有插件检查会加载插件，走现有沙箱；链接下载走现有插件下载规则。
- **两个接口而不是一个**：确认框里的勾选要在服务端也成立（`apply` 只认列出的项），而且 Key 从「识别」到「保存」之间必须留在 sidecar。
- **批量的暂存与单个分开**：不改单个检查的语义（AI 工具的检查仍按 20 个封顶），只是让一批不被自己挤掉（D-51）。批次满了拒绝新的一次，而不是淘汰旧批：已摆在用户面前的确认框不能失效。
- **上限按实际字节**：zip 头部的声明是攻击者可控的，只按它计大小等于没设上限。
- **文件名只用于显示**：`filename` 不进 `origin`、不进更新地址；`origin=url` 与 `sourceUrl` 只来自真正下载的链接（#1）。
- **每批一次事件**：界面刷新一次列表，避免 32 次重载。
- 出处：D-51（暂存）、D-52（`ParseHeader` 在多插件文件里读到第一段）。

## 界面（O1b / R4）

一个控件、一个确认框，全应用只有这两个。

- **导入控件**（`app/src/ui/SetupImportControl.vue`）：三个入口「选择文件 / 粘贴文本 / 从链接」。选文件用 `<input type="file">`（`accept` = `.js,.json,.zip,.toml,.yaml,.yml,.env,.txt`；手机上就是系统文件选择器），**一次一个文件**（多选了就说「音源可以合在一个 .js 里，也可以都放进一个 .zip」），**按二进制读**，一律以 `{data: base64, filename}` 交给 `POST /api/setup/inspect`——是不是 zip 由 sidecar 认，前端只拦 16 MB（`MAX_IMPORT_BYTES`，与 `setup.MaxInputBytes` 一致）。粘贴文本以 `{text}`、链接以 `{url}`（只收 https，http 被 sidecar 拒并给出原因）。控件下面一行列出认得的格式，认不出时原因就显示在控件里。
- **入口**：
  - 设置 → 音源 →「添加音源」菜单：从文件 / 粘贴文本 / 从链接，以及「装上 Jamendo（CC 音乐）」（已装同版本时不显示，随包更新时「更新 Jamendo」；直接 `{builtin}` 走同一确认框）；前三个选中哪一个就打开同一个控件的那一路（从文件直接弹文件选择器）。单个插件只是「N=1 的一次导入」：不再走旧的 `PluginInstallDialog`（它只剩 AI 安装与外部 agent 请求安装在用）。
  - 还没有音源（`app/src/components/NoSources.vue`，搜索 / 榜单 / 歌单广场的空状态）：按钮「导入音源」**就地展开控件**，不再只是跳到设置页；旁边一个不显眼的链接「或者去设置里管理音源」去 `#/settings#plugin-import`，设置页看到这个 hash 会打开「添加音源」菜单（`PluginSection.vue` 的 `openImportFromHash`）。
- **确认框**（`app/src/ui/SetupImportDialog.vue`，挂在 `App.vue`，单例请求 `app/src/ui/setupImport.ts:askSetupImport`，模式同 `app/src/ui/pluginInstall.ts`）：标题「导入 N 个音源、M 个模型」，为 0 的部分不写。
  - 音源每行：勾选框、名称、版本、新装 / 升级 a → b / 降级 / 重新安装、功能、要访问的网站（升级时新增的标「新增」）、**需要填写的设置项**；带多个音源时另起一段逐个音源列出名字、id、能力、网站（新增的标「新增」）与设置项，并列出升级新增 / 移除的音源、会接管的已装单音源插件；「更多」展开作者、说明、来源（本机文件 / 链接 / 清单第几项）、将访问的网站与校验码。
  - 模型服务每行：勾选框、名称（主机）、模型名、「带 Key / 不带 Key」（本机服务写「不需要 Key」）、「将更新已有服务」、单选「设为当前使用」、可选的「测试」，以及「更多」里的接口地址与上下文。**输入里没有模型名时（`needsModel`）**：一个输入框（`datalist`，选中或手填都行）加「从服务取模型名」（`POST /api/agent/models`，用这次导入的 Key 问服务）；取到就按服务给的名单给候选，取不到（服务不列、连不上、超时）就说原因并让人手填。**没填名字不能勾、也不计入按钮的数字**；填上名字自动勾上，清空又取消。
  - 默认勾选：除了**降级**和**没有模型名**的模型服务，全部勾上；按钮「导入所选（N）」，一项都没勾时不能点。
  - 没认出的项折叠列出原因；保留第三方代码警示；手机上（`base.css` 的 `.dialog`）是底部面板，列表滚动、按钮常驻底部。
- **结果**：全部成功给一条 toast（「已导入 3 个音源、1 个模型，模型已经在用」——只有现在真的在用才这么写）；有失败时 toast 是错误色且不自动消失，设置页的「音源」一节同时列出每项失败的原因，**成功的已经生效**。导入的插件若还有空着、没有默认值的设置项（要 Cookie、client id 的），设置页在这一节顶部提示「刚导入的「X」（Cookie）还要填写设置才能用：点它的「⋯ → 设置」填」。
- 导入后刷新：`plugins` 事件与 `useSetupStore` 自己的刷新都会重读插件列表、`/api/platforms` 与平台开关，窗口只刷一次。
- **导入带模型且用户从没选过界面模式时，导入成功后切到 Agent 并写 kv `ui_mode`**（O1d R9，`useSetupStore` 里动态调 `useUiStore().adoptAgentMode()`；用户已经选过就不动）。确认框与结果本身仍只负责装音源、存模型、给出结果。

## 改动时注意

- 加一种模型服务的形态：在 `models.go` 里加一个 `read*` 函数和 `readModelText` 里的一个分支，并补表驱动测试；新形态若带 Key，Key 只能进 `setup.Model.Key`（JSON 里是 `-`）。
- 改响应形状要更新契约快照（`internal/api/contract_test.go` 的 `setup_*` 用例）与确认框（`app/src/api.ts` 的形状、`app/src/ui/setupImport.ts` 的纯函数、`app/src/ui/SetupImportDialog.vue`）。
- 加一个导入入口：只放 `SetupImportControl`，流程走 `useSetupStore`——不要在入口里自己调 `inspectSetup` / `applySetup`，否则会出现第二个确认框。
- `POST /api/agent/models` 现在支持 `{stageId, index}`（导入确认框）、`{serviceId}` 与 `{baseURL, apiKey}`（模型表单，O1c 用）；O1c 的表单接这一条时只加调用方，接口不用改。
- **e2e 里「从链接」**：e2e 不联网，只验 http 被拒与取不到时说得出原因；取回清单与 zip 的成功路径由 Go 测试覆盖（`internal/api` 的 setup 测试用 httptest）。不为测试在 sidecar 里加替身。
- 不要在 `setup` 包里读文件、发请求或 `log.Printf`：Key 会经过这里。
- `docs/PLUGIN-SPEC.md` §7.6 是对外承诺，先改那里再改这里。
