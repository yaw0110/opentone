# 浏览器端到端测试（scripts/e2e）

Playwright 驱动**浏览器里的前端 + 真实编译的 sidecar + 假模型**，双内核（Chromium 用本机 Chrome，WebKit 用 Playwright 自带）。
Go 单测直接调处理器，发现不了 CORS 预检（D-42）、WebKit/Chromium 差异（D-36）、流式与重连时序、折叠与焦点这类问题，这里补上。
背景与写法见 `docs/wiki/platform/testing.md` 的「浏览器 E2E」。**改了界面行为就跑，发版必跑，WebKit 必测。**

## 前置条件

- macOS（只在这里验证过；Linux 理论可行，Chrome 要自己对）。
- 命令：`node`（20+）、`npm`、`go`、`sqlite3`、`lsof`、`curl`；本机装了 Google Chrome。
- 前端依赖：`cd app && npm ci`（脚本用 `app/node_modules/.bin/vite`）。
- 端口 1420、18951、18952、18996 必须空闲（1420 是 vite 的固定端口：sidecar 的 CORS 只放行 `http://localhost:1420`，所以**所有套件只能串行**）。被占用时脚本拒绝启动并告诉你是谁；`E2E_FORCE_KILL=1` 让它直接结束占用者。

## 安装（一次）

```bash
scripts/e2e/install.sh          # npm ci（playwright 1.65.1，见 package-lock.json）+ playwright install webkit
# 本机下载浏览器要走代理：
HTTPS_PROXY=<代理地址> scripts/e2e/install.sh
```

浏览器装到 `PLAYWRIGHT_BROWSERS_PATH`（默认 `$E2E_WORK/browsers`，在仓库外）。`run.sh` 发现缺依赖或缺 WebKit 会自己调 `install.sh`。
`node_modules/` 在 `scripts/e2e/` 下，被仓库根 `.gitignore` 的 `node_modules/` 忽略。已经有一份浏览器缓存就设 `PLAYWRIGHT_BROWSERS_PATH` 指过去，免得重下。
不想用本机 Chrome：`E2E_CHROMIUM_CHANNEL= INSTALL_CHROMIUM=1 scripts/e2e/install.sh`，之后跑的时候同样设 `E2E_CHROMIUM_CHANNEL=`（置空，改用自带 Chromium）。

## 怎么跑

```bash
scripts/e2e/run.sh                          # 默认集合，两个内核，跑完汇总，退出码 = 失败条数（上限 125）
scripts/e2e/run.sh h1c q1                   # 只跑这几个套件
scripts/e2e/run.sh --browser webkit h1c     # 只用一个内核（chromium | webkit | both）
scripts/e2e/run.sh prod                     # 生产构建检查（不在默认集合里，要点名）
scripts/e2e/run.sh --list                   # 列出套件
ONLY='B0[1-3]' scripts/e2e/run.sh --browser chromium agent   # 只跑 app/agent/phone 里 id 匹配的用例
```

每个「套件 × 内核」各起一套**全新**环境：`<工作目录>/run/<套件>-<内核>/{cfg,data,dl,shots,home,*.log}`，起 sidecar（普通 `go build`，编到 `<工作目录>/bin`）、vite（dev，1420）、假模型，跑完全部杀掉。
**sidecar 子进程的 `HOME`、`USERPROFILE`、`APPDATA`、`XDG_CONFIG_HOME` 都指向 `<工作目录>/run/<套件>-<内核>/home`**（启动前建好；只给 sidecar，vite、假模型与套件脚本仍用真实 `HOME`）。原因是设置页的「写入 ~/.workbuddy/mcp.json」（`POST /api/mcp/install`）与 `clientsetup.WorkBuddyPath()` 走 `os.UserHomeDir()`：e2e 里点一下写入就会改真实的 `~/.workbuddy/mcp.json`。隔离后写的是工作目录里的 `home/.workbuddy/mcp.json`，`app` 套件直接读这个文件断言；下载目录等本来就由 `--config`/`--data` 指定，不依赖 `HOME`。
除 `welcome` 外，每个套件的 sidecar 都带隐藏参数 `--no-default-sources`（`suite_cfg` 里 `S_SEED=0`）：真实应用首次启动会自动装上随包的 Jamendo，而这些套件要从零开始断言音源数量。只有 `welcome` 套件设 `S_SEED=1`，用真实的首次启动行为检查「已自带 Jamendo」与手动装卸。
全默认集合两个内核约 20 分钟（大部分是套件里的等待，env 启停每次约 10 秒）。

- 实时输出在终端，同时存 `<工作目录>/logs/<套件>-<内核>.log`；汇总存 `<工作目录>/last-summary.tsv`；截图在 `run/<套件>-<内核>/shots/`。
- **交文件**：`page.waitForEvent("filechooser")` + `FileChooser.setFiles({name, mimeType, buffer})`，字节原样到达（两内核实测），走控件真实的读文件路径。
- 失败的用例（app / agent / phone）自动截一张 `…-FAIL.png`。
- 脚本崩溃（没有 FAIL 行但退出码非 0）、没有任何检查输出、套件超时（`E2E_SUITE_TIMEOUT`，默认 900 秒）都按 1 条失败算。
- 中断（Ctrl-C）也会收尾：sidecar、vite、假模型都结束。检查：`lsof -iTCP:1420 -sTCP:LISTEN` 应为空。

## 套件

「PASS/FAIL」按行统计：app / agent / phone 一条用例一行（失败的用例下面缩进列出具体哪条检查不成立），其余套件一条检查一行。

| 套件 | 假模型 | 测什么 |
|---|---|---|
| `app` | 要（A10 的配置检查） | App 模式 A01-A13：模式切换持久化、搜索与合并重复、平台胶囊行、换版本弹层、加入歌单菜单与新建歌单、歌单详情、发现/榜单、下载与待映射页、三套主题、MCP 开关与接入配置（含 WorkBuddy 页签：路径/片段/旁注、确认框按真实下载权限写「保持关闭」、写入隔离 HOME 下的 mcp.json 并断言内容、再点一次提示内容已是最新；Claude Desktop 页签：预置别的条目、接入后保留、提示「重启 Claude Desktop」）、助手模型表单（Key 不回显、留空不改、非 https 远程被拒）、播放条与队列抽屉、提示堆叠与清除、歌单广场没有启用平台时的空状态（不请求任何平台，R-46） |
| `agent` | 要（通用剧情） | Agent 模式 B01-B20：空状态、一轮对话（并行工具/分片参数/清单卡/Markdown/脚注）、步骤折叠、清单卡操作、「更多」菜单锚定、写操作审批（⌘↵ 条件、拒绝、10 秒恢复）、单轮上限、流式与停止、刷新恢复待确认、续接失败、发送失败回填、模型报错、会话标签、工具面板与审批模式、模型设置弹层焦点、音乐区标签与分隔条、窄窗口抽屉 |
| `phone` | 要 | 手机宽度（400）：底部标签栏、搜索平台行、「更多」底部面板、Agent 全屏与音乐区抽屉、深色总览（C01-C03、D01） |
| `q1` | 不要 | Q1 播放队列分组：三套主题的组标题/当前组高亮/长标题省略、键盘「播放这组」与「移除这组」、榜单页「追加到播放队列」去重与新建组 |
| `q1b` | 不要 | Q1 补充：「播放这组」先跳到该组第一首；手机上队列在全屏正在播放页 |
| `h1b` | 要（建歌单） | H1b：界面建/改/删歌单与 `created_by/updated_by/deleted_by`、连续 30 加 5 删重排改名后库与界面一致、软删级联、同名再建是新行、助手建的歌单与歌 `created_by`=会话 id、撤销、浏览器导出会话 JSON 不含 Key、删除确认文案。直接 `sqlite3` 查库 |
| `local` | 不要 | P4 本地音乐 L01-L05：设置里手填路径加文件夹（错路径报错）、扫描出 3 首、本地音乐排到优先级第一；「我的 → 本地音乐」列出、筛选、封面、没有下载按钮、真的在播（时间在走、总长 0:03）；搜索里的本地结果；删文件后重新扫描、移出文件夹后音源消失；手机宽度不溢出。音频复制自 `sidecar/internal/local/testdata` |
| `h1c` | 要（多步/无限任务） | H1c：回合中插话（待发送条、合并、撤回、被取走、接续回合）、步数用完的「继续」、Esc 停止后待发送文字退回输入框、三主题与手机宽度外观 |
| `h1d` | 要（卡片任务） | H1d：`show_songs` 的建议操作按钮（ask 模式不弹审批、建歌单 `created_by=user`、按钮变「已存为歌单」、刷新仍在）、隐藏的卡片会话记录、下一次请求带上记录、回合中点卡片不当插话 |
| `h1e` | 要（重试任务） | H1e：模型两次 503 后成功、页脚「重试过 2 次」与展开明细、刷新后仍在；sidecar 日志落盘且脱敏（503 响应体里带着假的 Bearer/token） |
| `h1f` | **真模型** | H1f：读往期会话的工具 `list_sessions` / `read_session`。需要 `OT_KEY` `OT_UPSTREAM` `OT_MODEL`，没设就 SKIP，见下 |
| `links` | 不要（模型不用；音源从零开始） | `opentone://` 链接与剪贴板：订阅链接与导入链接直接弹已有的确认框、配置码（`opentone-sidecar share` 生成）、组合链接依次弹、坏链接与不放行的地址被拒且不联网、确认框盖在引导页之上、剪贴板提示一次且点之前不联网（只 Chromium）、设置开关（K00-K07）。链接经页面上的 `__otOpenUrl` 注入；系统登记与唤起只能在打包后的应用上验 |
| `feeds` | 不要（模型不用；音源从零开始） | 订阅音源：设置「订阅」一节、非 https 被拒、确认框（列出插件与网站、说明订阅只放内存、取消不订阅）、确认后插件在内存里载入（标「订阅」、无停用开关与卸载、plugins 目录没有文件、订阅地址不出现在页面/localStorage/地址栏）、搜索与平台、刷新更新版本、订阅方给插件加新网站后不载入并提示重新确认、重新确认标出新增、取消订阅、手机宽度底部面板。订阅服务器是套件自己起的随机端口 http 服务，sidecar 带隐藏参数 `--plugin-allow-loopback`（回环 http 只在这个开关下放行） |
| `plugins` | 要（安装测试插件） | P2 音源插件：设置里「音源」一节、从文件导入与安装确认框（网站、功能、设置项、第三方警示）、取消不装、http 链接被拒、平台列表的「插件」标记与默认启用、设置项（密码只回「已填写」）、搜索与播放插件的歌且上游收到插件的请求头、停用后不出现、审批「自动」下 AI 安装仍弹确认框（取消不装、确认才装、`created_by` 是会话）、卸载、手机宽度底部面板。测试插件只有假数据（`fake/plugins.mjs`），音频是假服务器的静音 WAV，sidecar 带隐藏参数 `--plugin-allow-loopback` |
| `setup` | 不要（从零开始：一个音源都没有，只有一个假模型服务） | O1b 设置导入：还没有音源的空状态直接打开导入控件、设置页「添加音源」三项都走同一个控件、选一个 zip（清单 + 3 个假插件 + 带模型的 `.env`）→ 确认框列出 3+1、逐项勾选计数 → 取消不装 → 导入后 3 个音源启用与模型在用（`测试` 连得上）→ 同一服务再导入一次只更新、旧 Key 保留 → Key 不出现在日志与接口 → 再导入一遍标「重新安装」、合并文件、从链接（http 被拒、取不到时说得出原因）、`.env` 只有地址和 Key 时模型名未填不能勾、「从服务取模型名」用的是导入的 Key、没认出时说人话、手机宽度确认框是底部面板。环境带回环放行（清单里的插件从本机假服务器下载） |
| `models` | 不要（从零开始：没有 agent.toml；假模型服务当「本机 Ollama」） | O1c 模型表单：新建服务显示 sidecar 目录里的服务商卡片（与 `/api/agent/presets` 的置顶名单一致）、选中填好地址且焦点到 Key、有「去申请 Key」；本机探测经隐藏参数 `--agent-detect-ollama` 指到假服务（不是 11434），显示「本机有 Ollama，2 个模型」→「使用」先测试连接再保存为服务并在用、不带 Key，保存后表单退场。接口与页面都没有测试专用入口 |
| `update` | 不要（`S_SOURCES=0`；假服务器照样起，给 `/update/latest`） | 检查更新 U01-U04：套件经假服务器的 `/update/set` 设定「最新版本」，启动约 8 秒后弹提示（下载安装包 / 更新内容 / 跳过这个版本）、下载打开本平台的 dmg（`window.open` 被替换成记录）、重开再提醒但不重复问、「更新内容」到设置并滚到「版本与更新」、跳过后不再提醒、手动检查看到更新的版本但不弹提示、关掉自动检查写进 config、检查失败给原因且保留已知的新版本 |
| `welcome` | 不要（全新环境，`S_SEED=1`：首次启动自动装 Jamendo） | O1d 首次启动引导 W00-W07：出现条件与内容、开头一句、导入 zip 一次配完并进 Agent 模式、跳过/重开、已有数据不出现、本机音乐、随包 Jamendo（W00 已自带 / W02 经接口卸掉后手动装：取消不装、确认装上、不弹设置框）、本机模型「使用」、外部客户端（隔离 HOME 预置 Claude Desktop 与 Cursor 两份别的配置；不点时字节不变，点一次「全部接入」后两份都多 `opentone`、原有条目与未知键保留、总开关开、下载仍关、不弹确认框）、手机宽度。这个套件不搜索、不开榜单，sidecar 不访问 jamendo.com |
| `shots` | 真模型（`OT_KEY` 等） | **不是测试**：README 截图。生产构建的前端 + 真 sidecar + 真音源插件（`SHOTS_PLUGINS`，例如 Jamendo）+ 真模型，在隔离的临时数据里截浅色 / 深色桌面、Agent 对话（找歌 → 审批 → 撤销）和手机宽度，存到 `E2E_SHOTS_OUT`（默认 `<工作目录>/shots-adhoc/readme`）；`SCENES=agent,search` 只重拍几幕。需点名，没有 `OT_KEY` 时 SKIP。每张图都要自己看一遍再提交（真模型每次说法不同；设置页不要整页截，会露出临时目录路径） |
| `prod` | 要（卡片任务） | 生产构建：构建后的前端逐页打开、搜索、榜单追加队列、Agent 卡片，无脚本错误、无失败的 sidecar 请求。需点名运行，见下 |

## 环境变量与端口

| 变量 | 默认 | 说明 |
|---|---|---|
| `E2E_WORK` | `${TMPDIR:-/tmp}/opentone-e2e` | 所有运行产物（cfg/data/dl、日志、截图、sidecar 二进制、浏览器、生产构建）都在这里，仓库里不留东西 |
| `E2E_API_PORT` | 18951 | 测试 sidecar（令牌 `E2E_TOKEN`，默认 `e2e`） |
| `E2E_FAKE_PORT` | 18952 | 假模型 |
| `E2E_PROXY_PORT` | 18996 | 真模型的回环代理（keyproxy） |
| （固定）1420 | | vite（dev / preview） |
| `E2E_SIDECAR_BIN` | 空 | 用现成的 sidecar 二进制，不编译（例如发版前对着包里的 sidecar 跑 `prod`） |
| `E2E_SUITE_TIMEOUT` | 900 | 单个套件单个内核的超时秒数 |
| `E2E_FORCE_KILL` | 0 | 端口被占时直接结束占用者 |
| `E2E_CHROMIUM_CHANNEL` | `chrome` | 置空 = 用 Playwright 自带 Chromium |
| `PLAYWRIGHT_BROWSERS_PATH` | `$E2E_WORK/browsers` | 浏览器缓存 |
| `ONLY` | 空 | 正则，app/agent/phone 只跑 id 匹配的用例 |
| `OT_KEY` `OT_UPSTREAM` `OT_MODEL` `OT_CONTEXT_WINDOW` | 无 | 真模型套件，见下；**没有默认值** |

run.sh 传给套件脚本的：`OT_API`（`http://127.0.0.1:<API 端口>`）、`OT_TOKEN`、`OT_URL`（`http://localhost:1420/`）、`FAKE_PORT`、`SHOTS`（截图目录）、`DB`（测试库路径）、`OT_DATA`（数据目录，含 `logs/sidecar.log`）、`OT_HOME`（sidecar 的隔离 HOME，见上）、`PHASE`（h1f 与 setup 的第二遍）。套件脚本不写死任何路径或端口，读 `lib/harness.mjs` 导出的 `API / TOKEN / URL0 / SHOTS / DB / DATA / HOME_DIR`。

## 假模型（fake/model.mjs）

OpenAI 兼容的流式接口，无 Key、不联网，一个文件，按**最近一条用户消息**里的关键词选剧情。`run.sh` 写进临时 `agent.toml` 的只有占位 Key `sk-fake`。

通用剧情（`agent` / `phone` / `h1b` 用）：

| 消息里含 | 模型做什么 |
|---|---|
| `报错` | HTTP 500 |
| `慢` | 一大段慢速流式文字（测流式增长与停止） |
| `断流` | 说到一半把连接断掉 |
| `很多` | 一轮发出 14 个 `list_platforms`（测单轮 12 个上限） |
| `建歌单` | `search_songs` → `create_playlist`（「E2E歌单」，3 首）→「歌单**E2E歌单**建好了。」 |
| `播放` | `search_songs` → `play`（立即播放 2 首） |
| `删除歌单` | `list_my_playlists` → `delete_playlist` |
| `安装测试插件` | `install_plugin`（代码是 `fake/plugins.mjs` 的测试插件，id `e2eai`）→ 按工具结果说「测试音源装好了。」或「没有装上：…」。假服务器另有 `GET /plugin-audio/<id>.wav`（静音 WAV，记下请求头）与 `GET /plugin-audio-last`（最近一次的请求头） |
| 其他（默认） | `search_songs` + `find_songs` → `show_songs`（「周杰伦精选」12 首）→ Markdown 总结 |

导入套件（`setup`）另外用假服务器的几样东西，都不联网：

- `GET /v1/models` 列出 `fake`、`fake-mini`，`GET /models-last-auth` 给最近一次请求带的 `Authorization`（套件据此确认「从服务取模型名」用的是导入带的那把 Key）。
- `fake/model.mjs` 的 `makeZip` 写测试用的 zip（stored，UTF-8 名字），`sourceOf` 给出两个链接的原文：`https://banks.invalid/manifest.json`（一项指向 zip，一项指向取不到的地址）与 `https://banks.invalid/bank.zip`。两个名字都是 `*.invalid`（RFC 2606：保证解析不到）。域名是 `.invalid`（RFC 2606：保证解析不到），真机上这几段请求只会真的去下载、DNS 失败——套件里有一条检查就是这个。
- **两个内核共用一套环境**（像真模型套件那样）：第一个内核跑 `PHASE=real`，第二个跑 `PHASE=bare`——重走一遍整个过程，并换一条**落定字节**的路径重新填出同一个 `bundle.zip`（`bareZip` → `appendToZip` → 填完后再按需要的字节数走了几遍）。原因：`page.setInputFiles` 交上来的文件有一段会被浏览器按 UTF-8 洗掉，`*.invalid` 那一节出错时 zip 的几个字节就变了；两条路径写出来的字节相同，所以两种交法看到的是同一个包。

H1 期剧情（以「最近一条含『任务』的用户消息」为触发，`h1c` / `h1d` / `h1e` / `prod` 用）：

| 消息 | 模型做什么 |
|---|---|
| `多步任务` | 两步慢速 `list_platforms`，最后说「完成了。收到的补充：<回合中插话>」（慢，方便在中途插话） |
| `无限任务` | 每步都调 `list_platforms`，直到步数用完；收尾（`tool_choice:none`）说「步数用完了，先停在这里。」；之后用户发「继续」→「好的，接着做完了。」 |
| `卡片任务` | `search_songs` → `show_songs`（「夜跑推荐」3 首，建议操作：存为歌单「夜跑」+ 加入队列）→「给你列好了，可以直接存成歌单。」 |
| `重试任务` | 前两次请求回 503（响应体里故意带假的 `Bearer sk-fake-echo-123456 token=abc123`，测日志脱敏），第三次成功「第三次成功了。」 |
| `这几首怎么样` | 把请求里「用户在歌曲卡片上…」「用户撤销了…」的记录原样复述：「我看到了：…」 |

新功能需要新剧情就在 `plan()` 里加关键字；注意 H1 剧情节奏（100ms 一片、工具参数一次给全）是时序用例依赖的，改之前先看 `h1c`。

## 真模型套件（h1f）

不在 CI 或日常里跑，不落盘任何 Key：

```bash
OT_KEY=<Key> OT_UPSTREAM=https://<网关>/api/v1 OT_MODEL=<模型名> [OT_CONTEXT_WINDOW=1048576] scripts/e2e/run.sh h1f
```

`run.sh` 起 `fake/keyproxy.mjs`（回环 18996，把 `Bearer $OT_KEY` 加到转发请求上，Key 只在进程环境里，不打印），`agent.toml` 里只写占位 Key `sk-placeholder`、`baseURL` 指向代理。三个变量缺一个就打印 `SKIP` 并不起任何环境。
两个内核共用一套环境：第一个内核（`PHASE=real`）用真模型走三段对话（建歌单 → 问来历 → 普通找歌）并查库，第二个内核（`PHASE=look`）只看界面、复用前者留下的会话。真模型会花钱，别随手跑。

## 生产构建检查（prod）

```bash
scripts/e2e/run.sh prod                              # 构建（同发布包）→ vite preview 1420 → 两个内核
E2E_SIDECAR_BIN=<包里的 sidecar> scripts/e2e/run.sh prod   # 同时对着发布包里的 sidecar 测
```

构建用 `vite build --outDir <工作目录>/prod-dist`（不含 `vue-tsc`，类型检查另跑）。页面里没有 Tauri，所以脚本用 `addInitScript` 注入假的 `__TAURI_INTERNALS__.invoke("sidecar_info")` 指向临时 sidecar。
发版前这一条必须过（见 `CLAUDE.md`「发 Release」）。

## 写新套件

1. `suites/<名>.mjs`，`import … from "../lib/harness.mjs"`：`check(条件, 描述)` 每条一行 `PASS/FAIL`；INFO 行不计数；结尾 `finish()`。按用例分组（带自动截图）用 `runner()`，见 `app.mjs`。第一个命令行参数是内核（`chromium|webkit`）。
2. Agent 界面的公共操作在 `lib/agent-ui.mjs`（`open` 进入 Agent 模式、`say`、`waitIdle`…）。
3. 在 `run.sh` 里把名字加进 `DEFAULT_SUITES`（和 `desc()`），需要的话在 `suite_cfg()` 里写它用不用假模型、审批模式。
4. 造状态用 `api("/api/state/…")`，验落库用 `sql()`；等待用条件，不用固定睡眠。

## 常见坑

1. **1420 端口**：vite 必须在 1420，所以只能串行；残留的 vite / 你自己开着的 dev 服务会让脚本拒绝启动。
2. **sidecar 的 stdin 一关就退出**：脚本用 FIFO 撑着（脚本退出时 sidecar 随之退出，不留 `tail`）。手工起 sidecar 用 `tail -f /dev/null | sidecar …`，收尾时 `tail` 不会自己退，要按端口杀 sidecar 再杀 `tail`。
3. **WebKit 必测**：D-42 里预检失败 WebKit 抛 `Fetch API cannot load … access control checks`，Chromium 只是静默失败；「Chromium 过了」不代表过了。
4. **先等回合开始，再等回合结束**（`waitIdle`）：发出消息后立刻查「停止」按钮在不在，会误以为已结束。
5. **步骤组默认折叠**：断言写在步骤里的文字要先点开，或直接查库里的 `agent_messages`。
6. **测试音源**：除 `welcome` 外，e2e 的 sidecar 都带 `--no-default-sources`（不装随包 Jamendo），等于从零开始。除 `plugins` 外，每套环境起来后 `run.sh` 用 `fake/seed-sources.mjs` 装上 8 个假的目录音源（`fake/plugins.mjs:catalogPlugin`，id `e2ea`…`e2eh`，搜索 / 榜单 / 歌单 / 专辑按关键词确定地生成，音频是假服务器上的静音 WAV，所以 sidecar 带 `--plugin-allow-loopback`）。检查更新经隐藏参数 `--update-url` 指到假服务器的 `/update/latest`（没起假服务器的套件里就是连不上）。整个 e2e 不联网。`plugins` 套件从零开始，P00 检查一个音源都没有时的「去导入音源」空状态。
7. **假模型的 `fails` 计数是进程内的**：`重试任务` 只在每套环境里从头计，所以每个「套件 × 内核」要全新起；别手工复用环境。
8. **选择器用角色与可访问名**：界面改名（如「工作区」→「音乐区」、`menuitem` → `menuitemcheckbox`）会立刻让对应用例失败，这时改脚本，不是产品坏了。
9. `sqlite3` 命令行是必需的：`h1b`、`h1d`、`h1f` 直接查测试库。
