---
title: 播放与换源
summary: 播放、失败跳过、播放代理、歌词，以及无权/取流失败时跨平台换源（映射 → 试用 → 新试用 → 无），换源公开、可撤回、不静默。
code:
  - app/src/stores/player.ts
  - app/src/stores/sourceMap.ts
  - app/src/components/PlayerBar.vue
  - app/src/components/NowPlaying.vue
  - app/src/utils/queue.ts
  - app/src/api.ts
  - sidecar/internal/api/substitute.go
  - sidecar/internal/api/trials.go
  - sidecar/internal/api/media.go
  - sidecar/internal/provider/match.go
  - sidecar/internal/provider/lyrics_fallback.go
  - sidecar/internal/stream/proxy.go
  - sidecar/internal/stream/cache.go
related: [business/source-maps.md, business/queue.md, business/filter-rules.md, platform/media.md, business/downloads-export.md]
updated: 2026-12-13
---

# 播放与换源

## 是什么 / 用户看到什么

用户点一首歌（或自动切到下一首），播放条开始出声。绝大多数歌直接从原平台播。少数歌平台不让匿名播（VIP、版权），或取流失败，OpenTone 会**当场**去用户启用的其它平台找同一首歌：找到够把握的版本就直接播，并弹出一条提示让用户选「以后都用这个 / 不是这首 / 换一个」。找不到才提示并跳到下一首。

换源是**公开的、可撤回的**，不是静默的：每次都明确提示；不点「以后都用这个」就不会变成永久映射（硬规则，R-26）。

## 规则

### 选哪一版只在 sidecar

`POST /api/substitute`（`sidecar/internal/api/substitute.go:decideSubstitute`）一次做完决策，前端只按返回的 `kind` 播放或提示：

| `kind` | 条件 | 前端表现 |
|---|---|---|
| `mapped` | 该歌有**已确认**的映射且目标可播 | 队列里这一项直接换成映射目标，不再提示 |
| `trial` | 该歌已有试用版本，且目标可播、没有被规则隐藏 | 直接播试用版本，轻提示「正在播放试用版本（平台）」，带「换一个」 |
| `substitute` | 否则：登记待映射 → 只搜已启用平台 → 候选里第一个分数 ≥ 150 的写成**新试用** | 立刻播放，弹三选一提示（15 秒） |
| `none` | 没有够格的候选 | 前端当作失败，提示并跳到下一首 |

细节：

- **试用版本被隐藏**：试用目标后来被过滤规则隐藏，则软删这条试用（actor `system`），重新走下面的流程。
- **候选**来自 `match_candidates`（见 [source-maps.md](source-maps.md)）：先套「去掉不可播与被规则隐藏的、降权的分数压到 149 以下并排在未降权的后面」，再按**启用平台的优先级**排序（平台优先级在前，同平台内分数高的在前），取第一个 ≥ `autoSubstituteMinScore`（150）的。
- **自动选用的门槛 150**（`sidecar/internal/provider/match.go:AutoSubstituteMinScore`）= 标题相同 100 + 至少一位共同歌手 50。打分在 `sidecar/internal/provider/match.go:ScoreMatch`：
  - 候选是伴奏 / 纯音乐 / instrumental / karaoke / KTV / off vocal / 消音 / 无人声 / 片段 / 试听而原曲不是 → 直接排除（`notTheSongTokens`）。
  - 标题（去括号、小写）相同 +100，互相包含 +60，否则排除。
  - 歌手有重合 +40 + 10×重合人数（一位重合即 +50），完全不同 −30。
  - 时长差 ≤5 秒 +20，≤15 秒 +5，更大 −10（双方都有时长才算）。
  - 候选带原曲没有的非原版标记（live、环绕、8D、教学、钢琴、加速、降调、合集等，`rank.NotOriginalRecording`）→ −50，且分数压到 149 以下（仍留在候选里，可手动选）；反过来 −20。
  - 候选不可播 → 排除。
- **只有用户启用的平台**才会被搜（`Match` 的 `allow` = `enabledByPriority`），原曲所在平台排除。
- 同一首歌的试用期内每次都播同一个版本，只给轻提示，不再问三选一。
- 队列里记的始终是**原来那首歌**（除非走 `mapped`，才替换队列项）；点「以后都用这个」、在换版本弹层里确认，或试用到期自动确认之后，才变成正式映射。
- **下载不自动换源**：无权下载的歌必须先有正式映射，试用不算（见 [downloads-export.md](downloads-export.md)，D-25）。

### 播放器怎么走（`app/src/stores/player.ts:playCurrent`）

1. `song.playable === false`：先看本地已确认映射（`app/src/stores/sourceMap.ts:mappedOf`，省一次请求）→ 有且可播就替换当前队列项并重播；没有则 `trySubstitute`；仍不行 → `failCurrent`「当前平台无权播放」。
2. 可播的歌：`startAudio` 把 `audio.src` 设成 `/api/stream?s=…` 并等待出声。**12 秒**（`START_TIMEOUT_MS`）内没出声、或 `<audio>` 报错都算失败。
3. 起播失败（任何原因，不只是 VIP）→ 先 `trySubstitute`（D-14：匿名来源常常拒绝却不标 VIP）；找不到再 `failCurrent`。
4. **自动播放被浏览器拦截**（`NotAllowedError`）不算播不了：只标记 `autoplayBlocked` 等用户点一下，**不会换源、不记待映射**（D-24）。
5. 起播成功：`markPlaying` + `recordPlay`——每次从头开始的播放写一条播放记录（`POST /api/history`；续播 `at>0` 不记）。
6. **播放中途出错 / 卡住超过 15 秒**（`STALL_MS`）：直接 `failCurrent` 跳过，不换源（半路换版本太突兀）。
7. `failCurrent`：连续失败计数 +1；**连续 5 首**都失败则停止并提示；单曲循环下用 `nextIndexAfterFailure`，不会原地重试同一首（D-10）；其余提示「平台 …：歌名，播放下一首」并跳下一首。**用户任何一次主动操作**（点歌、换队列、上/下一首、播放键）都清零计数（D-09）。

### 三选一提示

- **以后都用这个**：`app/src/stores/sourceMap.ts:confirmTrial` → `POST /api/source-maps/trials/confirm`，试用转正式映射。
- **不是这首**：`app/src/stores/sourceMap.ts:decline` 把这个**替代版本**写进歌曲黑名单（永久）、删掉这次试用（歌回到待映射）、再 `playCurrent` 一次，会走到下一个够格的版本；全拒完才跳过（R-27）。
- **换一个**：打开待映射页（试用中的「换一个」则打开换版本弹层）。

### 播放代理 `/api/stream`

`sidecar/internal/api/media.go:handleStream`（参数 `s` = Base64 的歌曲 JSON）：

1. 向平台要播放地址，缓存 10 分钟（`urlCache`，512 项）。
2. WebKit 能直接播的格式（mp3 / m4a / aac / flac / wav）：边取边转发（`sidecar/internal/stream/proxy.go:ProxyGET`），支持 Range 拖动；界面断开时同步取消上游请求；同时纠正 CDN 给的错误 `Content-Type`。
3. 不能直接播的（如 ogg）：先依次试 `stream.PlayableQualities` 换音质档；仍不行就用 ffmpeg 转成 m4a 放进磁盘缓存再播（`serveTranscoded`）；没装 ffmpeg 返回 **415**。
4. 音源声明了「先缓存再播」（插件 `stream.cacheFirst`，例如不能按 Range 读取的流）或请求带 `mode=cache` 的歌：整首下载到磁盘缓存后再播（`serveCached`）。
5. 磁盘缓存上限 1 GiB，按最近使用淘汰（`sidecar/internal/stream/cache.go:maxCacheBytes`、`Cache.evictLocked`）。

### 歌词

`POST /api/lyrics`（`sidecar/internal/api/media.go:loadLyrics`）：先取本平台歌词，有**带时间轴**的就用；没有则查内存缓存；仍没有，到用户优先级里前 4 个能搜索又有歌词的其他音源（`sidecar/internal/provider/lyrics_fallback.go:FallbackLyrics`）按「歌名 + 第一位歌手」搜索，用标题、歌手、时长打分，**4 秒**内取最高分且带时间轴的一份（≥180 分立刻采用），整个请求 12 秒上限；界面标注歌词来自哪里（`from`、`fromSong`）。视频站（B 站）的视频标题会先清洗出歌名。只有纯文本歌词无法滚动，所以不算有效歌词。

### 队列与恢复

播放顺序、随机、分组、追加规则见 [queue.md](queue.md)。队列与模式存 `/api/state/player`，音量存 `/api/state/player-prefs`；启动时读回，**不自动开始播放**。

## 流程

```mermaid
flowchart TD
  A[用户点播放 / 自动切歌] --> B{playable = false ?}
  B -- 否 --> S["audio.src = /api/stream?s=…"]
  B -- 是 --> M{本地有已确认映射且可播?}
  M -- 有 --> R[队列项换成映射目标] --> S
  M -- 没有 --> SUB["POST /api/substitute"]
  S --> W{12 秒内出声?}
  W -- 是 --> OK[播放中 + POST /api/history]
  W -- 被自动播放策略拦截 --> BL[等用户点击；不换源]
  W -- 否 --> SUB
  SUB --> K{kind}
  K -- mapped --> R
  K -- trial --> TR[播试用版本 + 轻提示]
  K -- substitute --> AL[播新试用版本 + 三选一提示]
  K -- none --> F
  TR -- 播不出来 --> F
  AL -- 播不出来 --> F
  OK -- "中途出错 / 卡住 15 秒" --> F
  F[提示并跳下一首，连续失败 +1] --> C{连续 5 首失败?}
  C -- 是 --> Stop[停止并提示]
  C -- 否 --> A
```

## 代码地图

| 职责 | 文件 | 关键函数 / 类型 |
|---|---|---|
| 播放状态机、失败处理、换源接入 | `app/src/stores/player.ts` | `app/src/stores/player.ts:playCurrent`、`app/src/stores/player.ts:startAudio`、`app/src/stores/player.ts:trySubstitute`、`app/src/stores/player.ts:failCurrent`、`app/src/stores/player.ts:recordPlay` |
| 队列算法（下一首、随机、失败后下一首） | `app/src/utils/queue.ts` | `app/src/utils/queue.ts:nextIndex`、`app/src/utils/queue.ts:nextIndexAfterFailure` |
| 映射/试用状态、`suggest` / `decline` | `app/src/stores/sourceMap.ts` | `app/src/stores/sourceMap.ts:suggest`、`app/src/stores/sourceMap.ts:decline`、`app/src/stores/sourceMap.ts:confirmTrial`、`app/src/stores/sourceMap.ts:mappedOf` |
| 播放条与「正在播放」 | `app/src/components/PlayerBar.vue`、`app/src/components/NowPlaying.vue` | 组件本身 |
| 流地址与歌词请求 | `app/src/api.ts` | `app/src/api.ts:streamUrl`、`app/src/api.ts:lyrics` |
| 换源决策 | `sidecar/internal/api/substitute.go` | `sidecar/internal/api/substitute.go:handleSubstitute`、`sidecar/internal/api/substitute.go:decideSubstitute`、`sidecar/internal/api/substitute.go:prepareCandidates` |
| 候选打分与搜索其它平台 | `sidecar/internal/provider/match.go` | `sidecar/internal/provider/match.go:ScoreMatch`、`sidecar/internal/provider/match.go:Match` |
| 试用的确认 / 删除 | `sidecar/internal/api/trials.go` | `sidecar/internal/api/trials.go:handleTrialConfirm`、`sidecar/internal/api/trials.go:handleTrials` |
| 播放代理与转码 | `sidecar/internal/api/media.go` | `sidecar/internal/api/media.go:handleStream`、`sidecar/internal/api/media.go:resolvePlayableURL`、`sidecar/internal/api/media.go:serveTranscoded`、`sidecar/internal/api/media.go:serveCached` |
| 磁盘缓存 | `sidecar/internal/stream/cache.go` | `sidecar/internal/stream/cache.go:Cache` |
| 歌词与回退 | `sidecar/internal/api/media.go`、`sidecar/internal/provider/lyrics_fallback.go` | `sidecar/internal/api/media.go:loadLyrics`、`sidecar/internal/provider/lyrics_fallback.go:FallbackLyrics` |

## 数据

- 播放记录：表 `play_history`（见 [library.md](library.md)）；队列：kv `player`（含 `groupOf`、`groups`）；音量：kv `player-prefs`。
- 换源相关表：`source_maps`（正式映射）、`source_map_trials`（试用）、`source_map_pending`（待映射）、`match_candidates`（候选，7 天）。字段与流转见 [source-maps.md](source-maps.md)。
- 缓存：URL 缓存 10 分钟（内存）；歌词缓存 30 分钟（内存）；音频磁盘缓存 `stream-cache/` 1 GiB。

## 设计取舍

- 从「跳过，等你去映射」改成「先播替代版本，再问你」（R-26）：多数时候替代来源明确，不该打断用户听歌去填表单。代价是「不静默」的含义变为「每次都明确提示、可一键拒绝」，而不是事先确认。
- 决策收拢到 sidecar（R-28）：门槛、过滤、平台优先级只写一处，下载和 agent 工具共用；播放器仍保留本地映射的快速路径。
- 取流失败同样换源（D-14），但**被策略拦截的不算失败**（D-24），否则会在没人听到的情况下写试用和待映射。
- 没做「高优先级平台分够就提前返回」：各平台并行搜，先回来的常常是低优先级的，提前停会漏掉还没回来的高优先级平台（`sidecar/internal/api/substitute.go:cachedMatch` 注释，R-31）。

## 改动时注意

- 改门槛 150 或打分：`sidecar/internal/provider/match.go`、`sidecar/internal/api/substitute.go`、`rank.NotOriginalRecording` 三处互相依赖；同时更新 `sidecar/internal/api/substitute_test.go`、`sidecar/internal/api/mapflow_test.go`。
- 前端不得自己挑「哪个版本」：新增播放入口只能调 `sourceMap.suggest` / `player.playCurrent`。
- 新增会写试用/待映射的路径要确认用户真的听过这首歌（D-24）。
- 改 `/api/stream` 的格式处理要同时在 WebKit 里实测（WebKit 对 Content-Type、Range 更挑剔）。
- 失败计数的清零点分散在 `app/src/stores/player.ts` 里各个主动操作函数中（`failStreak`），新增主动操作入口要一并清零。
