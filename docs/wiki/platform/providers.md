---
title: 音源接入（provider 层）
summary: OpenTone 不自带音乐平台：所有音源都是用户导入的插件，对内是同一个 Provider 接口。这里讲接口、能力与注册表、歌曲可播性标记、播放策略、换源候选打分与歌词回退、rank 包的分工。
code:
  - sidecar/internal/provider/provider.go
  - sidecar/internal/provider/stream_policy.go
  - sidecar/internal/provider/song_meta.go
  - sidecar/internal/provider/httpclient.go
  - sidecar/internal/provider/match.go
  - sidecar/internal/provider/lyrics_fallback.go
  - sidecar/internal/provider/fake.go
  - sidecar/internal/model/model.go
  - sidecar/internal/rank/rank.go
  - sidecar/internal/rank/merge.go
  - sidecar/internal/rank/prefer.go
  - sidecar/internal/api/search.go
  - sidecar/internal/api/catalog.go
  - sidecar/internal/plugin/adapter.go
related: [00-overview.md, business/search.md, business/playback-substitute.md, platform/media.md, platform/plugins.md, platform/architecture.md]
updated: 2026-12-15
---

# 音源接入（provider 层）

## 是什么 / 用户看到什么

用户在设置「音源」里导入的每个插件提供一个或多个音源（界面上也叫“平台”），装一个插件可以一次带来多个平台；另有唯一的内置音源 `local`（本地音乐，用户加了文件夹才出现，见 [business/local-library.md](../business/local-library.md)），在「平台」一节勾选启用、拖动排序；搜索时谁先回来谁先显示，某个音源挂了只是它那一格出警示、别的照常。**OpenTone 除首次启动随包装上的 Jamendo 外不带任何在线音乐平台**，一个音源都没有时搜索、榜单、歌单广场显示「还没有音源 → 去导入音源」（`app/src/components/NoSources.vue`）。插件怎么写、怎么装、沙箱边界见 [plugins.md](plugins.md)；本页讲插件之上、与具体音源无关的那一层。

## 规则

1. **音源清单只有一份**：注册表 `sidecar/internal/provider/provider.go:Registry`（插件装好时 `Registry.Replace`，停用或卸载时 `Registry.Remove`）。`Registry.Infos` 按**默认优先级**列出：内置的本地音乐 `local` 第一，然后用户导入 / 订阅的音源（按注册顺序，也就是插件、清单、订阅里的书写顺序），最后是随包附带的插件音源（`origin` 为 `builtin`，目前只有 Jamendo）；没在 `platformOrder` 里的 id 就按这个顺序（规则 2）。前端通过 `GET /api/platforms` 读取（`id`、`name`、`caps`、`defaultEnabled`、插件的 `plugin` / `version` / `origin`），不得硬编码平台 id；给 agent 或前端“列平台”一律调 `Registry.Infos`。
2. **默认启用**：每个音源的 `defaultEnabled` 都是 true（插件装好即启用）。启用与顺序存 `config.toml` 的 `platforms` / `platformOrder`；`platforms` 为空表示全部启用。新装的插件追加进 `platforms`（`sidecar/internal/api/plugins.go:Server.enableNewPlatform`）。
3. **能力 `Caps`**（`sidecar/internal/provider/provider.go:Caps`）决定哪些接口有答案：`search`、`toplist`、`lyrics`、`url`、`download`、`playlist`、`playlistSearch`、`playlistCategory`、`album`；插件的能力由它导出了哪些函数决定。榜单 / 歌单 / 专辑接口对没有该能力的音源**返回空列表而不是报错**（`sidecar/internal/api/catalog.go:catalog`）。
4. **歌曲的形状**是我们自己的 `sidecar/internal/model/model.go:Song`（还有 `TopList`、`PlaylistCategory`）。**它的 JSON 键是存储格式**：整首歌以 JSON 存在歌单、播放记录、映射、候选、`song_refs`、下载任务里，键名一个都不能改（`album_id`、`is_vip` 等沿用 P3 之前的写法，旧数据照常读）。
5. **歌曲可播性写在歌曲上**：`Extra["playable"]`（`"true"/"false"`）、`Extra["vip"]`、`Extra["preview"]`；插件返回的 `playable` / `vip` / `preview` 由适配层写进去（`sidecar/internal/plugin/adapter.go:Provider`），没有标记按“可播”（`sidecar/internal/provider/song_meta.go:songPlayable`）。`util.Song` 把它们规范成 `playable`、`vip`、`preview` 三个布尔给前端（`sidecar/internal/util/song.go:Song.Normalize`）。
6. **上层超时**：每个音源一次搜索的上限是 **12 秒**（`sidecar/internal/api/search.go:searchTimeout`），超时返回 `error:"timeout"`，不拖累别的音源（D-01）。成功的页缓存 5 分钟（[business/search.md](../business/search.md)）。插件自己的调用期限、熔断见 [plugins.md](plugins.md)。
7. **播放策略**（`sidecar/internal/provider/stream_policy.go:StreamPolicy`）：音源经 `StreamPolicer` 声明（插件的 `stream` 导出：`cacheFirst`、`ext`）；`/api/stream` 只问 `StreamPolicyOf`，对 `CacheFirst` 的音源强制走缓存模式（`sidecar/internal/api/media.go:Server.handleStream`），缓存缺省扩展名取 `DefaultExt`，没声明的代理直通、缺省 mp3。策略是内部字段，不进 `/api/platforms`（R-48）。
8. **换源候选**（`sidecar/internal/provider/match.go:Match`）：并发搜**允许的音源**（调用方传入：只搜用户启用的，减去歌曲自己的音源与 `exclude`），关键词是「歌名 + 主要歌手」，取每个音源第 1 页 30 条，用 `ScoreMatch` 打分，负分丢弃，按分数降序。API 给它 5 秒（`matchTimeout`），结果存 `match_candidates` 7 天（[data-store.md](data-store.md)）。
   - `ScoreMatch`：歌名规范化后相同 +100、互相包含 +60、否则拒绝；有共同歌手 `+40 + 10×共同数`，两边都有歌手却无交集 −30；时长差 ≤5 秒 +20、≤15 秒 +5、更大 −10；候选带「伴奏 / 纯音乐 / karaoke / 片段 / 试听」等词而原歌没有 → 直接拒绝（`notTheSongTokens`）；非原版录音再扣 50 并封顶在 149（用 `rank.NotOriginalRecording`，与搜索排序共用一份词表，R-33）；不可播的候选拒绝。
   - **自动替换的门槛 `AutoSubstituteMinScore = 150`**（同名 100 + 共同歌手 50）：低于它的只供人在「换版本」里手选，**不会自动换**。规则本身（谁先谁后、黑名单、试用）在 `sidecar/internal/api/substitute.go`，见 [business/playback-substitute.md](../business/playback-substitute.md)。
9. **歌词回退**：本音源歌词没有 LRC 时间轴时，按用户的音源优先级取前 `maxLyricSources`（4）个能搜索又有歌词的**其他**音源，搜同一首歌的歌词，4 秒内取得分最高的（`sidecar/internal/provider/lyrics_fallback.go:FallbackLyrics`，调用方传 `enabledByPriority`）；视频站（`videoTitleSources`，现为 `bilibili`）的歌名是视频标题，要先清洗成歌名（`LyricsQuery`）。

## 流程：一次搜索到 provider

```mermaid
flowchart TD
  A["handleSearch：为每个启用的音源起一个 goroutine"] --> B["searchOne：查页缓存（5 分钟）"]
  B -- 命中 --> Z["返回"]
  B -- 未命中 --> C["Provider.Search（12 秒上限）"]
  C --> P["插件：从 VM 池取一个 VM 调 search(keyword, page)，校验返回"]
  P --> Z
```

## rank 包的分工

打分与合并的**规则**在 [business/search.md](../business/search.md)；这里只说包的边界：`sidecar/internal/rank` 不依赖 `provider`，反过来 `provider.ScoreMatch` 复用它的 `NotOriginalRecording`。

| 做什么 | 函数 |
|---|---|
| 搜索综合排序（标题相似度 50 + 原唱倾向 30 + 平台优先级 20） | `sidecar/internal/rank/rank.go:OrderRefs`、`songScore`、`Weights` |
| 同名同歌手合并为一组（可播的当主条目） | `sidecar/internal/rank/merge.go:MergeGroups`、`MergeKey` |
| 「是不是原版录音」词表（搜索与换源共用） | `sidecar/internal/rank/rank.go:NotOriginalRecording`、`OriginalScore` |
| `find_songs` 的版本偏好（studio / live / any） | `sidecar/internal/rank/prefer.go:ByPreference`、`PreferenceScore` |

`rank` 的输出形状是 `{order: [[平台, 下标]…], groups: [[order 下标…]…]}`；前端只按它组装，不排序（硬规则）。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 接口、能力、注册表 | `sidecar/internal/provider/provider.go` | `Provider`、`Caps`、`Info`、`Registry`、`Registry.Infos`、`Registry.Replace`、`Registry.Remove`、`PluginProvider`、`StreamPolicer`、`FetchHeaders` |
| 歌曲与列表的形状 | `sidecar/internal/model/model.go` | `Song`、`TopList`、`PlaylistCategory` |
| 播放策略 | `sidecar/internal/provider/stream_policy.go` | `StreamPolicy`、`StreamPolicyOf` |
| HTTP 客户端 | `sidecar/internal/provider/httpclient.go` | `StreamClient`（只限响应头 20 秒，不限 body）、`FetchClient`（插件走 netguard） |
| 换源候选 | `sidecar/internal/provider/match.go` | `ScoreMatch`、`Match`、`AutoSubstituteMinScore`、`NormalizeTitle` |
| 歌词回退 | `sidecar/internal/provider/lyrics_fallback.go` | `FallbackLyrics`、`HasSyncedLyrics`、`LyricsQuery`、`maxLyricSources` |
| 插件适配 | `sidecar/internal/plugin/adapter.go` | `Provider`（实现 `provider.Provider`） |
| 测试替身 | `sidecar/internal/provider/fake.go` | `Fake`（可注入 `SearchFn` 等；契约快照与大部分 API 测试用它） |
| 搜索编排（并发、缓存、规则、rank） | `sidecar/internal/api/search.go` | `Server.searchOne`、`Server.searchPlatform`、`Server.searchAll`、`Server.rankView` |
| 榜单 / 歌单 / 专辑（泛型） | `sidecar/internal/api/catalog.go` | `catalog`、`catalogCached` |

## 数据

音源设置在 `config.toml`：`platforms`（启用的 id 列表，空 = 全部）、`platformOrder`（优先级，越靠前越优先）。`platformOrder` 里没列出的 id 按默认顺序排在后面：本地音乐 → 用户导入 / 订阅的音源（书写顺序）→ 随包插件音源（Jamendo）。用户拖动或开关后写回完整顺序，此后一切以保存的 `platformOrder` 为准。音源 id（音源头上的 `@id`；单音源 `@api 1` 插件就是插件的 `@id`）会写进歌曲键 `source:id`、映射、歌单、黑名单——**id 一经发布不得改名**。装上与旧数据同 id 的插件，旧歌单里的歌就接上了；没装的音源，它的歌仍在歌单里，播放时按换源规则找别的版本。

## 设计取舍

- **主程序不带平台**：平台接口变化快、各有授权问题；主程序只做播放器、规则与 Agent，在线音源全部由用户导入的插件提供，仓库不附带任何商业平台的插件。
- **`model` 包只有三个类型**：`Song`、`TopList`、`PlaylistCategory`；JSON 键是存储格式，不改名。
- **没有“并行回退 / 熔断”这层**：插件的 `search(keyword, page)` 本身就分页，卡住的调用由插件运行时按期限丢弃。

## 改动时注意

- 要支持一个新平台：写插件（[plugins.md](plugins.md)、`docs/PLUGIN-API.md`），不要往主程序里加平台代码。
- 改 `model.Song` 只能加字段，不能改已有字段的 JSON 键。
- 主程序代码里不应出现平台 id 字面量；唯一的例外是 `videoTitleSources`（歌词关键词清洗的启发式）。
- 改 `/api/platforms` 的形状要更新契约快照：`cd sidecar && go test ./internal/api -run Contract -update`。
