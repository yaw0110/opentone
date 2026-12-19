---
title: 数据存储
summary: SQLite 的全部表与字段要点、迁移只追加与 user_version、软删 / 级联 / 不恢复、谁改的（created_by 等）、kv 状态键、守卫测试，以及加一张表的清单。
code:
  - sidecar/internal/store/store.go
  - sidecar/internal/store/softdelete.go
  - sidecar/internal/store/playlists.go
  - sidecar/internal/store/playlist_sort.go
  - sidecar/internal/store/agent.go
  - sidecar/internal/store/plugins.go
  - sidecar/internal/store/candidates.go
  - sidecar/internal/store/songrefs.go
  - sidecar/internal/store/softdelete_test.go
  - sidecar/internal/api/actor.go
  - sidecar/internal/api/songref.go
  - sidecar/internal/config/config.go
related: [00-overview.md, platform/api-conventions.md, platform/logging-security.md, business/library.md, business/source-maps.md, agent/records-traceability.md]
updated: 2026-12-16
---

# 数据存储

## 是什么 / 用户看到什么

用户的数据——歌单、最近播放、下载记录、映射与黑名单、过滤规则、助手的对话——都在**一个 SQLite 文件** `opentone.db` 里（纯 Go 驱动 `modernc.org/sqlite`，不需要 cgo）。用户看到的只是：关掉再开，东西都在；升级后东西一条不少；删掉的东西不会再出现，但**也没有“恢复”按钮**（软删的数据不恢复）。

## 规则

1. **一个库、一条连接**：`store.Open` 打开 `file:<路径>?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)`，`SetMaxOpenConns(1)`，用同一条连接串行化所有写，自己的 goroutine 之间不会 `SQLITE_BUSY`。**因此一个事务里不能再调另一个会拿连接的方法**（`seedFilterRules` 的注释写了这个死锁）。
2. **迁移只追加**（`sidecar/internal/store/store.go:migrations`）：每一项把 `PRAGMA user_version` 升一级，在事务里执行；**发布过的项永远不改**。当前 13 项，所以 `user_version = 13`（第 10 项是 P2 的 `plugins` 表 `migrationPlugins`，第 11 项是 P4 的 `local_tracks` 表 `migrationLocalTracks`，第 12 项是 O1a 给 `plugins` 加的 `update_url` / `download_url` 两列 `migrationPluginUpdateURL`，第 13 项是给 `plugins` 加的 `sources` 列 `migrationPluginSources`）。新库从头依次跑完，旧库从自己的版本继续，两者最终的列必须一致（`TestUpgradeIsIdempotentAndAFreshDatabaseHasTheSameSchema`）。
3. **业务删除一律软删**（D-41、R-43）：`UPDATE … SET deleted_at = ?, deleted_by = ?`，读取处一律加 `deleted_at IS NULL`。**只有 `source_maps` 物理删除**（映射表）；`kv` 里的内部标记可以删（一次性导入黑名单后删掉旧键；音源插件的 `ot.store` 键 `plugin:<音源 id>:<key>`，卸载插件时整批删掉）。删除下载记录时勾选「同时删除文件」，记录仍是软删，**音频与歌词文件**才从磁盘物理删除。
4. **级联**：删歌单连同其中的歌、删会话连同其消息，用**同一个 `deleted_at`**（`sidecar/internal/store/playlists.go:DeletePlaylist`、`sidecar/internal/store/agent.go:DeleteAgentSession`），一个事务内完成。
5. **软删的数据不恢复，再添加是新行。** 有自然键的表（歌单里的歌、黑名单、`song_refs`、`source_map_pending` / `trials`）都重建成「自增 `id` + 只对**有效行**唯一的部分索引」，所以删掉再加一首同样的歌是新行、新的 `created_by`、新的时间。歌单自己的 `id` 是主键，**软删后不能复用**（`ErrPlaylistExists`），前端「撤销删歌单」因此是用新 id 重建（R-43）。
6. **谁改的记在行上**，不建变更日志表：每张业务表有 `created_by / updated_by / deleted_by`，取值：

   | 值 | 含义 |
   |---|---|
   | 会话 id（`^[A-Za-z0-9_-]{1,64}$`） | 应用内助手在该会话里做的（用它可以回到对话查原因：`list_sessions` / `read_session`） |
   | `user` | 用户手动 |
   | `mcp:<客户端名>`（或 `mcp`） | 外部 agent |
   | `cli` | 命令行 |
   | `system` | 导入、迁移、后台任务（旧行迁移后都是 `system`；自动裁剪历史、清理 `song_refs`） |

   常量在 `sidecar/internal/store/softdelete.go:ActorUser`、`ActorSystem`、`ActorCLI`；HTTP 请求怎么得到操作者见 `sidecar/internal/api/actor.go:actorOf`（[api-conventions.md](api-conventions.md)）。agent 消息的 `created_by`：用户输入记 `user`，其余记会话 id。
7. **所有删除走 `softDelete` / `softDeleteN`**（`sidecar/internal/store/softdelete.go`）：它同时写 `deleted_at / deleted_by / updated_at / updated_by`，且只命中 `deleted_at IS NULL` 的行。新代码不要自己拼 `DELETE FROM`，测试会拦（见「守卫测试」）。
8. **歌单按操作写**（H1b）：新建、改名 / 排序、删除、加歌（带位置）、移歌、重排各是一次操作（`sidecar/internal/store/playlists.go`），不存在“整表覆盖”；`PUT /api/library` 已是 405（[api-conventions.md](api-conventions.md)）。显示顺序（默认 / 最近添加 / 歌名 / 歌手 / 时长）是 `playlists.sort` 列，只影响显示，不改存储顺序（`sidecar/internal/store/playlist_sort.go:SortSongs`）。
9. **时间单位不统一，用之前看清**：`deleted_at` 与 `*_at`（`updated_at` 等）一般是 Unix **毫秒**；但 `match_candidates.matched_at`、`source_map_trials.created_at`、`song_refs.created_at / updated_at` 是 Unix **秒**（同一行里 `created_at` 秒、`updated_at` 毫秒并存的情况存在，见 `sidecar/internal/store/candidates.go`、`sidecar/internal/store/songrefs.go`）。
10. **库文件的位置**：桌面默认在配置目录（`~/Library/Application Support/opentone/opentone.db`），显式 `--data` 时在 data 目录；手机在 `<app_data_dir>/data/`。

## 流程：一次升级

```mermaid
flowchart LR
  A["Open(path)"] --> B["PRAGMA user_version = v"]
  B --> C{"v < len(migrations)?"}
  C -- 是 --> D["事务：执行 migrations[v]<br/>PRAGMA user_version = v+1"]
  D --> C
  C -- 否 --> E["seedFilterRules"]
  E --> F["就绪"]
```

升到 9 时（`migrationSoftDelete`）：所有业务表补上审计列，旧行 `*_by = 'system'`；`playlist_songs`、`blacklist_*`、`song_refs`、`source_map_pending / trials` 重建为自增 id + 有效行唯一索引；`agent_messages` 去掉 `ON DELETE CASCADE`。对真实的 0.4.1 库做过副本迁移，行数一条不少、`integrity_check` 与 `foreign_key_check` 通过。

## 数据

### 业务表（软删，带审计列）

审计列 = `created_at, created_by, updated_at, updated_by, deleted_at, deleted_by`（`deleted_at` 为 NULL 表示有效）。下表只写各表自己的列。

| 表 | 主键 / 唯一 | 业务列 | 说明 |
|---|---|---|---|
| `downloads` | `id` TEXT | `kind`（下载 / 导出）、`status`、`stage`、`progress`、`notified`、`finished_at`、`data`（整个任务的 JSON） | 下载与导出共用；启动时未完成的任务标为“被中断” |
| `playlists` | `id` TEXT | `name`、`position`、`created_at`、`sort` | 默认歌单 id 为 `default`，不可删。重名由上层自动加编号 |
| `playlist_songs` | `id` 自增；`(playlist_id, song_key)` 对有效行唯一 | `playlist_id`→`playlists`、`song_key`（`source:id`）、`position`、`song`（歌曲 JSON，含 `addedAt`） | 外键无级联；位置索引 `playlist_songs_pos` |
| `play_history` | `id` 自增 | `song_key`、`song`、`played_at` | 有效行超过 5000 条，最旧的被 `system` 软删（`historyCap`） |
| `source_map_pending` | `id` 自增；`from_key` 对有效行唯一 | `from_key`、`from_song` | 待映射（无权播放的歌） |
| `source_map_trials` | `id` 自增；`from_key` 对有效行唯一 | `from_key`、`from_song`、`to_song`、`created_at`（**秒**） | 试用中的自动换源 |
| `blacklist_keywords` | `id` 自增；`keyword` 对有效行唯一 | `keyword`（已 trim、小写） | |
| `blacklist_songs` | `id` 自增；`song_key` 对有效行唯一 | `song_key`、`source`、`song_id`、`name`、`artist` | |
| `filter_rules` | `id` TEXT | `name`、`enabled`、`match_mode`、`action`、`conditions`（JSON） | 预置规则「时长<60 秒→降权」只种一次（`filter_rules_seeded`），删掉不会再回来；关键词与歌曲黑名单**不存这里**，读时合成为内置规则 |
| `song_refs` | `id` 自增；`ref` 对有效行唯一 | `ref`（`s_` + 12 位 base32）、`song`、`updated_at`（**秒**） | 给 agent 的歌曲引用；保留 30 天、最多 2 万条，超出的最久未用的被 `system` 软删（`sidecar/internal/api/songref.go`） |
| `agent_sessions` | `id` TEXT | `title`、`created_at`、`updated_at`（毫秒） | 助手会话 |
| `agent_messages` | `(session_id, seq)` | `role`（user / assistant / tool / compaction…）、`payload`（JSON：OpenAI 消息 + `ui` 部分） | `seq` 连软删的行一起计，所以不重复 |
| `plugins` | `seq` 自增；`plugin_id` 对有效行唯一（`plugins_live`） | `plugin_id`、`name`、`version`、`api`、`sources`（JSON：`[{id, name, hosts}]`，旧行是 `'[]'`，读时按单音源处理）、`hosts`（JSON，各音源 hosts 的并集）、`sha256`、`origin`（file / url / text）、`source_url`、`update_url` / `download_url`（`@updateURL` / `@downloadURL`，空表示没有，只存不用）、`enabled`、`installed_at` | 已安装的音源插件（user_version 10；两列来自 12，`sources` 来自 13）。升级 / 重装 / 降级就地更新有效行；卸载 = 软删，再装是新行。文件本身在 `<库所在目录>/plugins/<插件 id>.js`，`sha256` 对不上就不加载（`sidecar/internal/store/plugins.go`，见 [plugins.md](plugins.md)） |
| `local_tracks` | `seq` 自增；`track_id` 对有效行唯一（`local_tracks_live`） | `track_id`（路径的 sha1 前 16 位）、`path`、`size`、`mtime`、`title`、`artist`、`album`、`duration`、`ext`（按内容判断的格式）、`has_cover`、`lyrics_file` | 本地音乐库（user_version 11）。扫描器写，`*_by` 是 `system`；文件不见了软删，回来是新行（`sidecar/internal/store/local.go`，见 [local-library.md](../business/local-library.md)） |

### 例外表（无软删列）

| 表 | 主键 | 列 | 说明 |
|---|---|---|---|
| `source_maps` | `from_key` | `from_song`、`to_song`、`updated_at` | **确认的映射，物理删除**；存在映射就不再进待映射 |
| `match_candidates` | `from_key` | `candidates`（JSON，原始候选，读出时再过黑名单与优先级）、`matched_at`（**秒**） | 换源候选缓存，覆盖写、从不删；新鲜期 7 天（`sidecar/internal/api/substitute.go:matchFreshFor`） |
| `kv` | `key` | `value`（JSON）、`updated_at` | 小的应用状态，见下 |

### `kv` 状态键

`GET/PUT /api/state/{key}`（键名 `^[a-z][a-z0-9_-]{0,63}$`）读写：

| 键 | 谁写 | 内容 |
|---|---|---|
| `player` | 前端 `app/src/stores/player.ts` | 播放队列、当前项、模式、队列分组 |
| `player-prefs` | 同上 | 音量 |
| `ui_mode` | `app/src/stores/ui.ts` | App / Agent 模式 |
| `agent_last_session` | 同上 | 最后打开的会话 |
| `agent_workspace` | `app/src/stores/workspace.ts` | 音乐区开合与宽度 |
| `mcp_last_client` | `sidecar/internal/api/mcp.go` | 最近一个 MCP 客户端的名字（用于 `mcp:<名>`） |
| `filter_rules_seeded` | `store.seedFilterRules` | 预置规则已种过 |
| `blacklist`（旧） | — | 旧版的黑名单 JSON；启动时导入到表后即删除 |
| `plugin:<id>:<key>` | 音源插件的 `ot.store`（`sidecar/internal/store/plugins.go:DB.PluginKVSet`） | `{"v": 值, "exp": 过期毫秒}`；不经 `/api/state`，每插件合计 ≤ 1 MB，卸载时整批物理删除 |

另有两处不在库里：主题等界面偏好在浏览器 `localStorage`（`mh:theme`、`mh:lyricsLayout`）；模型服务与 Key 在 `agent.toml`（[logging-security.md](logging-security.md)）。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 迁移、打开、`kv`、下载、历史、映射、黑名单、规则 | `sidecar/internal/store/store.go` | `migrations`、`migrationSoftDelete`、`Open`、`DB.migrate`、`historyCap`、`DB.GetState`、`DB.SetState` |
| 软删原语与操作者常量 | `sidecar/internal/store/softdelete.go` | `softDelete`、`softDeleteN`、`ActorUser`、`ActorSystem`、`ActorCLI` |
| 歌单按操作写 | `sidecar/internal/store/playlists.go` | `DB.CreatePlaylist`、`DB.UpdatePlaylist`、`DB.DeletePlaylist`、`DB.AddPlaylistSongs`、`DB.RemovePlaylistSongs`、`DB.ReorderPlaylistSongs` |
| 歌单排序 | `sidecar/internal/store/playlist_sort.go` | `SortSongs`、`normalizePlaylistSort` |
| 会话与消息 | `sidecar/internal/store/agent.go` | `DB.AppendAgentMessage`、`DB.DeleteAgentSession`、`DB.FindAgentSessions` |
| 候选与试用 | `sidecar/internal/store/candidates.go` | `DB.GetMatchCandidates`、`DB.PutMatchCandidates`、`DB.UpsertSourceMapTrial`、`DB.SearchSourceMaps` |
| `song_ref` 落库 | `sidecar/internal/store/songrefs.go`、`sidecar/internal/api/songref.go` | `DB.PutSongRefs`、`DB.PruneSongRefs`、`refStore` |
| 默认位置 | `sidecar/internal/config/config.go` | `DesktopDBPath`、`DefaultDataDir`、`DefaultConfigPath` |

## 守卫测试

`sidecar/internal/store/softdelete_test.go`：

- `TestNoPhysicalDeletes`：扫描 `sidecar/internal` 全部非测试源码里的 `DELETE FROM`，只许出现在 `physicalDeleteAllowed`（`source_maps`、`kv`）。**新写一条会失败。**
- `TestOnlyKnownPlacesRemoveFiles`：列出所有调用 `os.Remove` / `os.RemoveAll` 的源文件，必须登记在 `removeAllowed` 并写明理由（试听缓存、临时文件、用户勾选的下载文件等）；登记了却不再删文件的也失败。**用户的数据不能被无意中从磁盘删掉。**
- 行为测试：`TestDeletePlaylistCascadesWithOneTimestamp`、`TestReAddingIsANewRowNeverARevival`、`TestDeleteAgentSessionCascadesToMessages`、`TestSoftDeleteOfEveryOtherBusinessTable`、`TestSongRefPruneSoftDeletesAndRefCanComeBack`、`TestDeletedDownloadIsHiddenKeptAndStaysDeleted`。
- 升级：`TestUpgradeFromV041KeepsEveryRowAndAttributesThemToSystem`（旧库升级一条不少、`*_by` 为 `system`、外键检查通过）。

## 设计取舍

- **软删 + 行上记 `*_by` 而不是变更日志表**（D-41 方案 1 对方案 2）：数据与日志可能不一致，用户明确不要。
- **歌单按操作写**（R-43）：整表覆盖让前端内存里的旧副本盖掉助手刚写的内容，也让“谁删的”无从谈起。
- **`source_maps` 例外**：映射是派生数据，丢了能重新生成，定为物理删除；它的 `updated_at` 仍记毫秒。
- **歌单 id 不复用**：保持“软删的就是死的”，撤销通过新建完成，不去“复活”旧行。
- **没有降级路径**：旧版二进制打开 `user_version` 更高的库不会报错（`migrate` 循环不执行），但它不认 `deleted_at`，会把软删的行当有效行显示。**替换应用版本前先备份库**（含 `-wal` / `-shm`）。

## 改动时注意：加一张表（或一个字段）的清单

1. 在 `migrations` **末尾追加**一项，不要改已发布的项；`PRAGMA user_version` 由 `migrate` 自动升。给旧行补默认值（`'system'`）。
2. 业务表一律带审计列；自然键用「自增 `id` + `CREATE UNIQUE INDEX … WHERE deleted_at IS NULL`」；外键不要 `ON DELETE CASCADE`（我们从不物理删除，级联靠代码用同一个 `deleted_at`）。
3. 所有读取加 `deleted_at IS NULL`；所有删除走 `softDelete`；写方法收一个 `by` 参数，API 层传 `actorOf(r)`，工具层传 `actorFor(caller)`。
4. 要物理删除？那是产品决定，先问用户，再加进 `physicalDeleteAllowed` 与本页。
5. 把新表加进 `TestUpgradeIsIdempotentAndAFreshDatabaseHasTheSameSchema` 的表单，并给它写软删 / 再添加的行为测试。
6. 要在 `kv` 里放新键：键名符合 `stateKey`，写进上面的表。
7. 用真实库的**副本**跑一遍迁移（行数不变、`integrity_check`、`foreign_key_check`），不要碰真实库。
8. 响应形状变了就更新契约快照（[api-conventions.md](api-conventions.md)），并更新相关的 business 页与本页。
