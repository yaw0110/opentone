# 音源插件规格

状态：**已实现**。实现说明见 wiki `platform/plugins.md`，插件作者看 `docs/PLUGIN-API.md`。接口已定为 `@api 1`（单音源）与 `@api 2`（一个插件多个音源），只增不改。

## 1. 目标与范围

把“歌从哪来”从主程序里拿出去。一个**插件**是一个 JS 文件，由用户（或用户让 AI）导入；插件里有一个或多个**音源**（`@api 1` 就是一个音源、音源 id = 插件 id；`@api 2` 可以带多个）。每个音源在 sidecar 内嵌的沙箱里独立运行，对上层表现为现有的 Go 接口 `provider.Provider`。排序、换源、映射、下载队列和现有 Agent 工具都不用改。

本规格覆盖：
- 插件运行时（goja 沙箱 + `ot.*` 宿主接口）与适配层 `pluginProvider`；
- 插件的安装、管理与本机设置项；
- 设置里的「音源」页和安装确认框；
- 给 Agent 与外部 agent 的插件工具；
- 批量导入（§7.6）：一个文件或一段文本里的多个插件与模型服务，一次确认；
- 开发文档、示例插件与测试。

P2 不做：
- 本地音乐库（P4，已完成：内置音源 `local`，见 wiki `business/local-library.md`）；
- **订阅更新**与插件市场（以后再做；批量导入已做，见 §7.6，但不会自动检查、拉取新版本）、声明式规则源、`opentone://` 一键安装、剪贴板识别、汽水解密钩子；
- 主程序自己的登录或账号能力。凭证只通过插件设置项由用户填写，见 §5.1。

P2 期间内置平台还在，插件的 `@id` 不能与之重名。**P3 已删除内置平台（2026-12-15）**：主程序不再带任何平台，重名检查随之去掉（只剩保留名 `local`），用与旧数据同 id 的插件就能接上旧歌单里的歌。

## 2. 插件文件

单个 UTF-8 文本文件，≤ 1 MB。开头是注释头，其后是 CommonJS 风格的 `module.exports`：

```js
// ==OpenTonePlugin==
// @id          demo
// @name        示例音源
// @version     1.2.0
// @api         1
// @author      someone
// @homepage    https://example.com/opentone-demo
// @description 一句话说明
// @hosts       api.example.com, *.cdn.example.com
// ==/OpenTonePlugin==

module.exports = {
  stream: { cacheFirst: false, ext: "mp3", headers: { Referer: "https://example.com/" } },
  settings: [
    { key: "cookie", label: "Cookie", type: "password", help: "可选，填了能播会员歌" },
    { key: "region", label: "地区", type: "select", options: ["cn", "global"], default: "cn" },
  ],

  async search(keyword, page, pageSize) { /* → { songs, hasMore } */ },
  async url(song, quality)              { /* → { url, ext?, preview?, headers? } */ },
  async lyrics(song)                    { /* → LRC 文本 */ },
  async toplists()                      { /* → [List] */ },
  async toplistSongs(id)                { /* → [Song] */ },
  // 可选：searchPlaylists / recommendPlaylists / playlistCategories /
  //       categoryPlaylists / playlistSongs / searchAlbums / albumSongs
};
```

一个文件带多个音源时写 `@api 2`：插件头之后可以有**共用的前置代码**（每个音源的沙箱里都会先执行它），然后每个音源一段 `// ==OpenToneSource==` … `// ==/OpenToneSource==`，每段之后是这个音源的 `module.exports`：

```js
// ==OpenTonePlugin==
// @id          demo-pack
// @name        示例音源包
// @version     1.0.0
// @api         2
// @author      someone
// ==/OpenTonePlugin==

// 共用前置代码（可选）：出现在第一个音源头之前
function md5hex(s) { /* … */ }

// ==OpenToneSource==
// @id          alpha
// @name        甲音源
// @hosts       api.alpha.example, *.cdn.alpha.example
// @description 可选
// ==/OpenToneSource==
module.exports = {
  settings: [ /* 与 @api 1 相同 */ ],
  async search(keyword, page, pageSize) { /* … */ },
  async url(song, quality) { /* … */ },
};

// ==OpenToneSource==
// @id          beta
// @name        乙音源
// @hosts       beta.example
// ==/OpenToneSource==
module.exports = { /* … */ };
```

`@api 2` 的规则：

- 有音源段 ⇔ `@api 2`。`@api 2` 而没有任何音源段：拒绝。`@api 1` 的文件里出现 `// ==OpenToneSource==`：拒绝，并说明「带音源段的插件要写 @api 2」。旧版本应用遇到 `@api 2` 会以「@api 2 不受支持」拒绝，这是有意的。
- 音源头的键：`@id`（必填，规则同插件 id：`^[a-z][a-z0-9_-]{1,31}$`，`local` 保留）、`@name`（必填，≤ 32 字）、`@hosts`（规则同现在的插件头）、`@description`（可选，≤ 200 字）。同一个键写两次、未知键的处理与插件头一致。音源 id 可以等于插件 id，但同一文件里不得重复。
- 一个插件最多 32 个音源；整个文件仍 ≤ 1 MB。
- 每个音源段的代码 = 共用前置代码 + 该段正文（从它的 `// ==/OpenToneSource==` 之后到下一个 `// ==OpenToneSource==` 之前或文件末尾）。编译时保持行号与原文件一致（不属于这个音源的行换成空行），报错里的行号才对得上。
- 每个音源各自满足现在对单个插件的要求：`search` 与 `url` 至少导出一个；`stream`、`settings` 的校验照旧；能力由导出的函数决定。一个音源在沙箱里加载失败不影响其它音源；但整份文件一个音源都加载不起来时，插件在检查阶段就拒绝安装。
- 注释头与音源段都按**行**识别，主程序不解析 JS 语法：`// ==OpenTonePlugin==`、`// ==/OpenTonePlugin==`、`// ==OpenToneSource==`、`// ==/OpenToneSource==` 必须从这一行的开头写（前面只允许空白），这一行除它之外不要写别的内容。字符串、模板字符串、块注释里出现同样的一行也会被当成头/音源段——不要把这些标记放进代码或注释文本里。
- 「批量导入」里把多个 `// ==OpenTonePlugin==` 头拼在一个 `.js` 里的容错写法照旧（`sidecar/internal/setup/setup.go` 的 `splitPlugins`）：先按插件头切段，每段再按上面的规则解析（可以是 `@api 1`，也可以是带音源段的 `@api 2`）。

| 头字段 | 必填 | 规则 |
|---|---|---|
| `@id` | 是 | 插件 id，`^[a-z][a-z0-9_-]{1,31}$`，同一台机器上（未卸载的插件里）唯一；`local` 保留。**它不是平台 id**：歌单、映射、`song_ref` 按音源 id 引用歌。一个插件带一个音源（`@api 1`）时音源 id 就是它 |
| `@name` | 是 | 插件显示名，≤ 32 字 |
| `@version` | 是 | semver 的 `x.y.z`（可带 `-pre`）。音源没有自己的版本，`PluginProvider.PluginVersion()` 返回所属插件的版本 |
| `@api` | 是 | `1` 或 `2`（见下）；主程序不认识的版本拒绝安装 |
| `@hosts` | 否 | 只有 `@api 1` 的插件头能写：它会访问的全部域名，逗号分隔。`@api 2` 写在每个音源头上；插件头出现 `@hosts` 即拒绝。插件整体的 hosts（表里的 `hosts` 列、确认框总览）= 各音源 hosts 的并集 |
| `@author` `@homepage` `@description` | 否 | 只用于展示；`@homepage` 必须是 https；`@description` ≤ 200 字 |
| `@updateURL` `@downloadURL` | 否 | 含义同用户脚本（Tampermonkey 文档）的同名键：新版本发布在哪里。必须是 https、不带用户名口令。**本期只解析并记下，不做自动更新**；从链接安装而头部没写时，记下的就是安装来源地址 |

**能力由导出了哪些函数决定**，不另外声明（避免“声明了却没实现”）：
- 有 `search` 才能搜索，有 `url` 才能播放和下载，有 `lyrics` 才有歌词，依此类推，对应 `provider.Caps`。
- `search` 与 `url` 至少要有一个，否则拒绝安装。

## 3. 数据结构（插件 ⇄ 主程序）

插件返回普通 JS 对象。主程序在 Go 侧逐字段校验、截断，并丢弃不认识的字段。

**Song**

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | string，必填 | 平台内的歌曲 id，≤ 128 |
| `name` | string，必填 | ≤ 256 |
| `artist` `album` | string | ≤ 256 |
| `albumId` | string | |
| `duration` | number | 秒 |
| `cover` | string | http(s) 图片地址 |
| `link` | string | 平台网页地址 |
| `ext` | string | 已知的文件扩展名（`mp3`/`flac`/`m4a`…） |
| `playable` | boolean | 默认 true；false 时按现有规则走换源（不静默换源） |
| `vip` `preview` | boolean | 需要会员 / 只能试听 |
| `extra` | {string: string} | **插件自己的数据**，原样保存在歌单、队列、映射里；之后 `url(song)`、`lyrics(song)` 收到的 song 带着它。合计 ≤ 2 KB。键 `playable` `vip` `preview` `preview_only` 归主程序用，插件写了会被删掉 |

`platform`/`source` 由主程序填成提供这首歌的**音源**的 `@id`（不是插件 id），插件写了也会被覆盖。

- **List**（榜单、歌单、专辑）：`{ id, name, cover?, creator?, count?, desc?, playCount? }`。
- **Category**：`{ id, name, group?, hot? }`。
- 一页最多 100 首，列表最多 200 项，超出截断。

**url 的返回**：`{ url, ext?, preview?, headers? }`。
- `url` 必须是 http(s)，**域名在 `@hosts` 里**（CDN 也要声明，可用通配），端口同 §4.1，且通过公网地址检查；播放与下载的跳转逐跳按同样规则检查。歌曲与列表的 `cover` 不在 `@hosts` 里的被丢掉。这样确认框里「将访问的网站」就是插件能碰到的全部网站（2026-12-14 审查后收紧：原稿允许 `url()` 访问任意域名，插件可借此把用户填的凭证带到未声明的网站）。
- `headers` 合并到 `stream.headers` 之上，用于播放代理与下载请求。`Cookie`、`Authorization` 照常带上（用户的选择，见 §5.1）。

**音质**：`url(song, quality)` 的 `quality` 原样沿用主程序现有取值：
- `""` 表示自动；
- 其余为 `low`、`standard`、`higher`、`high`、`lossless`。

插件不支持某档时，自行选最接近的。

**报错**：
- 插件 `throw new Error("…")` 即可。
- 想让主程序给出准确的中文提示，就抛 `ot.error(code, message)`，`code` ∈ `not_found | vip_required | rate_limited | network | unsupported`，对应现有的下载错误码与工具错误码。
- 原文只进日志（经脱敏），不给用户和模型。

## 4. 宿主接口 `ot.*`

插件里只能用这些，以及 JS 语言本身（goja：ES2020+ 的 `async/await`、`Promise`、`class`、私有字段、`?.`/`??`、`JSON`、正则）。**没有** `require`、`fetch`、`XMLHttpRequest`、`setTimeout`、文件、进程、环境变量。

### 4.1 `ot.http`

```js
const r = await ot.http.request({
  method: "GET",                  // GET | POST | PUT | HEAD
  url: "https://api.example.com/search",
  query: { key: "晴天", pn: 0 },   // 自动编码，按写的顺序拼接
  headers: { "User-Agent": "…" },
  body: "a=1",                    // 或 json: {...} / form: {...} 三选一
  responseType: "text",           // text | json | base64
  timeout: 10000,                 // 毫秒，上限 15000，且不超过本次调用剩余的时间
});
r.status; r.headers; r.text; r.json; r.base64; r.url /* 跳转后的最终地址 */
ot.http.get(url, opts) / ot.http.post(url, opts)   // 简写
```

- 只能访问 `@hosts` 声明的域名；跳转到声明外的域名即失败。
- 只允许 http / https，端口 80 / 443 / 8080 / 8443。
- **公网地址检查**：每次请求（含每一跳跳转）先解析域名，任何一个地址落在回环、私有网段、链路本地、组播、未指定地址里就失败，防止插件打本机 sidecar 或局域网。插件请求不走系统代理。测试时可用隐藏参数放行回环，见 §8。
- 响应体 ≤ 5 MB；单个插件同时最多 4 个请求，多出的排队（排队时间计入超时）。
- 不维护 Cookie 罐。响应的 `Set-Cookie` 出现在 `r.headers` 里，插件要保留就自己存进 `ot.store`。
- 顶层代码（加载时）调用 `ot.http` 直接报错。

### 4.2 `ot.crypto` 与编码

- `ot.crypto`：
  - `md5 / sha1 / sha256(data, out?)`、`hmacSha256(key, data, out?)`；
  - `aesEncrypt / aesDecrypt({ mode: "cbc"|"ecb", key, iv?, data, padding: "pkcs7"|"none", in?, out? })`；
  - `rsaEncrypt({ modulus, exponent, data, padding: "none"|"pkcs1" })`（模数与指数为十六进制）；
  - `randomBytes(n, out?)`。
- `ot.encode.base64 / unbase64 / hex / unhex`：在 UTF-8 文本、`binary` 串（每字符一个字节）与编码之间转换。

输入输出统一用字符串。`out` 取 `hex`（默认）、`base64` 或 `binary`，`in` 取 `utf8`（默认）、`hex`、`base64` 或 `binary`。这些足够覆盖常见网页接口的参数加密与签名。

### 4.3 `ot.store`

每个**音源**自己的小键值存储（同一个插件里的音源各一份，互相读不到），比如缓存一个匿名 token：
- 接口：`await get(key)`、`await set(key, value, ttlSeconds?)`、`await delete(key)`。
- 限额：值是字符串，单值 ≤ 64 KB，每个音源合计 ≤ 1 MB。
- 存放：SQLite `kv` 表，键为 `plugin:<音源 id>:<key>`。kv 不是业务数据，允许物理删。
- 卸载插件时清除它全部音源的；升级时被移除的音源也按卸载清掉。

### 4.4 `ot.settings`

每个音源在自己的 `module.exports.settings` 里声明设置项：
- 每项字段：`key`、`label`、`type: "text" | "password" | "select" | "switch"`，可选 `options`、`default`、`help`、`placeholder`；
- 最多 20 项，`key` 符合 `^[a-zA-Z][a-zA-Z0-9_]{0,31}$`。

用户在「音源」页按音源填写（`plugin-settings.json` 里按音源 id 分节），插件用 `ot.settings.get(key)` 读自己那一节（同步，返回字符串；`switch` 是 `"true"`/`"false"`；没填过就用 `default`，没有 default 返回 `""`）。改设置后，下一次调用就能读到新值。一个音源读不到另一个音源的设置。

### 4.5 其它

- `ot.log.debug / info / warn(...)`：写进 sidecar 日志。前缀是音源 id，经现有脱敏，每音源每分钟最多 60 条。
- `ot.error(code, message)`：见 §3。
- `ot.env`：`{ app: "<主程序版本>", api: 1, platform: "desktop" | "android" }`，只读。
- `await ot.sleep(ms)`：≤ 3000 毫秒，且不超过本次调用的剩余时间。用于重试退避。

## 5. 沙箱与资源限制

| 项 | 限制 |
|---|---|
| 加载 | 顶层代码 2 秒内跑完；加载时**不能**发网络请求 |
| 单次调用 | `search` 10 秒（api 层每平台 12 秒，插件要先于它给出自己的错误）；其它列表类 15 秒；`url` 20 秒；`lyrics` 10 秒 |
| 超时与打断 | 到点后调用方立即返回超时，同时对 VM 发 `Interrupt`；被打断的 VM **丢弃不复用** |
| 正则 | 每次匹配最长 1 秒（`regexp2.DefaultMatchTimeout`），超时在 JS 里抛 RangeError。goja 的正则回溯不检查打断标志，不设这个上限，病态正则会无限卡住（实测 `/^(a+)+$/` 跑了 7 分钟仍未结束） |
| 并发 | 每个**音源**一个 VM 池，最多 4 个 VM，按需创建（同一个插件的音源之间不共用 VM）。goja 的 VM 不能多线程共用。池满时排队，排队时间计入超时。各 VM 分别执行该音源的顶层代码，**模块级变量不在调用之间共享**，跨调用的状态放 `ot.store` |
| 卡死的 VM | 原生操作（如 `new Array(3e7).fill(0)`）打断不了，会在后台跑完才停。同一音源这样的 VM 达到 4 个时，新调用直接失败（`plugin_busy`），直到它们退出 |
| 熔断 | 搜索连续失败 5 次（超时、报错、结果不合格；`not_found` 不算），该**音源**的搜索暂停 60 秒，期间直接返回 `plugin_paused`。播放、下载、歌词不熔断（用户主动的操作） |
| 结果 | Go 侧按 §3 校验；结构不对算失败，不会把半截数据交给上层 |
| 异常 | JS 异常、panic 都被捕获，只影响这一次调用 |

**内存没有硬上限**：goja 不提供分配计数。“响应 ≤ 5 MB、结果条数上限、调用超时”只能间接约束。实验中一个 `new Array(3e7).fill(0)` 占到约 1.6 GB。这是已知风险，写进开发文档与安装确认框（“第三方代码，能占用本机资源”）。

### 5.1 凭证

主程序自己不收集任何平台凭证。插件可以声明 `password` 类型的设置项，让用户自己填 Cookie、token 之类，这是用户的选择。规则：

1. **只存在本机**：存放在 `config.toml` 同目录的 `plugin-settings.json`（0600，与 `agent.toml` 同等对待），按音源 id 分节，不进数据库、不进会话导出、不上传。卸载插件时删掉它全部音源的那几节；升级移除某个音源时删掉那一节。
2. **不进日志**：`password` 项的值加入日志脱敏（`logsink.AddSecret`）；插件发出的请求与播放、下载请求，日志里不记录 `Cookie` / `Authorization` 头的值。
3. **不给模型看**：Agent 与外部 agent 的插件工具只返回“某设置项填了没有”，不返回值，也**不能改设置项**。设置只能在界面里改。
4. `url()` 返回的 `Cookie` / `Authorization` 头照常用于播放代理与下载请求；`url` 与跳转都限定在 `@hosts` 内，跳转到不同域名时这两个头由标准库去掉。

## 6. 适配层 `pluginProvider`（Go）

- 实现 `provider.Provider`：
  - `ID()` 是音源的 `@id`，`Name()` 是音源的 `@name`，`Caps()` 由这个音源导出的函数推出，`ProxyHeaders()` 是它的 `stream.headers`；
  - `PluginID()` / `PluginVersion()` 是所属插件的 id 与版本（`PluginProvider` 接口），`provider.Info` 的 `pluginId` 用它填；本地音乐等非插件音源没有；
  - `Download()` 返回“不支持”，下载队列改走 URL + 抓取。
- 现在按具体类型判断的 `provider.StreamPolicyOf`、`HasNativeDownload` 改为查询可选接口（`StreamPolicer`），插件实现它，返回 `stream.cacheFirst` / `stream.ext`。
- `URLResult` 新增可选 `Headers`。播放代理（`api/media.go`）与下载（`download/queue.go`）经 `provider.FetchHeaders(p, ur)` 合并使用。内置平台不受影响。
- 插件歌曲的抓取（播放、缓存、下载）走带公网地址检查的客户端（`netguard`）。封面代理 `/api/cover` 对所有平台都加公网地址检查（内置平台的封面本来就在公网）。
- 插件歌曲进入上层后，与内置平台的歌没有区别：`rank` 打分、换源、映射、`song_ref`、软删、`*_by` 全部照旧。
- `provider.Info` 增加 `plugin`、`version`、`pluginId`、`origin`（只有插件音源才有，本地音乐的 `/api/platforms` 输出不变；`origin` 是安装来源，随包插件为 `builtin`）。`provider.Registry` 增加 `Remove(id)`，`Infos` 按默认优先级返回（本地音乐 → 用户音源 → 随包插件）。
- 新包 `sidecar/internal/plugin`：
  - `ParseHeader` / `ParseFile`：插件头、音源段与静态检查；
  - `LoadPack`：把整份文件编译成若干可运行单元（每个音源一个 `Plugin`：自己的 VM 池、导出声明、沙箱）；
  - `Runtime`：VM 池、事件循环、超时、宿主接口；
  - `Provider`：适配层；
  - `Manager`：安装、启停、卸载、启动时加载（按插件，内部按音源）。
- 新包 `sidecar/internal/netguard`：公网地址检查与带检查的 `http.Client`。
- 手机上同样可用：goja 是纯 Go，跟着 `libopentone.so` 一起编。

## 7. 安装与管理

### 7.1 存放

- 文件：`<数据目录>/plugins/<id>.js`。
- 表 `plugins`（迁移 user_version 10；13 加 `sources`）：
  - 列：`rowid` 主键，`plugin_id, name, version, api, sources(JSON), hosts(JSON), sha256, origin(file|url|text|builtin), source_url, enabled, installed_at, updated_at, created_by, updated_by, deleted_at, deleted_by`；
  - `sources` 是 `[{id, name, hosts}]` 的 JSON 数组；迁移前写入的旧行是 `'[]'`，读出来按「单音源：id = plugin_id、name = name、hosts = hosts」处理，数据不用迁移；
  - `plugin_id` 在未删除的行里唯一（部分唯一索引）。音源 id 在未删除的插件里唯一由管理器保证（索引 + 冲突规则），不另建表。
- 安装同 id 的已装插件 = 原行就地更新：升级、重装、降级都允许，确认框里分别标明；升级后音源可以增减，被移除的音源像卸载一样清掉它的 `ot.store` 与设置项，新增的音源默认启用。卸载 = 软删行 + 删文件（在 `os.Remove` 守卫里登记）+ 清它全部音源的 `ot.store` 与设置项。卸载后再装同 id = 新行。
- 启动时按表加载。文件缺失，或 sha256 与表里不一致（安装后被改过），就不加载，在列表里显示错误，提示重新安装。
- 设置项的值：`plugin-settings.json`，见 §5.1。
- 迁移 12（O1a）加了 `update_url` / `download_url` 两列：`@updateURL` / `@downloadURL` 的值（从链接安装而头部没写时是那个链接），空表示没有。**只存不用**，没有自动更新，也没有检查更新的接口。

### 7.2 启用与平台开关

两层开关，含义不同：
- **插件启用 / 停用**（`plugins.enabled`）：停用 = 整个插件不运行，它全部音源一起从注册表拿掉。歌单里它的歌保留，但播放会失败，走现有的失败处理与换源（不静默换源）。
- **平台开关与优先级**（设置「平台」一节，`config.toml` 的 `platforms` / `platformOrder`）：按**音源 id**，是插件音源还是本地音乐都一样，只决定这个音源是否参与搜索与换源候选。插件停用时这些开关置灰（状态还是同一个）。

**装好默认启用**：安装时 `enabled = 1`。若 `config.toml` 的 `platforms` 不为空，把新插件的每个音源 id（升级时只把新增的音源 id）追加进去，否则它不会参与搜索。

### 7.3 HTTP 接口（全部 `s.auth`）

| 接口 | 作用 |
|---|---|
| `GET /api/plugins` | `{plugins: [...], builtin: [...]}`：已装插件的元数据、能力、域名、启用、加载错误、设置项声明与“是否已填”；每个插件带 `sources: [{id, name, description?, hosts, caps?, running, error?, settings, stuck?}]`（单音源插件也有一项，顶层 `hosts` 是并集、`caps` 是并、`settings` 多音源时为空数组）；`builtin` 是随包附带的音源（目前只有 `jamendo-cc`），用来显示「装上 / 更新 Jamendo」，未安装也列出 |
| `POST /api/plugins/inspect` `{text}` 或 `{url}` | 只检查不安装：解析头与音源段、逐音源在沙箱里试加载、算 sha256；返回预览与一个 `stageId`（内存保留 10 分钟）。预览带 `sources`（每个音源自己的 `newHosts`）、升级的 `addedSources` / `removedSources`、会接管的已装单音源插件 `takeover`。同 id 已装时给出 `kind`（`install`/`upgrade`/`reinstall`/`downgrade`）、旧版本与**新增的域名** |
| `POST /api/plugins` `{stageId}` | 界面确认框里点「安装」：装的就是刚才检查过的那份字节，不会被偷换 |
| `PUT /api/plugins/{id}` `{enabled}` | 启用 / 停用 |
| `DELETE /api/plugins/{id}` | 卸载 |
| `POST /api/plugins/{id}/reload` | 丢弃 VM 池并清除熔断（插件状态出问题时用） |
| `GET /api/plugins/{id}/settings` | 设置项的值；`password` 项只返回是否已填。单音源插件照旧；多音源插件返回 400，提示用带音源的地址 |
| `PUT /api/plugins/{id}/settings` `{values}` | 改设置；`password` 项传 `null` 表示不改，传 `""` 表示清空。多音源插件同样 400 |
| `GET` / `PUT /api/plugins/{id}/sources/{sid}/settings` | 某一个音源的设置项，形状与上面相同（`sid` 必须属于这个插件，否则 400） |

从链接下载插件：只许 https，≤ 1 MB，10 秒超时，跟随跳转不超过 3 次，同样做公网地址检查。

### 7.4 给 AI 的工具（AI 可以装插件，安装必须经用户确认）

| 工具 | 风险 | 来源 | 说明 |
|---|---|---|---|
| `list_plugins` | read | app / mcp / cli | 已装插件、它提供的音源（各自的 id、名称、能力、域名、是否在运行、设置项是否已填）、启用、加载错误（不含设置项的值）。歌曲里的平台 id 是音源 id，不是插件 id |
| `inspect_plugin` | read | app / mcp / cli | `{url}` 或 `{code}`：检查不安装，逐音源试加载，返回预览（含音源、升级增删、接管）或可读的错误。AI 写插件时用它自查 |
| `install_plugin` | write | app / mcp / cli | `{url}` 或 `{code}`：检查后**一定在 OpenTone 窗口里弹安装确认框**，用户点「安装」才装，70 秒不操作视为拒绝。审批模式是“自动”、或对话里已批准，都照样弹；窗口没开就失败（`ui_offline`） |
| `set_plugin_enabled` | write | app / mcp / cli | 启用 / 停用 |
| `uninstall_plugin` | destructive | app / mcp / cli | 卸载。按现有规则确认：app 内走对话审批，外部 agent 走窗口确认 |

- 外部 agent（MCP / 命令行）受现有 `[mcp]` 开关约束：write 与 destructive 需要 `allowWrite`。
- 设置项没有工具：凭证不经过模型。
- 插件本身不会变成工具；工具清单固定，不随装卸变化（缓存不受影响）。

### 7.5 界面

- 设置新增「音源」一节（桌面与手机），放在「平台」一节之前，**一张卡一个插件**，包含：
  - 插件卡头：名称、版本、作者、整体启用开关、加载错误；只有一个音源时把音源 id 与网站并进卡头，不显得啰嗦；**单音源的卡头不再放平台开关**（卡头只留一个「启用」，平台开关只在「平台」一节，免得两个并排的开关分不清）；
  - 卡里逐行列出它的音源（多音源时）：名字、id、能力、要访问的网站、这一行的「启用 <音源名>」开关（就是 `config.toml` 的 `platforms`，不另造一套；不带「搜索」文字，`title` 写「关掉后不参与搜索与换源；歌单里它的歌仍可播放」）、设置入口（有设置项才显示）、这个音源自己的加载错误；某个音源有未填的 `password` 设置时在**那一行**标「待填写」；插件停用时开关置灰；
  - 每项的 `⋯` 菜单：设置 / 详情 / 重新加载 / 卸载（设置入口指向第一个声明了设置项的音源；多音源在每行各有「设置」）；
  - 「添加音源」菜单：从文件 / 从链接，以及「装上 Jamendo（CC 音乐）」（已装同一版本时不显示；随包版本更新时显示「更新 Jamendo」）。选中后走与导入相同的确认框，装好不弹设置框。
- 从文件：`<input type="file" accept=".js">` 读成文本发给 `inspect`，桌面与 Android 的 WebView 都可用。不做“把文件拖进窗口”：Tauri 的原生拖放会吞掉网页的拖放事件。
- 安装确认框，手动三种入口与 AI 安装共用一个组件，显示：
  - 名称、版本、作者、主页、**逐个音源列出**它的名字、id、将访问的网站、提供的功能与需要填写的设置项；总览的 hosts 仍是并集；sha256 前 12 位、来源（文件 / 链接 / AI 提交的代码）；
  - 升级时标出新增的音源、移除的音源（及其设置与存储会清掉）；安装会接管已单独安装的单音源插件时，写明「会接管已单独安装的：X、Y（它们的设置保留）」；
  - 提示：“这是第三方代码，OpenTone 不提供也不审核；它能访问上面列出的网站，能占用本机资源。”
  - 升级时标题为「升级 X a → b」，新增域名单独高亮。
- 设置框：按声明的设置项渲染表单，按音源分别保存。`password` 项显示“已填写”和「更换 / 清空」，不回显原值。
- 平台列表里，插件音源带「插件」标记与版本；平台开关、优先级沿用现有设置（同一个音源 id）。

### 7.6 批量导入（一个文件配完音源与模型）

用户可以把别人给的一个文件或一段文本交给应用：应用自己认出里面的音源插件与模型服务，**一个确认框逐项列出**，用户勾选后一次装好。认的格式都是公开生态里现成的约定，OpenTone **不定义自己的「配置包」信封格式**：

| 用途 | 沿用的约定 | 出处 |
|---|---|---|
| 插件清单（一个地址或文件列出多个插件） | `{"desc":"…","plugins":[{"name":"…","url":"https://…/x.js","version":"1.0.0"}]}` | MusicFree 的订阅清单 |
| 清单项的完整性校验（可选） | `"integrity": "sha256-<base64>"`（也认 `sha384-`、`sha512-`；空格分隔多个时按最强的那个校验） | W3C SRI（https://www.w3.org/TR/SRI/） |
| 插件头里的更新地址（可选） | `@updateURL`、`@downloadURL` | 用户脚本（Tampermonkey）的同名键 |
| 模型服务（环境变量） | `OPENAI_API_KEY`、`OPENAI_BASE_URL`；其它服务商的变量名见 models.dev 的 `env` | OpenAI SDK、models.dev |
| 模型服务（配置） | LiteLLM 的 `model_list`（`model_name` + `litellm_params.{model, api_base, api_key}`）；本项目的 `agent.toml` | LiteLLM 文档；§7.1 |

- **一个文件**：单插件 `.js`；多个插件**合并在一个 `.js`**（每个 `// ==OpenTonePlugin==` 头起一段，第一段之前的内容归第一段）——只为容错，不推荐；插件清单 `.json`；`zip` 压缩包（里面放上面任何一种，外加 `.env` / YAML / TOML 形式的模型服务）。zip 只解一层，条目名只用于显示，绝不用来写文件；要「一个文件配完」，打成 zip。
- **清单**：`desc`、`name`、`version` 只用于显示，以插件文件自己头部声明的为准。`url` 只许 https（由主程序按 §7.3 的下载规则取），zip 里的清单可以用**包内相对路径**指向包里的 `.js`。清单不含模型、不含 Key。
- **上限**：输入 ≤ 16 MB；zip 条目 ≤ 64 个、单个解压后 ≤ 1 MB、总解压 ≤ 16 MB；插件 ≤ 32 个、模型服务 ≤ 32 个。非 UTF-8 文本拒绝。
- **Key**：`.env` 或 YAML 里带 Key 的 zip 等于把 Key 给了拿到文件的人。Key 只进 sidecar 的暂存（内存，10 分钟，用过即删），确认框只显示「带 Key」，接口与日志里没有 Key。
- **随包音源**：`POST /api/setup/inspect` 还接受 `{"builtin":"jamendo-cc"}`（第四个输入形态，与 `text` / `data` / `url` 互斥），来源是 sidecar 里 `go:embed` 的那份 `sidecar/internal/plugin/examples/jamendo-cc.js`；确认框里的来源写「随 OpenTone 附带」，`origin` 为 `builtin`，其余流程与普通导入完全相同（含确认、启用、事件）。未知的 id 返回 400。首次启动时 sidecar 用同一套 inspect → install 自动装上并启用（只做一次，卸载后不会装回；见 `docs/wiki/business/startup.md`）；设置与引导里的「装上 Jamendo」也走这一条。随包版本的 `clientId` 设置项带默认值 `38d7ab83`（Jamendo 公开的公用 id，可能被限流），用户可以换成自己申请的；429 或鉴权失败时报错里给出「可换成自己的 client_id（设置 → 音源 → Jamendo → 设置）」与 `developer.jamendo.com`。
- **接口**（只给界面，不是给 AI 的工具）：`POST /api/setup/inspect` 识别并逐个检查，返回 `{stageId, name, plugins[], models[], skipped[]}`，每个插件项带着它的音源清单（`sources`，形状同检查预览），界面据此逐音源列出；`POST /api/setup/apply` 只应用勾选的项，逐项给结果。插件仍是一次确认覆盖一批：确认框里逐个列出、可逐项取消。

### 7.7 订阅里的音源

订阅（一个 https 清单；在「设置 → 音源」里添加，见 [plugins.md](wiki/platform/plugins.md)）里的插件只在内存里运行，安装、升级、卸载、确认仍按整份插件。订阅刷新时：

- 某个已批准的插件新增了音源，只要新音源的 `@hosts` 都在这个插件**已批准**的网站范围内，就直接载入、不重新确认——各音源的设置与 `ot.store` 互不可见，新音源读不到别的音源的凭证。新增了范围外的网站，整份插件才转为「待确认」，用户确认后才载入。
- 刷新后不再提供的音源：摘下 provider、清掉它的 `ot.store`，但用户填的设置项保留（设置是用户的，取消订阅也一样）。
- 同一订阅里两个插件声明了同一个音源 id：先出现的载入，后出现的报冲突、不载入，不会静默顶掉。

## 8. 测试与验收

**Go 单测**（`internal/plugin`、`internal/netguard`）：
- 解析：缺字段、坏 id、坏版本、不认识的 `@api`、`@hosts` 含 `*`/IP/localhost、超 1 MB、保留名 → 拒绝，且错误可读；`@api 2` 的合格文件、每条拒绝规则各一例（没有音源段、`@api 1` 带音源段、插件头带 `@hosts`、音源 id 重复 / 不合格 / 保留名、超过 32 个音源、未闭合的音源段），以及编译后行号与原文件一致。
- 沙箱：
  - 死循环、await 之后的死循环、永不落定的 Promise、病态正则都按时结束；原生长操作时调用方按时返回；
  - 加载时联网被拒；越权域名、跳转出界、访问回环 / 私网、超大响应、超时 → 失败；
  - `require`/`fetch` 不存在；异常不影响下一次调用；VM 池并发正确（`-race`）；卡死 VM 上限；熔断。
- 宿主接口：crypto 与已知向量对比；`ot.store` 的配额与 TTL；`ot.settings` 的读取与默认值；跳转到别的主机时去掉 Cookie。
- 隔离：音源甲访问音源乙声明的网站被拒；甲读不到乙的设置与 `ot.store`；共用前置代码两边都能用，但各自一份状态。
- 适配：校验与截断（缺 id、超长、extra 超 2 KB、保留键）；`extra` 往返；错误码映射；能力推导。
- 管理：
  - inspect → install 只认 stageId；升级、重装、降级的判定与新增域名；
  - 装一个多音源插件注册每一个音源（各自能搜、取地址）；停用 / 启用 / 卸载 / 重启覆盖全部音源；一个音源加载失败其余仍可用；
  - 升级增删音源：被删的 `ot.store` 与设置清掉、新增的默认启用；
  - 四条冲突规则各一例；接管后设置与 `ot.store` 还在、旧行软删、旧文件删除；
  - 卸载 = 软删 + 删文件 + 清全部音源的 `ot.store` 与设置；
  - 重启后恢复；文件被改动时拒绝加载；
  - 默认启用并把每个音源 id 追加进 `platforms`；
  - 设置项不出现在工具结果与日志里；多音源插件的顶层设置接口返回 400，逐音源接口可用。
- 工具：`install_plugin` 在 auto 模式和已批准时仍下发窗口确认；拒绝、超时、窗口离线三种情况。

测试里用 `httptest` 起假的上游，需要放行回环：sidecar 增加隐藏参数 `--plugin-allow-loopback`（只给测试和 e2e 用，界面里没有入口）。

**集成**：用测试插件跑通 搜索 → 合并排序 → 播放（代理）→ 下载 → 换源 → 加入歌单 → 重启后从歌单播放 → Agent `find_songs` / `show_songs` → Agent `install_plugin`。

**e2e**：新增套件 `plugins`（双内核），内容：
- 从文件导入测试插件，检查确认框内容；
- 装一个 2 音源的假插件：确认框列出两个音源，设置里一张卡两行、各自开关，搜索里两个平台都出结果，卸载后两个都消失；
- 填设置项；
- 搜索出插件结果并播放；
- 停用后搜索不再出现；
- 卸载；
- 手机宽度下同样走一遍；
- 假模型调用 `install_plugin` 时弹出确认框。

**文档**：
- wiki 新增 `platform/plugins.md`（实现与规则）；
- `docs/PLUGIN-API.md`：给插件作者的开发指南，开源时公开，只讲接口，**不附任何商业平台的插件**；
- 示例插件只用假数据，或开放授权的接口；`jamendo-cc.js`（CC 授权音乐）随安装包附带、首次启动自动安装并启用（只做一次），源码只在 `sidecar/internal/plugin/examples/` 一份。
