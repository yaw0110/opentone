---
title: 下载与导出
summary: 下载/导出共用的队列与事件流、入队去重、正式映射门禁、同源重试、落盘与后处理、校验、失败码与中文提示、软删。
code:
  - app/src/stores/downloads.ts
  - app/src/views/DownloadsView.vue
  - app/src/utils/downloadStatus.ts
  - app/src/utils/events.ts
  - sidecar/internal/api/downloads.go
  - sidecar/internal/api/mcp_download.go
  - sidecar/internal/download/queue.go
  - sidecar/internal/download/export.go
  - sidecar/internal/download/verify.go
  - sidecar/internal/download/errorcode.go
  - sidecar/internal/download/events.go
  - sidecar/internal/transcode/ffmpeg.go
  - sidecar/internal/config/config.go
related: [business/source-maps.md, business/settings-data.md, platform/media.md, agent/tools.md]
updated: 2026-12-13
---

# 下载与导出

## 是什么 / 用户看到什么

歌曲行上的下载按钮把歌加入下载队列；「下载」页列出所有任务（进度、阶段、格式、错误提示、校验警告），可重试、删除（可勾选「同时删除文件」）、在 Finder 里显示。「导出为…」把**已下载**的文件转成 mp3 / flac / m4a / wav，走同一个队列和同一条事件流。agent / MCP 也能下载（`download_songs`、`retry_download`），默认关闭，见 agent/tools.md。

## 规则

### 入队

1. **不分档**：下载、导出、高音质对所有人开放，没有授权检查（见 [startup.md](startup.md)）。
2. **去重**（`sidecar/internal/download/queue.go:Queue.EnqueueBy`）：同一首歌（平台+id）已在排队 / 下载 → 返回那条任务的 id，不新建（D-03）；已下载完成且文件还在 → 返回 `{exists:true}`（界面提示「已下载过」）。
3. **正式映射门禁**（D-25，`sidecar/internal/api/downloads.go:resolveDownloadSong`）：`playable === false` 的歌若有**正式映射**且目标可播，改下映射目标；没有则返回 **409** `{"error":"mapping_required"}`，把这首歌记入待映射，不入队。**试用不算**。字段缺失的 `playable` 当作可播。前端同样先查本地映射（`app/src/stores/downloads.ts:enqueue`），拿不到就 `denyDownload`：提示「当前平台无权下载」并带「去映射」。**下载从不自动换源**。导出不走这条检查（它只转码已下载文件）。
4. 同时最多 **3 个**下载 worker 并行（`NewQueue` 起 3 个协程）；导出同时最多 **2 个**（`exportSem`）。
5. agent 下载：一次最多 100 首（`tools.CodeTooMany`），超过 10 首要在窗口 / 对话里确认（60 秒不操作视为拒绝；对话里已确认的不再弹），同一进程每分钟最多新入队 100 首（已下载过 / 拒绝的不计）（`sidecar/internal/api/mcp_download.go`）。

### 执行与后处理（`Queue.downloadOne`）

6. **同源重试**：第一次失败后，用 `standard` 音质在**同一平台**再试一次；两次都失败报**第一次**的错。**不会换平台**（`downloadWithRetry`，绕过平台自己的访问限制是不允许的）。被取消（重试 / 删除 / 退出）不开始第二次。
7. **落盘**：文件名「歌手 - 歌名.扩展名」（`sidecar/internal/util/filename.go:BuildDownloadPath`，缺歌手 / 歌名写 Unknown，重名加 (2)），存到设置的下载目录（桌面默认 `~/Music/OpenTone`，旧目录 `~/Music/MusicHub` 里还有文件而新目录没有时继续用旧的；手机是系统音乐目录 `…/OpenTone`）。目录不可写且是权限类错误时退到应用私有目录并给警告「没有存储权限，已保存到应用私有目录」。
8. **转码 / 标签 / 歌词**（遵从设置页）：
   - 设置格式 `mp3`（默认）且源不是 mp3 → 用 ffmpeg 转 mp3（阶段 `converting`），码率 128/192/320（默认 320，并按源码率封顶 `transcode.EffectiveBitrate`）。没有 ffmpeg：保留原格式并警告（手机版固定保存原始格式，警告「手机版保存原始格式」）。
   - 写入标题 / 歌手 / 专辑 / 封面 / 歌词标签（`embedLyrics`，歌词去时间戳）；封面写入失败自动重来一次不带封面，并警告。
   - 另存 `.lrc`（`writeLrc`，默认开）。
9. **校验**（`sidecar/internal/download/verify.go:VerifyFile`）：文件小于 64 KiB（`minAudioBytes`）、大小与 Content-Length 不符、开头嗅探出是 HTML / JSON（平台的错误页）、无法识别的音频头、要求 mp3 却不是 mp3 → **失败并删除文件**。有 ffprobe 时再探测：时长不到应有时长的一半，或应有时长 > 90 秒而实际约 30±2 / 60±2 秒 → 判为「疑似试听片段」，**保留文件但给警告**（`preview`）。没有 ffprobe（手机）只做头检查。
10. **失败归类**（`sidecar/internal/download/errorcode.go:ClassifyError`）：`vip_required`、`not_found`、`network`、`rate_limited`、`transcode`、`ffmpeg_missing`、`disk`、`interrupted`、`unknown`。界面把它们翻成中文提示（`app/src/utils/downloadStatus.ts`），例如 `vip_required`「该平台需要会员，无法下载。可以在『换版本』里选其它平台的版本」；原始英文错误不直接给用户（D-23）。
11. **中断**：退出时还在 queued / running 的任务，下次启动被标成 `interrupted` 错误（`Queue.load`），界面弹一条提示，可一键「全部重试」。

### 进度、通知、持久化

13. **事件**：sidecar 通过 `GET /api/events`（SSE）推送——连上先给一份完整快照 `{downloads, exports}`，之后每次变化推送完整任务（事件 `task`，被删的是 `removed`）；进度每任务每秒最多 4 次（`updateTask`，250ms 节流）。界面不轮询；界面卡住而漏收事件（每连接缓冲 64 条）时，sidecar 在它追上后补发一份完整快照（D-06，`internal/sse`）。
14. **播报**：每个结果只通知一次（toast；窗口在后台时用系统通知）。「已通知」记在库里（`POST /api/downloads/{id}/notified` → `MarkNotified`），重启后不重复。
15. **状态持久化**：任务每次**状态变化**写一行到 `downloads` 表；**进度不落库**。
16. **删除是软删**：`DELETE /api/downloads/{id}?deleteFile=1` 把记录软删（`deleted_by` = 操作者），勾选 `deleteFile` 时音频与 `.lrc` 文件仍从磁盘物理删除（唯一会物理删的东西，随用户意愿）。

### 导出

17. `POST /api/exports {items:[{downloadId|path}], format, bitrate?, outDir?, embedTags?, writeLrc?}`：`format` ∈ mp3 / flac / m4a / wav；**必须有 ffmpeg**，否则 400；默认码率 320、写标签和 `.lrc`；输出目录默认 `<下载目录>/export/<格式>`，已存在重名自动加编号（`UniquePath`）。任务 `kind: "export"`，和下载同一个队列与事件流。

## 流程

```mermaid
stateDiagram-v2
  [*] --> queued: POST /api/downloads（去重 / 映射门禁）
  queued --> running: 3 个 worker 之一取到
  state running {
    [*] --> resolving
    resolving --> downloading: 取到地址
    downloading --> converting: 设置为 mp3 且源不是 mp3
    downloading --> verifying
    converting --> verifying
  }
  running --> done: 校验通过
  running --> error: 任一步失败（先同源 standard 重试一次）
  error --> queued: 重试
  queued --> error: 应用退出，下次启动标为 interrupted
  running --> error: 同上
```

## 代码地图

| 职责 | 文件 | 关键函数 / 类型 |
|---|---|---|
| 前端：入队、重试、导出、播报 | `app/src/stores/downloads.ts` | `app/src/stores/downloads.ts:useDownloadsStore`、`app/src/stores/downloads.ts:enqueue`、`app/src/stores/downloads.ts:denyDownload`、`app/src/stores/downloads.ts:startExport` |
| 下载页 | `app/src/views/DownloadsView.vue` | 组件本身（导出对话框） |
| 错误提示、未播报判断 | `app/src/utils/downloadStatus.ts` | `app/src/utils/downloadStatus.ts:unannounced` |
| SSE 客户端 | `app/src/utils/events.ts` | `app/src/utils/events.ts:connectEvents` |
| 接口与映射门禁 | `sidecar/internal/api/downloads.go` | `sidecar/internal/api/downloads.go:createDownload`、`sidecar/internal/api/downloads.go:resolveDownloadSong`、`sidecar/internal/api/downloads.go:createExport`、`sidecar/internal/api/downloads.go:handleEvents` |
| agent 下载工具 | `sidecar/internal/api/mcp_download.go` | `sidecar/internal/api/mcp_download.go:toolDownloadSongs`、`sidecar/internal/api/mcp_download.go:toolRetryDownload` |
| 队列、worker、重试、落盘、后处理 | `sidecar/internal/download/queue.go` | `sidecar/internal/download/queue.go:Queue.EnqueueBy`、`sidecar/internal/download/queue.go:Queue.run`、`sidecar/internal/download/queue.go:Queue.downloadWithRetry`、`sidecar/internal/download/queue.go:Queue.downloadOne`、`sidecar/internal/download/queue.go:Queue.Delete`、`sidecar/internal/download/queue.go:Queue.load` |
| 导出 | `sidecar/internal/download/export.go` | `sidecar/internal/download/export.go:Queue.EnqueueExport`、`sidecar/internal/download/export.go:Queue.runExport` |
| 校验 | `sidecar/internal/download/verify.go` | `sidecar/internal/download/verify.go:VerifyFile`、`sidecar/internal/download/verify.go:DetectFormat` |
| 失败码 | `sidecar/internal/download/errorcode.go` | `sidecar/internal/download/errorcode.go:ClassifyError` |
| ffmpeg 转码与标签 | `sidecar/internal/transcode/ffmpeg.go` | `sidecar/internal/transcode/ffmpeg.go:Convert`、`sidecar/internal/transcode/ffmpeg.go:WriteTagsInPlace`、`sidecar/internal/transcode/ffmpeg.go:FindFFmpeg` |
| 下载设置 | `sidecar/internal/config/config.go` | `sidecar/internal/config/config.go:DefaultDownloadDir`、`sidecar/internal/config/config.go:File` |

## 数据

- 表 `downloads`：`id`、`kind`（`download` / `export`）、`status`、`stage`、`progress`、`notified`、`created_at`、`finished_at`、`data`（整条任务 JSON）、`created_by/updated_*/deleted_*`。`created_by` = 谁入的队（`user`、会话 id、`mcp:<客户端>`、`cli`）。
- `config.toml` 配置：`downloadDir`、`downloadFormat`（`mp3` | `original`）、`mp3Bitrate`（128 / 192 / 320，默认 320）、`writeLrc`（默认开）、`embedLyrics`（默认开）；点「保存」后对**下一个**任务生效。
- 文件：音频与同名 `.lrc` 在下载目录；导出在 `<下载目录>/export/<格式>/`；重名文件自动加「 (2)」编号。
- 接口：`GET/POST /api/downloads`、`POST /api/downloads/{id}/retry`、`DELETE /api/downloads/{id}`、`POST /api/downloads/{id}/notified`、`GET/POST /api/exports`、`GET /api/events`。

## 设计取舍

- 下载与导出一个队列、一条事件流（R-08、R-19）：原先两条流、每个事件后前端再全量拉一次，改为快照 + 增量。
- 每次状态变化只写一行（R-09），进度不落库：下载进度每秒变几次，落库没有意义。
- 同源重试而非跨平台重试：硬规则「不静默换源」，也避免绕开平台的访问限制。
- 门禁放在 sidecar（D-25）：界面、agent 工具走同一条检查，不会因入口不同而绕过映射要求。
- 校验失败就删文件：保留错误页或空文件，用户会误以为下载成功；而「试听片段」只是警告并保留，因为文件本身是可播的音频。

## 改动时注意

- 新增一种失败原因：加 `Code*` 常量与 `classifyErrorText` 规则，同步 `app/src/utils/downloadStatus.ts` 的中文提示和 `sidecar/internal/download/errorcode_test.go`。
- 新增下载入口必须走 `resolveDownloadSong` + `s.downloads.EnqueueBy`（带操作者），不要直接 `Enqueue`。
- 改任务 JSON 字段要考虑旧库里的 `data` 能否读回（`Queue.load` 里对旧行有兼容）。
- 软删规则：删下载只能软删记录；`守卫测试` 禁止新增 `DELETE FROM`（D-41）。
- 手机端没有 ffmpeg / ffprobe：任何依赖它们的新逻辑都要有降级（保存原格式、跳过探测）。
