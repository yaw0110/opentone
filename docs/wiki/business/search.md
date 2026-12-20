---
title: 搜索
summary: 多平台流式搜索、sidecar 打分排序与合并重复、翻页与缓存、熔断回退、平台失败的展示。
code:
  - app/src/views/SearchView.vue
  - app/src/api.ts
  - app/src/stores/settings.ts
  - sidecar/internal/api/search.go
  - sidecar/internal/api/rules.go
  - sidecar/internal/rank/rank.go
  - sidecar/internal/rank/merge.go
  - sidecar/internal/cache/cache.go
related: [business/filter-rules.md, business/playback-substitute.md, platform/providers.md, agent/tools.md]
updated: 2026-12-13
---

# 搜索

## 是什么 / 用户看到什么

搜索页有三种对象：歌曲、歌单、专辑。搜歌曲时，同时向用户**启用的所有平台**发请求，谁先回来谁先显示；顶部有「全部」和每个平台一个标签。「全部」是 sidecar 排好序的综合列表，可勾选「合并重复」把各平台的同一首歌合成一行（行内展开看各平台版本）；平台标签是该平台原样的顺序。某个平台出错时，它的标签上有警示，点进去能看到原因。每个平台标签底部有「加载更多」。

## 规则

1. **搜哪些平台**：搜索框下方的平台开关，与设置页是同一份，存 `config.toml`（`platforms`、`platformOrder`）。平台就是已安装插件提供的音源，装好默认启用；清单与能力以 sidecar 的注册表为准，前端不写死（硬规则）。一个音源都没有时搜索页显示「还没有音源 → 去导入音源」。
2. **「哪首排第几」只在 sidecar**：前端只按返回的 `rank` 取歌，不自己打分、不自己合并（硬规则；旧的前端 rank.ts 已移除，R-30）。
3. **打分**（`sidecar/internal/rank/rank.go:songScore`）：`标题匹配 50 × TitleSimilarity + 原唱倾向 30 × OriginalScore × 原唱共识 + 平台优先级 20 × PlatformScore`，权重来自 `sidecar/internal/rank/rank.go:Weights`，前端可读 `GET /api/rank/weights`。
   - `TitleSimilarity`：查询与歌名完全相同 1；歌名包含查询时，查询是歌名里被分隔符隔开的独立片段 0.85，否则 0.45；查询包含歌名按比例 0.5–0.9；其余用 bigram Dice 系数 ×0.7。查询是「歌名+歌手」（任意顺序）算 1；只搜歌手名封顶 0.5。
   - `OriginalScore`：歌名带 live / 伴奏 / KTV / DJ / 翻唱·翻自 / remix / 片段·铃声 / 加速降调 / 教学·乐器演奏 / 8D·环绕 / 合集·串烧等标记**而查询里没有**则为 0（`NotOriginalRecording`，与换源候选打分共用同一份词表，R-33）；官方改编版（「…版」「Acoustic」「ver」）为 0.5；其余 1。时长超过 15 分钟（`maxSongSeconds`）一律按 0。
   - 原唱共识（`originalArtistConsensus`）：同一歌名在多个平台、不同歌手名下出现时，歌手出现的平台数不是最多的那位，原唱倾向乘 0.3（`coverCredit`），防止短片段翻唱压过原唱（D-22、D-29）。
   - `PlatformScore`：按「全部平台优先级顺序」，第一名 1、线性降到最后 0（`s.platformOrder()`，与设置页 `platformOrder` 同一套规则；未列出的按默认顺序：本地音乐 → 用户音源 → 随包插件）。
   - 并列时依次比较：该平台自己的原顺序、用户的平台顺序（`sidecar/internal/rank/rank.go:rankHits`）。被规则**降权**的歌排在所有未降权的歌之后，两组各自保持相对顺序。
4. **合并重复**（`sidecar/internal/rank/merge.go:MergeGroups`）：以「去括号并小写去空白的歌名 + 规范化歌手」为键；组内第一个是主条目，**可播的优先**（可播的替换不可播的主条目），组按键第一次出现的顺序排。勾选「合并重复」时前端按 `groups` 组装成一行；不勾选就按 `order` 平铺。
5. **`rank` 的形状**：`{order: [[平台, 该平台 songs 下标], …], groups: [[order 下标…], …]}`。流式时每一行 `rank` 是「**到目前为止已返回且没报错的平台**」的累计排序；`order` 里不含出错平台。
6. **「全部」页首次显示的时机**：等 0.4 秒（`app/src/views/SearchView.vue:FIRST_PAINT_MS`）或全部平台到齐，之后迟到的平台自动并入、列表重排。
7. **每个平台独立超时 12 秒**（`sidecar/internal/api/search.go:searchTimeout`）；超时的平台结果是 `error: "timeout"`，不拖累别的平台（D-01）。
8. **翻页**：`pages=netease:2,kuwo:1` 表示该平台取前 N 页并拼接，`hasMore` 取最后一页；N 上限 50（`maxSearchPages`）。第 1 页失败整个算失败，后面某页失败保留已拿到的页并把 `hasMore` 置 false。不带 `pages` 时 `page` 表示「只要这一页」。每页条数默认 30，最多 50。「加载更多」会带新的 `pages` 对所有平台重跑一遍流式搜索（其它平台命中页缓存），整份结果换掉。
9. **缓存**：成功的（平台、关键词、页码、每页条数）结果缓存 5 分钟、最多 256 项（`sidecar/internal/api/server.go` 里 `searchCache`）；失败不缓存。**规则（过滤、降权）在读出缓存之后才套**，所以改规则立刻生效。
10. **翻页**：每个音源的 `search(keyword, page)` 自己分页（`hasMore`）；插件调用的期限、熔断与重试见 [platform/plugins.md](../platform/plugins.md)。
11. **隐藏与降权**：每个平台的答案出缓存后套过滤规则（含关键词、歌曲黑名单）。隐藏的从结果里删掉，降权的 `平台:id` 放进该行的 `ruleHits`，排序时被压后（见 [filter-rules.md](filter-rules.md)）。搜索词里已经有的黑名单关键词不生效。
12. **歌单 / 专辑搜索**：逐平台请求 `/api/playlists/search`、`/api/albums/search`，前端按 `platformOrder` 的先后合并展示（**不走打分**）；平台不支持时返回空列表而不是报错（`sidecar/internal/api/catalog.go`，见 [discover.md](discover.md)）。
13. 刚被用户在结果里「禁止」的行，搜索页用本地的歌曲键立刻藏起来，不等重新搜索（`app/src/views/SearchView.vue:rankedSong`）。

## 流程

```mermaid
sequenceDiagram
  participant U as SearchView
  participant G as sidecar /api/search
  participant P as 各平台
  U->>G: GET ?q&platforms=启用平台&stream=1&pages=…
  par 每个平台一个并发（各 12 秒上限）
    G->>P: Provider.Search（音源插件）
  end
  loop 谁先回来谁先写
    G->>G: 缓存 → 过滤规则 → 累计 rank
    G-->>U: 一行 {platform, songs, hasMore, error, ms, rank, ruleHits}
  end
  G-->>U: {"done": true}
  U->>U: 0.4 秒或全部到齐后首次显示「全部」页
```

非流式（`stream` 不为 1）时一次返回 `{results:[…], rank}`，供 MCP 与命令行工具（`search_songs`、`find_songs`）复用同一套 `searchAll`。

## 代码地图

| 职责 | 文件 | 关键函数 / 类型 |
|---|---|---|
| 搜索页、标签、合并重复、加载更多 | `app/src/views/SearchView.vue` | `app/src/views/SearchView.vue:run`、`app/src/views/SearchView.vue:loadMore`、`app/src/views/SearchView.vue:rankedSong`、`app/src/views/SearchView.vue:songs` |
| 流式读取 ndjson | `app/src/api.ts` | `app/src/api.ts:searchStream`、`app/src/api.ts:search` |
| 启用平台与优先级 | `app/src/stores/settings.ts` | `app/src/stores/settings.ts:enabledByPriority`、`app/src/stores/settings.ts:platformOrder` |
| 搜索入口、分页、缓存、流式 | `sidecar/internal/api/search.go` | `sidecar/internal/api/search.go:handleSearch`、`sidecar/internal/api/search.go:searchOne`、`sidecar/internal/api/search.go:searchPages`、`sidecar/internal/api/search.go:searchPlatform`、`sidecar/internal/api/search.go:searchAll`、`sidecar/internal/api/search.go:rankView` |
| 套过滤规则 | `sidecar/internal/api/rules.go` | `sidecar/internal/api/rules.go:applySearchRules`、`sidecar/internal/api/rules.go:engine` |
| 平台优先级顺序 | `sidecar/internal/api/substitute.go` | `sidecar/internal/api/substitute.go:platformOrder` |
| 打分与排序 | `sidecar/internal/rank/rank.go` | `sidecar/internal/rank/rank.go:OrderRefs`、`sidecar/internal/rank/rank.go:rankHits`、`sidecar/internal/rank/rank.go:songScore`、`sidecar/internal/rank/rank.go:TitleSimilarity`、`sidecar/internal/rank/rank.go:OriginalScore`、`sidecar/internal/rank/rank.go:NotOriginalRecording` |
| 合并重复 | `sidecar/internal/rank/merge.go` | `sidecar/internal/rank/merge.go:MergeGroups`、`sidecar/internal/rank/merge.go:MergeKey` |
| 音源注册表 | `sidecar/internal/provider/provider.go` | `sidecar/internal/provider/provider.go:Registry` |
| 页缓存 | `sidecar/internal/cache/cache.go` | `sidecar/internal/cache/cache.go:TTL` |
| 歌单 / 专辑搜索 | `sidecar/internal/api/catalog.go` | `sidecar/internal/api/catalog.go:catalog` |

## 数据

- 不落库。结果只在内存缓存（5 分钟）。
- 配置：`config.toml` 的 `platforms`（启用）与 `platformOrder`（优先级），设置页改动后 0.3 秒自动保存。
- 接口：`GET /api/search`（`q` 必填，缺则 400；`platforms`、`page`、`pageSize`、`pages`、`stream`）、`GET /api/rank/weights`。

## 设计取舍

- 排序、合并全部收拢到 sidecar：前端、MCP、agent 看到同一个顺序，且不用把全部歌曲在两端各算一遍（R-30）。
- 流式 + 累计 rank：最快的平台先出结果，慢平台不拖累（D-01）；代价是「全部」页会在迟到平台并入时重排，所以有 0.4 秒的首屏等待。
- 规则在缓存之后才套：缓存里存原始结果，改规则不需要清缓存。

## 改动时注意

- 改权重或打分：同步 `sidecar/internal/rank/rank_test.go`，并确认换源候选打分（`sidecar/internal/provider/match.go`）共用的 `NotOriginalRecording` 词表没被意外改动。
- 改 `/api/search` 响应形状：跑契约快照 `go test ./internal/api -run Contract -update` 并检查 diff。
- 新增平台 = 在音源插件里写一个音源（一个插件可以带多个音源），主程序不加平台代码；前端平台标签来自 `/api/platforms`。
- 搜索新增的过滤必须放在 `searchPlatform` 里（缓存之后），不要写进 `searchOne`。
- 注意 `sidecar/internal/rank/rank.go` 文件头注释写着「Port of app/src/utils/rank.ts」，该前端文件已不存在，不要去找。
