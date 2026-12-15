---
title: 我的：歌单与最近播放
summary: 我的歌单与最近播放：前端按操作排队追加写、重名自动编号、排序方式、软删不复活（撤销=新行）、created_by/updated_by/deleted_by 记谁改的。
code:
  - app/src/stores/library.ts
  - app/src/views/LibraryView.vue
  - app/src/views/RecentView.vue
  - app/src/components/AddToPlaylistMenu.vue
  - app/src/ui/PlaylistSortSelect.vue
  - app/src/utils/playlistSort.ts
  - app/src/stores/agent.ts
  - sidecar/internal/api/playlists.go
  - sidecar/internal/api/userdata.go
  - sidecar/internal/api/actor.go
  - sidecar/internal/store/playlists.go
  - sidecar/internal/store/playlist_sort.go
  - sidecar/internal/store/softdelete.go
  - sidecar/internal/store/store.go
related: [business/queue.md, platform/data-store.md, agent/tools.md, agent/ui-integration.md, glossary.md]
updated: 2026-12-13
---

# 我的：歌单与最近播放

## 是什么 / 用户看到什么

侧栏「我的」有两块：

- **我的歌单**（`LibraryView`）：默认歌单「我的歌单」（`id = default`，不能删）加用户建的歌单。可新建、改名、删除、移歌、拖动排序、选排序方式（默认顺序 / 最近添加 / 歌名 / 歌手 / 时长）；「播放全部」「追加到播放队列」。任何歌曲行上的心形都打开「加入歌单」菜单（`AddToPlaylistMenu`）；心形实心表示它在某个歌单里（合并行里任一平台版本在歌单里就算）；在菜单里点已打勾的项就是把歌**移出**（有「撤销」）。
- **最近播放**（`RecentView`）：按歌曲聚合并带播放次数，可清空。

Agent 助手和外部 agent 改歌单也走同一条路径（由窗口执行），并带上「是谁改的」。

## 规则

1. **歌单按操作追加写，不再整表覆盖。** 前端内存里先改，每次变更排成一个操作，由 `app/src/stores/library.ts` 的队列**按序、一次一个**发给 sidecar：`POST /api/library/playlists`（建，可带初始歌曲与插入位置）、`PUT …/{id}`（改名或改排序方式；用 PUT 不用 PATCH 是为了 CORS 预检）、`DELETE …/{id}`、`POST …/{id}/songs`（加歌，可带 `index`）、`POST …/{id}/songs/remove`、`PUT …/{id}/order`（只改位置）。同一歌单里连续的加歌 / 移歌合成一次请求（同一操作者才合并）。任何一步失败：丢弃后面排队的操作，提示「歌单没有保存成功，已按已保存的内容重新载入」并重新 `GET /api/library`。旧的 `PUT /api/library` 整表覆盖已经是 405（R-43）。
2. **默认歌单**：`id = default`、名字「我的歌单」、不能删除（`DELETE` 返回 409「默认歌单不能删除」）；界面一开始就显示它，第一次载入时若库里没有，由 `system` 建成真实一行。
3. **歌单内按（平台, id）去重**，只对**有效**行去重：已在歌单里的歌再加会被跳过（`added` / `skipped` 里反映）。
4. **重名自动编号**：新建、改名重名一律加编号「适合写代码」→「适合写代码 2」「… 3」（`app/src/stores/library.ts:uniquePlaylistName`，改名时排除自己）。这是**前端**规则（sidecar 只拒绝空名，400）；agent 工具的新建 / 改名也经窗口执行，所以同样得到编号，工具回执里的 `name` 是实际名称。空名输入落成「推荐歌曲」。
5. **排序方式只影响显示**：`sort` ∈ `default | added | name | artist | duration`（存库时默认顺序是空串）。存储顺序（`position`）不变；`added` 按歌曲上的 `addedAt` 倒序（没有的排在后面）；`name` / `artist` 用中文 collation，空值排最后；`duration` 缺失排最后；相同的保持原顺序（稳定）。前端排序 `app/src/utils/playlistSort.ts:sortPlaylistSongs`，工具读取时 sidecar 用同样规则 `sidecar/internal/store/playlist_sort.go:SortSongs`，所以 `get_my_playlist` 按**显示顺序**返回并带 `sort`。非默认排序下拖动重排，`reorder_playlist` 的回执提示切回默认顺序。加歌时前端给每首歌打 `addedAt` 时间戳（`stampPlain`）；agent 改歌单后，列表滚到新增项（`pickFocusKey`）。
6. **删除一律软删并级联**：删歌单 = 歌单和其中所有存活歌曲在同一事务、**同一个 `deleted_at`** 标记删除（`sidecar/internal/store/playlists.go:DeletePlaylist`）；从歌单移歌 = 标那一行（`RemovePlaylistSongs`）。读取一律只看 `deleted_at IS NULL`。
7. **软删的数据不恢复**：再加同一首歌、再建同名歌单都是**新行**。因此撤销都是「新建」：撤销「移歌」是把歌按原位置插成新行（`app/src/stores/library.ts:insertSongAt`）；撤销「删歌单」是用**新 id** 按原位置重建歌单并把歌插成新行（`app/src/stores/library.ts:restorePlaylist`，同一份撤销只生效一次，`restoredAs`）。id 在一个会话里永不复用（`freshId` + `usedIds`）。
8. **谁改的**（`created_by / updated_by / deleted_by`）：
   | 操作者 | 值 | 怎么得到 |
   |---|---|---|
   | 用户手动 | `user` | 默认 |
   | 应用内助手 | 会话 id | 窗口执行助手指令时带请求头 `X-OpenTone-Session` |
   | 外部 agent | `mcp:<客户端名>` | 指令里带 `by`，窗口放进 `X-OpenTone-Actor`（名字 URL 转义） |
   | 命令行 | `cli` | 同上 |
   | 导入 / 迁移 / 后台 | `system` | sidecar 内部 |
   `sidecar/internal/api/actor.go:actorOf` 解析请求头：会话头（须匹配 `^[A-Za-z0-9_-]{1,64}$`）优先，其次操作者头，否则 `user`。**不建变更日志表**，谁改的只记在行上。`get_my_playlist` / `list_my_playlists` 的模型结果带 `created_by` / `updated_by`（歌曲上与歌单创建者不同时带 `added_by`），值是会话时附 `*_title`，让模型能 `read_session` 读当时的对话（见 agent/records-traceability.md）。
9. **最近播放**：每次从头起播记一条（续播不记，`POST /api/history`，操作者 `user`）；`GET /api/history?limit=N`（默认 200，最大 1000）按歌曲聚合，取每首最近一次，附播放次数 `plays`，最近的在前；存活的原始记录最多 **5000** 条，超出的最旧记录由 `system` 软删（`sidecar/internal/store/store.go:historyCap`）；`DELETE /api/history` 软删全部存活记录，记操作者。
10. 歌单、最近播放里的歌曲**不受过滤规则 / 黑名单影响**（见 [filter-rules.md](filter-rules.md)）。
11. 点歌单里的「播放全部」替换整个队列并以歌单为来源组（默认歌单是 `library` 类，其它是 `playlist` 类，key 是 `playlist:<歌单id>`）；「追加到播放队列」接到该组末尾（见 [queue.md](queue.md)）。

## 流程

```mermaid
sequenceDiagram
  participant U as 界面（心形菜单 / 歌单页）
  participant L as stores/library.ts（内存 + 操作队列）
  participant G as sidecar /api/library/…
  participant DB as SQLite
  U->>L: addSong / create / rename / removeSong / setSort …
  L->>L: 先改内存；排成一个 Op（连续加歌合并）
  L->>G: 按序发送，请求头带 X-OpenTone-Session 或 -Actor（代 agent 时）
  G->>DB: 事务：写 playlists / playlist_songs，更新 *_by
  alt 失败
    L->>L: 清空后续操作，提示并重新 GET /api/library
  end
```

agent 改歌单：sidecar 工具不直接写库，而是下发窗口命令（`/api/agent/events`），窗口用 `library.as(by, …)` 执行同样的上述操作，再回执 `POST /api/agent/ack`（见 agent/tools.md）。

## 代码地图

| 职责 | 文件 | 关键函数 / 类型 |
|---|---|---|
| 歌单状态与操作队列 | `app/src/stores/library.ts` | `app/src/stores/library.ts:useLibraryStore`、`app/src/stores/library.ts:uniquePlaylistName`、`app/src/stores/library.ts:restorePlaylist`、`app/src/stores/library.ts:insertSongAt`、`app/src/stores/library.ts:setSort` |
| 页面 | `app/src/views/LibraryView.vue`、`app/src/views/RecentView.vue` | 组件本身 |
| 加入歌单菜单 | `app/src/components/AddToPlaylistMenu.vue` | 组件本身 |
| 排序（显示用） | `app/src/utils/playlistSort.ts`、`app/src/ui/PlaylistSortSelect.vue` | `app/src/utils/playlistSort.ts:sortPlaylistSongs`、`app/src/utils/playlistSort.ts:pickFocusKey` |
| 窗口执行 agent 的歌单指令与撤销 | `app/src/stores/agent.ts` | `app/src/stores/agent.ts:startAgentChannel` |
| 歌单接口 | `sidecar/internal/api/playlists.go` | `sidecar/internal/api/playlists.go:registerPlaylistRoutes`、`sidecar/internal/api/playlists.go:handlePlaylistCreate`、`sidecar/internal/api/playlists.go:handlePlaylistSongsAdd` |
| 读取与最近播放接口 | `sidecar/internal/api/userdata.go` | `sidecar/internal/api/userdata.go:handleLibrary`、`sidecar/internal/api/userdata.go:handleHistory` |
| 谁改的 | `sidecar/internal/api/actor.go` | `sidecar/internal/api/actor.go:actorOf`、`sidecar/internal/api/actor.go:actorFor`、`sidecar/internal/api/actor.go:putBy` |
| 歌单存储 | `sidecar/internal/store/playlists.go` | `sidecar/internal/store/playlists.go:CreatePlaylist`、`sidecar/internal/store/playlists.go:DeletePlaylist`、`sidecar/internal/store/playlists.go:AddPlaylistSongs`、`sidecar/internal/store/playlists.go:RemovePlaylistSongs`、`sidecar/internal/store/playlists.go:ReorderPlaylistSongs` |
| 排序（工具读取用） | `sidecar/internal/store/playlist_sort.go` | `sidecar/internal/store/playlist_sort.go:SortSongs` |
| 软删公共函数 | `sidecar/internal/store/softdelete.go` | `sidecar/internal/store/softdelete.go:softDelete` |
| 播放记录 | `sidecar/internal/store/store.go` | `sidecar/internal/store/store.go:AddPlay`、`sidecar/internal/store/store.go:RecentPlays`、`sidecar/internal/store/store.go:ClearHistory` |

## 数据

| 表 | 字段要点 |
|---|---|
| `playlists` | `id`（`default` 或 `u<时间36进制>`）、`name`、`position`（歌单顺序）、`created_at`（毫秒；默认歌单为 0）、`sort`、`created_by`、`updated_at/by`、`deleted_at/by` |
| `playlist_songs` | 自增 `id`、`playlist_id`、`song_key`（`平台:id`）、`position`、`song`（歌曲 JSON，含 `addedAt`）、`created_at/by`、`updated_at/by`、`deleted_at/by`；`(playlist_id, song_key)` 的唯一约束只覆盖存活行 |
| `play_history` | 自增 `id`、`song_key`、`song`、`played_at`（毫秒）、`created_by`…、`deleted_at/by` |

- 迁移到 user_version 9（H1b）时已有行的 `*_by` 记为 `system`（见 platform/data-store.md）。
- 接口：`GET /api/library`（只读，PUT 405）、`/api/library/playlists…`（上面六个）、`/api/history`。
- 队列与音量等小状态走 kv（`/api/state/{key}`），不在这里。

## 设计取舍

- 按操作追加，而不是整表覆盖（R-43、D-41）：整表覆盖会让两个窗口 / 助手与用户的改动互相盖掉，也让「谁改的」无从记录。
- 软删不复活：复活要处理「同名 / 同歌已被再次创建」的冲突，且让历史含义模糊；撤销用新行最简单，代价是撤销删歌单后歌单 id 变了（已知遗留）。
- 重名编号放前端：agent 与用户走同一条窗口路径，规则只写一处；代价是别的客户端直接调接口可以建出重名歌单。
- 排序只影响显示：agent 与用户看到同一个顺序，且不破坏拖动重排的存储顺序。
- `*_by` 记在行上而不是日志表：够回答「这首歌是谁加的」，又不增加一张要维护的表。

## 改动时注意

- 新增歌单写操作：先在前端 `Op` 类型和 `sendOp` 里加，再加 sidecar 路由（用 `s.auth`），并确保用 `actorOf(r)` 写 `*_by`；同时跑 `GET /api/library` 契约快照与守卫测试（禁止新增 `DELETE FROM`）。
- 前端新写法必须经过 `push`，不能直接改 `playlists` 后忘了排队，否则只在内存里生效。
- 任何「删除」都要软删并级联；不要让撤销去清 `deleted_at`。
- 改了 CORS 放行头（`X-OpenTone-Session` / `X-OpenTone-Actor`）会让助手的歌单请求在预检被拦（D-42）。
- 歌单 id 前缀 `u`、默认 id `default` 被 agent 工具和撤销逻辑依赖。
