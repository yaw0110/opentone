---
title: 播放队列
summary: 播放队列：三种模式、随机轮次、按来源分组（来源组）、追加到组末尾、下一首播放、移除与播放这组、保存与旧数据兼容；agent 的 play 也按这套规则。
code:
  - app/src/utils/queue.ts
  - app/src/utils/queueOrigin.ts
  - app/src/stores/player.ts
  - app/src/components/QueueDrawer.vue
  - app/src/ui/SongList.vue
  - app/src/stores/agent.ts
  - sidecar/internal/api/mcp_agent.go
  - sidecar/internal/api/userdata.go
related: [business/playback-substitute.md, business/library.md, business/discover.md, agent/tools.md, glossary.md]
updated: 2026-12-13
---

# 播放队列

## 是什么 / 用户看到什么

队列是「接下来按什么顺序播哪些歌」。点击一张歌单 / 榜单 / 搜索结果的「播放全部」，队列被替换成这批歌；「追加到播放队列」「下一首播放」则往里添。队列抽屉（`QueueDrawer`）里歌按**来源分组**显示：「夜跑（助手）」「华语新歌榜」「我的歌单」…每组有标题，组内的歌始终连在一起。

三种模式：列表循环、单曲循环、随机。

## 规则

### 模式与顺序（`app/src/utils/queue.ts`）

1. 模式 `loop`（列表循环，默认）、`one`（单曲循环）、`shuffle`（随机）；按钮依次切换。
2. 播放顺序**始终是整个队列从头到尾**；随机在整个队列上洗牌。随机模式维护一份洗好的顺序 `shuffleOrder`，「上一首 / 下一首」沿这份顺序走；**一轮结束回到本轮开头**，不是回到列表第 1 首（D-07）。
3. 切到随机时当前歌放在本轮第一位；切走随机清空洗牌顺序。
4. `loop` 的最后一首的下一首是第一首；`one` 的下一首是当前歌；非循环越界返回 −1。
5. **播不了的歌**：`nextIndexAfterFailure` 与 `nextIndex` 相同但**永不返回同一首**，单曲循环下按列表循环处理，只有一首时停（D-10）。连续 5 首失败停播见 [playback-substitute.md](playback-substitute.md)。

### 来源组（Q1，`QueueOrigin`）

6. 队列里每首歌属于一个**来源组** `{key, kind, title}`。`kind` ∈ `session`（助手会话 / 外部 agent）、`toplist`（榜单）、`playlist`（歌单）、`album`（专辑）、`library`（我的默认歌单）、`recent`（最近播放）、`manual`（其它）。**`key` 决定「是不是同一个来源」**：

   | 来源 | key | 生成 |
   |---|---|---|
   | 助手会话 | `session:<会话id>`（没有会话 id 时 `session:new`） | `app/src/utils/queueOrigin.ts:sessionOrigin` |
   | 外部 agent / 命令行 | `agent:mcp` / `agent:cli`，kind 为 `session` | `app/src/utils/queueOrigin.ts:externalOrigin` |
   | 榜单 | `toplist:<平台>:<榜单id>` | `app/src/utils/queueOrigin.ts:toplistOrigin` |
   | 我的歌单 | `playlist:<歌单id>`（默认歌单 kind 为 `library`） | `app/src/utils/queueOrigin.ts:userPlaylistOrigin` |
   | 平台歌单 | `playlist:<平台>:<id>` | `app/src/utils/queueOrigin.ts:platformPlaylistOrigin` |
   | 专辑 | `album:<平台>:<id>` | `app/src/utils/queueOrigin.ts:albumOrigin` |
   | 最近播放 | `recent` | `app/src/utils/queueOrigin.ts:RECENT_ORIGIN` |
   | 其它 | `manual`（标题「播放队列」） | `app/src/utils/queue.ts:MANUAL_ORIGIN` |

7. **同一来源的歌始终连在一起**（`groupOf` 里同一 key 必须相邻）；组按第一次进队列的先后排。来源由各页面传给 `player.setQueue / queueSongs / enqueueNext / appendToQueue` 的 `origin`，不传归 `manual`。
8. **播放全部 / 点列表里一首歌**：替换整个队列，只剩一个组（带来源）（`app/src/stores/player.ts:setQueue`，`SongList` 里点歌调用它）。**队列抽屉和音乐区「正在播放」里点歌只是跳转**（`jumpTo`），不动分组。
9. **追加**（各页「追加到播放队列」、助手卡片「加入队列」、agent `play` 的 `mode=append`）：队列里已有这个来源的组 → 接到该组**末尾**；没有 → 在队列末尾新建一组（`app/src/utils/queue.ts:appendToGroup`）。同组里已有的同一首（`平台:id`）跳过，别的组里有同一首不受影响。随机模式下新歌加入**本轮末尾**。新歌若落在当前歌之前（那一组排在正在播放的歌前面），下一轮才播到，toast 会写明：「已追加到「夜跑」组的末尾（12 首）。这组排在正在播放的歌之前，下一轮才会播到」（`appendMessage`）；全已存在则提示「…的歌已经都在队列里了」。
10. **下一首播放**（单首与 agent `mode=next`）：插在当前歌之后，**归入当前歌所在的组**，保持组连续（`app/src/utils/queue.ts:insertNext`）；没在播（`currentIndex < 0`）则接在队尾所在组之后；队列为空时新建该来源的组。随机模式下它们就是本轮的下几首（D-08）。
11. **移除**：单首移除后组空了就删组（`pruneGroups`）；移除的是当前歌，则播顶上来的那首。抽屉里组标题上有「播放这组」（`playGroup`，跳到该组第一首）和「移除这组」（`removeGroup`；正在播的歌在组里就接着播顶上来的那首）。「清空」清空队列并停播，保留模式。
12. **助手的来源**：sidecar 下发给窗口的指令里，只有来源为 `app` 且带会话 id 的才有 `session` 字段（`sidecar/internal/api/mcp_agent.go:dispatchToUI`，来自 `tools.Caller.SessionID`，只有运行时设置）；窗口的 `play` 用 `session:<id>`，标题取会话标题（`app/src/stores/agent.ts:agentOrigin`）。MCP / 命令行没有会话，归 `agent:<来源>`。
13. **连续失败计数**只数无人干预的失败；用户任何主动操作（点歌、换队列、上/下一首、播放键、跳转）都清零。

### 保存与恢复

14. 队列与模式存 kv `player`：`{mode, songs, currentIndex, groupOf, groups}`；音量单独存 `player-prefs`，**拖音量不会重写整个队列**（R-17）。改动后 0.4 秒防抖写入（`debouncedSaver`）；`restore` 之前不写，免得盖掉已存的。
15. 启动时读回队列，**不自动开始播放**。
16. **旧数据兼容**（`app/src/utils/queue.ts:restoreQueue`）：没有 `groupOf` / `groups` 的旧数据，或对不上的（长度不符、同一 key 不连续、缺组信息、kind 不认识），一律整体归为一个 `manual`「播放队列」组；歌和当前位置不丢。

## 流程

```mermaid
flowchart TD
  A[页面按钮] --> B{动作}
  B -- 播放全部 / 点一首 --> C["createQueue(songs, start, mode, origin)<br/>替换整个队列，只剩一个来源组"]
  B -- 追加到播放队列 --> D{队列里有这个 key 的组?}
  D -- 有 --> E[接到该组末尾，跳过组内已有的]
  D -- 没有 --> F[队尾新建一组]
  B -- 下一首播放 --> G[插在当前歌之后，并入当前歌的组]
  B -- 队列抽屉里点歌 --> H[jumpTo：只改 currentIndex]
  C --> S[saveQueue 防抖 0.4s → PUT /api/state/player]
  E --> S
  F --> S
  G --> S
```

## 代码地图

| 职责 | 文件 | 关键函数 / 类型 |
|---|---|---|
| 队列的纯函数（模式、洗牌、分组、追加、移除） | `app/src/utils/queue.ts` | `app/src/utils/queue.ts:QueueSnapshot`、`app/src/utils/queue.ts:createQueue`、`app/src/utils/queue.ts:nextIndex`、`app/src/utils/queue.ts:prevIndex`、`app/src/utils/queue.ts:appendToGroup`、`app/src/utils/queue.ts:insertNext`、`app/src/utils/queue.ts:insertAt`、`app/src/utils/queue.ts:removeGroup`、`app/src/utils/queue.ts:groupRanges`、`app/src/utils/queue.ts:restoreQueue` |
| 各来源的 key 与标题 | `app/src/utils/queueOrigin.ts` | `app/src/utils/queueOrigin.ts:sessionOrigin`、`app/src/utils/queueOrigin.ts:externalOrigin`、`app/src/utils/queueOrigin.ts:toplistOrigin`、`app/src/utils/queueOrigin.ts:collectionOrigin` |
| 播放器对队列的操作与持久化 | `app/src/stores/player.ts` | `app/src/stores/player.ts:setQueue`、`app/src/stores/player.ts:playNow`、`app/src/stores/player.ts:enqueueNext`、`app/src/stores/player.ts:queueSongs`、`app/src/stores/player.ts:appendToQueue`、`app/src/stores/player.ts:jumpTo`、`app/src/stores/player.ts:playGroup`、`app/src/stores/player.ts:removeGroupFromQueue`、`app/src/stores/player.ts:restore` |
| 队列抽屉（分组显示、播放这组 / 移除这组） | `app/src/components/QueueDrawer.vue` | 组件本身 |
| 歌曲列表里点歌 / 下一首 / 追加 | `app/src/ui/SongList.vue` | `origin` 属性 |
| agent 的 `play`（now / next / append） | `app/src/stores/agent.ts` | `app/src/stores/agent.ts:agentOrigin`、`app/src/stores/agent.ts:play` |
| 下发窗口命令并带 `session` | `sidecar/internal/api/mcp_agent.go` | `sidecar/internal/api/mcp_agent.go:dispatchToUI` |
| 小状态存取 | `sidecar/internal/api/userdata.go` | `sidecar/internal/api/userdata.go:handleState` |

## 数据

- kv `player`：`mode`（`loop|one|shuffle`）、`songs`、`currentIndex`、`groupOf`（与 `songs` 等长的组 key 数组）、`groups`（`{key,kind,title}` 数组，按队列顺序、无空组）；`volume` 字段只作旧数据兜底。
- kv `player-prefs`：`{volume}`。
- 没有队列表；队列不记 `*_by`（kv 是物理覆盖写，属于小状态）。

## 设计取舍

- 来源分组而不是一个扁平队列：agent 一轮轮追加、用户又手动加歌时，扁平队列会越来越乱；按来源分组后，同一来源再追加是「接到那一组后面」，直观且可整组移除。
- 追加不去别的组里查重：同一首歌出现在两个来源里是合理的，只防同组重复。
- 组连续是**不变量**：`insertMany` 的调用方负责选对插入点；`restoreQueue` 对不满足的存档整体退化成单组，不会修补。
- 队列抽屉点歌不改分组：只是「跳到那里播」。
- 随机轮次到头回到本轮开头（D-07），下一首播放在随机模式下立即成为本轮下一首（D-08）。

## 改动时注意

- 新增往队列加歌的入口：必须传 `origin`（`app/src/utils/queueOrigin.ts` 里加生成函数），key 要稳定（同一来源每次相同），否则追加不会并入原来的组。
- 改 `QueueSnapshot` 字段要同步改 `saver`、`SavedQueue`、`restoreQueue`、`removeRange` 与所有 `insertMany` 的返回值，并跑 `app/src/utils/queue.test.ts`、`app/src/stores/player.test.ts`。
- sidecar 的 `/api/state/player` 只是 kv，没有结构校验；校验与兼容都在前端 `restoreQueue`。
- 外部 agent 的组标题固定「外部 agent」/「命令行」，不要去读客户端名当 key（会拆成多组）。
