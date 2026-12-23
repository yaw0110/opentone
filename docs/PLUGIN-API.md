# OpenTone 音源插件开发指南（`@api 1` 与 `@api 2`）

OpenTone 自己不带任何商业音乐平台。「歌从哪里来」由**音源插件**决定：一个插件是一个 JS 文件，里面可以只有一个音源（`@api 1`，音源 id = 插件 id），也可以带多个音源（`@api 2`）。安装、升级、卸载、确认都按**插件**；歌曲、歌单、映射里的平台 id 是**音源 id**。用户在「设置 → 音源」里从文件或链接导入，也可以让 OpenTone 里的助手（或通过 MCP 连接的外部 agent）安装，安装前一定会弹出确认框。安装包另带一个 Jamendo（CC 授权音乐）音源（`builtin`）：首次启动时自动安装并启用，只做一次，卸载后不会装回；设置里也能手动装上。

本文只讲接口。示例：
- [`docs/plugin-examples/hello.js`](plugin-examples/hello.js)：不联网的最小示例，用假数据演示能力、设置项、`ot.store` 与报错。
- [`docs/plugin-examples/hello-pack.js`](plugin-examples/hello-pack.js)：一个插件两个音源，演示共用前置代码、各自的搜索与设置项。
- [`sidecar/internal/plugin/examples/jamendo-cc.js`](../sidecar/internal/plugin/examples/jamendo-cc.js)：用 Jamendo 公开接口播放 CC 授权音乐，演示 `ot.http`、带默认值的 client_id 设置项、榜单。这份文件只留这一处，用 `go:embed` 编进 sidecar；没有 `client_id` 时用附带的公用 id（可能被限流），也可以填自己申请的。

> 插件是第三方代码，OpenTone 不提供也不审核。请只发布你有权使用的接口；不要在插件里内置别人的账号或凭证。

## 1. 最小插件

```js
// ==OpenTonePlugin==
// @id          my-source
// @name        我的音源
// @version     1.0.0
// @api         1
// @author      你的名字
// @description 一句话说明
// @hosts       api.example.com
// ==/OpenTonePlugin==

module.exports = {
  async search(keyword, page, pageSize) {
    const r = await ot.http.get("https://api.example.com/search", {
      query: { q: keyword, page, size: pageSize },
      responseType: "json",
    });
    return {
      songs: r.json.items.map((x) => ({ id: x.id, name: x.title, artist: x.artist, duration: x.seconds })),
      hasMore: r.json.hasMore,
    };
  },
  async url(song, quality) {
    const r = await ot.http.get("https://api.example.com/play/" + song.id, { responseType: "json" });
    return { url: r.json.audio };
  },
};
```

## 2. 注释头

| 字段 | 必填 | 规则 |
|---|---|---|
| `@id` | 是 | **插件 id**，`^[a-z][a-z0-9_-]{1,31}$`，同一台机器上唯一；`local` 保留。它不是平台 id（只有单音源插件才恰好相同）：歌单、映射、下载记录按**音源 id** 记住歌，发布后不要改 |
| `@name` | 是 | 插件显示名，≤ 32 字 |
| `@version` | 是 | `x.y.z`，可带 `-pre`。同 `@id` 再装时，界面按版本标「升级 / 重新安装 / 降级」；音源没有自己的版本 |
| `@api` | 是 | 写 `1`（一个音源）或 `2`（带音源段，见 §2a） |
| `@hosts` | 否 | 插件会访问的全部域名，逗号分隔：`ot.http`、`url()` 返回的音频地址、封面、播放时的跳转都只能落在这里。`api.example.com` 精确匹配；`*.example.com` 匹配所有子域（不含 `example.com` 本身）。不能写 `*`、IP、`localhost`、`.local`。**不写 = 不能联网**。`@api 2` 写在每个音源头上，插件头不许写。安装确认框会把它们列给用户看 |
| `@author` `@homepage` `@description` | 否 | 展示用；`@homepage` 必须是 https，`@description` ≤ 200 字 |
| `@updateURL` `@downloadURL` | 否 | 新版本发布在哪里（同 Tampermonkey 用户脚本的同名键），必须是 https。现在只解析并记下，**不会自动更新**；从链接安装而没写时，记下的就是安装来源地址 |

文件 ≤ 1 MB，UTF-8。代码风格是 CommonJS：`module.exports = { … }`；没有 `require`，所有代码写在一个文件里。

## 2a. 一个插件多个音源（`@api 2`）

**什么时候拆成多个音源**：几个网站（或同一个网站的不同入口）共用同一段签名、解密、格式化代码，但各有自己的音源 id、`@hosts`、设置项或功能——把它们放进一个插件，用户装一次就得到全部，升级也一起。**什么时候还是一个音源**：只连一个网站、一套凭证；或者两段代码的网站与凭证完全不同、生命周期也不同，分成两个插件更好装也好卸。

格式：插件头写 `@api 2`，不写 `@hosts`；插件头之后可以有一段**共用前置代码**（每个音源的沙箱里都会先执行），然后每个音源一段 `// ==OpenToneSource==` … `// ==/OpenToneSource==`，每段之后是这个音源的 `module.exports`：

```js
// ==OpenTonePlugin==
// @id          demo-pack
// @name        示例音源包
// @version     1.0.0
// @api         2
// @author      someone
// ==/OpenTonePlugin==

// 共用前置代码（可选）：每个音源都会先执行一遍
function sign(s) { return ot.crypto.md5("salt" + s); }

// ==OpenToneSource==
// @id          alpha
// @name        甲音源
// @hosts       api.alpha.example, *.cdn.alpha.example
// @description 可选
// ==/OpenToneSource==
module.exports = {
  settings: [{ key: "cookie", label: "Cookie", type: "password" }],
  async search(keyword, page, pageSize) { /* … */ },
  async url(song, quality) { /* … */ },
};

// ==OpenToneSource==
// @id          beta
// @name        乙音源
// @hosts       beta.example
// ==/OpenToneSource==
module.exports = { async search() { /* … */ } };
```

规则：

- `@id`、`@name`、`@hosts`、`@description` 的规则与插件头相同（`@id` 不能是保留名 `local`）；同一文件里音源 id 不得重复，可以等于插件 id。一个插件最多 32 个音源。
- 每个音源各自满足「`search` 与 `url` 至少有一个」，`stream`、`settings`、能力推导都按这个音源自己的 `module.exports` 算。
- 每个音源一个独立沙箱：自己的 VM 池、自己的 `@hosts`（甲访问不了乙声明的网站）、自己的 `ot.store` 前缀（`plugin:<音源 id>:`）与自己的设置项分节。甲读不到乙的设置与存储。
- 共用前置代码在每个音源的沙箱里各执行一遍；模块级变量因此各有一份，不要拿它当跨调用、跨音源的共享状态（要共享就用 `ot.store`，但只限同一个音源）。
- 编译时保持行号：报错里的行号就是文件里的行号。
- 注释头与音源段按**行**识别，主程序不解析 JS 语法：`// ==OpenTonePlugin==`、`// ==/OpenTonePlugin==`、`// ==OpenToneSource==`、`// ==/OpenToneSource==` 必须从这一行的开头写（前面只允许空白），这一行除它之外不要写别的内容。字符串、模板字符串、块注释里出现同样的一行也会被当成头/音源段——不要把这些标记放进代码或注释文本里。
- 只有一个音源就别用 `@api 2`：写 `@api 1`（音源 id = 插件 id），安装确认与设置都更直接。反过来，`@api 1` 的文件里出现音源段会被拒绝，并提示改 `@api 2`。

## 2b. 通过订阅分发

插件也可以放在一个 https 订阅清单里（MusicFree 形状，`{"plugins":[…]}`），sidecar 每次启动重新取，只放内存，不写本机文件。订阅方更新某个已批准的插件、新增了音源而新音源的 `@hosts` 都在这个插件已批准的范围内时，用户不用再确认就载入；新增了范围外的网站才提示「重新确认」。各音源的设置与 `ot.store` 互不可见，新音源读不到别的音源的凭证。

## 3. 导出的函数与能力

每个音源导出了哪些函数，它就有哪些能力；不用另外声明。`search` 与 `url` 至少要有一个。

| 函数 | 能力 | 返回 |
|---|---|---|
| `search(keyword, page, pageSize)` | 搜索 | `{ songs: Song[], hasMore }`，或直接 `Song[]`。`page` 从 1 开始，`pageSize` 通常 30 |
| `url(song, quality)` | 播放与下载 | `{ url, ext?, preview?, headers? }`，或直接 url 字符串 |
| `lyrics(song)` | 歌词 | LRC 文本（没有时间轴的纯文本也行），或 `{ lrc }` |
| `toplists()` + `toplistSongs(id)` | 榜单 | `List[]`；`Song[]` |
| `playlistSongs(id)` | 歌单 | `Song[]`（或 `{ songs }`） |
| `recommendPlaylists()` | 推荐歌单（可选） | `List[]` |
| `searchPlaylists(keyword)` + `playlistSongs` | 搜歌单 | `List[]` |
| `playlistCategories()` + `categoryPlaylists(id, page)` | 歌单分类 | `Category[]`；`List[]` |
| `searchAlbums(keyword)` + `albumSongs(id)` | 专辑 | `List[]`；`Song[]` |

另外两个可选的导出是数据，不是函数：

```js
module.exports = {
  // 播放方式。cacheFirst: true 表示要先整首下载再播放（例如不能按 Range 读取的流）；ext 是缺省扩展名
  stream: { cacheFirst: false, ext: "mp3", headers: { Referer: "https://example.com/" } },
  // 设置项，见 §6
  settings: [{ key: "token", label: "Token", type: "password" }],
  …
};
```

## 4. 数据结构

### Song

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | string / number，必填 | 平台内的歌曲 id，≤ 128 |
| `name` | string，必填 | ≤ 256 |
| `artist` `album` | string | ≤ 256 |
| `albumId` | string | |
| `duration` | number | 秒 |
| `cover` | string | http(s) 图片地址，域名要在 `@hosts` 里（不在的会被丢掉，不算错误），不能是本机或内网地址。请给缩略图（约 500 像素）而不是原图：列表一屏几十张，原图会加载得很慢 |
| `link` | string | 网页地址 |
| `ext` | string | 已知的扩展名（`mp3` `flac` `m4a`…） |
| `playable` | boolean | 默认 true。false 时 OpenTone 会按自己的规则找别的版本，并当场告诉用户 |
| `vip` `preview` | boolean | 需要会员 / 只能试听 |
| `extra` | { [key]: string } | **你自己的数据**，随歌曲存进歌单、队列、下载记录，之后 `url(song)`、`lyrics(song)` 收到的 song 带着它。合计 ≤ 2 KB；键 `playable` `vip` `preview` `preview_only` 被主程序占用，写了会被删掉 |

`source` / `platform` 由主程序填成提供这首歌的**音源**的 `@id`。一次最多 100 首（列表 200 项），多的截断。必填字段缺失或类型不对，这次调用就算失败（不会把半截数据交给界面）。

### List（榜单、歌单、专辑）

`{ id, name, cover?, creator?, count?, desc?, playCount? }`

### Category

`{ id, name, group?, hot? }`

### url 的返回

`{ url, ext?, preview?, headers? }`

- `url` 必须是 http(s)，**域名必须在 `@hosts` 里**、端口是 80 / 443 / 8080 / 8443，也不能指向本机或内网地址；播放与下载时的跳转逐跳按同样规则检查。音频在 CDN 上就把 CDN 的域名（可以用 `*.cdn.example.com`）写进 `@hosts`：安装确认框据此告诉用户插件会访问哪些网站。
- `headers`：播放与下载请求要带的请求头，合并在 `stream.headers` 之上。可以带用户在设置项里填的 `Cookie` / `Authorization`；跳转到别的域名时这两个头会被去掉。
- `quality` 参数：`""`（自动）、`low`、`standard`、`higher`、`high`、`lossless`。不支持的档位请自己选最接近的。

## 5. 宿主接口 `ot`

插件里只有 `ot`、`console` 和 JS 语言本身（async/await、Promise、class、`?.`、`??`、JSON、正则……）。没有 `fetch`、`require`、`setTimeout`、文件、进程、环境变量。

### `ot.http`

```js
const r = await ot.http.request({
  method: "GET",               // GET | POST | PUT | HEAD
  url: "https://api.example.com/x",
  query: { a: 1, b: "晴天" },   // 自动编码，按写的顺序追加到 url（有的接口认参数顺序）
  headers: { "User-Agent": "…" },
  body: "raw text",            // 或 json: {...}（自动 Content-Type）或 form: {...}（按写的顺序编码），三选一
  responseType: "text",        // text | json | base64
  timeout: 10000,              // 毫秒，最长 15000，也不会超过这次调用剩下的时间
});
r.status; r.ok; r.headers;     // headers 的键是小写；多个 Set-Cookie 用换行连接
r.text; r.json; r.base64; r.url;   // url 是跳转后的地址
ot.http.get(url, opts); ot.http.post(url, opts);
```

- 只能访问 `@hosts` 里的域名（跳转也一样，最多 5 次）；只许 http/https，端口 80 / 443 / 8080 / 8443。
- 目标解析到本机或内网地址一律失败。插件请求不走系统代理。
- 响应 ≤ 5 MB；同一插件同时最多 4 个请求，多的排队。
- 没有 Cookie 罐：要保留 `Set-Cookie`，自己存进 `ot.store`，下次自己带上。
- 失败时抛出错误，可以 `try/catch`。`responseType: "json"` 时，2xx 但响应不是 JSON 仍会抛错；非 2xx 且响应不是 JSON 时**不会**抛错，返回值里有 `status`、`text`，`json` 为 `undefined`（如 Jamendo 的 429 空响应）。插件加载时（顶层代码）不能调用。

### `ot.crypto` 与 `ot.encode`

所有输入输出都是字符串。`in` 是输入的编码：`utf8`（默认）、`hex`、`base64`、`binary`（每个字符一个字节，0–255）；`out` 是输出的编码：`hex`、`base64`、`binary`、`utf8`。

```js
ot.crypto.md5(data, out = "hex", in = "utf8");    // sha1 / sha256 同
ot.crypto.hmacSha256(key, data, out = "hex", in = "utf8");
ot.crypto.randomBytes(n, out = "hex");           // n ≤ 1024
ot.crypto.aesEncrypt({ mode: "cbc" | "ecb", key, iv, data, padding: "pkcs7" | "none", in, out = "base64", keyIn = "utf8" });
ot.crypto.aesDecrypt({ mode, key, iv, data, padding, in = "base64", out = "utf8", keyIn });
ot.crypto.rsaEncrypt({ modulus: "十六进制", exponent: "010001", data, padding: "none" | "pkcs1", in, out = "hex" });
// padding "none" 是不加填充的 RSA（m^e mod n，左侧补零到模数长度），一些网页播放器用它

ot.encode.base64(data, in = "utf8");   ot.encode.unbase64(b64, out = "utf8");  // 解码也接受 url-safe 与不带 = 的
ot.encode.hex(data, in = "utf8");      ot.encode.unhex(hex, out = "utf8");
```

### `ot.store`

每个音源自己的小键值存储（同一个插件的音源各一份），跨调用、跨重启都在（同一个音源的多个调用可能跑在不同的 VM 里，**模块级变量不可靠**，要共享的状态放这里）：

```js
ot.store.get(key);                // 字符串或 null
ot.store.set(key, value, ttlSeconds?);
ot.store.delete(key);
```

键 ≤ 128 字节，值 ≤ 64 KB，每个音源合计 ≤ 1 MB。卸载插件时清空它全部音源的；升级移除某个音源时清空那一个的。

### `ot.settings`

```js
ot.settings.get("token");   // 用户填的值；没填用 default；都没有是 ""；switch 是 "true" / "false"
```

只能读 `settings` 里声明过的键，加载时（顶层代码）不能读。

### 其它

```js
ot.log.debug(...args); ot.log.info(...); ot.log.warn(...);   // 写进 OpenTone 的日志，每分钟最多 60 条
console.log(...)                                            // 同 ot.log.debug
ot.error(code, message)                                      // 见 §7
await ot.sleep(ms)                                           // ≤ 3000 毫秒，重试退避用
ot.env                                                       // { app: "0.7.0", api: 1, platform: "desktop" | "android" }
```

## 6. 设置项（让用户填 client_id、Cookie 之类）

```js
settings: [
  { key: "clientId", label: "client_id", type: "text", help: "在某某网站免费申请", placeholder: "…" },
  { key: "cookie", label: "Cookie", type: "password", help: "可选，填了能播更多歌" },
  { key: "region", label: "地区", type: "select", options: ["cn", "global"], default: "cn" },
  { key: "hq", label: "优先高音质", type: "switch", default: "false" },
],
```

- 设置项属于**音源**：`@api 2` 的每个音源写在自己的 `module.exports.settings` 里，界面按音源分开展示与保存，`ot.settings.get` 只读得到这个音源的那一节。
- `type`：`text`、`password`、`select`（要 `options`）、`switch`。最多 20 项，`key` 合 `^[a-zA-Z][a-zA-Z0-9_]{0,31}$`。
- `default`：用户没填时 `ot.settings.get(key)` 返回它；用户填了自己的值就用用户的，清空后回到默认值。
- 值只保存在用户本机（与 OpenTone 的配置同目录，仅本人可读），不进数据库、日志、会话导出；`password` 类的值在日志里被打码，界面上只显示「已填写」，**助手与外部 agent 既看不到也改不了**。
- 用户改了设置，下一次调用就读到新值。

## 7. 报错

直接 `throw new Error("…")` 就行；想让 OpenTone 给出准确的中文提示，抛：

```js
throw ot.error("vip_required", "这首要会员");
```

| code | 含义 |
|---|---|
| `not_found` | 没有这首 / 没有结果（不算插件故障） |
| `vip_required` | 需要会员 |
| `rate_limited` | 被限流 |
| `network` | 网络或接口出错 |
| `unsupported` | 不支持（例如还没填必需的设置项） |

你写的 message 只进日志，用户看到的是按 code 的固定句子。

## 8. 限制与沙箱

| 项 | 限制 |
|---|---|
| 加载（顶层代码） | 2 秒内跑完；不能联网、不能读设置项 |
| 一次调用 | `search` 10 秒，榜单 / 歌单类 15 秒，`url` 20 秒，`lyrics` 10 秒；超时即失败 |
| 正则 | 单次匹配最长 1 秒，超时在 JS 里抛 RangeError |
| 递归 | 调用栈有上限，无限递归会抛错而不是让程序崩溃 |
| 并发 | 每个插件最多 4 个 VM；各 VM 独立执行顶层代码 |
| 熔断 | 搜索连续失败 5 次（`not_found` 不算）暂停 60 秒；播放、下载、歌词不受影响 |
| 内存 | 没有硬上限，请不要一次分配巨大的数组或字符串 |

超时或卡住的调用会被放弃；正在跑原生操作（例如一次超大的 `Array.fill`）的 VM 打断不了，同一插件这样的 VM 达到 4 个时，新的调用会直接失败，直到它们结束。

## 9. 调试

1. 改好后在「设置 → 音源 → 添加音源 → 从文件」重新导入（同 `@id` 会提示「重新安装 / 升级」）。装好的文件被改动过就不会再加载，这是有意的：要改就重新导入。
2. `ot.log` / `console.log` 的输出在 OpenTone 的日志里：Mac 是 `~/Library/Caches/opentone/logs/sidecar.log`，每行带 `plugin <id>`。
3. 让 OpenTone 的助手帮你检查：它有 `inspect_plugin` 工具，能在不安装的情况下解析、试加载你的代码并说出哪里不合格。
4. 插件状态乱了（例如 `ot.store` 之外的缓存），用「⋯ → 重新加载」丢掉所有 VM 并清除熔断。

## 9a. 检查工具

OpenTone 仓库带一个命令行检查工具，对真实接口逐项调用你的插件（搜索两页、播放地址并取音频开头确认是音频、歌词、榜单、歌单、专辑，以及各列表的封面：有封面的行不到八成、抽查的图不到八成能打开、或平均超过 300 KB 都算失败），退出码是失败项数：

```bash
cd sidecar
go run ./cmd/opentone-plugin-check -q 晴天 -set token=xxx /path/to/plugin.js
go run ./cmd/opentone-plugin-check -q 晴天 -source alpha /path/to/pack.js
```

`@api 2` 的文件默认逐个音源检查；`-source <音源 id>` 只检查其中一个。播放地址默认按自动和 `high` 各取一次；`-quality ,standard,lossless` 改成别的档位组合（空项 = 自动）。音源本来就没有封面时用 `-skip-covers` 跳过封面检查。

## 10. 版本兼容

`@api 1` 与 `@api 2` 发布后都只增不改：新的宿主接口、可选字段会加上，现有的行为不会变。`@api 2` 在只认 1 的旧版 OpenTone 上会被拒绝安装，并说明原因（有意如此：旧版不认识音源段，不能装半个插件）。
