---
title: 音源插件
summary: 一个插件 = 一个 JS 文件，里面可以带一个或多个音源（@api 1 / @api 2；可以安装，也可以订阅：订阅来的只放内存、每次启动重新取、退出即清）；每个音源跑在 sidecar 内嵌的 goja 沙箱里，对上层就是一个 provider；运行时、宿主接口 ot.*、沙箱限制、适配层、冲突与接管、本机/内网访问防护；随包的 Jamendo 音源只有一份源码，用 go:embed 编进 sidecar。
code:
  - sidecar/internal/plugin/builtin.go
  - sidecar/internal/plugin/examples/jamendo-cc.js
  - sidecar/internal/plugin/meta.go
  - sidecar/internal/plugin/runtime.go
  - sidecar/internal/plugin/vm.go
  - sidecar/internal/plugin/host.go
  - sidecar/internal/plugin/crypto.go
  - sidecar/internal/plugin/adapter.go
  - sidecar/internal/plugin/errors.go
  - sidecar/internal/plugin/manager.go
  - sidecar/internal/plugin/settings.go
  - sidecar/internal/plugin/feeds.go
  - sidecar/internal/api/feeds.go
  - app/src/components/settings/FeedSection.vue
  - app/src/ui/FeedSubscribeDialog.vue
  - app/src/ui/feedSubscribe.ts
  - app/src/stores/feeds.ts
  - sidecar/internal/store/plugins.go
  - sidecar/internal/api/plugins.go
  - sidecar/internal/api/tool_plugins.go
  - app/src/components/settings/PluginSection.vue
  - app/src/components/settings/PluginSettingsDialog.vue
  - app/src/ui/PluginInstallDialog.vue
  - app/src/ui/pluginInstall.ts
  - app/src/stores/plugins.ts
  - app/src/utils/pluginView.ts
  - sidecar/internal/netguard/netguard.go
  - sidecar/internal/provider/provider.go
  - sidecar/internal/provider/httpclient.go
related: [platform/setup-import.md, platform/providers.md, platform/media.md, platform/logging-security.md, platform/data-store.md, agent/tools.md, business/settings-data.md]
updated: 2026-12-19（一个插件多个音源：@api 2，按插件安装 / 升级 / 卸载）
---

# 音源插件

## 是什么

规格（接口与用户的决定）在 `docs/PLUGIN-SPEC.md`，给插件作者的开发指南在 `docs/PLUGIN-API.md`，示例插件 `hello.js` 在 `docs/plugin-examples/`；`jamendo-cc.js` 只留一份，在 `sidecar/internal/plugin/examples/`，用 `go:embed` 编进 sidecar（`sidecar/internal/plugin/builtin.go`），`sidecar/internal/plugin/examples_test.go` 保证它们一直能加载、能用；这页讲**实现**：插件怎么跑、哪些限制在哪段代码里、改它要注意什么。

一个音源插件是一个带 `// ==OpenTonePlugin==` 注释头的 JS 文件。`@api 1` 的文件就是「一个音源、音源 id = 插件 id」，`module.exports` 直接导出 `search`、`url`、`lyrics`、榜单与歌单等函数；`@api 2` 的文件里有一个或多个 `// ==OpenToneSource==` 段，每段后面是这个音源的 `module.exports`（`meta.go:ParseFile`），第一个音源段之前是共用前置代码。sidecar 用 goja（纯 Go 的 JS 引擎，固定在 `sidecar/go.mod` 的 `github.com/dop251/goja` 提交 516d13cfa287）把每个音源各加载进独立沙箱（`runtime.go:LoadPack`），包成 `sidecar/internal/plugin/adapter.go:Provider`，实现 `provider.Provider`。安装、升级、卸载、启停、确认按**插件**；歌曲、歌单、映射、`song_ref`、下载记录、`config.toml` 的 `platforms` / `platformOrder` 按**音源 id**。主程序不自带商业平台（P3），音源都是插件；唯一的随包插件是 Jamendo（CC 授权音乐，`builtin.go` 里 `go:embed examples/jamendo-cc.js`，`Builtins()` 只返回这一个，保持 `@api 1`），**首次启动自动安装并启用，只做一次**（`sidecar/internal/api/seed.go`；卸载后不会装回），用户手动装或更新时仍按导入流程安装，`origin` 记为 `builtin`。插件歌曲进入上层后走同一套排序、换源、映射、`song_ref`、下载。

## 规则

1. **注释头与音源段**（`sidecar/internal/plugin/meta.go:ParseHeader`、`sidecar/internal/plugin/meta.go:ParseFile`）：插件 `@id` 合 `^[a-z][a-z0-9_-]{1,31}$`、`local` 保留（`ReservedIDs`，留给本地音乐）；`@version` 为 `x.y.z[-pre]`；`@api` 认 `1` 与 `2`（`APIVersion` / `APIVersionPack`）。有音源段 ⇔ `@api 2`：`@api 2` 没有一点音源段、`@api 1` 带音源段都拒绝；`@api 2` 的插件头写 `@hosts` 也拒绝（网站写在音源头上）。音源头的 `@id` 规则同插件 id、同一文件里不得重复、最多 32 个音源（`MaxSources`）。`@hosts` 可省（= 不能联网），不许 `*`、IP、`localhost`、`.local`；文件 ≤ 1 MB、UTF-8。拒绝时返回 `*ParseError`，文字可直接给用户和模型看。每个音源的代码 = 共用前置代码 + 该段正文，编译时其他行换成空行，行号与文件一致（`meta.go:unitText`）。
2. **能力由导出的函数决定**（`sidecar/internal/plugin/adapter.go:CapsOf`）：`search` → 搜索；`url` → 播放与下载；`toplists`+`toplistSongs` → 榜单；`playlistSongs` → 歌单；`searchPlaylists`+`playlistSongs` → 搜歌单；`playlistCategories`+`categoryPlaylists` → 分类；`searchAlbums`+`albumSongs` → 专辑。每个音源自己的 `search` 与 `url` 至少一个。
3. **每个音源一个独立沙箱**（`runtime.go:LoadPack` → `loadUnit`）：自己的 VM 池、自己的 `@hosts`、自己的 `ot.store` 前缀 `plugin:<音源 id>:`、自己的设置项分节。一个音源访问不了另一个音源声明的网站，读不到它的设置与存储；同一个插件里一个音源加载失败不影响其他音源（失败的那个不注册，带着错误显示）。共用前置代码在每个音源的沙箱里各执行一遍，模块级变量各一份。
4. **沙箱里只有 `ot` 与 `console`**（`sidecar/internal/plugin/host.go:installHost`，对象都被 `Object.freeze`）：没有 `require`、`fetch`、`setTimeout`、文件、进程、环境变量。
5. **超时由调用方计时**（`sidecar/internal/plugin/runtime.go:Plugin.call`）：VM 在自己的 goroutine 里跑，调用方到点就返回 `plugin_timeout` 并对 VM 发 `Interrupt`。被打断或超时的 VM **丢弃不复用**。打断不了的原生操作（如 `new Array(3e7).fill(0)`）让 VM 成为“卡住的 VM”（`Plugin.Stuck`），同一音源达到 `MaxStuckVMs`（4）时新调用直接 `plugin_busy`。时限：加载 `LoadTimeout` 2 秒、`SearchTimeout` 10 秒、`ListTimeout` 15 秒、`URLTimeout` 20 秒、`LyricsTimeout` 10 秒。
6. **正则每次匹配最长 1 秒**：`init` 里设 `regexp2.DefaultMatchTimeout`。goja 的正则全交给 regexp2，回溯不看打断标志，不设上限的话病态正则能卡几分钟（实测 `/^(a+)+$/` 跑了 7 分钟仍未结束）。超时在 JS 里抛 RangeError。
7. **调用栈上限** `maxCallStackSize`（1024）：无限递归变成 JS 异常，而不是把整个 sidecar 的 Go 栈撑爆。
8. **VM 池**：每音源最多 `MaxVMs`（4）个，按需创建（同一个插件的音源不共用池）；每个 VM 各自执行一遍该音源的顶层代码，所以**模块级变量不在调用之间共享**，跨调用的状态要放 `ot.store`。`Plugin.Reset` 丢弃这个音源的全部空闲 VM（「重新加载」按插件，重建它全部音源）。
9. **每次调用一个小事件循环**（`sidecar/internal/plugin/vm.go:vm.run`）：宿主的异步接口（`ot.http`、`ot.sleep`）在 goroutine 里干活，结果经 `callState.post` 回到 VM 线程再兑现 Promise。调用结束后迟到的结果被丢弃。
10. **结果在 Go 侧校验**（`adapter.go`）：歌曲 `id`、`name` 必填，超长截断；`extra` ≤ 2 KB，键 `playable`/`vip`/`preview`/`preview_only` 归主程序（`reservedExtra`），插件写了会被删；一页最多 100 首、列表 200 项；`url()` 必须给 http(s)；`url` 与 `stream` 的请求头名、值都校验。结构不对 = `plugin_bad_result`，不会把半截数据交给上层。
11. **错误**（`sidecar/internal/plugin/errors.go`）：插件可抛 `ot.error(code, msg)`，`code` ∈ `not_found / vip_required / rate_limited / network / unsupported`；宿主自己报 `plugin_timeout / plugin_busy / plugin_paused / plugin_bad_result / plugin_error / plugin_load / canceled`。`Error()` 只给按代码的中文句子，插件原文（`Detail`）只进日志。
12. **搜索熔断**（`adapter.go:Provider.record`）：连续 `BreakerFailures`（5）次失败（`not_found` 与取消不算）就暂停 `BreakerPause`（60 秒），期间返回 `plugin_paused`。播放、下载、歌词不熔断。
13. **`ot.http`**（`host.go:vm.httpRequest`）：`query` 与 `form` 按插件写的键顺序编码（`host.go:orderedObject`；有的平台按位置读参数或对原串签名，排序会拿不到数据）；只能访问**这个音源**的 `@hosts`（`meta.go:HostAllowed`，`*.x.com` 不含 `x.com` 本身），跳转逐跳检查、最多 5 次；只许 http/https 与端口 80/443/8080/8443；每请求最长 15 秒且不超过调用剩余时间；响应 ≤ 5 MB；每音源同时 4 个请求；不走系统代理；加载时（顶层代码）调用直接报错。
14. **本机 / 内网防护**（`sidecar/internal/netguard/netguard.go`）：在实际拨号的地址上检查（`net.Dialer.Control`，防 DNS 重绑定），拒绝回环、私网、链路本地、组播、未指定、CGNAT 等地址；域名经 TUN 代理 Fake-IP 解析得到的 `198.18.0.0/15` 放行，直接写字面 IP `198.18.x.x` 仍拒绝（D-61）。用在：插件的 `ot.http`；插件歌曲的播放代理、缓存、转码源与下载（`provider.FetchClient`）；所有平台的封面代理 `/api/cover` 和下载时嵌入的封面。只有测试与 e2e 用 `netguard.SetAllowLoopback` 放行回环。
15. **凭证**：`url()` 与 `stream.headers` 里的 `Cookie` / `Authorization` 照常用于播放与下载；跳转到不同域名时由 Go 标准库去掉这两个头（同域或子域保留）。
   - **插件碰到的网站都在 `@hosts` 里**（审查后收紧）：`url()` 的地址（`sidecar/internal/plugin/adapter.go:Plugin.fetchAllowed`，域名与端口同 `ot.http`）、歌曲与列表的封面（`Provider.coverURL`，不在的丢掉）、播放与下载时的跳转（`Provider.FetchClient` 的 `CheckRedirect`，经 `provider.FetchClient` 用在 `/api/stream`、缓存、下载与嵌入封面）。否则插件可以把用户填的凭证经播放地址带到确认框里没列出的网站。测试放行回环时（`--plugin-allow-loopback`）回环 IP 也可用。
   - **读导出也受保护**：加载后读 `module.exports`（getter、Proxy、`toJSON` 都会执行插件代码）与顶层代码同一个 2 秒时限，异常与 panic 变成 `*ParseError`（`sidecar/internal/plugin/runtime.go:guarded`）；`Manager.loadRow` 再兜一层 recover，所以一个坏插件不会让 sidecar 启动时崩溃。启用、重新加载时加载插件不持 `Manager` 的锁（`Manager.loadInto`），列表等接口不会被它卡住。检查（inspect）同时最多 2 个（`maxInspect`）。
   - 带 BOM 的插件文件：检查时去掉 BOM，写盘与 sha256 用的是同一份字节。安装顺序是 临时文件 → 写表 → 改名，写表失败不会留下与记录对不上的文件。`plugin-settings.json` 读不出来时改名为 `.corrupt-<时间>` 保留，不被覆盖。


## 安装与管理

### 规则

16. **存放**：插件文件 `<库所在目录>/plugins/<插件 id>.js`（桌面默认在应用支持目录，**不在缓存目录**，清缓存不会删插件；`sidecar/internal/api/plugins.go:Server.newPlugins`）；表 `plugins` 一行一个已装插件，`sources` 列是它的音源清单（迁移 13；[data-store.md](data-store.md)）。启动时 `sidecar/internal/plugin/manager.go:Manager.LoadAll` 按表加载：文件缺失或 `sha256` 与表里不一致（安装后被改过）就不加载，列表里显示错误，要重新安装。
17. **先检查再安装**：`Manager.Inspect` 解析整份文件（`ParseFile`）、逐音源沙箱试加载、算整份文件的 sha256，把结果放进内存里的 stage（`StageTTL` 10 分钟）；`Manager.Install` 只认 `stageId`，装的就是检查过的那份字节。预览带每个音源的 `newHosts`、升级的 `addedSources` / `removedSources`、会接管的单音源插件 `takeover`。暂存分两类（`Manager.pruneStagesLocked`）：单个检查（手动装、AI 工具、升级检查）最多 20 个（`maxStages`），超了丢最旧的；**批量导入的一批单独放**（`Manager.InspectBatch`，批次号在 `stage.batch`），单个检查挤不掉它，一批在检查过程中也从不删自己的（所以 32 个一批能整批装）。同时最多 4 批（`MaxBatches`），再来一批整批拒绝（`ErrTooManyBatches`），**不会**用新的一批淘汰旧批。`Manager.Sweep` 与 `Server.stageSweepLoop` 每分钟清一次过期的（顺便释放它加载的插件）。详见 [setup-import.md](setup-import.md)。同 id 已装时判定 `upgrade / reinstall / downgrade`（`CompareVersions`）并列出**新增的域名**；三种都允许，原行就地更新（保留 `installed_at`、`created_by` 与启用状态）。
18. **装好默认启用**：新装的行 `enabled = 1` 并立即注册它全部音源；若 `config.toml` 的 `platforms` 不为空，把每个**音源 id** 追加进去（`Server.enableNewPlatform`），否则它不参与搜索。升级只追加新增的音源，已有音源不重复追加。
19. **两层开关**：插件「停用」= 整个插件不运行、全部音源一起从注册表拿掉（`Registry.Remove`），歌单里它的歌保留但播放失败、走现有换源；设置「平台」的开关按音源 id，只决定这个音源参与搜索与换源候选（插件停用时置灰）。启动时停用的插件不加载，所以它的设置项要启用后才能改（`ErrNoDecls`）。
20. **卸载** = 行软删 + 删文件 + 清它**每个音源**的 `ot.store`（kv 前缀 `plugin:<音源 id>:`）+ 删它们在 `plugin-settings.json` 里的分节；再装同 id 是新行。
21. **从链接安装**：只许 https、≤ 1 MB、10 秒、跳转 ≤ 3 次且仍须 https，不访问本机与内网（`Manager.fetch`）。
22. **设置项的值**：`plugin-settings.json`（与 `config.toml` 同目录，0600，`sidecar/internal/plugin/settings.go:SettingsFile`），**按音源 id 分节**。`password` 类只回「是否已填」，值登记进日志脱敏；`PUT` 里 `null` = 不改、`""` = 清空；`select` 只收选项里的值，`switch` 只收 `true/false`。多音源插件的顶层 `GET/PUT /api/plugins/{id}/settings` 返回 400（`ErrMultiSourceSettings`），要用 `…/sources/{sid}/settings`。
23. **更新地址**（O1a）：头部可写 `@updateURL` 与 `@downloadURL`（同用户脚本的同名键），必须是 https 地址、不带用户名口令，可以都不写。检查结果（`Preview.updateURL` / `downloadURL`）、已装列表（`Info` 的同名字段）与 `plugins` 表的 `update_url` / `download_url` 两列都记着它；从链接安装、头部又没写时，这两个就是安装来源地址。**本期只存不用**：没有自动更新、也没有检查更新的接口。
24. **变动通知窗口**：安装、启停、重新加载、卸载后在 `/api/agent/events` 发 `plugins` 事件（`{id, action}`），界面据此重读插件列表与平台。
25. **冲突与接管**（`Manager.inspect` / `Manager.install`、`Manager.bySource`）：音源 id 在整个注册表里唯一。新插件的音源已被另一个多音源插件或订阅插件提供 → 拒绝「音源 X 已由插件「Y」提供」；等于一个已单独安装的单音源插件的 id、而新插件不是它自己 → **接管**：旧插件软删行、删文件、从注册表摘下，但**保留**它的设置与 `ot.store`（音源 id 没变，新插件接着用）。反过来装单音源插件而它的 id 已是某个多音源插件的音源 → 拒绝。订阅永远不接管已装的（见下）。
26. **升级增删音源**：被移除的音源摘下 provider，并按卸载清掉它的 `ot.store` 与设置；新增的音源立即注册、默认启用并追加进 `platforms`（`OnInstalled` 按音源 id）。确认框列出两侧的清单。

### HTTP 接口（全部 `s.auth`，外部 agent 的受限凭证进不来）

| 接口 | 作用 |
|---|---|
| `GET /api/plugins` | `{plugins: [Info], builtin: [Builtin]}`：已装插件的元数据、能力、域名、启用 / 在运行、加载错误、设置项声明与是否已填、谁装的；每个插件带 `sources: [SourceInfo]`（单音源也有一项；顶层 `hosts` 是并集、`caps` 是并、`settings` 多音源时为空数组）；`builtin` 是随包音源（`id`、`name`、`version`），未安装也返回，界面据此显示「装上 / 更新 Jamendo」 |
| `POST /api/plugins/inspect` `{text, origin?}` 或 `{url}` | 预览 + `stageId`；预览带 `sources`（每个音源的 `newHosts`）、`addedSources` / `removedSources`、`takeover`；不合格 400 `{error: "invalid_plugin", message}`，`message` 可直接给用户看 |
| `POST /api/plugins` `{stageId}` | 安装（`created_by` / `updated_by` 取请求的 actor，界面手动装是 `user`） |
| `PUT /api/plugins/{id}` `{enabled}` | 启用 / 停用 |
| `DELETE /api/plugins/{id}` | 卸载；不存在 404 `not_found` |
| `POST /api/plugins/{id}/reload` | 丢弃 VM 池并清熔断，或重试加载失败的插件 |
| `GET` / `PUT /api/plugins/{id}/settings` | 单音源插件的设置项（`password` 不回值）；`PUT {values: {key: string|null}}`；多音源插件 400 `invalid_plugin`（提示用带音源的地址） |
| `GET` / `PUT /api/plugins/{id}/sources/{sid}/settings` | 某一个音源的设置项，形状同上（`sid` 必须属于这个插件，否则 400） |

### 给 AI 的工具（`sidecar/internal/api/tool_plugins.go`）

`list_plugins`、`inspect_plugin`（read）、`install_plugin`、`set_plugin_enabled`（write）、`uninstall_plugin`（destructive），app / mcp / cli 都可见，外部 agent 受 `[mcp]` 开关约束。参数与返回见 [`docs/TOOLS.md`](../../TOOLS.md)。要点：

- `install_plugin` **一定**经窗口命令 `plugin.install` 弹安装确认框（不读 `Confirmed`），用户点「安装」后 sidecar 才 `Install`，`created_by` 记 AI 的会话 id 或 `mcp:<客户端>`。窗口没开 `ui_offline`，拒绝 `rejected`，都不会安装。
- `uninstall_plugin` 按删歌单的规则：应用内对话里批准过就直接卸，外部 agent 先发 `plugin.uninstall` 让窗口确认。
- **没有设置项工具**：凭证不经过模型；工具结果里设置项只有 `filled`。
- **插件 id 与音源 id 不是一回事**：工具参数 `plugin_id` 是插件 id；`list_plugins` 的输出逐个列出音源，歌曲里的平台 id 是音源 id。

```mermaid
sequenceDiagram
  participant M as 模型 / 外部 agent
  participant S as sidecar
  participant W as 窗口
  M->>S: install_plugin {code | url}
  S->>S: Manager.Inspect（解析、试加载、stage）
  S->>W: command plugin.install {preview}
  W->>W: 安装确认框（网站、能力、设置项）
  W-->>S: ack ok / 拒绝
  S->>S: Manager.Install(stageId, actor)
  S-->>W: event plugins {id, installed}
  S-->>M: installed {id, version, kind…}
```

### 代码地图（管理）

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 安装、启停、卸载、加载、设置项、冲突与接管 | `sidecar/internal/plugin/manager.go` | `Manager`、`Manager.Inspect`、`Manager.Install`、`Manager.bySource`、`Manager.SetEnabled`、`Manager.Uninstall`、`Manager.Reload`、`Manager.PutSettings`、`Manager.PutSourceSettings`、`Preview`、`Info`、`SourceInfo` |
| 设置项文件 | `sidecar/internal/plugin/settings.go` | `SettingsFile`、`OpenSettings` |
| 表与 ot.store 的 kv | `sidecar/internal/store/plugins.go` | `PluginRow`、`DB.SavePlugin`、`DB.SoftDeletePlugin`、`DB.PluginKVSet`、`DB.PluginKVDeletePrefix` |
| HTTP 接口与接线 | `sidecar/internal/api/plugins.go` | `Server.newPlugins`、`Server.enableNewPlatform`、`Server.pluginRoutes`、`pluginError` |
| AI 工具 | `sidecar/internal/api/tool_plugins.go` | `Server.pluginTools`、`Server.toolInstallPlugin`、`Server.toolUninstallPlugin`、`pluginForModel` |
| 测试用回环放行 | `sidecar/cmd/opentone-sidecar/main.go` | 隐藏参数 `--plugin-allow-loopback` |


## 订阅（运行时音源，不落盘）

订阅 = 一个 https 地址（MusicFree 形状的 `plugins.json` 清单、zip 或单个插件文件），sidecar **每次启动都重新取**，里面的插件**只放内存**，退出就没；不写 `plugins/<id>.js`，不进 `plugins` 表，也没有「离线时用上次的」兜底（用户要求：不缓存）。适合「一份自己维护的插件清单，多台设备共用」。它不是安装：订阅的插件不能单独停用、卸载、重装，只能整个取消订阅。

### 规则

1. **地址是秘密**（知道地址的人都能取到插件）：记录在 `plugin-feeds.json`（与 `config.toml` 同目录，0600，`sidecar/internal/plugin/feeds.go:FeedFile`），不进 `config.toml`（设置导出会带它）、数据库、日志（`logsink.AddSecret`）；所有接口与 `Info` 只给订阅 id 与 host，错误文案里的地址换成 host（`sidecar/internal/api/feeds.go:scrub`）。订阅插件的 `Info.sourceUrl` 为空，`Info.feed` 是订阅 id。
2. **同意模型**：添加订阅先 `POST /api/feeds/inspect`（取回、沙箱里逐个插件、逐个音源检查，什么都不载入），确认框逐个插件列出它的音源与要访问的网站，`POST /api/feeds` 才记录并载入，**载入的就是确认框里那份字节**（不再取一次）。确认时记下每个插件**批准的 `@hosts`（它全部音源 hosts 的并集）**（`FeedRecord.Approved`）。以后每次启动：插件 id 不在批准集里、或任一音源的 hosts 超出批准集 → **不载入**，状态 `needs_approval`，设置页提示「重新确认」（`inspect` 传 `{id}`，确认框标出新增的网站）；代码变了但 hosts 没变 → 静默载入。已批准的插件**新增音源**、而新音源的网站都在这个插件已批准的范围内时，同样静默载入、不重新确认（各音源设置与 `ot.store` 互不可见，新音源读不到别的音源的凭证）；新增了范围外的网站才重新确认。这样订阅方不能悄悄把带着用户 Cookie 的请求指向新网站；同网站内的恶意逻辑它挡不住，订阅就是持续信任订阅方。
3. **只收插件**：订阅里的模型服务一律忽略（订阅不能推接口地址与 Key）。
4. **载入**（`sidecar/internal/plugin/feeds.go:Manager.ReplaceFeed`）：每个插件在沙箱里加载它的全部音源（与检查同一个并发上限），换掉这个订阅之前提供的整批；上一次有、这一次没有（或这次未获批准）的音源被卸掉并清它的 `ot.store`（用户填的设置保留，与取消订阅一样）。冲突按**音源 id** 判：已是本地安装的音源、或已被另一个订阅先占了 → 整个插件 `conflict`，不载入（订阅**不接管**已装的）；订阅里重复的插件 id 只留先出现的；**同一订阅里两个插件用了同一个音源 id** 时同样只载入先出现的，后来的那个报 `conflict`（`ReplaceFeed` 在循环内登记本批占用的音源 id，`PreviewFeed` 也查）。新出现的音源 id 按安装一样追加进 `config.toml` 的 `platforms`（`Server.enableNewPlatform`，持有 `cfgMu`）。
5. **启动与重试**：`Server.startFeeds` 在 `New` 里为每个订阅起后台载入，不阻塞启动；失败按 0 / 10 秒 / 30 秒 / 2 分钟 / 5 分钟重试（`feedRetry`），之后只能手动「刷新」。载入前先清上一次运行里订阅插件留下的 `ot.store`（防上次没正常退出）。取消订阅时**先删记录、再停载入、再卸插件**；一个已在进行的载入完成后会核对记录还在不在，不在就把刚载入的撤掉（`sidecar/internal/api/feeds.go:Server.feedLoadOnce`），所以取消订阅后不会有插件被加回来。
6. **退出即清**：`Manager.Close` 对订阅插件清 `ot.store`（每个音源的 kv 前缀 `plugin:<音源 id>:`）并关 VM；磁盘上本来就没有它们。**用户填的设置项（`plugin-settings.json`）保留**——那是用户的，不是订阅方的；否则 JOOX 的 Cookie 每次启动都要重填。
7. **保护**：对订阅插件，停用、卸载、同 id 手动安装 / 升级都返回 `ErrFeedPlugin`（`sidecar/internal/plugin/feeds.go`）；「重新加载」与设置项照常可用。
8. **链接规则同安装**：https、有大小上限（zip ≤ 16 MB，单个插件 ≤ 1 MB）、10 秒、≤ 3 次跳转、不访问本机与内网（`Manager.FetchFile`）。**唯一例外**：隐藏测试参数 `--plugin-allow-loopback` 打开时，到本机的明文 http 也放行（`sidecar/internal/plugin/feeds.go:LinkAllowed`，导入识别器也用它），e2e 靠它起一个不用证书的订阅服务；发布版本不会打开。
9. **只给界面**：路由全部 `s.auth`（主令牌），外部 agent 的受限凭证进不来；**没有 AI 工具**。

### HTTP 接口

| 接口 | 作用 |
|---|---|
| `GET /api/feeds` | `{feeds: [{id, host, state: loading\|ok\|error, error?, attention, plugins: [{id, name, version, hosts, sources: [{id, name, hosts}], status: loaded\|needs_approval\|conflict\|error, message?}], loadedAt?, attempt?}]}` |
| `POST /api/feeds/inspect` `{url}` 或 `{id}` | 取回并逐个音源检查，返回 `{stageId, id, host, existing, plugins: [Preview（带 sources）], skipped, expiresAt}`（每个音源的 `newHosts` = 没批准过的网站）；`stageId` 10 分钟有效 |
| `POST /api/feeds` `{stageId}` | 确认：记录订阅、批准这批插件与网站、从确认过的字节载入；返回订阅状态 |
| `POST /api/feeds/{id}/refresh` | 重新取（202，后台进行）；用于「刷新」与失败后手动重试 |
| `DELETE /api/feeds/{id}` | 取消订阅：卸掉它的所有插件、清它们的 `ot.store`、删记录 |

状态变化也走 `plugins` 事件（`action: "feed"`），界面据此重读订阅列表与插件列表。

### 界面

订阅也可以由一条 `opentone://subscribe?url=…` 链接或剪贴板里的订阅地址发起，落到同一个确认框（platform/open-link.md）。

- **设置 →「音源」→「订阅」**（`app/src/components/settings/FeedSection.vue`，在 `PluginSection` 之后）：每个订阅一块——host、状态（正在获取 / 已载入 N 个 / 失败原因与自动重试说明）、逐个插件的结果、「刷新」「取消订阅」（底部确认条，写明会移除它提供的所有音源）；有插件待确认时出现「重新确认」。「添加订阅」的地址输入框是 password 类型，地址不进 toast、`localStorage`、地址栏。
- **订阅确认框**（`app/src/ui/FeedSubscribeDialog.vue`，单例请求 `app/src/ui/feedSubscribe.ts:askFeedSubscribe`，挂在 `App.vue`）：整体确认 / 取消，没有逐项勾选；逐个插件、逐音源列出网站、能力与设置项；写明「只放在内存里、每次启动重新获取、订阅方可随时更换插件代码、只有要访问新网站时才再问你」；重新确认时才标「新增」的网站（首次订阅一切都是新的，不标）。
- 订阅来的插件行（`PluginSection.vue`）标「订阅」，同样列出它的音源（各自的开关与设置），没有插件启用开关，菜单里没有「卸载」。
- 状态在 `app/src/stores/feeds.ts:useFeedsStore`（有项在载入时每 2.5 秒轻拉一次，作为事件漏掉时的兜底）。

## 界面

- **设置 →「音源」**（`app/src/components/settings/PluginSection.vue`，排在「平台」之前，桌面与手机同一个组件）：**一张卡一个插件**——卡头是名称、版本、`加载失败` / `未运行` / `待填写`（有没填的 `password` 设置项）标记、作者与能力、插件整体启用开关、`⋯` 菜单（设置 / 详情 / 重新加载 / 卸载）；卡里逐行列出它的音源（多音源时）：名字、id、能力、网站、这个音源的开关（`useSettingsStore.togglePlatform`，与「平台」一节同一个状态）、有设置项才出现的「设置」、这个音源自己的错误。只有一个音源时把 id 与网站并进卡头、不另起一行。插件停用时音源开关置灰。右上「添加音源」菜单：从文件 / 粘贴文本 / 从链接，以及「装上 Jamendo（CC 音乐）」（已装同一版本时不显示，随包版本更新时显示「更新 Jamendo」；以 `{"builtin":"jamendo-cc"}` 走同一个确认框，装好不弹设置框）。前三个都打开**同一个导入控件**（[setup-import.md](setup-import.md)「界面」）——单个插件就是「N=1 的一次导入」，确认框是导入确认框（标题「导入 1 个音源」），不是插件一个的旧对话框。「从文件」直接弹文件选择器。导入完成后这一节顶部列出失败原因与还要填的设置项。卸载用底部确认条（`askConfirm`）。不支持把文件拖进窗口：Tauri 的原生拖放会吞掉网页的拖放事件。
- **还没有音源**（`app/src/components/NoSources.vue`）：搜索、榜单、歌单广场在没有任何平台时显示，按钮「导入音源」就地展开导入控件。
- **安装确认框**（`app/src/ui/PluginInstallDialog.vue`，挂在 `App.vue`，单例请求 `app/src/ui/pluginInstall.ts:askPluginInstall`）：**只剩 AI 安装与外部 agent 请求安装**在用（窗口命令 `plugin.install`，有倒计时）。手动装插件与 Jamendo 走导入确认框（`app/src/ui/SetupImportDialog.vue`，见 [setup-import.md](setup-import.md)）。标题按 `kind` 写「安装音源 / 升级 a → b / 降级 / 重新安装」，内容是版本、作者、主页、说明、来源（本机文件 / 链接 / 随 OpenTone 附带 / AI 提交的代码）、**逐个音源列出**名字、id、将访问的网站（升级时新增的标「新增」；没有 `@hosts` 写「不联网」）、能力与需要填写的设置项，以及升级新增 / 移除的音源、会接管的已装单音源插件、校验码前 12 位与第三方警示（文案由 `app/src/utils/pluginView.ts:previewSourceLines` / `changeLines` 生成，导入确认框共用）。AI 安装多一行「助手 / 外部 agent 请求安装」和 60 秒倒计时（窗口命令 `plugin.install`，`app/src/stores/agent.ts:confirmPluginInstall`）。手机上是底部面板。
- **设置框**（`app/src/components/settings/PluginSettingsDialog.vue`）：按声明渲染 text / password / select / switch；`password` 已填时只显示「已填写」与「更换 / 清空」，不回显。
- **平台列表**里插件音源带「插件 版本」标记（`/api/platforms` 的 `plugin`、`version`、`pluginId`；`origin` 说明插件从哪来，随包的为 `builtin`，默认排在用户音源之后，见 [providers.md](providers.md) 规则 1）。
- **自动刷新**：sidecar 的 `plugins` 事件（`app/src/utils/agentChannel.ts:connectAgent` 的第二个参数）让窗口重读插件列表、`/api/platforms` 与平台开关（`app/src/stores/plugins.ts` 的 `refresh` → 设置 store 的 `init`）；手动操作后也走同一个 `refresh`。
- 文案集中在 `app/src/utils/pluginView.ts`（能力名、标题、来源、谁请求）；`builtin` 的来源写「随 OpenTone 附带」。
- **Jamendo 随包版本**：设置菜单与首次启动引导里的「装上 Jamendo」都用 `plugins.builtin` 与已装版本比较（`versionOlder`）；已装同版本不显示，随包版本更新时显示「更新 Jamendo」。`clientId` 设置项带默认值 `38d7ab83`（用户可换成自己的；清空回到默认），429 / 鉴权失败由插件报 `rate_limited`，提示换自己的 client_id 与 `developer.jamendo.com`。Client Secret 不随包、不写进任何文件。
- 写插件的检查工具：`sidecar/cmd/opentone-plugin-check`（`go run ./cmd/opentone-plugin-check -q 晴天 plugin.js`），对真实接口逐项调用每个导出的能力，并像播放那样取音频开头确认是音频，抽查各列表的封面（`sidecar/cmd/opentone-plugin-check/covers.go:judgeCovers`；`-skip-covers` 跳过）；`-quality` 指定要检查的播放档位。
- Android：WebView 的 `<input type="file">` 会打开系统文件选择器。已在模拟器上实测（2026-12-14，release 包）：从「下载」目录选中 `hello.js` → 弹出确认框 → 安装后列表显示运行正常，说明 goja 随 `libopentone.so` 在手机上正常工作。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 注释头、音源段、版本比较、域名匹配 | `sidecar/internal/plugin/meta.go` | `ParseHeader`、`ParseFile`、`File`、`Source`、`SourceHosts`、`HostAllowed`、`CompareVersions`、`ReservedIDs`、`MaxSources` |
| 加载（整份插件 → 每个音源一个单元）、VM 池、调用与超时、日志限流 | `sidecar/internal/plugin/runtime.go` | `LoadPack`、`Pack`、`loadUnit`、`Plugin`、`Plugin.PluginID`、`Plugin.call`、`Plugin.Reset`、`Plugin.Stuck`、`Env`、`KV` |
| VM 与事件循环 | `sidecar/internal/plugin/vm.go` | `Plugin.newVM`、`vm.run`、`vm.reason` |
| 宿主接口 | `sidecar/internal/plugin/host.go`、`sidecar/internal/plugin/crypto.go` | `vm.installHost`、`vm.httpRequest`、`Plugin.checkURL`、`vm.storeSet`、`vm.settingGet`、`vm.aes`、`vm.rsaEncrypt` |
| 适配为 provider | `sidecar/internal/plugin/adapter.go` | `Provider`、`NewProvider`、`CapsOf`、`Provider.Search`、`Provider.URLWithQuality`、`Provider.record` |
| 订阅（记录、载入、清理、预览） | `sidecar/internal/plugin/feeds.go` | `FeedFile`、`FeedRecord`、`FeedID`、`Manager.ReplaceFeed`、`Manager.PreviewFeed`、`Manager.RemoveFeed`、`Manager.PurgeStore`、`ErrFeedPlugin`、`LinkAllowed` |
| 订阅的启动载入、重试与接口 | `sidecar/internal/api/feeds.go` | `Server.startFeeds`、`Server.feedLoad`、`Server.fetchFeed`、`Server.handleFeedInspect`、`Server.handleFeedAdd`、`feedRetry` |
| 订阅的界面 | `app/src/components/settings/FeedSection.vue`、`app/src/ui/FeedSubscribeDialog.vue` | `useFeedsStore`、`askFeedSubscribe` |
| 界面的音源分组与文案（纯函数） | `app/src/utils/pluginView.ts` | `sourceLines`、`missingSettings`、`previewSourceLines`、`changeLines` |
| 错误码 | `sidecar/internal/plugin/errors.go` | `Error`、`CodeOf` |
| 本机 / 内网防护 | `sidecar/internal/netguard/netguard.go` | `CheckAddr`、`Transport`、`Client`、`SetAllowLoopback` |
| provider 侧的接口 | `sidecar/internal/provider/provider.go`、`sidecar/internal/provider/httpclient.go` | `PluginProvider`、`IsPlugin`、`StreamPolicer`、`FetchHeaders`、`Registry.Remove`、`FetchClient` |

## 设计取舍

- **goja 而不是 V8 / QuickJS**：纯 Go，桌面与 Android 的 `libopentone.so` 都不用加 C 依赖；代价是没有内存上限（见下）。
- **调用方计时 + 丢弃 VM**，而不是只靠 `Interrupt`：`Interrupt` 只在执行字节码时生效，打断不了原生操作和正则回溯；调用方必须在 VM 线程之外按时返回。
- **内存没有硬上限**：goja 不做分配计数，只靠响应 5 MB、结果条数、超时间接约束（实验里 `new Array(3e7).fill(0)` 约 1.6 GB）。这是已知风险，安装确认框会写明“第三方代码能占用本机资源”。
- **能力不单独声明**：只看导出了哪些函数，避免“声明了却没实现”。

## 改动时注意

- 下载失败的错误码：插件错误实现 `provider.CodedError`，`sidecar/internal/download/errorcode.go:ClassifyError` 先看它（`not_found / vip_required / rate_limited / network` 原样，`plugin_timeout` 记为 `network`）。
- 改订阅的界面文案或 `data-testid`：e2e 套件 `scripts/e2e/suites/feeds.mjs`；订阅的后端行为（重启重取、退出清缓存、地址不外露）由 `sidecar/internal/api/feeds_test.go` 守着。
- 改界面文案：e2e 套件 `scripts/e2e/suites/plugins.mjs` 按文字与无障碍名称找元素（「添加音源」「从文件」「<名称> 的更多操作」「启用 <名称>」、对话框标题），要一起改。
- 改工具：同步 `docs/TOOLS.md`、Go 的工具计数断言、契约快照 `tools_list_app.golden`、前端 `resultView.ts` / `agentStream.ts` 与它们的测试。

- 升级 goja 要重跑 `go test -race ./internal/plugin`，尤其 `TestTimeoutsAndReuse`（打断、正则上限、栈上限）；规定固定到发布满两周的提交。
- 加宿主接口：在 `installHost` 里加，并同步 `docs/PLUGIN-SPEC.md` 与 `docs/PLUGIN-API.md`；接口只增不改（`@api 1` / `@api 2`）。
- 新的“替插件取网络资源”的路径都要走 `netguard`（`provider.FetchClient` 或 `netguard.Client`），不能用 `http.DefaultClient`。
