---
title: 发现：歌单广场与榜单
summary: 平台歌单广场（推荐 / 分类）、榜单、歌单与专辑详情；能力由平台表决定、不支持返回空、5 分钟缓存、不套过滤规则。
code:
  - app/src/views/PlaylistsView.vue
  - app/src/views/ToplistView.vue
  - app/src/views/PlaylistDetailView.vue
  - app/src/composables/useToplists.ts
  - app/src/composables/usePlaylistSquare.ts
  - app/src/utils/queueOrigin.ts
  - app/src/api.ts
  - sidecar/internal/api/catalog.go
  - sidecar/internal/provider/provider.go
related: [business/search.md, business/queue.md, platform/providers.md, agent/tools.md]
updated: 2026-12-14（fix-residue 分支，R-46～R-48）
---

# 发现：歌单广场与榜单

## 是什么 / 用户看到什么

侧栏「发现」有两个分区：

- **歌单广场**（`/playlists`）：选平台 → 看推荐歌单；有分类的平台有「分类」下拉，选了分类就看该分类下的歌单。点一张歌单进详情页。
- **榜单**（`/toplist`）：选平台 → 左侧榜单列表 → 右侧该榜单的歌曲，可「播放全部」「追加到播放队列」。

搜索页的「歌单 / 专辑」搜索结果、点进去的**歌单详情 / 专辑详情**（`/playlist`）也属于这里：显示歌曲列表，「播放全部」「追加到播放队列」。Agent 模式的音乐区「榜单」标签复用同一套榜单逻辑（`useToplists`）。

## 规则

1. **每个音源支持什么由它自己声明**（音源插件导出了哪些函数 → `Caps`，经 `/api/platforms` 下发，前端不写死，见 [platform/plugins.md](../platform/plugins.md)）：榜单 `Toplist`、歌单 `Playlist`（歌单歌曲）、`PlaylistSearch`、`PlaylistCategory`（分类）、`Album`。
2. **不支持的能力一律返回空列表**，不报错：`catalog` 在平台缺能力、或上游报 "unsupported" 时回 `200 []`（`sidecar/internal/api/catalog.go:catalog`）。缺 `platform` 参数、平台未知、缺必填参数（`id` / `q`）才是 400；上游真正失败是 502。
3. 前端展示的差别：**榜单页**的平台标签只列启用且 `caps.toplist` 的平台（`app/src/composables/useToplists.ts:useToplists`）；**歌单广场**的平台标签列所有启用平台，点到不支持的平台就是空列表。**一个音源都没装时**榜单页与歌单广场显示「还没有音源 → 去导入音源」（`app/src/components/NoSources.vue`）；**装了但没有启用任何平台时**歌单广场不请求任何平台（不兜底写死某个平台），显示「还没有启用任何平台」与「去设置」入口；启用的平台变化（设置晚于页面加载、用户关掉当前平台）时，当前平台不在启用列表里就切到第一个，列表为空则回到空状态（R-46）。
4. **歌单广场的加载顺序**（`app/src/composables/usePlaylistSquare.ts:usePlaylistSquare`）：先取分类，再取推荐歌单；推荐为空而有分类时，自动选第一个分类并取它的第 1 页。切换分类取该分类第 1 页（`page` 参数默认 1，可翻页的接口是 `/api/playlists/category`）。快速切换平台时只有最新一次请求的结果会写入界面。
5. **缓存 5 分钟**（`toplistCache`，最多 512 项），键含接口名、平台、页码和所有参数；失败（含 unsupported）不缓存，nil 结果存成空数组。
6. **这里的歌曲不套过滤规则**：搜索与换源候选才套规则和黑名单；歌单、榜单、专辑、播放队列是用户自己放的或平台给的列表，不过滤（R-27，见 [filter-rules.md](filter-rules.md)）。返回的歌带 `platform` 和播放标记（`util.EnsurePlatform`），VIP/无权的歌 `playable=false`，播放时再走换源。
7. **队列来源**：榜单播放全部 / 追加使用 `toplist:<平台>:<榜单id>` 组；平台歌单 `playlist:<平台>:<id>`；专辑 `album:<平台>:<id>`（`app/src/utils/queueOrigin.ts:toplistOrigin`、`app/src/utils/queueOrigin.ts:collectionOrigin`）。「播放全部」替换整个队列，「追加」接到该来源组末尾，规则见 [queue.md](queue.md)。
8. 歌单搜索 / 专辑搜索（搜索页）逐平台请求，按 `platformOrder` 排列，不走打分（见 [search.md](search.md)）。

## 流程

```mermaid
sequenceDiagram
  participant U as 歌单广场 / 榜单
  participant G as sidecar catalog
  participant P as 平台
  U->>G: GET /api/playlists/categories?platform=
  U->>G: GET /api/playlists/recommend?platform=
  G->>G: 缺能力 → 200 []；命中缓存 → 直接返回
  G->>P: 能力支持且未缓存 → 调 provider
  G-->>U: 列表（失败不缓存）
  U->>G: 点歌单 → GET /api/playlists/songs?platform=&id=
  G-->>U: 歌曲（带 platform 与播放标记）
  U->>U: 播放全部 / 追加（带来源组）
```

## 代码地图

| 职责 | 文件 | 关键函数 / 类型 |
|---|---|---|
| 歌单广场页与逻辑 | `app/src/views/PlaylistsView.vue`、`app/src/composables/usePlaylistSquare.ts` | `app/src/composables/usePlaylistSquare.ts:usePlaylistSquare` |
| 榜单页与逻辑 | `app/src/views/ToplistView.vue`、`app/src/composables/useToplists.ts` | `app/src/composables/useToplists.ts:useToplists` |
| 歌单 / 专辑详情页 | `app/src/views/PlaylistDetailView.vue` | `app/src/views/PlaylistDetailView.vue:load` |
| 队列来源 | `app/src/utils/queueOrigin.ts` | `app/src/utils/queueOrigin.ts:toplistOrigin`、`app/src/utils/queueOrigin.ts:platformPlaylistOrigin`、`app/src/utils/queueOrigin.ts:collectionOrigin` |
| 接口封装 | `app/src/api.ts` | `app/src/api.ts:toplists`、`app/src/api.ts:toplistSongs`、`app/src/api.ts:playlistsRecommend`、`app/src/api.ts:playlistsCategories`、`app/src/api.ts:playlistsCategory`、`app/src/api.ts:playlistsSongs`、`app/src/api.ts:albumsSongs` |
| 泛型接口、能力判断、缓存 | `sidecar/internal/api/catalog.go` | `sidecar/internal/api/catalog.go:catalog`、`sidecar/internal/api/catalog.go:catalogCached`、`sidecar/internal/api/catalog.go:Server.catalogRoutes` |
| 音源能力 | `sidecar/internal/plugin/adapter.go` | `sidecar/internal/plugin/adapter.go:Provider`（插件导出的函数 → `Caps`） |

## 数据

不落库。接口：`GET /api/toplists`、`/api/toplists/songs`、`/api/playlists/{recommend,categories,category,songs,search}`、`/api/albums/{search,songs}`；通用参数 `platform`（必填）、`page`（默认 1）、`id` / `q`（按接口必填）。

## 设计取舍

- 8 个接口共用一个泛型 `catalog`（R-12）：能力判断、unsupported 处理、缓存只写一处，新增平台只需在平台表里声明 caps。
- 「不支持就返回空」而不是 4xx：界面不用为每个平台写分支，agent 工具也得到一致的结果。
- 歌单 / 榜单 / 专辑不过滤：它们不是搜索结果，过滤会让用户困惑「为什么这首歌不在歌单里」。

## 改动时注意

- 新增一个浏览类接口：在 `catalogRoutes` 里加一条 `route(...)`，选对 `caps` 判断函数和必填参数；缓存键会自动带上参数。
- 新增一种能力要同时改 `provider.Caps`、插件适配层与 `docs/PLUGIN-API.md`，并确认 `/api/platforms` 的 `caps` 契约快照。
- agent 的 `list_toplists` / `get_toplist_songs` / `search_playlists` / `get_playlist_songs` / `search_albums` / `get_album_songs` 复用同一套能力判断与缓存，没给平台时用优先级里第一个支持该能力的已启用平台（见 agent/tools.md）。
