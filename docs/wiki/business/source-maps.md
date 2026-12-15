---
title: 待映射与映射
summary: 待映射 / 试用中 / 已映射三态与流转、候选存表与 7 天新鲜度、后台补齐与重新匹配、自动确认、换版本弹层。
code:
  - app/src/views/SourceMapsView.vue
  - app/src/ui/VersionPicker.vue
  - app/src/ui/confirmVersion.ts
  - app/src/stores/sourceMap.ts
  - app/src/api.ts
  - sidecar/internal/api/sourcemap.go
  - sidecar/internal/api/trials.go
  - sidecar/internal/api/substitute.go
  - sidecar/internal/provider/match.go
  - sidecar/internal/store/store.go
  - sidecar/internal/store/candidates.go
  - sidecar/internal/config/config.go
related: [business/playback-substitute.md, business/filter-rules.md, business/downloads-export.md, business/settings-data.md]
updated: 2026-12-13
---

# 待映射与映射

## 是什么 / 用户看到什么

「映射」= 「平台 A 上的这首歌（A 不让播或播不出来）→ 平台 B 上的那一版」。侧栏「待映射」页有三个标签：

- **试用中**：播放时自动换上的版本，还没确认。每行是「原曲 → 试用版本」，显示「约 N 小时后自动确认」（开了自动确认）、「即将自动确认」（不足 1 小时或已到期）或「等你确认」（没开）。操作：确认 / 更换 / 拒绝。
- **待确认**：播放时碰到无权的歌，还没有任何版本被选用（没找到够格的版本，或用户拒绝过）。表单里选候选、确认或跳过；列表每行显示「最佳：平台 · 歌名（分数）」。
- **已映射**：正式映射，以后播这首歌直接用目标那一首。可更换、删除。

顶部搜索框（停 250ms 触发）和「最近播放」开关打开时，三个列表被 `GET /api/source-maps/search` 的结果替换，每行带状态标签和对应操作。三个列表都能勾选：「重新匹配」提交勾选的 key，「全部重新匹配」提交当前标签的全部 key；进行中页头显示「重新匹配中 N 首」，每 2 秒查询到没有剩余，再刷新列表和当前选中行的候选。

「换版本」弹层（`app/src/ui/VersionPicker.vue`）从歌曲列表每一行、播放条当前歌旁边、试用中和已映射的「更换」打开，作用对象是队列里的**原曲**。

## 规则

1. **只有播放时真的碰到的无权/播不出的歌才进待映射**，不会因为搜索结果里有 VIP 标记就批量记录（`sidecar/internal/api/substitute.go:decideSubstitute` 在无映射、无试用时登记）。已有正式映射的歌不会再入待映射（`UpsertSourceMapPending` 跳过）。
2. **三态流转**（key 是原曲的 `平台:id`；已映射之后不会再有待映射 / 试用行，因为转正的事务把它们软删了）：
   - 待映射 → 试用：`/api/substitute` 找到分数 ≥150 的候选，写试用，**待映射行保留**，直到转正或被删除（`decideSubstitute` 不删待映射行）。
   - 试用 / 待映射 → 已映射：`PUT /api/source-maps {from,to}` 或 `POST /api/source-maps/trials/confirm`。在**同一事务**里写正式映射并**软删**该 key 的待映射行与试用（`sidecar/internal/store/store.go:UpsertSourceMap`）。
   - 试用 → 待映射：`DELETE /api/source-maps/trials?key=`（「拒绝」）：软删试用，并把原曲重新登记为待映射（`sidecar/internal/api/trials.go:repend`）。
   - 待映射 → 无：`DELETE /api/source-maps/pending?key=`（「跳过」）。
   - 已映射 → 无：`DELETE /api/source-maps?key=`，**物理删除**（`source_maps` 是唯一允许物理删除的业务表，D-41 / R-43）。
3. **试用到期自动确认**：只有设置里开启「自动确认」（`config.toml` 的 `autoConfirm`，默认关；`autoConfirmHours` 默认 24、限制 1–720，`sidecar/internal/config/config.go`）时，sidecar 启动时以及之后每 10 分钟（`sidecar/internal/api/substitute.go:promoteEvery`）把「创建时间早于 N 小时」的试用转为正式映射，操作者记为 `system`。未开启则试用一直留着。这是硬规则的唯一例外：用户明确开了开关。
4. **手动选定直接成映射**：换版本弹层的「确认」、待确认表单的「确认」、批量确认，都是 `PUT /api/source-maps`，不经过试用。若原曲正是队列当前歌，弹层确认后立刻 `replaceCurrent` + `playCurrent` 按新映射重播（`app/src/ui/confirmVersion.ts:confirmVersion`）。
5. **候选**（`match_candidates`）：
   - 只搜**用户启用**的平台（排除原曲所在平台），关键词 = 歌名 + 第一位歌手，每个平台第 1 页 30 条，整体 5 秒（`matchTimeout`）。打分规则见 [playback-substitute.md](playback-substitute.md)。
   - 库里存的是**原始**候选（含不可播、被规则隐藏的）；读出来再按当前过滤规则、可播性和平台优先级过滤排序（`sidecar/internal/api/substitute.go:prepareCandidates`）。所以改了黑名单/规则不需要重搜。
   - **7 天内算新鲜**（`matchFreshFor`）；`POST /api/match` 带 `refresh:true` 则覆盖重搜。
   - 前台（`/api/match`、`/api/substitute`）同时最多 4 路（`matchSem`）；后台补齐单独一路（`bgSem`），不占前台名额。
   - 同一首歌在前台没有新鲜候选时才真正搜索；排队等名额的请求遇到界面取消会立即退出。
6. **后台补齐**（`fillLoop`）：没有新鲜候选的待映射，按登记顺序逐首补，**同时只补 1 首、两首之间隔 1 秒**（`fillGap`）。
7. **重新匹配**：`POST /api/source-maps/rematch {keys}` → `{queued:n}`；`keys` 为空数组 = 当前所有待映射、试用和已映射。进同一个后台 worker，排在自动补齐前面，同一 key 去重，无视新鲜度并覆盖候选。`GET /api/source-maps/rematch` → `{pending:n, running?:fromKey}`（`pending` 不含正在跑的）。缺 `keys` 字段返回 400。
8. `GET /api/source-maps` 的待确认每行带 `best`（过滤排序后的第一条 `{song,score}`）和 `candidateCount`（新鲜时是过滤后的条数）；**没有新鲜候选则两个字段都不出现**，`candidateCount: 0` 表示刚搜过但一个都不剩。全选可映射和批量确认用这一条，不必先逐行请求候选。
9. **候选只为当前选中的待确认行加载**（`app/src/stores/sourceMap.ts:loadTargetsFor`），进页面不会把整张表的候选请求一遍；确认之后也不等批量加载（D-11、D-18）。
10. 换版本弹层：给定原曲调 `POST /api/match`（排除原曲平台），标出当前的正式映射或试用目标；目标不在候选里也置顶并标「当前」。每条可试听；底部「重新匹配」（`refresh:true`）和「确认」。没候选显示「没找到其它版本」。Esc、点遮罩、右上角关闭、切到别的页面都会关（D-19）。
11. **下载只认正式映射**：见 [downloads-export.md](downloads-export.md)。受理下载时 sidecar 自己查，试用不能代替（D-25）。
12. 搜索 `GET /api/source-maps/search?q=&recent=1&limit=50`：在正式映射、试用、待映射里按歌名或歌手（原曲或目标都算，不区分大小写，空 `q` 不过滤）找；`recent=1` 只留播放记录里出现过的，按最近播放倒序，带 `lastPlayedAt`（毫秒，与播放记录同一时钟）。

## 流程

```mermaid
sequenceDiagram
  participant P as 播放器
  participant U as 待映射页 / 换版本弹层
  participant G as sidecar
  participant DB as SQLite
  P->>G: POST /api/substitute {song}
  G->>DB: 无映射、无试用 → 写 source_map_pending
  G->>G: cachedMatch：新鲜取 match_candidates，否则搜启用平台
  G->>DB: 分数 ≥150 → 写 source_map_trials
  G-->>P: kind、要播的歌、候选
  Note over G,DB: 后台 fillLoop 为没有新鲜候选的待映射逐首补候选
  U->>G: POST /api/match {song, exclude:[原平台], refresh?}
  G-->>U: 已过滤排序的候选、matchedAt
  U->>G: PUT /api/source-maps {from, to}
  G->>DB: 事务：upsert source_maps + 软删 pending + 软删 trials
  P->>P: 以后播到这首歌，直接换成映射目标
```

## 代码地图

| 职责 | 文件 | 关键函数 / 类型 |
|---|---|---|
| 待映射页（三标签、搜索、勾选、批量） | `app/src/views/SourceMapsView.vue` | 组件本身（`tab`、`debouncedQ`） |
| 换版本弹层 | `app/src/ui/VersionPicker.vue`、`app/src/ui/confirmVersion.ts` | `app/src/ui/confirmVersion.ts:loadVersions`、`app/src/ui/confirmVersion.ts:confirmVersion` |
| 前端状态 | `app/src/stores/sourceMap.ts` | `app/src/stores/sourceMap.ts:refresh`、`app/src/stores/sourceMap.ts:suggest`、`app/src/stores/sourceMap.ts:loadTargetsFor`、`app/src/stores/sourceMap.ts:confirmKeys`、`app/src/stores/sourceMap.ts:rematch`、`app/src/stores/sourceMap.ts:search` |
| 接口封装 | `app/src/api.ts` | `app/src/api.ts:matchSong`、`app/src/api.ts:substitute`、`app/src/api.ts:putSourceMap`、`app/src/api.ts:confirmTrial`、`app/src/api.ts:rematchStatus`、`app/src/api.ts:searchSourceMaps` |
| 映射 / 待映射 / 重新匹配接口 | `sidecar/internal/api/sourcemap.go` | `sidecar/internal/api/sourcemap.go:handleSourceMaps`、`sidecar/internal/api/sourcemap.go:handleSourceMapPending`、`sidecar/internal/api/sourcemap.go:handleRematch`、`sidecar/internal/api/sourcemap.go:pendingViews` |
| 试用接口与搜索 | `sidecar/internal/api/trials.go` | `sidecar/internal/api/trials.go:handleTrials`、`sidecar/internal/api/trials.go:handleTrialConfirm`、`sidecar/internal/api/trials.go:handleSourceMapSearch` |
| 候选缓存、后台补齐、自动确认 | `sidecar/internal/api/substitute.go` | `sidecar/internal/api/substitute.go:cachedMatch`、`sidecar/internal/api/substitute.go:fillLoop`、`sidecar/internal/api/substitute.go:enqueueRematch`、`sidecar/internal/api/substitute.go:promoteDueTrials` |
| 候选打分 | `sidecar/internal/provider/match.go` | `sidecar/internal/provider/match.go:ScoreMatch`、`sidecar/internal/provider/match.go:Match` |
| 存储 | `sidecar/internal/store/store.go`、`sidecar/internal/store/candidates.go` | `sidecar/internal/store/store.go:UpsertSourceMap`、`sidecar/internal/store/store.go:UpsertSourceMapPending`、`sidecar/internal/store/candidates.go:UpsertSourceMapTrial`、`sidecar/internal/store/candidates.go:PutMatchCandidates`、`sidecar/internal/store/candidates.go:SearchSourceMaps` |
| 自动确认配置 | `sidecar/internal/config/config.go` | `sidecar/internal/config/config.go:AutoConfirm` |

## 数据

| 表 | 主键 / 关键字段 | 说明 |
|---|---|---|
| `source_maps` | `from_key`（`平台:id`）、`from_song`、`to_song`（歌曲 JSON）、`updated_at` | 正式映射；**物理删除**；没有 `*_by` / `deleted_at` |
| `source_map_trials` | `from_key`（仅存活行唯一）、`from_song`、`to_song`、`created_at`（unix 秒） | 试用；软删，带 `created_by/updated_by/deleted_by` |
| `source_map_pending` | `from_key`（仅存活行唯一）、`from_song`、`created_at` | 待映射；软删；`from_song` 里 `playable=false` |
| `match_candidates` | `from_key`、`candidates`（原始候选 JSON）、`matched_at`（unix 秒） | 候选缓存，7 天 |

- 配置：`config.toml` 的 `autoConfirm`（默认 false）、`autoConfirmHours`（默认 24，1–720）；设置页点「保存」生效。
- 软删后「再待映射」是**新行**（唯一索引只覆盖存活行，R-43）。
- 接口汇总：`GET/PUT/DELETE /api/source-maps`、`POST/DELETE /api/source-maps/pending`、`GET/DELETE /api/source-maps/trials`、`POST /api/source-maps/trials/confirm`、`GET/POST /api/source-maps/rematch`、`GET /api/source-maps/search`、`POST /api/match`、`POST /api/substitute`。

## 设计取舍

- 试用表是「自动换上」与「正式映射」之间的中间态（R-31）：既不立刻永久，也不每次都重问。
- 候选落库而非放 5 分钟内存缓存：同一首歌反复匹配很贵，重启不丢；原始候选落库、读出再过滤，规则改了即时生效。
- 匹配只搜启用平台：关掉的平台不该再被请求。
- 数据库放配置目录而非缓存目录，清缓存不会清掉映射和播放记录（R-31、R-32，详见 [settings-data.md](settings-data.md)）。
- 页面状态由原曲 key 派生，表单显示的歌和读的候选始终是同一首（D-11）。

## 改动时注意

- 改 `GET /api/source-maps` 形状：跑契约快照（`go test ./internal/api -run Contract -update`）。
- 新增「转正」入口必须走 `UpsertSourceMap`，保证同事务清掉待映射和试用。
- `source_maps` 要新增字段时要注意它是**物理删除**表，不要给它加 `deleted_at`（守卫测试按此区分）；见 platform/data-store.md。
- 自动确认不得默认开启，也不得绕过 `autoConfirm` 开关（硬规则）。
- 后台补齐不能占用前台名额（`bgSem` 与 `matchSem` 分开），否则播放换源会被补齐拖慢。
