---
title: 过滤规则与黑名单
summary: 条件→隐藏/降权的过滤规则引擎、预置「时长<60 秒→降权」、关键词与歌曲黑名单作为内置规则、作用范围（搜索与换源候选，不含歌单/榜单/队列）。
code:
  - sidecar/internal/rules/rules.go
  - sidecar/internal/api/rules.go
  - sidecar/internal/api/blacklist.go
  - sidecar/internal/store/store.go
  - app/src/rulesForm.ts
  - app/src/stores/blacklist.ts
  - app/src/views/SettingsView.vue
  - app/src/ui/SongList.vue
  - app/src/views/SearchView.vue
related: [business/search.md, business/playback-substitute.md, business/source-maps.md, business/settings-data.md]
updated: 2026-12-13
---

# 过滤规则与黑名单

## 是什么 / 用户看到什么

「不要给我这些」的清单。设置页有两处：

- **过滤规则**：每条规则是「条件 → 隐藏 / 降权」，例如预置的「时长少于 60 秒的片段 → 降权」。可新建、编辑、启用/停用、删除。
- **黑名单**：关键词（匹配歌名和歌手）与歌曲（平台 + id）。搜索结果每行的禁止图标、换源提示里的「不是这首」都把对应歌曲加进歌曲黑名单；设置页可移出。

规则让搜索结果和自动换源 / 换版本的候选更干净。**歌单、榜单、专辑、播放队列不受影响**（它们是用户自己放的或平台给的列表）。

## 规则

### 规则模型（`sidecar/internal/rules/rules.go`）

1. 一条规则 `{id, name, enabled, match, conditions, action}`。`match` 是 `all`（全部条件都满足）或 `any`（满足任一）；`action` 是 `hide` 或 `demote`；至少一个条件；名称非空、最多 64 个字。
2. 条件 `{field, op, value}`：
   | 字段 | 运算 | 值 |
   |---|---|---|
   | `title` 歌名、`artist` 歌手、`album` 专辑 | `contains`、`not_contains`、`equals`、`regex`（都不区分大小写） | 非空文本；`regex` 编译失败保存时 400 |
   | `duration` 时长（秒） | `lt`、`lte`、`gt`、`gte`、`between` | 数字；`between` 为 `[a,b]` 且 a ≤ b |
   | `platform` | `in`、`not_in` | 平台 id 列表（至少一个） |
   | `vip` | `is` | true / false |
   **时长缺失（0）时数字条件不命中**。
3. **隐藏**（`hide`）：从搜索结果、换源候选（自动换源和「换版本」）、待映射的 `best` 里去掉。**降权**（`demote`）：搜索里排到所有未降权的歌之后，两组各自保持原顺序；换源候选里分数被压到自动替代门槛 150 以下（不会被自动选中，「换版本」里仍可手选），并排在未降权的后面。多条规则同时命中时**隐藏优先于降权**（`Engine.Evaluate`）。
4. **预置规则**：新库插入一条 `preset-short`「时长少于 60 秒的片段」（`duration < 60` → `demote`，默认启用）。库里用 kv 键 `filter_rules_seeded` 记住「已经播种过」，**用户删除后不会再自动加回来**（`sidecar/internal/store/store.go:seedFilterRules`）。
5. 正则**编译失败的存量规则被跳过**（`rules.New`），不会因一行损坏的数据把所有歌隐藏。

### 黑名单作为内置规则

6. 关键词和歌曲黑名单仍是原来的两张表、原来的接口，评估时被合成**内置规则**一起算（`sidecar/internal/api/rules.go:engine`；内置规则带 `Builtin` 标记，不存进 `filter_rules`）：
   - 每个关键词：歌名**或**歌手包含该词（小写比较）→ 隐藏（`rules.KeywordRule`）。关键词入库前去首尾空白并转小写；空白关键词 400；重复添加保持原来那条。
   - **搜索词或原曲标题里已经有这个词则这条规则不生效**（`Context.Query`）：黑名单里有「伴奏」，搜「晴天 伴奏」仍然搜得到；对「晴天（伴奏）」换源时同理。
   - 每首被拉黑的歌：`平台:id` 相等 → 隐藏（`rules.SongRule`）。
7. 在换源提示里点「不是这首」的那个替代版本就是一条歌曲条目（`sourceMap.decline`）。
8. 启动时若 kv 里还有旧的 `blacklist` 状态，就导入这两张表并删掉那个键；同一份内容再导入一次不会多出条目（`importBlacklistState`，R-29）。

### 作用位置

9. 搜索：每个平台的结果出缓存后套规则；降权的歌 `平台:id` 放进该行 `ruleHits`（没有降权则不带）（`sidecar/internal/api/search.go:searchPlatform` → `sidecar/internal/api/rules.go:applySearchRules`）。**改规则立刻生效**，因为缓存里存的是未过滤的结果。
10. 换源候选：`sidecar/internal/api/substitute.go:prepareCandidates` 同样套规则；已有试用的目标被隐藏时试用作废。
11. 前端：搜索页用本地的歌曲键把刚拉黑的行立即藏起来，不等重新搜索（`app/src/views/SearchView.vue:rankedSong`）；歌曲行的禁止图标由 `SongList` 的 `bannable` 控制，目前只有搜索结果页传了它。
12. 不套规则的地方：歌单、榜单、专辑、播放队列、最近播放、我的歌单。

### 接口

- `GET /api/rules` → `{rules:[…]}`（按添加时间排）；`POST /api/rules`（body 是一条不带 id 的规则）；`PUT /api/rules/{id}` 整条替换；`DELETE /api/rules/{id}`（软删）。写成功都返回和 GET 一样的最新列表。校验失败 400 `{reason:"中文原因"}`，不存在 404 `{reason:"规则不存在"}`。
- `GET /api/blacklist` → `{keywords, songs:[{id,source,name,artist}]}`；`POST /api/blacklist/keywords {keyword}`、`DELETE /api/blacklist/keywords?k=`；`POST /api/blacklist/songs {song}`、`DELETE /api/blacklist/songs?key=平台:id`。写操作返回最新整份，界面用返回值替换本地状态。

## 流程

```mermaid
flowchart LR
  A[设置页 / 禁止图标 / 不是这首] -->|增删| B[(filter_rules<br/>blacklist_keywords<br/>blacklist_songs)]
  B --> E["engine()：存储规则 + 关键词/歌曲内置规则"]
  E --> S[搜索：缓存之后过滤 / 降权]
  E --> C[换源候选：prepareCandidates]
  E --> P[待映射 best / 候选条数]
```

## 代码地图

| 职责 | 文件 | 关键函数 / 类型 |
|---|---|---|
| 规则模型、校验、评估（纯函数） | `sidecar/internal/rules/rules.go` | `sidecar/internal/rules/rules.go:Rule`、`sidecar/internal/rules/rules.go:Validate`、`sidecar/internal/rules/rules.go:Engine.Evaluate`、`sidecar/internal/rules/rules.go:KeywordRule`、`sidecar/internal/rules/rules.go:SongRule`、`sidecar/internal/rules/rules.go:PresetShort` |
| 规则接口、引擎装配 | `sidecar/internal/api/rules.go` | `sidecar/internal/api/rules.go:Server.engine`、`sidecar/internal/api/rules.go:applySearchRules`、`sidecar/internal/api/rules.go:handleRulePut`、`sidecar/internal/api/rules.go:writeRuleErr` |
| 黑名单接口 | `sidecar/internal/api/blacklist.go` | `sidecar/internal/api/blacklist.go:handleBlacklistKeywords`、`sidecar/internal/api/blacklist.go:handleBlacklistSongs` |
| 存储与播种 | `sidecar/internal/store/store.go` | `sidecar/internal/store/store.go:ListFilterRules`、`sidecar/internal/store/store.go:seedFilterRules`、`sidecar/internal/store/store.go:Blacklist`、`sidecar/internal/store/store.go:importBlacklistState` |
| 规则表单 | `app/src/rulesForm.ts` | `app/src/rulesForm.ts:buildRule`、`app/src/rulesForm.ts:ruleSummary`、`app/src/rulesForm.ts:ruleError` |
| 黑名单状态 | `app/src/stores/blacklist.ts` | `app/src/stores/blacklist.ts:addKeyword`、`app/src/stores/blacklist.ts:addSong` |
| 设置页「过滤规则」「黑名单」 | `app/src/views/SettingsView.vue` | 组件本身 |
| 禁止图标 | `app/src/ui/SongList.vue` | `bannable` 属性 |

## 数据

- 表 `filter_rules`：`id`、`name`、`enabled`、`match_mode`、`action`、`conditions`（JSON）、`created_at`、`created_by/updated_*/deleted_*`；软删。
- 表 `blacklist_keywords`（`keyword` 小写）、`blacklist_songs`（`song_key`、`source`、`id`、`name`、`artist`）；软删，`*_by` 记 `user`（HTTP 路径上不取请求头里的操作者）。
- kv 键 `filter_rules_seeded`（预置规则已播种）；旧键 `blacklist` 导入后删除。

## 设计取舍

- 黑名单不拆成两套机制，而是被当作内置规则一起评估（R-34）：一个引擎、一处语义，用户的复杂规则与关键词、单曲黑名单行为一致。
- 黑名单从整块 JSON 改成表（R-29）：整块覆盖写会让两个窗口互相盖掉。
- 「搜索词里已有该关键词则不隐藏」：避免用户明明在搜「伴奏」却什么都搜不到。
- 规则在缓存之后才套：改规则无需清缓存；歌单 / 队列不套规则：过滤会让用户困惑「为什么这首歌不在歌单里」（R-27）。
- 降权而非隐藏作为短片段的默认处理：片段仍可能是用户想要的，只是不该排前面、不该被自动换源选中。

## 改动时注意

- 新增字段 / 运算：同步 `fieldOps`、`fieldName`、`canon`、`condMatches`，前端 `app/src/rulesForm.ts` 的字段表与 `ruleSummary`，并补 `sidecar/internal/rules/rules_test.go` 与 `sidecar/internal/api/rules_api_test.go`。
- 规则的**作用位置**目前只有搜索与换源候选；新增任何「列出歌曲」的入口要明确它算不算「搜索结果」，算就必须经 `applySearchRules` / `prepareCandidates`，不要另写一套过滤。
- `Validate` 返回的中文原因直接展示给用户，不要改成英文。
- 守卫测试禁止新增 `DELETE FROM`：删除规则 / 黑名单条目一律软删。
