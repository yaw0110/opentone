# OpenTone 工具清单

所有入口（外部 MCP、`/api/tools`、之后的命令行与应用内 agent）用的是同一份工具定义：`sidecar/internal/tools` 的注册表，工具由 `sidecar/internal/api` 在启动时注册（`tools_http.go` 的 `registerTools`）。约定见 [AGENT-PRD](AGENT-PRD.md) 第 3 节，调用流程见 [FLOWS](FLOWS.md) 第 11 节。

## 风险与权限档

| 风险 | 含义 | MCP annotations | mcp / cli 受哪个开关 |
|---|---|---|---|
| `read` | 只读 | `readOnlyHint: true` | 总开关 |
| `write` | 可撤销的改动 | `readOnlyHint: false, destructiveHint: false` | 总开关 + `allowWrite` |
| `destructive` | 删除类 | `readOnlyHint: false, destructiveHint: true` | 总开关 + `allowWrite` |
| `download` | 占磁盘、访问平台 | `readOnlyHint: false, destructiveHint: false` | 总开关 + `allowDownload` |

`get_now_playing` 风险是 `read`，但经窗口执行，`Gate` 设成 write 档：`allowWrite` 关时它也不出现。
来源 `app` 不看 `[mcp]` 开关，所以只有应用自己能以 `app` 调用：它持主 token；外部 agent（桥、命令行）拿到的是 `mcp-runtime.json` 里的受限凭证，以它调 `/api/tools*` 时声明 `app` 一律 403 `source_denied`（R1 S1，D-31）。没有激活与功能档的检查（2026-12-14 删除）。

**只对应用内可见的工具**：`tools.Tool.Sources` 限定来源。`show_songs`、`list_sessions`、`read_session` 只给 `app`：`mcp`/`cli` 的清单里没有它，调用就是 `unknown_tool`（MCP 里是 JSON-RPC -32602），与不存在的工具一样。

**只对外部来源可见的工具**：`present_songs` 只给 `mcp` / `cli`（`app` 的应用内对话用 `show_songs`）。注册表里一共 **34** 个工具；`app` 的清单是 **33** 个；`mcp` / `cli` 最多 **31** 个（34 个里减去 3 个只给 `app` 的；受 `[mcp]` 开关与两档权限再少几个）。

**每个工具都有输入与输出 schema**：`inputSchema` 是调用的参数，`outputSchema`（MCP `tools/list` 里；手写在 `sidecar/internal/api/mcp_output.go`）描述 `tools/call` 成功时 `structuredContent` 的形状。参数里 schema 没写的键会被拒（`invalid_args`，`fix` 指回正确的参数名），不会被静静忽略。

**给模型的与给界面的分开**：执行函数可以返回 `tools.Shown{Model, UI}`。模型、MCP、命令行、`POST /api/tools/call` 都只拿 `Model`；应用内对话的 `tool_result` 事件与存档拿 `UI`。`show_songs` 给模型一句回执、给界面整首歌；`search_playlists`、`search_albums`、`list_toplists` 给界面的每行多一个 `cover`，给模型的与以前逐字相同。

**给模型的歌曲一律精简**（D1：每首只有 `song_ref/name/artist/album/duration/platform`，空的专辑、0 时长省略；`playable` 只在不可播放时出现（`false`）；不给 `vip`。`search_songs`、`find_songs`、榜单 / 歌单 / 专辑 / 我的歌单 / 最近播放都如此，列表最多 50 首并给 `total`，截断时给 `note`。界面那份是完整的（与 D1 之前相同）。MCP 与命令行拿到的也是精简的那份，这是有意的输出变更。

## 幂等键（D-50）

**写类工具**（下表风险列带「幂等」的 13 个：`create_playlist`、`add_to_playlist`、`remove_from_playlist`、`reorder_playlist`、`rename_playlist`、`delete_playlist`、`play`、`playback_control`、`download_songs`、`retry_download`、`install_plugin`、`set_plugin_enabled`、`uninstall_plugin`）的入参多一个可选的 `idempotency_key`：

- 类型 string，**1–64 个可见 ASCII 字符**（0x21–0x7E，不含空格）；超长或含其它字符是 `invalid_args`。空字符串视同没给。
- sidecar 按 **（来源, 工具名, key）** 记住第一次的结果，**10 分钟**内同一个 key 的重复调用**不再执行**，直接返回第一次的结果，并在结果对象里加 `replayed: true`（结果不是对象时包成 `{"replayed": true, "result": …}`）。
- 第一次的**失败**也算那个 key 的第一次结果（它可能已经改动了东西），重复调用原样返回同一个错误，不再执行。参数校验、权限档这类**没进到工具**的失败不占 key：改正参数后带同一个 key 再调仍会执行。
- 同一个 key 的两个请求**同时**进来也只执行一次：后到的等前一个跑完，拿同一个结果。
- **一个 key 只配一组参数**：第一次调用时 sidecar 记住参数的指纹（规范化 JSON 的 SHA-256，只存哈希，不存歌单名、搜索词这些原文）。10 分钟内同一个 key 换了参数再来，**不执行、也不重放**，返回 `idempotency_conflict`，提示「换一个新的 key，或者用与上次完全相同的参数重试」；第一次的结果不受影响，参数一致的重试仍然拿得到。指纹对**对象键的顺序不敏感**（`{"a":1,"b":2}` 与 `{"b":2,"a":1}` 是同一组参数），对**数组顺序敏感**（`song_refs` 换个顺序算另一组参数）；`1` 与 `1.0`、`"a":1` 与 `"a":1.0` 这类数值写法算同一个数。这条防的是外部调用方把上一次的 key 复制到新调用上——没有它，第二次会被静默吞掉，用户以为建了两个歌单其实只有一个。
- 并发时窗口命令按（key, op, 参数）去重，不会给窗口发两条命令。
- 表只在内存里，上限 1024 个 key，过期的在每次带 key 的调用时清掉；sidecar 重启后视为没执行过。
- **不带 key 时行为与以前完全一样**（不记、不查、不重放）。

应用内对话也用这套，但 key 一律由运行时给：`conv-<会话 id>-<名字与参数摘要>`——key 本身已经含参数摘要，所以同一个会话里不同参数不可能撞上 `idempotency_conflict`。给模型的工具清单里**没有** `idempotency_key`，模型给的会被覆盖，所以同一回合里两次同参数的调用是同一操作，不会被模型起的 key 串在一起；窗口也不会把超时的那条命令再执行一遍。要「再播一遍」放在下一轮说，那是另一次操作。外部来源（mcp / cli）照常自己带 key，见上。

## 工具

参数后带 `?` 的可省略。列表类结果超过上限时带 `total` 与 `note`。歌曲一律带 `song_ref`（`s_` + 12 位），写类工具只收 `song_ref`。外部来源的写类工具都可带 `idempotency_key`?（见上节；应用内对话的清单里没有这个参数，运行时自己给）。同 key 换参数是 `idempotency_conflict`。

| 工具 | 风险 | 参数 | 返回要点 | 常见错误码 |
|---|---|---|---|---|
| `search_songs` | read | `query`: string，`limit`?: integer（默认 5，最多 30） | 探索性搜索。`songs[]` 分组：`name/artist/album/duration`（空的省略）、`versions[]`（最多 3 个，第一个最推荐，可播放的在前；与组相同或为空的字段省略；`playable` 只在 `false` 时出现）、`versions_total`（只在版本被截断时）；组数超出时 `total`、`note`。界面那份：至少 10 组、每组最多 6 个版本、字段齐全（D1 之前的形状） | `invalid_args` `unsupported`（没有启用的平台）`upstream_failed` |
| `find_songs` | read | `queries`: string[]（1–20 条「歌名 歌手」），`prefer`?：`studio`（默认）/`live`/`any` | 已知歌名时一次找齐。`results[]`：`query`、`song`（最匹配的 1 首）、`alternatives`（最多 2 个），歌曲带 `album`（有则给）；`match`：`exact`（歌名、歌手如所问且版本符合偏好）/ `close`（同一首，写法或版本略有出入）/ `unsure`（歌名对不上，需核对）；`not_found`、`reason`（平台失败时）；`found`、`not_found`，有没找到的时 `note`。界面那份：`results[]` 带 `song_ref` 与整首歌、`alternatives[]{song_ref,song}`、`unsure`、`match`、`failed`，以及 `prefer` | `invalid_args` `too_many`（超过 20 条）`unsupported` `upstream_failed`（全部失败时） |
| `list_platforms` | read | — | `platforms[]`：`id/name/caps` | — |
| `list_toplists` | read | `platform`? | `platform/name/toplists[]`（`id/name/trackCount/updateFrequency`） | `not_found`（未知平台）`unsupported` `upstream_failed` |
| `get_toplist_songs` | read | `id`，`platform`? | `platform/name/songs[]/total`，给模型最多 50 首（界面最多 100 首）。声明了 MCP Apps UI 扩展的会话里同时是卡片：`structuredContent` 另加 `title`（「榜单（平台名）」）、`permissions`、`row_play`、`play_button`、`actions_handle`，`songs` 仍是模型这一份，不重复放 | 同上，`invalid_args` |
| `search_playlists` | read | `query`，`platform`? | `playlists[]`：`id/name/creator/count/platform` | 同上 |
| `get_playlist_songs` | read | `id`，`platform`? | 同 `get_toplist_songs`（UI 会话卡片标题为「歌单（平台名）」） | 同上 |
| `search_albums` | read | `query`，`platform`? | `albums[]`，字段同歌单 | 同上 |
| `get_album_songs` | read | `id`，`platform`? | 同 `get_toplist_songs`（UI 会话卡片标题为「专辑曲目（平台名）」） | 同上 |
| `get_lyrics` | read | `song_ref` | `song_ref/text`（已去时间轴），没有歌词时 `note` | `ref_expired` `upstream_failed` |
| `list_my_playlists` | read | — | `playlists[]`：`id/name/count/createdAt`，另带 `created_by`，`updated_by` 与创建者不同时也带（H1b） | `internal` |
| `get_my_playlist` | read | `playlist_id` | `id/name/sort/songs[]/total`（`sort`：default/added/name/artist/duration；非 default 时歌曲按该方式排序）；给模型最多 50 首（界面最多 100 首）；另带 `created_by` / `updated_by`（谁建的、谁最近改的：会话 id、`user`、`system`、`cli`、`mcp:<客户端>`；是会话时附 `*_title`），歌曲上与歌单创建者不同时带 `added_by`（H1b）。UI 会话卡片用歌单真名作标题，另加 `permissions`、`row_play`、`play_button`、`actions_handle` | `not_found` `internal` |
| `get_recent_plays` | read | `limit`?（默认 20，最多 100） | `plays[]`：`song/playedAt/plays`，给模型最多 50 条（超出时 `total`、`note`） | `internal` |
| `list_downloads` | read | `status`?：queued/running/done/error | `downloads[]`：`id/status/stage/progress/song/format/file`（只有文件名）；失败时 `errorCode` 与中文 `error` | `invalid_args` |
| `create_playlist` | write · 幂等 | `name`，`song_refs`? | 窗口回执：新歌单 `id/name/added`（`name` 为实际名称，重名会自动加「 2」「 3」） | `ref_expired` `ui_offline` `ui_timeout` `rejected` |
| `add_to_playlist` | write · 幂等 | `playlist_id`，`song_refs` | 窗口回执（已有的跳过） | 同上 |
| `remove_from_playlist` | destructive · 幂等 | `playlist_id`，`song_refs` | 窗口回执；窗口有撤销 | 同上 |
| `reorder_playlist` | write · 幂等 | `playlist_id`，`song_refs` | 窗口回执；非默认排序时 `note` 提示切回默认顺序 | 同上 |
| `rename_playlist` | write · 幂等 | `playlist_id`，`name` | 窗口回执：`name` 为实际名称，撞名时自动加编号 | `ui_offline` `ui_timeout` `rejected` |
| `delete_playlist` | destructive · 幂等 | `playlist_id` | 窗口里确认，60 秒不操作视为拒绝；默认歌单不能删 | 同上 |
| `play` | write · 幂等 | `song_refs`，`mode`：now/next/append，`start`?（0 起，`song_refs` 的下标；只在 `now` 时可用，整张清单进队列后从这一首开始播，省略即 0） | 窗口回执；不能播时仍走换源与试用提示。UI 会话里同时是卡片：`structuredContent` 另加 `songs`（这次入队的歌，按 `song_refs` 顺序）、`title`（正在播放 / 已插到下一首 / 已加入播放队列，带首数）、`current`（仅在 now，`start` 或 0）、`permissions`、`row_play`、`actions_handle`，`builtins` 为空数组（刚播过，不再放按钮） | `ref_expired` `ui_offline` … |
| `playback_control` | write · 幂等 | `action`：pause/resume/next/previous | 窗口回执 | `ui_offline` `ui_timeout` |
| `get_now_playing` | read（write 档） | — | `song`、是否在播、进度、`queue` 前 10 首（都带 `song_ref`） | `ui_offline` `ui_timeout` |
| `download_songs` | download | `song_refs`（最多 100） | `results[]`：`song_ref/name/status/id/message`，`status` 为 `queued`/`exists`/`mapping_required`/`error`；超过 10 首先在窗口确认 | `too_many` `rate_limited` `ref_expired` `ui_offline` `rejected` |
| `retry_download` | download | `task_id`（来自 `list_downloads`） | `id` | `not_found` `invalid_state`（只能重试失败或中断的） |
| `present_songs`（只有 mcp / cli） | read | `song_refs`（1–50，重复的只算一次），`title`?，`note`?，`actions`?（最多 4 个建议操作，同 `show_songs`；按调用来源的 `[mcp]` 开关过滤，`allowWrite` 关去掉 `save_playlist`/`add_to_playlist`/`play`/`queue`，`allowDownload` 关去掉 `download`） | **请求没有 UI 能力头 `X-OpenTone-MCP-UI: 1`**（没声明 MCP Apps UI 扩展的客户端如 Claude Code，以及直接打 `/mcp` 不经 stdio 桥的宿主；头由桥按会话加）：经窗口下发 `songs.present`，窗口用与 `show_songs` 同款的清单卡呈现（不读写任何会话；被开关禁掉的按钮不下发，清单照常下发）；窗口回执后返回模型：`shown/message`（「已在 OpenTone 窗口向用户展示「…」N 首」；带建议操作时句尾加「，并展示了 N 个建议操作，用户点击前不会执行」，另有 `suggested_actions`；有按钮被隐去时多 `dropped_actions`（如 `["download"]`），句尾加「，下载按钮已按用户的设置隐去」）。**带 UI 能力头的会话**（声明了 UI 扩展的客户端经桥转发，如 WorkBuddy 5.12.3）：不投窗口，`structuredContent` 是卡片数据（`songs[]` 每首带 `song_ref`、`title`、`note`、过滤后的 `actions[]`、做过一轮去重合并的 `builtins[]`、`play_button`、`row_play`、`actions_handle: "present_songs"`、`permissions{write,download}`），`content` 是回执（「已把清单发给客户端渲染「…」N 首」，**不打包票说卡片已经显示**——服务端只把结果交给了宿主；句尾附一句提示：点按钮才执行、结果会作为新消息回来、用户说没看到就让他**在客户端里把 opentone 这个 MCP 服务重连一次以刷新 MCP Apps 目录**后再试），`_meta` 同时带 `ui.resourceUri` 与 `ui/resourceUri`，卡片在客户端对话里画（见 [wiki agent/mcp-cli.md](wiki/agent/mcp-cli.md)「MCP Apps」）。两条路卡片上的按钮都由用户点击才执行、回调现有工具（`play`/`create_playlist`/`add_to_playlist`/`download_songs`），写入的歌单行记 `mcp:<客户端名>` / `cli`，下载仍受「>10 首先确认」约束；**卡片上点某一行**调 `play`（`mode: now`，整张卡片的 `song_refs` 加 `start` = 被点那首在其中的下标：整张清单进队列、从这一首开始播，与应用里点列表里一首一样），`allowWrite` 关掉时与「播放全部」一起不可用 | `invalid_args` `too_many` `ref_expired` `not_found` `ui_offline` `ui_timeout` `rejected`（`ui_offline`/`ui_timeout`/`rejected` 只在窗口卡那条路） |
| `show_songs`（只有 app） | read | `song_refs`（1–50，重复的只算一次），`title`?，`note`?，`actions`?（最多 4 个建议操作，见下） | 模型：`shown/message`（「已向用户展示「…」8 首」；带建议操作时句尾加「，并展示了 N 个建议操作，用户点击前不会执行」，另有 `suggested_actions`）；界面：`title/note/song_refs/songs[]`（整首歌，重开会话仍能显示）与校验过的 `actions[]`，有具名建议时另有 `builtins[]`（模型没顶掉的卡片自带按钮）与 `actions_handle: "show_songs"` | `invalid_args` `too_many` `ref_expired` `not_found`（`add_to_playlist` 的歌单不存在） |
| `download_songs` | download · 幂等 | `song_refs`（最多 100） | `results[]`：`song_ref/name/status/id/message`，`status` 为 `queued`/`exists`/`mapping_required`/`error`；超过 10 首先在窗口确认 | `too_many` `rate_limited` `ref_expired` `ui_offline` `rejected` |
| `retry_download` | download · 幂等 | `task_id`（来自 `list_downloads`） | `id` | `not_found` `invalid_state`（只能重试失败或中断的） |
| `present_songs`（只有 mcp / cli） | read | `song_refs`（1–50，重复的只算一次），`title`?，`note`?，`actions`?（最多 4 个建议操作，同 `show_songs`；按调用来源的 `[mcp]` 开关过滤，`allowWrite` 关去掉 `save_playlist`/`add_to_playlist`/`play`/`queue`，`allowDownload` 关去掉 `download`） | 经窗口下发 `songs.present`，窗口用与 `show_songs` 同款的清单卡呈现（不读写任何会话；被开关禁掉的按钮不下发，清单照常下发）；窗口回执后返回模型：`shown/message`（「已在 OpenTone 窗口向用户展示「…」N 首」；带建议操作时句尾加「，并展示了 N 个建议操作，用户点击前不会执行」，另有 `suggested_actions`；有按钮被隐去时多 `dropped_actions`（如 `["download"]`），句尾加「，下载按钮已按用户的设置隐去」）。卡片按钮仍由用户点击才执行，点击写入的歌单行记 `mcp:<客户端名>` / `cli`，下载仍受「>10 首先确认」约束 | `invalid_args` `too_many` `ref_expired` `not_found` `ui_offline` `ui_timeout` `rejected` |
| `show_songs`（只有 app） | read | `song_refs`（1–50，重复的只算一次），`title`?，`note`?，`actions`?（最多 4 个建议操作，见下） | 模型：`shown/message`（「已向用户展示「…」8 首」；带建议操作时句尾加「，并展示了 N 个建议操作，用户点击前不会执行」，另有 `suggested_actions`）；界面：`title/note/song_refs/songs[]`（整首歌，重开会话仍能显示）与校验过的 `actions[]` | `invalid_args` `too_many` `ref_expired` `not_found`（`add_to_playlist` 的歌单不存在） |
| `list_sessions`（只有 app） | read | `query`?（空格分隔的词，都要出现在标题或用户/助手说的话里，不分大小写；工具参数与结果不算），`since`?（`2026-12-01` 这样的日期，或最近多少天如 `7`、`7d`），`limit`?（默认 20，最多 50） | `sessions[]`：`id/title/created/updated`（`2006-01-02 15:04` 本地时间）、`preview`（用户的第一句，最长 50 字；与标题相同时省略）、带 `query` 时 `match`（命中处前后各取一小段，如「用户：…跑步用的歌单…」，只在标题命中时为「标题匹配」）；最近更新的在前；没有结果时 `note`。**不含当前会话与已软删的会话** | `invalid_args`（`since` 格式不对）`internal` |
| `read_session`（只有 app） | read | `session_id`，`from`?（起始消息序号 seq，默认 0 = 从头），`limit`?（默认 40，最多 100） | `session_id/title/created/updated/total/from/messages[]`，还有时 `next_from`（下一次的 `from`）。每条 `{seq, role, …}`：`user` 的 `text`（≤600 字）与 `at`；`assistant` 的 `text`（≤800 字）与 `tool_calls[]{name,args}`（参数摘要，`song_refs` 只写个数）、`model`、`failed`、`reason`；`tool` 的 `name`、`ok`、一行 `result`（`summarize()` 的摘要，去掉会过期的 song_ref、保留歌名；摘要不出内容的短结果给原文开头；`show_songs` 给展示的前 10 首歌名；≤360 字）、`approval`（只在被拒绝/超时时）、`cancelled`。**隐藏记录照常返回**并标明：界面动作 `hidden: true, kind: "card_action"` 或 `"undo"`，运行时自己写的收尾提示 `kind: "hint"`，压缩摘要 `role: "compaction", kind: "compaction"`（原消息仍都在）；插话有 `queued: true`。一次返回的文字总量有上限（约 12000 字），超出时提前结束并给 `next_from`。读当前会话允许，带 `note` 说明没必要 | `invalid_args` `not_found`（不存在或已软删）`internal` |
| `list_plugins` | read | — | `plugins[]`：`id/name/version/enabled/running/hosts/caps/settings[]{key,label,type,filled}`，另 `sources[]`（每个音源 `id/name/description?/hosts/caps?/running/error?/settings[]{key,label,type,filled}/stuck?`；`hosts`、`caps` 是顶层并集，单音源插件各项与音源相同，多音源插件顶层 `settings` 为空数组）；加载失败时 `error`；**不含设置项的值** | — |
| `inspect_plugin` | read | `code` 或 `url`（二选一） | 只检查不安装：`id/name/version/kind`（install/upgrade/reinstall/downgrade）`/old_version/caps/hosts/new_hosts/settings[]/size`，另 `sources[]`（每项带自己的 `hosts/new_hosts/caps/settings[]`）、`added_sources[]`、`removed_sources[]`（升级时）、`takeover[]`（会被接管的已装单音源插件，`{id,name}`） | `invalid_args`（不合格时 `message` 是可读原因） |
| `install_plugin` | write · 幂等 | `code` 或 `url`（二选一） | 检查后**一定在窗口里弹安装确认框**（逐个列出音源与它们会访问的网站；审批模式是自动、或对话里已批准都一样），70 秒不操作视为拒绝；成功 `installed{…, kind}` | `invalid_args` `ui_offline` `ui_timeout` `rejected` |
| `set_plugin_enabled` | write · 幂等 | `plugin_id`，`enabled` | `plugin{…}` | `not_found` |
| `uninstall_plugin` | destructive · 幂等 | `plugin_id` | 删文件、清插件存储与设置项（行软删）；`mcp`/`cli` 先在窗口确认，应用内对话里批准过的不再弹 | `not_found` `ui_offline` `rejected` |

**音源插件工具（AI 可以装插件）**：安装与升级一定由用户在窗口里点「安装」，确认框逐个列出插件带的音源与它们会访问的网站；**没有改设置项的工具**，插件需要的 Cookie、token 只能用户在「设置 → 音源」里填，工具结果只说「填了没有」。一个插件提供一个或多个音源，歌曲里的平台 id 是音源 id，不是插件 id；`plugin_id` 参数一律指插件 id。插件本身不会变成工具，装卸插件不改变工具清单。实现见 [wiki platform/plugins.md](wiki/platform/plugins.md)。

两个会话工具（H1f）只读、不改任何数据：它们让助手顺着歌单或歌曲上的 `created_by` / `added_by`（会话 id）读到当时的对话，不另建记忆或变更表。结果算进上下文，受现有压缩规则管理（旧回合里的 `read_session` 结果会被压成「read_session「会话 id」→ N 条消息」一行）。界面上它们的步骤显示为一行回执：「查了往期会话：3 个」「读了《夜跑歌单》第 3–42 条」。

**`tools/list` 的描述按 UI 能力分叉（W2b）**：声明了 UI 扩展的会话拿到的是「卡片画在当前对话里」版的说明（该能力见文末「MCP Apps（W2）」），其余客户端拿到的是原文（卡片投到 OpenTone 窗口）。`present_songs` 两版都带与 `show_songs` 相同的指令（推荐/筛选/列举具体歌曲就调它，正文只写理由、不逐行列歌名，一次回答可以调多次）；卡片目录里提到窗口确认的工具（`download_songs`）在 UI 版里改成「会先请用户确认」——卡片在自己的对话里跑工具，不弹窗口确认。`play` / `create_playlist` / `add_to_playlist` 本来就不提窗口，两版相同。仓库里的 `Description`（命令行的 `opentone-sidecar tools`、`GET /api/tools`）仍是非 UI 版。只改文案，权限与行为不变。

**MCP Apps（W2）**：在 `initialize` 声明了 `capabilities.extensions["io.modelcontextprotocol/ui"]`（mime `text/html;profile=mcp-app`）的会话（stdio 桥解析后给该会话的每个 `/mcp` 请求加 `X-OpenTone-MCP-UI: 1` 头；服务端按请求头分叉，没有头按不支持 UI 处理，直接打 `/mcp` 的宿主拿不到卡片）会多拿三样东西：`tools/list` 里 `present_songs`/`play`/`create_playlist`/`add_to_playlist`/`download_songs` 的 `_meta.ui.resourceUri = "ui://opentone/songs"`；`resources/read` 取该 uri 得到自包含的卡片 HTML（`resources/list` 只有这一条只读 UI 资源，不暴露任何用户数据）；`present_songs` 的上述卡片结果。没声明的客户端拿到的 `tools/list` 与工具结果与以前逐字节相同。卡片回调的仍是现有工具，`tools.Decide`、`[mcp]` 开关、>10 首下载确认与 `mcp:<客户端名>` 记名照旧生效；`allowWrite`/`allowDownload` 关掉时卡片上不出现对应按钮，回执的 `dropped_actions` 照旧列出。

**`show_songs` / `present_songs` 的 `actions`（H1d）**：`[{kind, name?, playlistId?}]`，`kind` 只能是 `save_playlist`（要 `name`）、`add_to_playlist`（要 `playlistId`，必须是现有歌单，先 `list_my_playlists`；界面拿到的多带 `playlistName`）、`play`、`queue`、`download`；未知 `kind`、缺字段、非数组一律 `invalid_args`，超过 4 个 `too_many`，同一个按钮重复的只留一个；**和卡片自带的按钮合成一排、同一个动作只出现一次**（具名的 `save_playlist`/`add_to_playlist` 顶掉卡片自带的「存为歌单」/「加入歌单」，光秃秃的 `play`/`queue` 就是卡片自带的「播放全部」/「加入队列」，不重复画；`download` 卡片本来没有，单列）。它们只是卡片上的按钮：**用户点击前什么都不执行，所以不走审批**；点击后由界面用现有逻辑执行，下载仍受「>10 首先确认」约束。`show_songs`（`app`）的点击（`*_by` 记 `user`）通过 `POST /api/agent/sessions/{id}/notes` 告诉对话（见 FLOWS 第 12 节「界面动作」）；`present_songs` 的记名不同：卡片按钮写入的行记 `by`（`mcp:<客户端名>` / `cli`），不写也不读任何会话，因此没有 note（理由见 wiki records-traceability.md）。权限上：`show_songs` 不看 `[mcp]` 开关；`present_songs` 的建议按钮按调用来源的开关过滤（`allowWrite` 管 `save_playlist`/`add_to_playlist`/`play`/`queue`，`allowDownload` 管 `download`），清单照常下发，回执的 `dropped_actions` 与 `message` 说明被隐去的按钮。点击后的下载确认两边一致。

## 错误码

所有入口给的都是同一个 `code`（`sidecar/internal/tools/errors.go`，一经发布不改名）：`POST /api/tools/call` 放在 `error.code`，MCP 的 `tools/call` 放在 `_meta["opentone.io/error"].error.code`，两者字段同形（`code`、`message`、`hint`，`invalid_args` 时还有 `fix`）。

| code | 什么时候 | 示例（MCP 显示「message，hint」） |
|---|---|---|
| `invalid_args` | 缺参数、类型不对、不在枚举里、来源不认识、`idempotency_key` 超长或含非可见 ASCII | 「缺少参数 query，按工具说明补上再调用」「mode 只能是 now、next 或 append」「idempotency_key 太长（65 个字符，上限 64）」 |
| `unknown_tool` | 没有这个工具（MCP 里是 JSON-RPC -32602） | 「没有这个工具：xxx，先列出可用工具」 |
| `permission_off` | 设置里的开关不允许这个来源 | 「已在设置里关闭歌单与播放权限」 |
| `source_denied` | HTTP：带 Origin 的请求不是 `app`，或外部 agent 凭证声明 `app`（403） | 「浏览器里只能以 app 身份调用工具」「外部 agent 凭证不能以 app 身份调用工具」 |
| `ref_expired` | `song_ref` 不认识或已清理 | 「song_ref 已失效，请重新搜索」 |
| `ui_offline` | 没有打开的 OpenTone 窗口 | 「OpenTone 窗口未就绪，请打开 OpenTone 后重试」 |
| `ui_timeout` | 指令已发给窗口，但没在时限内回执（或等待中被取消）：**操作可能已经执行**（D-39） | 「OpenTone 没有响应，操作可能已经执行；请先查询结果（例如 get_my_playlist），不要直接重做」 |
| `rejected` | 窗口或用户拒绝，文案来自窗口 | 「用户没有确认下载」 |
| `mapping_required` | 下载行状态：要先在待映射确认版本 | 「需要先在 OpenTone 的『待映射』里确认版本」 |
| `not_found` | 歌单、下载任务、平台不存在 | 「没有这个歌单」 |
| `unsupported` | 平台不支持该能力 / 没有启用的平台 | 「平台 某音源 不支持榜单」 |
| `upstream_failed` | 平台失败或超时 | 「获取歌词失败，平台暂时无法访问，请稍后重试」 |
| `rate_limited` | 每分钟下载名额用完 | 「下载太频繁，请稍后再试」 |
| `too_many` | 一次超过 100 首 | 「一次最多下载 100 首」 |
| `invalid_state` | 状态不允许（重试正在下载的） | 「只能重试失败或中断的下载」 |
| `idempotency_conflict` | 同一个 `idempotency_key` 10 分钟内配了**不同的参数**：不是重试，这次没有执行，也没有重放（D-50） | 「这个 idempotency_key 上一次调用 create_playlist 时用的参数不同，这次没有执行，同一个 key 只用于重试同一次操作。换一个新的 key 重新调用；如果是重试上一次的操作，参数要和上次完全相同」 |
| `internal` | 我们自己的失败（数据库、编码）；原文只进日志 | 「读取歌单失败，请稍后重试」 |

码一经发布不改名。新增码加在 `sidecar/internal/tools/errors.go` 并补这张表。

### `fix`：结构化的改法

参数类错误另带 `fix`，调用方按它改参数重试，不用读中文：

| `fix.action` | 含义 | 用到的字段 |
|---|---|---|
| `missing_param` | 缺必填参数 | `param`；`other` = 疑似写错的那种写法（客户端把 `song_refs` 写成 `song_ids` 时，报的就是「缺少参数 song_refs」+ `fix.param = song_refs`） |
| `wrong_value` | 参数类型或取值不对 | `param`；`values` = 允许的值（枚举、布尔、数组元素类型） |
| `unknown_param` | 参数名不在 schema 里 | `param`；`values` = 可用参数；`other` = 最像的那个 |
| `drop_param` | 两个参数只能给一个 | `param`、`other` |
| `unknown_tool` | 没有这个工具，先重新列工具 | —（`status = "list"`） |

`fix.status` 为空 = 就地改参数重试；`list` = 先重新 `tools/list`；`user` = 只有用户能解开（例如窗口没开、设置里的开关关着）。

`POST /api/tools/call` 的例子：

```json
{"ok": false, "error": {"code": "invalid_args", "message": "缺少参数 song_refs", "hint": "按工具说明补上再调用",
  "fix": {"action": "missing_param", "param": "song_refs"}}}
```

MCP `tools/call` 失败时（`isError: true` + 同一句文本照旧，另加 `_meta`）：

```json
{"isError": true,
 "content": [{"type": "text", "text": "缺少参数 song_refs，按工具说明补上再调用"}],
 "_meta": {"opentone.io/error": {"ok": false, "error": {
   "code": "invalid_args", "message": "缺少参数 song_refs", "hint": "按工具说明补上再调用",
   "fix": {"action": "missing_param", "param": "song_refs"}}}}}
```

应用内 agent 的工具结果另有三个码，只出现在聊天事件流里：`rejected`（用户在对话里拒绝或 5 分钟没确认，文案「用户拒绝了这次操作」）、`cancelled`（回合被取消，工具没执行；若指令已发给窗口还没回执，文案是「用户取消了这次对话；这个操作已发给 OpenTone 窗口，可能已经执行」，D-39）、`truncated`（模型回复因输出上限被截断，这一轮的调用一个都不执行，D-38）、`step_limit`（超出步数上限没执行：一轮超过 12 个调用、本回合用满 8 轮或 60 次调用；`message` 是界面那行灰字用的短理由，如「已用满 8 轮」，`hint` 告诉模型怎么收尾）。只读模式下模型硬调写工具得到 `permission_off`「当前是只读模式，不能执行改动」。

**对话里已确认**：运行时在用户批准某次调用后，以 `tools.Caller{Source: app, Confirmed: true}` 执行。这时 `delete_playlist` 下发给窗口的指令带 `confirmed: true`（窗口跳过确认条），`download_songs` 超过 10 首也不再发 `download.confirm`。`mcp`/`cli` 来源即使带 `Confirmed` 也不跳过。

## 命令行

`opentone-sidecar tools` 列出当前可用工具（名称、风险、一句说明）。`find_songs` 的结果是「要找的 → 歌名 / 歌手 / 专辑 / 时长 / song_ref」一行一条（没找到的写原因，`--json` 里有备选）。`opentone-sidecar tool <名称> key=value` 调用一个工具；`tool <名称> --help` 看参数。`--json` 原样输出 `{ok,result|error}`。`--config` 指向 `config.toml`（运行时文件在同目录）。歌曲和歌单结果是对齐的表格（歌曲含 `song_ref` 列），其它结果是缩进 JSON。没运行或没打开外部 agent 时退出码 3，工具失败 1，用法错误 2。

可执行文件链接成 `opentone` 之后，`opentone tools` 与 `opentone-sidecar tools` 相同（分流看的是子命令，不看文件名）。设置页「命令行」页签有复制用的命令，应用不会替你改文件。

搜索、建歌单、播放：

```bash
opentone-sidecar tool search_songs query=晴天 limit=3
opentone-sidecar tool create_playlist name=晴天 song_refs=s_xxxxxxxxxxxx
opentone-sidecar tool play song_refs=s_xxxxxxxxxxxx mode=now
```

`song_refs` 用上一步表格里的 `song_ref`。建歌单和播放要打开「允许修改歌单与控制播放」，并且 OpenTone 窗口开着。

重试同一次操作带同一个 key（窗口超时、脚本中断之后）：`idempotency_key` 照常写进参数，10 分钟内不会执行第二次，结果里多一个 `replayed: true`。

```bash
opentone-sidecar tool create_playlist name=晴天 song_refs=s_xxxxxxxxxxxx idempotency_key=build-20261216-1
```

## 新增一个工具的步骤

1. **定名与参数**：小写下划线、动词开头；参数名沿用已有概念（`playlist_id`、`song_refs`、`platform`、`limit`）。写类工具只收 `song_ref`，不收歌名。
2. **写执行函数**：放在 `sidecar/internal/api`（需要 `*Server`），签名 `func(ctx context.Context, args map[string]any) (any, error)`。参数已由注册表按 schema 校验过，空白字符串的可选参数视同省略；业务上的检查（空数组、上限、`song_ref` 解析用 `s.songsByRefs`）仍在函数里做。返回的歌曲用 `s.bindSong` 签发 `song_ref`。要知道来源用 `tools.CallerFrom(ctx)`。
3. **出错**只返回 `*tools.ToolError`：`tools.New(code, message, hint)`，或 `errArgs` / `errRefExpired` / `errUpstream` / `errInternal`；能说清怎么改的，挂一个 `fix`（`tools.New(...).WithFix(&tools.Fix{Action: tools.FixWrongValue, Param: "mode", Values: ...})`），`hint` 会由它生成。不要把 `err.Error()` 拼进文案；其它类型的 error 会被注册表换成「操作没有完成，请稍后重试」并只记日志。
4. **注册**：在 `readTools` / `writeTools` / `downloadTools`（`mcp_tools.go`、`mcp_agent.go`、`mcp_download.go`）加一项 `tools.Tool{Name, Description, Schema, Risk, OpenWorld, Gate, Call}`。改动类工具再在 `tool_summary.go` 的 `withSummaries` 里加一句审批卡片用的中文摘要（如「删除歌单『跑步』」），没有就显示工具说明。说明写清「何时用、参数从哪来、返回什么」；schema 用 `objSchema` / `strProp` / `intProp` / `refsProp` 手写，枚举写进 `enum`。`Risk` 决定权限档与 MCP annotations；只有「风险是 read 但要走窗口」这类特例才设 `Gate`。**改动类工具一律设 `Idempotent: true`**：注册表给它的 schema 自动加上 `idempotency_key`，并按（来源, 工具名, key）重放第一次的结果（`internal/tools/idem.go`）；执行函数看不到这个 key。
5. **改窗口执行的**：在 `dispatchToUI` 下发新 op，并在前端 `app/src/stores/agent.ts` 实现与回执。
6. **对话里怎么显示**：`app/src/utils/agentStream.ts` 的 `TOOL_ACTIONS` 加中文动词，`app/src/utils/resultView.ts` 的 `RESULT_VIEWS` 选一种展示（歌曲、歌曲集卡片、回执、下载、歌词…）。不加也不会显示 JSON（退回键值摘要），但 `resultView.test.ts` 会对照 `tools_list_app.golden` 报错提醒。只给应用内用的设 `Sources`；结果里有界面要而模型不需要的（封面、整首歌），返回 `tools.Shown`。
7. **测试**：执行函数的行为测试；`TestMCPProtocol` 与 `TestToolsListVisibility` 里的工具数量；给新工具在 `sidecar/internal/api/mcp_output.go` 的 `outputSchemas` 里写 `outputSchema` 与一个 `Example` 调用（`TestOutputSchemasCoverEveryTool`、`TestOutputSchemasMatchResults` 会对 34 个工具逐个比对真实返回）；`TestMCPToolErrorShape` 里的错误码；`go test ./internal/api -run Contract -update` 只应改 `tools_list_app.golden`。
8. **文档**：本表加一行；行为有变化的写进对应的 wiki 页面。
