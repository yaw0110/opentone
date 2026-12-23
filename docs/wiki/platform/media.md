---
title: 播放流、试听缓存与转码
summary: /api/stream 怎么把平台的音频交给 WebView（直通代理、WebKit 不认的格式换档或转 m4a、声明了先缓存再播的音源）、试听缓存的上限与淘汰、ffmpeg 的查找与用途，以及手机没有 ffmpeg 时的处理。
code:
  - sidecar/internal/api/media.go
  - sidecar/internal/api/cover.go
  - app/src/ui/cover.ts
  - sidecar/internal/netguard/netguard.go
  - sidecar/internal/stream/cache.go
  - sidecar/internal/stream/format.go
  - sidecar/internal/stream/proxy.go
  - sidecar/internal/transcode/ffmpeg.go
  - sidecar/internal/transcode/tags.go
  - sidecar/internal/download/queue.go
  - sidecar/internal/download/export.go
  - sidecar/internal/download/move.go
  - sidecar/internal/download/verify.go
  - sidecar/internal/config/config.go
  - sidecar/internal/provider/httpclient.go
related: [00-overview.md, platform/providers.md, platform/architecture.md, business/downloads-export.md, business/playback-substitute.md]
updated: 2026-12-14
---

# 播放流、试听缓存与转码

## 是什么 / 用户看到什么

点播放，歌声从 WebView 的 `<audio>` 出来；拖进度条、暂停恢复都不会重新下载整首。这些在 sidecar 里由三块东西撑着：`/api/stream`（把平台的音频 URL 变成 WebView 能直接播的流）、试听缓存（有些平台的音频必须先落盘才能播，也让重复听更快）、ffmpeg 封装（转格式、写标签；本机装了才有）。手机没有 ffmpeg，行为不同，见最后一节。

## 规则

1. **前端从不直接访问平台的音频地址**：`<audio src>` 指向 `GET /api/stream?s=<base64url 歌曲 JSON>&token=…`（`app/src/api.ts:streamUrl`，令牌放查询串因为 `<audio>` 不能带请求头）。sidecar 带上该平台需要的 `Referer` / `User-Agent`（`Provider.ProxyHeaders`）再回源，前端因此不必面对防盗链。
2. **直通代理**：URL 的音频格式 WebKit 能播（`mp3 / mpeg / m4a / aac / mp4 / flac / wav`，`sidecar/internal/stream/format.go:IsWebKitPlayable`）就用 `ProxyGET` 反向代理：转发 `Range`，回传 `Content-Type / Content-Length / Content-Range / Accept-Ranges`，没有 `Accept-Ranges` 时补 `bytes`。某些 CDN（B 站）回 `application/octet-stream`，WebKit 不认，所以直通前按扩展名**改写 `Content-Type`**（`sidecar/internal/api/media.go:contentTypeForExt`）。
3. **WebKit 不认的格式（如 ogg）**依次尝试：换音质档再取 URL（`PlayableQualities`：high、standard、higher、low、lossless，取第一个 WebKit 能播的）→ 都不行就**下载整首并用 ffmpeg 转成 m4a**（AAC 256k，写进试听缓存后用 `http.ServeContent` 支持 Range）→ 没有 ffmpeg 返回 **415** 与一条说明。
4. **本地音乐的文件直接从磁盘播**：实现 `provider.LocalFiler` 的音源（`local`）由 `handleStream` 对文件 `ServeContent`，WebKit 不认的格式用 ffmpeg 转 m4a 缓存（`sidecar/internal/api/local.go:Server.serveLocalFile`，见 [local-library.md](../business/local-library.md)）。
5. **声明“必须先缓存再播”的音源走缓存模式**（插件 `stream.cacheFirst`，例如不能按 Range 读取的流）：先整首取回落盘再 `ServeContent`。`handleStream` 不认平台 id，只问 `sidecar/internal/provider/stream_policy.go:StreamPolicyOf`（`StreamPolicy{CacheFirst, DefaultExt}`，没声明的缺省 mp3）；这个策略是内部的，不进 `/api/platforms`（R-48）。`?mode=cache` 也能对任何平台强制，前端目前不用。缓存文件的扩展名依次取：歌曲自带 → 解析出的 URL 的扩展名 → 平台的 `DefaultExt`。
6. **音频 URL 缓存 10 分钟、最多 512 条**（`urlCache`），歌词缓存 30 分钟（`lyricsCache`）；**URL 不缓存失败**。试听 URL 的 `preview` 标记（`/api/url` 返回）告诉前端这是约 30 秒的试听。
7. **试听缓存**（`sidecar/internal/stream/cache.go:Cache`）：目录 `<数据目录>/stream-cache`（Mac：`~/Library/Caches/opentone/stream-cache`），文件名 `<平台>-<清洗后的歌曲 id>.<扩展名>`；**同一首歌的并发请求只做一次**（`singleflight`）；每次写完后检查总大小，超过 **1 GiB**（`maxCacheBytes`）就按**修改时间从旧到新**删文件直到不超；命中时刷新修改时间（近似 LRU）。写入先到 `.part` 再改名，`.part` 不参与淘汰。缓存可随时整个删除。
8. **封面**：界面里的封面一律用 `app/src/ui/CoverImg.vue`（逻辑在 `app/src/ui/cover.ts:useCover`），不直接写 `<img>`。`https` 封面先直接向图片服务器要；失败、或 2.5 秒（`SLOW_MS`）还没加载完，改走封面代理，并且这次运行里该主机后面的封面直接走代理；代理也取不到时再直连一次、不限时；都不行才显示占位。换了封面地址就从头来过，上一张坏图不会影响下一首（D-60）。`http://` 封面只走代理（Tauri 的 CSP 不放行外部 http 图片，`app/src/api.ts:coverSrc`）。前端同时最多 2 张封面走代理（`MAX_PROXIED`）：webview 到 sidecar 最多 6 条连接，要留给音频流、事件流与接口。
   **封面代理** `/api/cover?u=…&token=…`（`sidecar/internal/api/cover.go:Server.handleCover`）只接受 `http/https`，不访问本机与内网地址（`sidecar/internal/netguard/netguard.go:Client`，封面地址可能来自音源插件，也因此不走系统代理），上限 5 MB，总共 10 秒，必须是 `image/*`，响应 `Cache-Control: private, max-age=86400`。图片服务器 1.2 秒没回就再发一个请求、3 秒再发一个，取最先成功的（`sidecar/internal/api/cover.go:fetchCover`）。取到的图存 `<数据目录>/cover-cache`（上限 200 MB，淘汰规则同试听缓存），下次启动不用再取。
   封面多大由音源插件决定：主程序不改写地址，插件应给缩略图地址（`docs/PLUGIN-API.md`）。搜索里合并的一行，首选版本没有封面时显示其它版本的（`app/src/ui/SongList.vue:coverOf`）。
9. **客户端分两种**（`sidecar/internal/provider/httpclient.go`）：`searchClient` 整体 20 秒超时；`StreamClient` 只限制拨号、TLS 与等响应头（20 秒），**不限 body**——音频流长度不定，靠请求的 context 取消。**音源插件的歌**改用带本机 / 内网防护的同类客户端（`sidecar/internal/provider/httpclient.go:FetchClient`），请求头是平台头加 `url()` 返回的头（`sidecar/internal/provider/provider.go:FetchHeaders`），见 [plugins.md](plugins.md)。
10. **ffmpeg 的查找**（`sidecar/internal/transcode/ffmpeg.go:findTool`）：先试 Homebrew 的固定路径（`/opt/homebrew/opt/ffmpeg/bin`、`/usr/local/opt/ffmpeg/bin`、`/opt/homebrew/bin`、`/usr/local/bin`），再试 `PATH`；每个候选都实际执行 `-version` 验证能跑（`PATH` 里可能有坏掉的 `ffmpeg-full` 链接）。**找到就在进程生命周期内缓存，没找到缓存 30 秒**（用户可能刚装）。`ffprobe` 同理。**应用不捆绑 ffmpeg**（是否捆绑待评估，体积大）。
11. **ffmpeg 的用途**：下载后转 MP3（`Convert`，码率取设置与源码率的较小值 `EffectiveBitrate`，写 ID3v2.4 标签与封面）、写标签（`WriteTagsInPlace`，重封装）、导出转码（mp3 / flac / m4a / wav）、上面的 ogg → m4a 试听；`ffprobe` 用于下载后的校验与码率时长（`transcode.Probe`）。
12. **下载文件的落盘约定**（详见 [business/downloads-export.md](../business/downloads-export.md)）：先写 `<目标>.part`；共享音乐目录拒绝 `.part` 时改写到暂存目录（`config.DownloadScratchDir`，应用缓存），完成后再移动到位，跨文件系统的 `EXDEV` 退化为复制后删除（`sidecar/internal/download/move.go:moveFile`）；共享存储写不进去时落到应用私有的下载目录（`PrivateDownloadDir`）。

## 流程：一次播放

```mermaid
flowchart TD
  A["WebView 的 audio 元素请求 /api/stream?s=…"] --> B{"音源声明先缓存 或 mode=cache?"}
  B -- 是 --> C["serveCached：Cache.Ensure → fetchToFile → ServeContent"]
  B -- 否 --> D["resolvePlayableURL：URL（缓存 10 分钟）"]
  D --> E{"扩展名 WebKit 能播?"}
  E -- 是 --> F["改写 Content-Type → ProxyGET（转发 Range）"]
  E -- 否 --> G["依次试 high / standard / higher / low / lossless"]
  G --> H{"有能播的?"}
  H -- 是 --> F
  H -- 否 --> I{"找得到 ffmpeg?"}
  I -- 是 --> J["serveTranscoded：下载 → 转 m4a → 进试听缓存 → ServeContent"]
  I -- 否 --> K["415 Unsupported Media Type"]
```

## 手机没有 ffmpeg

- 没有 ffmpeg 与 ffprobe，**不提供转码导出**（`EnqueueExport` 在找不到 ffmpeg 时直接报错；界面在 Android 上不提供导出）。
- **下载保存原始格式**：`config.normalize` 一见到系统音乐目录（`PublicMusicDir` 非空）就把 `downloadFormat` 强制为 `original`（`sidecar/internal/config/config.go:normalize`）；即使之后检查要求 MP3，队列也只加一条警告「手机版保存原始格式」而不是报错（`sidecar/internal/download/queue.go`）。
- **校验去掉 ffprobe 的探测**：只做文件头检查，不再给「ffprobe not found」的英文警告（`sidecar/internal/download/verify.go:VerifyFile`）。
- **播放**：WebView 的 Chromium 能播 ogg 等更多格式，直通代理基本够用；遇到仍不能播的格式没有转码兜底，返回 415。
- 共享音乐目录（`Music/OpenTone`）拒绝 `.part`、封面图与普通文本：`.part` 写在应用缓存，完成后复制进去；`.lrc` 与音频直接写；封面留在缓存；写完通知系统媒体库扫描（壳的 `scan_media_file`）。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 歌词、URL、播放、封面接口 | `sidecar/internal/api/media.go`、`sidecar/internal/api/cover.go` | `Server.handleStream`、`Server.resolvePlayableURL`、`Server.serveTranscoded`、`Server.serveCached`、`fetchToFile`、`contentTypeForExt`、`Server.handleCover` |
| 反向代理 | `sidecar/internal/stream/proxy.go` | `ProxyGET` |
| 格式判断与 m4a 转码 | `sidecar/internal/stream/format.go` | `IsWebKitPlayable`、`PlayableQualities`、`TranscodeToM4A` |
| 试听缓存 | `sidecar/internal/stream/cache.go` | `Cache`、`Cache.Ensure`、`maxCacheBytes`、`Cache.evictLocked` |
| ffmpeg 封装 | `sidecar/internal/transcode/ffmpeg.go`、`sidecar/internal/transcode/tags.go` | `FindFFmpeg`、`findTool`、`Convert`、`WriteTagsInPlace`、`Probe`、`EffectiveBitrate` |
| 下载 / 导出里的转码与落盘 | `sidecar/internal/download/queue.go`、`sidecar/internal/download/export.go`、`sidecar/internal/download/move.go` | `Queue.EnqueueExport`、`moveFile`、`openPart`、`commitDownload` |
| 前端 | `app/src/api.ts` | `streamUrl`、`coverSrc`、`coverProxyUrl`；封面组件见 `app/src/ui/CoverImg.vue`、`app/src/ui/cover.ts` |

## 数据

- 试听缓存：`<数据目录>/stream-cache/`（上限 1 GiB），封面缓存：`<数据目录>/cover-cache/`（上限 200 MB），不在数据库里。
- 下载暂存：`config.DownloadScratchDir`（Mac：`~/Library/Caches/opentone`；手机：`<root>/cache`）。
- 设置项：`downloadFormat`（`mp3` / `original`）、`mp3Bitrate`（128 / 192 / 320）、`writeLrc`、`embedLyrics`（`config.toml`，`sidecar/internal/config/config.go:File`）。

## 设计取舍

- **直通优先，缓存兜底**：直通代理不占磁盘、起播快；只有音源声明必须先缓存或必须转码时才落盘。
- **不捆绑 ffmpeg**：体积大、各平台二进制与许可麻烦；缺失时下载退化为原始格式并说明，而不是失败（R-02：找 ffmpeg 的结果要缓存，原先每次都重新找）。
- **缓存淘汰只看修改时间**：简单、够用；`.part` 与正在写的文件不参与。

## 改动时注意

- 想让前端播新的格式：先改 `IsWebKitPlayable`，并在 macOS WebKit 与 Android WebView 上实测——两者支持的容器不同。
- 缓存文件名由平台与清洗后的 id 构成：**换了清洗规则会让旧缓存失效但不会出错**；改了淘汰上限要同时想想用户磁盘。
- 新加会删文件的代码，必须同步登记到 `sidecar/internal/store/softdelete_test.go` 的 `removeAllowed`，否则 `TestOnlyKnownPlacesRemoveFiles` 失败（[data-store.md](data-store.md)）。
- 改了 `/api/stream` 的查询参数要同步 `app/src/api.ts:streamUrl`，别忘了令牌只能放查询串。
