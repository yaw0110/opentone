---
title: 本地音乐
summary: 内置音源 local：用户选的文件夹怎么扫描进库（标签、时长、封面、歌词）、怎么参与搜索与换源、怎么播放，文件不见了怎么办，以及「我的 → 本地音乐」页与设置一节。
code:
  - sidecar/internal/local/library.go
  - sidecar/internal/local/meta.go
  - sidecar/internal/local/duration.go
  - sidecar/internal/local/provider.go
  - sidecar/internal/store/local.go
  - sidecar/internal/api/local.go
  - sidecar/internal/api/media.go
  - sidecar/internal/config/config.go
  - app/src/stores/local.ts
  - app/src/components/settings/LocalSection.vue
  - app/src/views/LocalView.vue
  - scripts/e2e/suites/local.mjs
related: [platform/providers.md, platform/plugins.md, business/search.md, business/playback-substitute.md, business/settings-data.md, platform/data-store.md, platform/media.md]
updated: 2026-12-15
---

# 本地音乐

## 是什么 / 用户看到什么

OpenTone 唯一内置的音源（P4）。用户在「设置 → 本地音乐」里添加电脑上的音乐文件夹（桌面用系统选择框；手机和浏览器手填完整路径，另有「添加下载目录」快捷按钮），里面的 mp3 / flac / m4a / aac / ogg / opus / wav 被扫描进库，作为音源 `local`（名「本地音乐」）出现在平台列表里：参与搜索、排序合并、换源候选，能加进歌单、播放、看歌词和封面；「我的 → 本地音乐」（`/local`）列出全部本地歌曲，可筛选、播放全部、重新扫描。文件只在本机读取，扫描不写、不改、不删任何音乐文件。

## 规则

1. **有文件夹才有这个音源**：`config.toml` 的 `localFolders` 为空时不注册 `local`（`sidecar/internal/api/local.go:Server.syncLocal`），没用本地音乐的人看到的一切照旧。第一次加文件夹时把 `local` 放到平台优先级第一（`putLocalFirst`）：本机文件最可靠，搜索与换源都先用它；之后用户可以照常拖动。插件不能用 `local` 这个 id（`sidecar/internal/plugin/meta.go:ReservedIDs`）。
2. **文件夹**必须是已存在的目录、写完整路径；`PUT /api/config {localFolders}` 会清理、去重，不合格时 400 并给出可读的原因（`checkLocalFolders`）。改了文件夹就重新注册并扫描。
3. **扫描**（`sidecar/internal/local/library.go:Library.Scan`）：遍历每个文件夹（文件夹本身是符号链接时先解析成真实路径；里面跳过以点开头的文件和目录、不跟随符号链接；一次最多 5 万个文件，超出时标记 `truncated` 并且不删除没扫到的歌）；按 (大小, 修改时间) 增量，没变的文件不再读，只检查同名 `.lrc` 有没有出现或消失、目录里有没有新放的封面图。标签读不出（含解析库 panic，`readMeta` 兜住）的文件计入 `failed`、不入库。同一时刻只跑一次（后台扫描与同步扫描共用一把锁），后台扫描中又被要求扫描则排在后面再扫一次。启动时、改文件夹后、点「重新扫描」时都在后台扫；扫完经 agent 事件流发 `local` 事件，界面据此刷新。
4. **读什么**（`sidecar/internal/local/meta.go:ReadMeta`）：格式看文件内容而不是扩展名（`Sniff`：存成 .aac 的 MP4 按 m4a 处理）；标签用 `github.com/dhowden/tag`（ID3、MP4、FLAC、Vorbis）；没有歌名标签时按文件名「歌手 - 歌名」（与下载命名一致，去掉开头的曲目号）；时长从文件头算，不解码（`sidecar/internal/local/duration.go`：mp3 的 Xing/VBRI 或按码率估算、flac STREAMINFO、mp4 mvhd、wav、ogg/opus 末页 granule、ADTS 按前几百帧平均大小估算），算不出记 0；封面取内嵌图片，没有就用同目录的 cover/folder/front.jpg|png；歌词取同名 `.lrc`（UTF-8 或 GB18030），没有就取内嵌歌词，都没有交给歌词回退（[playback-substitute.md](playback-substitute.md)）。
5. **歌怎么认**：`track_id` = 文件绝对路径的 sha1 前 16 位（`TrackID`）。歌单、播放记录、映射里存的是 `local:<track_id>`；**文件路径不进歌曲 JSON**，不给前端、模型和外部 agent，只在 sidecar 里按 id 查（`sidecar/internal/store/local.go:DB.LocalTrackByID`）。文件改名或移动等于换了一首歌。
6. **文件不见了**：重新扫描时软删（数据规则：软删不恢复，文件回来是新行，id 相同，所以歌单里的歌又能播）。**读不到的目录保留它下面的歌**：整个文件夹读不到（移动硬盘没插、权限被收回）时状态里报 `missing`；里面某个子目录列不出来时也一样保留，不当成删除；文件夹被移出本地音乐时它的歌全部软删。播放一首库里还在、文件却已被删的歌，报 `not_found`（「本地文件找不到了」），按换源规则处理。
7. **播放**：`local` 实现 `provider.LocalFiler`，`/api/stream` 直接对文件 `ServeContent`（支持 Range）；WebKit 不认的格式（ogg、opus）用 ffmpeg 转 m4a 放进试听缓存再播（缓存名带文件的修改时间和大小，文件换了会重新转），没有 ffmpeg 返回 415（`sidecar/internal/api/local.go:Server.serveLocalFile`）。`URL()` 只回 `otlocal:file/<id>`（`FilePrefix`），路径不经 `/api/url` 和地址缓存外流。
8. **封面地址**写成 `otlocal:cover/<track_id>`，前端 `coverSrc` 换成 `/api/local/cover/<id>?token=…`（`app/src/api.ts:coverSrc`）；它不是 URL，别的代码不会去抓。
9. **不下载**：`local` 的能力里没有 `download`，歌曲行不显示下载按钮（`app/src/ui/SongList.vue:canDownload`）；下载队列收到本地歌直接拒绝（`sidecar/internal/download/queue.go:ErrNotDownloadable`，接口 400 `unsupported`）。
10. **搜索**：每个词都要出现在 歌名 / 歌手 / 专辑 之一里（SQL `LIKE`，ASCII 不分大小写），分页；结果和插件结果一起走 rank 排序与合并。

## 接口

| 接口 | 作用 |
|---|---|
| `GET /api/local` | 状态：`folders`、`count`、`scanning`、`scannedAt`、`added/updated/removed`、`missing`、`truncated`、`error` |
| `POST /api/local/scan` | 后台重新扫描（没有文件夹时 400 `no_folders`） |
| `GET /api/local/tracks?q=&limit=&offset=` | 本地音乐页的列表（每页最多 5000），按 歌手 / 专辑 / 歌名 排 |
| `GET /api/local/cover/{id}` | 封面图片，`Cache-Control: private, max-age=86400` |
| `PUT /api/config {localFolders}` | 改文件夹（合并写，见 [settings-data.md](settings-data.md)） |

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 扫描与状态 | `sidecar/internal/local/library.go` | `Library`、`Library.ScanAsync`、`Library.Scan`、`TrackID`、`Status` |
| 标签、封面、歌词、文件名 | `sidecar/internal/local/meta.go` | `ReadMeta`、`Cover`、`Lyrics`、`LyricsFile`、`FromFilename` |
| 格式与时长 | `sidecar/internal/local/duration.go` | `Sniff`、`Duration` |
| 音源 | `sidecar/internal/local/provider.go` | `Provider`、`SongOf`、`Provider.LocalPath`、`CoverPrefix` |
| 表 | `sidecar/internal/store/local.go` | `LocalTrack`、`DB.SaveLocalTrack`、`DB.SoftDeleteLocalTracks`、`DB.SearchLocalTracks` |
| 接口、注册、播放 | `sidecar/internal/api/local.go` | `Server.syncLocal`、`Server.putLocalFirst`、`Server.serveLocalFile` |
| 前端 | `app/src/stores/local.ts`、`app/src/components/settings/LocalSection.vue`、`app/src/views/LocalView.vue` | `useLocalStore` |

## 数据

表 `local_tracks`（user_version 11，见 [data-store.md](../platform/data-store.md)）：每个 `track_id` 一条有效行，`created_by/updated_by/deleted_by` 是 `system`（扫描器）。文件夹列表在 `config.toml` 的 `localFolders`。

## 设计取舍

- **扫进数据库而不是每次遍历**：大库启动不必重读标签，搜索是一条 SQL；增量扫描 130 个文件约 16 毫秒。
- **自己算时长**：标签库不给时长，手机上又没有 ffprobe；只读文件头，几种主流格式够用，算不出就是 0（只影响换源打分里的时长项）。
- **不监视文件夹**：没有文件系统监听，靠启动、改文件夹与手动「重新扫描」；简单、不常驻占资源。
- **已知限制**：首次扫描逐首提交，几万首的库第一次会慢一些（之后是增量）；文件内容换了但大小和修改时间（秒）都没变时不会重读。
- **Android 只读应用自己能读的路径**：读整机音乐库要 READ_MEDIA_AUDIO 运行时权限，本期没做；下载目录 `/sdcard/Music/OpenTone` 是应用自己写的文件，可以加进来。

## 改动时注意

- `track_id` 的算法一改，所有歌单里的本地歌都对不上了：不要改。
- 新格式：在 `audioExts`、`Sniff`、`Duration` 三处加，并给 `testdata` 加一个 3 秒样例（`testdata/README.md`）。
- 本地歌曲的 JSON 里不要放路径（模型和外部 agent 会看到歌曲 JSON）。
