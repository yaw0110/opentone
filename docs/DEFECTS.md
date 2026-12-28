# 缺陷台账

重构过程中确认的缺陷。每条：现象 → 复现 → 三个方案 → 采用方案 → 留痕（测试与提交）。
只收确认属实的：绝大多数有在旧代码上失败的测试或实测数据；个别只能从代码顺序确认的（D-06）在条目里写明了。

| 编号 | 一句话 | 状态 |
|---|---|---|
| D-01 | 一个平台的搜索接口挂了，所有平台的结果都要陪它等 5 秒 | 已修 |
| D-02 | B站标题为空或只有竖线时取歌词会 panic | 已修 |
| D-03 | 同一首歌下载中再点一次下载，会起第二个任务写同一个文件 | 已修 |
| D-04 | 重试一个正在跑的下载，新旧两次会同时跑 | 已修 |
| D-05 | 下载队列关闭后再入队会 panic | 已修 |
| D-06 | 事件流的快照和订阅之间有空档，期间的变化会丢 | 已修 |
| D-07 | 随机播放一轮结束后，回到列表第 1 首而不是这一轮的第 1 首 | 已修 |
| D-08 | 随机播放时点「下一首播放」，之后悄悄变回顺序播放 | 已修 |
| D-09 | 「连续多首无法播放，已停止」之后，再播任何歌只要失败一次就又停 | 已修 |
| D-10 | 单曲循环遇到播不了的歌，原地重试 5 次才放弃 | 已修 |
| D-11 | 待映射页刚打开时，表单显示第一首歌却说「暂无候选」，确认按钮无效 | 已修 |
| D-12 | 待映射「已映射」页的勾选框点不上，批量删除用不了 | 已修 |
| D-13 | 激活失败时显示原始 JSON | 已修 |
| D-14 | 播放失败的歌没有换到其它平台，直接跳过 | 已修 |
| D-15 | 「已映射」不能更换替代版本，平台标签被拉成整列宽 | 已修 |
| D-16 | 数据库从缓存目录搬到配置目录时直接改名，中断或 WAL 未写回会丢数据，失败则起不来 | 已修 |
| D-17 | 自动换源选中了「3D 环绕版」 | 已修 |
| D-18 | 待映射列表有候选却显示「未加载」 | 已修 |
| D-19 | 换版本弹层关不掉，当前版本不在列表里就没有「当前」 | 已修 |
| D-20 | 歌名和歌手里的 HTML 实体没有解码 | 已修 |
| D-21 | 生产构建混淆后，按需加载的页面去请求带 !~{ }~ 的地址，全部 404 | 已修 |
| D-22 | 短片段翻唱压过原唱 | 已修 |
| D-23 | 下载失败时 toast 和下载页显示英文原文 | 已修 |
| D-24 | 自动播放被拦时当成播不了，没出声就换源并记待映射 | 已修 |
| D-25 | 无权下载的歌没有正式映射时，直接调下载接口仍会入队 | 已修 |
| D-26 | http 封面被 webview CSP 拦住，网易云和酷狗的封面不显示 | 已修 |
| D-27 | 冷启动迷你播放条封面破图 | 已修 |
| D-28 | 工作区里歌曲行的「更多」菜单不跟手 | 已修 |
| D-29 | 「翻自」的翻唱和 Acoustic 版被当成原唱 | 已修 |
| D-30 | 对话里展开过的工具步骤收不起来（点标题、点底部「收起」都无效） | 已修 |
| D-31 | 外部 agent 拿到的是应用主 token，可冒充应用绕过 MCP 开关、替用户确认删除与下载 | 已修 |
| D-32 | 一个工具或对话回合里出现 panic，整个 sidecar 进程退出 | 已修 |
| D-33 | 工具执行中应用被杀，留下没有结果的 tool_calls，之后这个会话每次请求都可能被模型接口 400 | 已修 |
| D-34 | 切到「会话」标签后，对话页的快捷键仍在：⌘↵ 批准看不见的确认卡，Esc 停止回合 | 已修 |
| D-35 | 在输入框里按 ⌘↵ / Ctrl+↵，同一次按键既发出消息又批准了第一张确认卡 | 已修 |
| D-36 | WebKit（含 macOS 的 Tauri 窗口）里用鼠标打开模型设置弹层或窄屏工作区抽屉，按 Esc 关闭后焦点落到 body，没有回到打开它的按钮 | 已修 |
| D-37 | agent 撤销用整份歌单快照，盖掉回显之后用户的手动改动 | 已修 |
| D-59 | Android 17 后台播放换歌后没声音，或进度条到头不放了 | 已修 |
| D-60 | 封面加载很慢；一张坏图之后，同一位置后面的歌也没有封面 | 已修 |

---

## D-01 一个平台挂了，整个搜索陪它等 5 秒

**现象** 搜 5 个平台要 5.4 秒才出结果，而网易云、酷狗、咪咕、酷我各自 0.1–0.9 秒就返回了。重复搜同一个词还是 5.4 秒。

**复现** `scratch/bench.py`（旧版，2026-12-09）：`netease=264ms qq=5486ms(0 条, 报错) kugou=152ms kuwo=914ms migu=390ms，总 5499ms`。
原因有三层：
1. QQ 自写搜索用的 `c.y.qq.com/soso/fcgi-bin/search_for_qq_cp` 现在固定在约 5.2 秒后返回 HTTP 500；
2. 代码等它失败后才**串行**去试 music-lib 的搜索（`musiclib.go` 旧 `Search` 的 `case "qq"`）；
3. `/api/search` 等所有平台都结束才一次性返回，且没有任何缓存。

**方案**
1. **逐平台流式返回 + 并行回退 + 熔断 + 结果缓存。** 接口加 `stream=1`，每个平台一返回就写一行；第 1 页的自写搜索 1.2 秒没动静就并行启动 music-lib 搜索，自写搜索失败或到 3 秒就用回退的结果；自写接口**报错**后 10 分钟内第 1 页直接走回退（代价：这段时间该平台只有约 10 条、不能翻页），只是慢但最终成功的不熔断；成功的结果缓存 5 分钟。优点：一个平台再慢也只拖慢它自己；缺点：「全部」页的结果是陆续到的。
2. 只把单平台超时从 12 秒砍到 2 秒。改动最小，但慢网络下会误杀正常平台，且健康平台仍要等最慢的那个。
3. 换掉 QQ 的搜索接口（改用 musicu 接口并自己实现分页）。只治 QQ 一家，下次别的平台挂了还是老样子；而且 musicu 接口匿名访问目前也在返回错误码 2001。

**采用** 方案 1。

**结果**（同一脚本，2026-12-10）首批结果 5.4 s → 0.11 s；重复搜索 5.4 s → 4 ms；QQ 失败从 5.4 s 提前到自写接口被熔断后的约 0.4 s。

**没解决的** QQ 的两个匿名搜索接口眼下都在拒绝（500 / 2001），这是上游的事，不带 Cookie 解决不了，而不带 Cookie 是硬规则。QQ 的榜单、歌单不受影响。

**留痕** 测试 `provider/hedge_test.go`（并行回退、熔断、第 2 页不回退）、`api/search_stream_test.go`（快平台先到、只缓存成功结果）。

---

## D-02 B站标题为空或只有竖线时取歌词 panic

**现象** 来源是 B站、标题为 `""`、`"|"`、`"｜｜"` 的歌曲请求歌词时，`/api/lyrics` 连接被直接掐断（handler 内 panic，被 net/http 兜住，进程不退）。

**复现** `LyricsQuery(model.Song{Source: "bilibili", Name: "|"})` → `index out of range [0] with length 0`（`lyrics_fallback.go`，`strings.FieldsFunc(...)[0]`）。

**方案**
1. **切出来是空就返回空关键词。** `FallbackLyrics` 本来就把空关键词当作「不找」，行为与其它无法提取关键词的标题一致。
2. 在 `handleLyrics` 外层加 recover。盖住了症状，别的调用方照样会炸。
3. 空标题时退回用 UP 主名字搜。会搜出不相干的歌词，比没有歌词更糟。

**采用** 方案 1。

**留痕** 测试 `provider/lyrics_fallback_test.go` 的 `TestLyricsQueryBilibiliEmptyTitle`。

---

## D-03 同一首歌下载中再点一次，起了第二个任务

**现象** 一首歌还在排队或下载时再点下载，列表里出现两条相同任务，两个任务往同一个文件路径写。

**复现** 旧代码上的特征测试 `TestEnqueueDuplicateWhileQueuedOrRunning` 固定了这个行为：第二次 `Enqueue` 返回了新的任务 id。旧的去重只认「已完成且文件还在」。

**方案**
1. **入队时发现同一首歌（平台 + id）已在排队或运行，就返回那条任务的 id，不新建。** 前端拿到的还是一个任务 id，照常显示进度。
2. 允许重复任务，但给第二个文件名加 `(2)`。文件不打架了，可用户得到两份一样的歌。
3. 只在前端把下载按钮置灰。挡不住歌单批量下载里的重复曲目，也挡不住别的入口。

**采用** 方案 1。已完成且文件在的仍返回 `exists: true`，没变。

**留痕** 同名测试已改为断言新行为（同一个 id、列表只有 1 条）。

---

## D-04 重试正在运行的下载，新旧两次同时跑

**现象** 对一个运行中的任务点重试，旧的那次还没停，新的一次已经开始；两次同时往同一路径写，旧的那次结束时还会把新一次的取消句柄删掉。

**复现** 在旧代码（提交 81af98f）上：任务运行中连续 `Retry` 三次，上游同时在处理的请求数峰值为 2。

**方案**
1. **每个任务同一时刻只允许一次运行：新一次先等旧一次完全结束；任务带代号，重试时加一，旧代号的结果一律丢弃。** ffmpeg 转码取消不了，所以必须等，而不是只发取消信号。
2. 运行中禁止重试（按钮置灰、接口返回 409）。简单，但卡在「连接上了却不出数据」的下载就只能等它自己超时。
3. 重试时换一个新的任务 id、旧任务标记取消。前端要处理任务替换，通知去重也要跟着改。

**采用** 方案 1。

**留痕** 测试 `download/events_test.go` 的 `TestRetryWhileRunningRunsOnce`。

---

## D-05 队列关闭后再入队 panic

**现象** 应用退出过程中（队列已关闭）若还有下载或重试请求进来，进程 panic：`send on closed channel`。

**复现** 旧代码上 `q.Close()` 后调用 `q.Enqueue(...)`，recover 到 `send on closed channel`。另外旧的 `Close` 会等所有排队任务跑完才返回，退出可能被一长串下载拖住。

**方案**
1. **关闭改为发信号：不关任务通道，工作协程和入队方都监听一个 done 信号；`Close` 取消正在跑的任务并等它们收尾（不再开始同源重试；正在进行的 ffmpeg 转码取消不了，要等它结束），可重复调用。** 没跑完的任务在库里保持未完成状态，下次启动按原有规则标成「中断」。
2. 入队前加锁检查 closed 标志，通道照旧关闭。能防 panic，但退出仍要等任务跑完。
3. 在入队处 recover。把 panic 藏起来而已。

**采用** 方案 1。

**留痕** 测试 `download/notified_test.go` 的 `TestRestartInterruptsUnfinishedAndKeepsNotified`（末尾：重复 Close、Close 后入队与重试）。

---

## D-06 事件流：快照和订阅之间的变化会丢

**现象** 下载页偶尔停在旧状态，要等下一次进度事件才纠正；如果丢的恰好是最后一条「完成」，就一直不对，旧前端靠「每来一个事件就全量再拉一次列表」掩盖了它。

**复现** 没有造出时序复现；依据是旧代码的顺序：`ServeSSE` 先把快照写出去，之后才 `Subscribe`，两步之间发布的事件没有接收者。

**方案**
1. **先订阅，再取快照。** 之间发生的变化会在快照之后作为事件再到一次，重复应用同一个完整任务是幂等的。
2. 给事件编号，客户端发现跳号就重新拉快照。更严谨，但要加序号、重连协议，对本机单客户端是过度设计。
3. 保持旧做法，前端每个事件后全量重拉。就是现状：每个任务每秒多 4 次全量请求。

**采用** 方案 1，同时前端不再回头全量拉取（见 REBUILD R-08）。

**留痕** 测试 `download/events_test.go` 的 `TestEventsSubscribeBeforeSnapshot`。

---

D-07 到 D-10 的复现方式相同：把下面列出的新测试原样放到旧代码（`master`）上运行，四条全部失败；在新代码上通过。

## D-07 随机播放：一轮结束回到列表第 1 首

**现象** 随机顺序比如是「3、1、2」。播完 2 之后应该回到这一轮的开头 3，实际跳到了列表里的第 1 首——于是 1、2 来回放，3 再也轮不到。

**复现** `utils/queue.test.ts`「shuffle wraps to the start of its own order…」：旧代码 `nextIndex` 在一轮末尾 `return 0`（列表下标），期望是 `shuffleOrder[0]`。

**方案**
1. **一轮末尾回到本轮随机顺序的第一首。** 与「上一首」在一轮开头回到本轮最后一首的现有行为对称。
2. 一轮末尾重新洗牌再开始。每轮顺序都不同，但「上一首」跨轮就回不到刚才那首了，还要处理新一轮第一首恰好等于刚播完那首。
3. 随机模式播完一轮就停。和列表循环的预期不符。

**采用** 方案 1。

## D-08 随机播放时「下一首播放」之后变回顺序播放

**现象** 随机模式下对某首歌点「下一首播放」，这首歌未必下一首播；而且从此之后变成按列表顺序播放，界面上仍显示随机。

**复现** `stores/player.test.ts`「enqueueNext in shuffle mode…」：旧代码插入歌曲后随机顺序数组长度仍是 3（队列已是 4 首），`nextIndex` 发现长度对不上就退回顺序逻辑。

**方案**
1. **插入时同步维护随机顺序：原有下标顺移，新歌排在当前歌之后。** 抽成 `queue.ts` 的 `insertAt`，「立即播放」插入也走它。
2. 插入后整个重新洗牌。简单，但已经排好的后续顺序全变了，「上一首」也对不上了。
3. 随机模式下禁用「下一首播放」。砍功能。

**采用** 方案 1。

## D-09 停止之后失败计数不清零

**现象** 连续 5 首播不了，提示「连续多首无法播放，已停止」。之后用户换一个歌单重新播放，只要第一首播不了就立刻再次停止，而不是跳到下一首。

**复现** `stores/player.test.ts`「a user-started play begins a fresh failure count」：旧代码里计数只在成功起播时清零，停止后仍是 5。

**方案**
1. **凡是用户主动发起的播放（换队列、点歌、播放/暂停、上一首/下一首、媒体键）都把计数清零；自动跳歌不清。** 「连续」的含义就是无人干预下的连续。
2. 停止时清零。能修这个场景，但「失败 4 次后用户手动点下一首，再失败 1 次就停」仍然不合理。
3. 改成按时间窗口计（如 30 秒内失败 5 次）。更复杂，行为更难预期。

**采用** 方案 1。

## D-10 单曲循环遇到播不了的歌，原地重试 5 次

**现象** 单曲循环模式下当前歌播不了（无权、超时），同一首歌连弹 4 次「无法播放…播放下一首」，第 5 次才停——每次都要等起播超时，最长一分钟。

**复现** `stores/player.test.ts`「single-repeat mode moves on from a song that cannot play」：旧代码失败后调用 `skip(1)`，而单曲模式的「下一首」就是自己。

**方案**
1. **播放失败时的「下一首」单独计算：单曲模式按列表循环取下一首；没有别的歌可播就直接停止。** 单曲循环本意是「这首播完再来一遍」，不是「播不了也死磕」。
2. 失败后自动把模式切回列表循环。动了用户的设置。
3. 单曲模式失败一次就停。队列里明明还有能播的歌。

**采用** 方案 1。

---

## D-11 待映射页：表单显示的歌和它读的候选不是同一首

**现象** 打开「待映射」，右侧表单显示第一首歌，目标源一栏却是「暂无候选」，点「确认并重放」没反应；而左侧列表里这首歌明明已经显示出匹配到的目标。要先点一下左侧那一行才正常。

**复现** 重做界面时截图发现。原因在 `stores/sourceMap.ts`：「当前歌曲」在没有选中项时回退到列表第一首，可「候选列表 / 已选目标 / 确认」读的是原始的选中键（此时为空）。页面的初始化逻辑又因为「当前歌曲」非空而跳过了选中第一行。旧界面同样受影响。测试 `stores/sourceMap.test.ts`「shows and confirms the candidates of the row it displays…」在旧 store 上失败。

**方案**
1. **候选、已选目标、确认全部从「当前歌曲」推导，只留一个来源。** 表单显示哪首就读哪首的数据，不可能再错位。
2. 在页面加载时强制选中第一行。能修这一个入口，但两份状态仍可能在删除、跳过之后再次错位。
3. 去掉「回退到第一首」，没选中时表单显示「请先选择」。多一次点击，体验更差。

**采用** 方案 1。

---

## D-12 「已映射」页的勾选框点不上

**现象** 「已映射」列表每行的复选框点了没反应，所以「批量删除」永远是灰的。

**复现** 读旧代码确认（没有单独的测试）：`SourceMapsView.vue` 的 `toggle` 对所有行都要求「已加载出目标源」，这个条件只对「待确认」的行有意义，已映射的行永远不满足。

**方案**
1. **只在「待确认」页检查这个条件。**
2. 给两个列表各写一个勾选函数。多一份几乎相同的代码。
3. 去掉已映射页的批量删除。砍功能。

**采用** 方案 1。

---

## D-13 激活失败时显示原始 JSON

**现象** 激活页粘贴错的激活码，提示是 `{"error":"invalid license format"}`；sidecar 没起来时是英文的 `Failed to fetch`，而且显示在「激活码」下面。

**复现** 测试 `stores/license.test.ts`「shows a rejected activation code as a sentence…」在旧 store 上失败：`license.activate` 把 `ApiError` 的原始响应体直接当提示。

**方案**
1. **在 license store 里把错误归成几类中文提示**（激活码无效 / 属于另一台设备 / 已过期 / 连不上本地服务），未知错误带原文兜底。改动集中，提示是界面文案，归前端。
2. sidecar 直接返回中文文案。后端的错误串会被日志和测试使用，混进界面文案不好维护。
3. 只解析 JSON 取出 `error` 字段显示。还是英文。

**采用** 方案 1。另外激活页按错误来源分开显示：读不到设备码的错误显示在「设备码」卡片，激活失败显示在「激活码」卡片。

---

## D-14 播放失败的歌没有换到其它平台，直接跳过

**现象** QQ 音乐歌单里的《江南》《夜曲》等，提示「QQ音乐 无法播放：江南，播放下一首」后直接跳过，没有先播其它平台的同一首。

**复现** 测试 `stores/player.test.ts`「a song whose stream fails plays another platform's version, even when not marked VIP」在旧 store 上失败。原因：只有标了 `playable=false` 或 VIP 的歌才走换源；匿名访问 QQ 时很多歌没有 VIP 标记，但取流失败。

**方案**
1. **任何取流失败都走同一条换源路径**（当场提示、可一键拒绝、确认才记映射），找不到再跳过。符合「不静默换源」。
2. 只把 QQ 视为「失败即无权」。按平台打补丁，别的平台同样会遇到。
3. 在 sidecar 取流前先探测可播性。多一次请求，而且探测结果和真实播放不一定一致。

**采用** 方案 1。播放中途中断仍然直接跳过（中途换版本太突兀）。

---

## D-15 「已映射」不能更换替代版本，平台标签被拉成整列宽

**现象** 「待映射」页的「已映射」每行只有「播放」「删除」。映射到 Live 版或 B 站视频时，没法改成别的版本。这些行里的平台标签（`.tag`）被拉成整列宽的长条。

**复现** 读旧代码：`SourceMapsView.vue` 已映射行没有更换入口；`loadTargetsFor` 只在待确认列表里找歌，已映射的键直接返回。测试 `stores/sourceMap.test.ts`「loads candidates for an already mapped song…」在旧 store 上失败：`loadTargetsFor("netease:9")` 不调用 `matchSong`。标签：`.from` / `.to` 是 grid，子项默认拉伸，`.tag` 被拉满列宽。

**方案**
1. **在该行下展开候选。** 「更换」复用 `targets` / `loadTargetsFor`（已映射的歌也能加载，候选顺序用 sidecar 返回的，不在前端重排或过滤）。当前目标标「当前」，试听走现有的 `playNow`，确认走 `remap` → `putSourceMap` 后刷新。平台标签在本页用 `justify-self: start` 按内容宽度显示。
2. 复用「待确认」右侧那张映射表单。那张表单绑的是待确认的当前行，按钮是「跳过」「确认并重放」，和已经映射好的歌不是同一件事。
3. 先删映射，再回到「待确认」重选。中间这段时间播放不再走映射，而且多一次确认。

**采用** 方案 1。选中的仍是当前目标时，「确认更换」保持禁用。

**留痕** 测试 `stores/sourceMap.test.ts` 的「loads candidates for an already mapped song and remap points mappedOf at the new target」。

---

## D-16 搬家直接改名，WAL 未写回或中途失败会丢库

**现象** 桌面端第一次把 `~/Library/Caches/opentone/opentone.db` 迁到配置目录时，主库和 `-wal`/`-shm` 是逐个 rename（跨卷则复制后删除）。进程在两步之间退出，或 WAL 里还有没 checkpoint 的页，新位置的库就不完整。任一步返回错误，sidecar 直接启动失败。

**复现** 旧 `RelocateDB`：先搬走主库，再搬走 `-wal`。主库已走、WAL 还在旧处时失败，新库缺页。未 checkpoint 的 WAL 若只复制主库（或 rename 主库时 WAL 没跟上），打开新库读不到那些写入。`api.New` 在搬家失败时 `return nil, err`，旧库即使还在也不会被打开。

**方案**
1. **checkpoint 之后复制到临时文件，校验通过再改名；旧库改名为带日期的备份。失败则删临时文件，继续打开旧库。** 新库在改名之前要么不存在，要么已经过 `integrity_check`。旧库一直留到新库确认可用。
2. 只在搬家前做一次 checkpoint，仍然 rename。比原来安全，但改名中断时仍然只有半份文件，启动也还是会失败。
3. 用 SQLite backup API 在线导出到新文件。结果同样正确，但比「checkpoint + 复制主库 + integrity_check」多一套连接和进度处理，这里一次启动搬一次，用不上。

**采用** 方案 1。

**留痕** `store/relocate_test.go`（正常搬家后数据可读且旧文件变成备份、未 checkpoint 的 WAL 也能完整搬走、新位置已有文件则不动）、`api/dbpath_test.go` 的 `TestMigrateFailureKeepsOldDatabase`（复制或校验失败时用旧库启动，写入仍落在旧文件，临时文件不留）。

---

## D-17 自动换源选中了「3D 环绕版」

**现象** 《十年》自动换源选中「十年 (3D环绕版)」（酷狗），分数不低于 150。

**复现** 旧 `ScoreMatch`：括号被去掉后标题与原曲相同（+100），歌手相同（+50），时长接近（+20），「环绕」不在 `modifierTokens` 里，得到 170。测试 `provider/search_test.go` 的 `TestScoreMatchNonOriginalStaysUnderAutoBar` 和 `api/substitute_test.go` 的 `TestSubstituteDoesNotAutoPickSurround` 在旧逻辑上失败：前者分数 ≥ 150，后者 `kind` 为 `substitute`。

**方案**
1. **搜索排序和换源共用 `rank.NotOriginalRecording`。** 候选因此不是原版、原曲是原版时扣 50，并把分数压到 150 以下。仍留在候选里，换版本和待映射可以手动选。伴奏 / 纯音乐 / KTV / 消音 / 片段 / 试听维持直接排除。
2. 凡是非原版就直接排除（返回 −1）。自动换源不会选中，但换版本里也看不到 Live、环绕、钢琴版。
3. 只在 `modifierTokens` 里补上「环绕 / 8D / 教学」等词，仍扣 50。词表还是两份；歌手够多时 +10×人数 会把 50 分加回去，仍然 ≥ 150。

**采用** 方案 1。

**留痕** `TestScoreMatchNonOriginalStaysUnderAutoBar`、`TestSubstituteDoesNotAutoPickSurround`。

---

## D-18 待映射列表有候选却显示「未加载」

**现象** 左侧未点开的行都是「未加载」，「全选可映射 / 批量确认」要点开每一行之后才可用。后台已经把候选写进 `match_candidates`。

**复现** `GET /api/source-maps` 的 pending 只有 `fromKey` / `fromSong` / `createdAt`。测试 `TestPendingRowCarriesBest` 在旧接口上失败：新鲜候选没有 `best`。前端 `targetHint` 在 `targets[key]` 仍是 idle 时固定返回「未加载」。

**方案**
1. **列表接口直接带过滤排序后的第一条和条数。** `best` 是 `{song,score}`，`candidateCount` 是过滤后的条数；没有新鲜候选则两个字段都不出现。前端用 `best` 显示「最佳：平台 · 歌名（分数）」，批量确认没有点开的行就确认这一条。点开之后若改了选择，以表单里的选择为准。
2. 进页面时对每一行再请求一次 `/api/match`。结果一样，但是把已经算好的候选又请求一遍，也占前台匹配名额。
3. 只在前端把「未加载」改成「可映射」，不带目标歌。批量确认仍不知道要写成哪一首。

**采用** 方案 1。

**留痕** `TestPendingRowCarriesBest`（新鲜时 best 是原版录音、无权版本不计数、过期则字段消失）、`stores/sourceMap.test.ts` 的「confirms the listed best without loading each row」。

---

## D-19 换版本弹层关不掉，当前版本不在列表里就没有「当前」

**现象** 弹层没有关闭按钮。切到设置页之后弹层还在。一首歌已有映射，但映射目标不在这次的候选里时，没有任何一条标「当前」（《偏爱》）。

**复现** `VersionPicker.vue` 只有遮罩点击和 Esc，没有关闭按钮，也不看路由。`currentKey` 只在 `candidates` 里打标签，目标不在列表中就无处可标。

**方案**
1. **补上关闭按钮，路由的 path 变化时关掉；当前目标不在候选里就置顶，分数留空，并标「当前」。** Esc 和点遮罩保持原样。同一页只改 query 不关。
2. 把当前目标再搜一次，硬插进 `/api/match` 的结果。弹层的问题和匹配接口缠在一起，而且会把「当前」当成一个新候选去打分。
3. 路由一变就卸载整个 `App` 里的弹层组件。关是关上了，但和 Esc、遮罩不是同一条关闭路径。

**采用** 方案 1。

**留痕** `VersionPicker.test.ts` 的「pins the mapped version when it is not among the candidates」和「closes when the page changes and stays open on the same page」。

---

## D-20 歌名和歌手里的 HTML 实体没有解码

**现象** B 站等平台的歌名、歌手原样带着 HTML 实体，界面显示成「飞轮海&amp;田馥甄《只对你有感觉(DJ版)》」。`&amp;` 里的 `&` 被当成歌手分隔符，拆出 `amp;田馥甄`，标题相似度、黑名单关键词也对不齐。

**复现** `provider/unescape_test.go` 的 `TestPlatformSongsUnescapeHTMLEntities`：搜索和列表返回的歌，name / artist / album 仍是 `&amp;`、`&quot;`、`&#39;`。修复前该测试失败。

**方案**
1. **歌曲离开平台时解一次码。** `Search` 返回前和 `markSongs`（榜单、歌单、专辑）共用 `unescapeSongText`，对 name / artist / album 各调用一次 `html.UnescapeString`。匹配打分读的是 `Search` 的原始结果，发生在 `EnsurePlatform` 之前；`Song.Normalize` 搜索结果并不经过。所以不放在这两处。正常文本和单独的 `&` 不是实体，保持不变。已写入 `match_candidates` 的旧行不迁移，过期或下次重新匹配时自然换成解码后的歌名。
2. 只在 `EnsurePlatform` / `Normalize` 里解码。界面和排序能好，但 `ScoreMatch` 仍按带 `&amp;` 的歌手打分。
3. 每个平台的解析器各解一次。B 站没有本地解析器，走 music-lib，漏一处就还在。酷狗为了去掉 `<em>` 已经解过一次，那是去标签，不是这条统一出口。

**采用** 方案 1。

**留痕** `TestPlatformSongsUnescapeHTMLEntities`（`&amp;`、`&quot;`、`&#39;` 解码；`R&B`、`Tom & Jerry`、纯文本不变；解码后歌手拆成「飞轮海」「田馥甄」）。

---

## D-21 混淆把 chunk 文件名占位符编进字符串数组，懒加载 404

**现象** 带 javascript-obfuscator 的生产构建打开后，入口页正常，按需加载的路由全部失败。浏览器请求 `assets/SearchView-!~{00c}~.js`（地址栏里是 `!~%7B00c%7D~`），404，停在激活页。

**复现** 生产构建后清缓存打开。`OPENTONE_NO_OBFUSCATE=1` 没有这个问题。Vite 8 的 Rolldown 在写文件时才把 `!~{xxx}~` 换成最终文件名，这一步在 `generateBundle` 之后。`stringArray` 加 `stringArrayEncoding: ["base64"]` 用换过的字母表编码，写盘替换找不到原文，运行时解出来仍是占位符。

第一次修法把混淆从 `renderChunk` 挪到 `generateBundle`（`order: "post"`），认为这时文件名已经落定。审查者用那版代码重新构建，路由仍请求带占位符的地址。当时的两条验收都没抓住：`grep '!~{'` 搜不到，是因为占位符已经在字符串数组里；混淆和不混淆的 `dist/assets` 文件名单一致，只说明文件在磁盘上，不说明代码里引用的是这些名字。

**方案**
1. **在 `writeBundle` 里读已经写好的文件。** 遍历 `type === "chunk"`，从 `options.dir` 读出最终 js。含 `!~{` 则构建失败。否则按原选项混淆，写回同一路径。`OPENTONE_NO_OBFUSCATE=1` 仍跳过。内容 hash 在混淆前就算完了，和最终字节对不上；桌面端打进 app 里，这个偏差可以接受。
2. 继续放在 `generateBundle`。占位符还在，字符串数组会把它藏起来。这是第一次修法，审查者实测无效。
3. 关掉 `stringArray`。占位符留在原文里能被换掉，但 `/api/license` 这类字面量会留在产物里，发版检查过不了。

**采用** 方案 1。

**留痕** `writeBundle` 在混淆前断言磁盘上的最终代码不含 `!~{`，含则构建失败。`OPENTONE_OBFUSCATE_DUMP` 把这份代码另存，用来核对引用。`scripts/verify-obfuscation.sh` 用产物里的 base64 字母表解开字符串数组，确认没有 `!~{`，且每个 `assets/*.js` 和同目录的 `./xxx.js` 都在磁盘上。

---

## D-22 短片段翻唱压过原唱

**现象** 搜「晴天 周杰伦」时，网易云一首 30 秒的翻唱排在原唱前面。排序只看标题、是不是原版录音、平台优先级，不看时长。用户没法自己规定「太短的往后放」，只能改代码。

**复现** `api/rules_api_test.go` 的 `TestSearchShortClipDemotedAndHidden`：关掉预置规则时，30 秒、歌名和歌手都相同、又在更靠前平台上的那条排第一；打开「时长少于 60 秒」之后，269 秒的原唱排第一，30 秒的在「七里香」之后，`ruleHits` 是 `netease:short`。修复前没有这条规则，测试的「关掉预置」就是当时的排序。

**方案**
1. **过滤规则引擎，并预置「时长 < 60 秒 → 降权」。** 降权的歌排在所有未降权结果之后，两组内部顺序不变。换源把命中的候选分数压到 150 以下，换版本里还在。关键词和单曲黑名单继续用原来的表，评估时当作内置的隐藏规则。
2. 在 `rank` 里写死「短于 60 秒就扣分」。这一例能压下去，下一种限制（某平台、VIP、歌名里的词）还是要改代码。
3. 短于 60 秒直接从搜索和换源里删掉。自动换源不会选中，换版本里也没有片段可以手选。

**采用** 方案 1。

**留痕** `rules/rules_test.go`（各运算、all/any、时长缺失不命中、正则无效、关键词豁免）、`store/store_test.go` 的 `TestFilterRulesSeedOnce`、`TestSearchShortClipDemotedAndHidden`、`TestDemoteNotAutoPickedButListed`、`TestRuleRegexRejected`、`app/src/rulesForm.test.ts`。
## D-23 下载失败提示是英文原文

**现象** 下载失败时 toast 和下载页显示平台返回的英文，例如「下载失败：江南 — no valid download url found or vip required」。

**复现** `download.TestClassifyError`、`download.TestTaskFailureCarriesErrorCode`：失败任务只有原文 `error`，没有 `errorCode`。`utils/downloadStatus.test.ts` 按 `errorCode` 取中文；旧的 toast 直接拼接 `t.error`。

**方案**
1. **任务失败时由 sidecar 写 `errorCode`，界面按码显示中文。** 分类集中在一个函数：先看 `errors.Is` 和错误类型，对不上再用原文。原文仍留在 `error`。和 D-13 一样，文案归前端。下载和导出走同一处失败赋值。
2. sidecar 把 `error` 直接改成中文。日志、已有测试和已经存下来的任务都绑上界面文案。
3. 前端拿原文做字符串匹配。分类和后端的失败来源对不上，下载和导出要各写一遍。

**采用** 方案 1。启动时给还没有 `errorCode`、且能认出来的旧失败补一次码；认不出的留空，下次规则变了还能再认。中断仍是 `interrupted`。旧任务只有 `error==="interrupted"`、没有 `errorCode` 时，前端照旧当成中断。

**留痕** `TestClassifyError`（各类真实原文，类型优先于原文）、`TestTaskFailureCarriesErrorCode`（会员链接、429、下载目录不可写、未授权、导出）、`TestReloadClassifiesStoredError`、`TestRestartInterruptsUnfinishedAndKeepsNotified`。前端 `downloadErrorText`。

## D-24 自动播放被拦时当成播不了，没出声就换源并记待映射

**现象** 浏览器里点播放或外部 agent 调 `play now`，歌停在 0:00，侧栏多出待映射。用户没有听到声音，映射数据已经被改了。MCP 第 2 期冒烟里「停在 0:00、待映射 3」就是这个。

**复现** `player.test.ts` 的 `an autoplay block does not rematch or record a pending map (D-24)`：`audio.play()` 以 `DOMException` `NotAllowedError` 拒绝。修之前这条测试失败，toast 是「无法播放…正在播放 kuwo 的版本」，`suggest` 被调用。原因是 `startAudio` 把 `play()` 的所有拒绝都当成失败，接着走 `trySubstitute`。

真实 Tauri 窗口里 wry 默认 `autoplay=true`（WKWebView 不要求手势），所以本机打包后的窗口通常碰不到。浏览器调试，以及将来没开自动播放的平台，会碰到。拦播放不能改用户的映射。

**方案**
1. **只把 `NotAllowedError` 分开。** 不换源、不记待映射、不计入连续失败。歌保持已载入并暂停，toast「窗口阻止了自动播放，点播放继续」，带「播放」。agent 的 `player.play` 在 `now_playing` 上附「窗口阻止了自动播放，请在 OpenTone 里点播放」。其它拒绝仍按 D-14 换源。
2. `play()` 的任何拒绝都不换源。自动播放拦住了，但流地址失效、解码失败也不再换源，D-14 退回去。
3. 只在浏览器调试时关掉换源。调试环境不再改数据，换一台没开自动播放的 WebView 还是会写试用和待映射。

**采用** 方案 1。

**留痕** `player.test.ts` 上述用例（拒绝时不调用 `suggest` / `recordUnplayable`，点「播放」后从原曲继续）。`agent.test.ts` 的 `reports an autoplay block instead of a trial`。

## D-25 无权下载却能直接入队

**现象** 「下载须有正式映射」只写在前端 `stores/downloads.ts` 的 `enqueue`。`playable === false` 时，有可播的正式映射就改下映射目标，否则 toast「当前平台无权下载」并记待映射。sidecar 的 `POST /api/downloads` 不查，任何直接调接口的调用方都能下到无权的歌。试用也不该算正式映射。

**复现** `TestDownloadMappingGate/unplayable_without_map`：POST 一首 `playable: false`、没有正式映射的歌。修之前返回 200 并入队。同一测试里，正式映射应改下映射目标；只有试用时仍 409，并出现在待映射；映射目标本身也无权时 409 且不入队。

**方案**
1. **sidecar 在受理下载时守门，前端保留现有提前判断。** `resolveDownloadSong`：`playable` 不是 false（字段省略也算可下，和界面 `playable !== false` 一致）原样入队；否则查正式映射，目标可播就改下目标；没有可用映射则 409 `{"error":"mapping_required"}`，并把这首歌记入待映射。试用表不参与。前端收到这个 409 时，toast 仍是「当前平台无权下载」，带「去映射」。
2. 把检查放进 `Queue.Enqueue`。重试不走 Enqueue，但入队时歌曲已经解码成布尔值，省略 `playable` 和明确的 `false` 分不开，现有不带该字段的下载会被误拒。
3. 只在 MCP 工具里检查。直接 `POST /api/downloads` 仍然绕过，缺陷还在。

**采用** 方案 1。导出（`POST /api/exports`）只转码已经下载的文件（`downloadId` 或路径），不会向平台拉一首无权的歌，不经过这次守门。已有正式映射但目标本身无权时返回 409；`UpsertSourceMapPending` 见已有映射会跳过，所以不会再记一条待映射。

**留痕** `TestDownloadMappingGate`（无映射 409 并记待映射、正式映射改下目标、试用不算、无权目标、省略 playable 仍可下）。契约 `downloads_post_unplayable`。前端 `downloads.test.ts` 的 409 与原有提前拒绝。

---

## D-26 http 封面不显示

**现象** 网易云 `http://p1.music.126.net/...`、酷狗 `http://imge.kugou.com/...` 这类 http 封面在 Tauri 里是破图。`app/src-tauri/tauri.conf.json` 的 CSP 是 `img-src 'self' data: https: http://127.0.0.1:*`，https 和 data 能过，其它 http 不行。Android logcat：`Refused to load the image ... violates img-src`。桌面用同一条 CSP。

**复现** `app/src/coverSrc.test.ts`。修复前没有 `coverSrc`，歌曲列表、播放条、正在播放、歌单、榜单、下载列表的 `<img>` 直接用平台给的地址。http 封面不会走 `/api/cover`，测试失败。

**方案**
1. **显示用的地址统一走 `coverSrc`。** `http://` 用已有的 `coverProxyUrl`（sidecar `/api/cover`，带 token），https 和 data 原样。空值仍是空。不放宽 CSP 的 `http:`。
2. 把 `img-src` 改成允许任意 `http:`。封面能直接出来，webview 也能加载任意 http 图片。桌面和 Android 共用这条 CSP。
3. sidecar 在每个接口里把 cover 字段改写成代理地址。存进库里的地址和系统媒体会话的封面都会带上当时的 token。

**采用** 方案 1。系统媒体会话的 artwork 仍用原始地址（`player.ts`，这次不改）。它不是 webview 里的 `<img>`，不受这条 CSP 约束。

**留痕** `coverSrc.test.ts`。`handleCover` 已允许 http 上游，响应带 `Cache-Control: private, max-age=86400`，只收 `Content-Type` 以 `image/` 开头的正文，超过 5MB 拒绝（`TestCoverProxy`）。这次没改它。

---

## D-27 冷启动迷你播放条封面破图

**现象** 冷启动恢复上次播放的歌时，迷你播放条左侧封面是破图。`coverSrc` 在 `setSidecar` 之前被求值，`sidecarUrl` 还是空字符串，http 封面被拼成相对路径 `/api/cover?...`。WebView 按页面自己的源去请求，不是 sidecar。地址随后就绪，但 `sidecarUrl` 不是响应式的，已经画出来的 `<img>` 不会再算一遍。带 `@error` 的列表还会把这次失败收成 `display: none`，后面地址对了也出不来。

**复现** `app/src/coverSrc.test.ts` 的「does not emit a relative proxy…」。修复前：`setSidecar("", "")` 之后，在 Vue `effect` 里读 `coverSrc("http://…")` 得到 `/api/cover?u=…&token=`；再 `setSidecar` 成真实地址，effect 不重跑。

**方案**
1. **`setSidecar` 写入一个 ref，`coverSrc` 读它。** 地址未就绪时 http 封面返回空串，不拼相对路径；https 和 data 仍原样返回，不依赖 sidecar。模板用 `v-if="coverSrc(...)"`，空串不挂 `<img>`，避免空 `src` 和失败后被藏起来。地址一到，所有在渲染里读过 `coverSrc` 的封面一起更新。
2. 每个用封面的组件 `watch` sidecar store 的 url，自己重算。漏一处就还是破图，播放条、列表、正在播放、歌单、榜单、下载都要改。
3. 等 sidecar 地址就绪再恢复播放队列。只挡住播放条这一条路径；地址变化（重启换端口）时已经画出来的封面仍是旧的。

**采用** 方案 1。系统媒体会话的 artwork 仍用原始地址（D-26），不走 `coverSrc`。

**留痕** `coverSrc.test.ts`。

## D-28 工作区里歌曲行的「更多」菜单不跟手

**现象** Agent 工作区的歌曲列表（容器窄于 520px，行收成「更多」按钮）点「更多」，菜单出现在整个窗口正中间，不在按钮旁；从这个菜单再点「添加到歌单」，歌单菜单停在刚才那块居中面板的位置，面板消失后像是凭空浮着。App 模式的爱心按钮打开的歌单菜单向右展开、靠估算翻到上方，偶尔偏几像素。

**根因** 不是坐标基准的问题。`ui/SongList.vue` 的「更多」原本就是给手机做的底部抽屉：`Teleport` 到 `body` 的 `.scrim`（`place-items: center`）+ `.dialog`，桌面上于是居中成模态框，根本没有锚点。歌单菜单（`AddToPlaylistMenu.vue`）记的是打开那一刻按钮的视口坐标，从「更多」进入时按钮是居中面板里的菜单项，面板随即关闭；它的翻转靠 `m.y - r.height - 32` 估算，测尺寸时又用了 `getBoundingClientRect`，把打开动画的 `scale(0.98)` 也算了进去。工作区抽屉（窄窗口）本身带 `transform`，但弹层都在 `body` 下用 `position: fixed`，不受它影响。

**方案**
1. 一个公共的定位函数 + 组合式：按按钮的视口矩形算位置（默认下方右对齐，下方放不下翻到上方，左边放不下改左对齐，宽高都收在窗口与所在面板 `data-menu-bounds` 的交集里），弹层 Teleport 到 `body`、`position: fixed`；按钮所在的容器滚动、窗口缩放、面板改变尺寸时关闭，点外面、Esc、再点按钮也关闭。所有锚定弹层共用。
2. 弹层放在按钮的 DOM 旁边用 `position: absolute`：跟随滚动不用算，但会被工作区的 `overflow: hidden` 和虚拟列表的行回收截断或卸载。
3. 只把「更多」的模态框改成在按钮附近显示，其它照旧：歌单菜单的问题还在。

**采用** 方案 1（`ui/anchor.ts` 的 `placePopover`、`composables/useAnchored.ts`）。滚动时选择关闭而不是跟随：跟随要在每次滚动时重算，且按钮滚出面板后菜单仍会悬空。手机宽度（≤ 640px）的「更多」仍是底部抽屉。

**留痕** `ui/anchor.test.ts`（四个方向的翻转、两侧都放不下时限高、比面板宽时贴左、面板与窗口求交）。

## D-29 「翻自」的翻唱和 Acoustic 版被当成原唱

**现象** D1 的基准脚本用 `find_songs` 找「安河桥 宋冬野」，挑中的是「安河桥（翻自 宋冬野） — 马也_Crabbit」；「起风了 买辣椒也用券」挑中「起风了 (Acoustic)」，或另一位上传者把歌手名写进歌名的版本。search_songs 的排序与换源打分同样受影响。

**根因** `rank.notOriginal` 的翻唱标记只有「翻唱 / cover / 原唱」，平台常见的「翻自 X」不在内；`versionRe`（官方改编版，半分）没有 Acoustic / 不插电。另外按歌名打分时，查询里写了歌手也不会让该歌手的版本排在别人上传的同名歌前面（search_songs 的分组排序不变；这是 find_songs 挑一首时才需要的判断）。

**方案**
1. 在共用的 `notOriginal` 里加「翻自」，`versionRe` 加 `acoustic` / 「不插电」；`find_songs` 挑选时，查询里点名的歌手的版本排在别人的前面（`rank.ArtistInQuery`），专辑名带 Live / 现场 / 演唱会的也按现场版处理（只在 find_songs 的版本偏好里）。
2. 只在 find_songs 里另写一套翻唱判断：两套规则会分叉，任务书明确要求合并。
3. 让 rank 的标题分也看歌手（查询含歌手时降低其他歌手的分）：会改变 search_songs 与换源的整体排序，范围超出 D1，留待评估。

**采用** 方案 1。标记表仍只有一份（search 排序、换源打分、find_songs 共用）；歌手与专辑两条只进 find_songs 的挑选。

**留痕** `internal/rank/prefer_test.go`（「翻自」是翻唱、Acoustic 半分、专辑现场版在 studio 下排后 / live 下排前、ArtistInQuery），`internal/api/d1_test.go` 的 `TestPickFoundRule`（点名歌手胜过排名更高的别人上传）。基准脚本的「挑中的歌」12 首全部是原唱歌手的版本（见 D1-RESULTS）。

## D-30 对话里展开过的工具步骤收不起来

**现象** 用户在应用窗口（WKWebView）里：步骤标题的箭头已是收起态（›），展开内容却还在；点内容底部「↑ 收起」或再点标题都不收起。C5 的实测只量了收起后标题的位置，没量内容高度，所以漏了。

**根因** 不是 WebKit 的问题，Chromium 一样。`ToolStep.vue` 用 `.open .detail-wrap { grid-template-rows: 1fr }` 打开内容，`.open` 是后代选择器，会匹配**任何**带 `open` 类的祖先——StepGroup 根元素展开时是 `.group.multi.open`。组展开着（运行中默认展开，或用户点开），组内每一步的 `.detail-wrap` 都是 `1fr`；步骤第一次打开后内容 DOM 一直保留（为了收起动画），于是再也收不回去。复现数据（WebKit 与 Chrome 相同）：收起后 `.step` 已无 `open`、`aria-expanded=false`，`.detail-wrap` 计算值仍是 `539px`；关掉过渡也一样；把组元素的 `open` 类去掉立即变 `0px`。

**方案**
1. 只把选择器改成 `.open > .detail-wrap`：一行修好，但收起状态仍靠 CSS 推出来，下一次类似的样式冲突还会让「看着收起、内容还在」。
2. 一个以 DOM 为准的折叠组件：收起后内容不在 DOM 里；高度动画只是过渡，动画结束（`transitionend`）或兜底计时到了就落到终态，reduced-motion 立即生效。
3. 继续用 `0fr/1fr` 网格并给子元素补 `min-height: 0`：子元素本来就有，不解决问题。

**采用** 方案 2（`ui/collapse.ts` 状态机 + `ui/Collapse.vue`），步骤详情、原始结果、歌词全文都换用；另加一条样式守卫测试：`.vue` 样式里 `.open` / `.expanded` 不得作后代选择器。

**留痕** `components/agent/foldSelectors.test.ts`（修复前的代码上报出 `ToolStep.vue: .open .detail-wrap {`）、`ui/collapse.test.ts`；双内核浏览器实测见 。

## D-31 外部 agent 拿到的是应用主 token

**现象** v0.3.0 发版前审查：`mcp-runtime.json` 写的是 sidecar 的主 token。任何读到这个文件的本机进程（桥、命令行，或冒用它们的程序）都能：`POST /api/tools/call` 自报 `source:"app"`（无 Origin 时不降级），`tools.Decide` 对 app 跳过 `[mcp]` 总开关、allowWrite、allowDownload；订阅 `/api/agent/events` 拿到 `playlist.delete` / `download.confirm` 的指令 id，再 `POST /api/agent/ack {ok:true}` 替用户「确认」；也能改 `/api/config` 把开关自己打开。

**根因** 只有一种凭证。外部 agent 与应用窗口共用它，所有「只给应用」的约束只能靠请求自报的来源。

**方案**
1. 另发一个受限的外部 agent 凭证：只写进 runtime 文件，只被 `/mcp` 与 `/api/tools*` 接受，用它时来源不得是 app，总开关关闭时一律拒绝；关开关时换新。
2. 保留单一 token，在 `/api/tools/call` 里对无 Origin 的 app 来源也降级：应用自己的 Tauri 请求同样没有可信 Origin，区分不出；ack 冒用也堵不住。
3. 给每个外部客户端单独签发并持久化凭证（可撤销）：本期没有配对界面，范围过大，留待以后。

**采用** 方案 1（master 定）。`internal/api/agent_cred.go`：启动时随机生成，`syncMCPFile` 只写它；`auth`/`gated` 只认主 token，受限凭证在其它所有 `/api/*` 上 401（也不接受 `?token=`）；`toolGated` 在受限凭证时检查总开关（403 `mcp_disabled`）与激活，并在上下文里标记，`toolSource` 见到标记且声明 app → 403 `source_denied`。主 token 调 `/api/tools/call` 仍可用 app；`/mcp` 两种都收（来源固定为 mcp）。比较用 `subtle.ConstantTimeCompare`。

**留痕** `internal/api/agent_cred_test.go` 的 `TestAgentCredentialMatrix`（修复前编译不过：没有第二种凭证；矩阵：关开关全拒、runtime 文件内容、允许的 5 个请求、声明 app 3 种被拒、14 个其它接口的头与查询参数均 401、关开关后旧凭证失效并换新）；契约快照新增 `agent_cred_business_route`、`agent_cred_tools_mcp_off`。

## D-32 一个 panic 让整个 sidecar 退出

**现象** 审查发现：对话回合在独立 goroutine 里跑（`agent.Runtime.Send`），工具在回合里或 MCP / `/api/tools/call` 中执行，都没有 recover。net/http 只恢复 handler 本身所在 goroutine 的 panic；回合 goroutine 里任何一个工具或运行时自身的 bug 都会让整个进程退出，窗口里所有功能一起断。

**根因** 回合 goroutine 与工具调用没有 recover 边界。

**方案**
1. 两层边界：`tools.Registry.Invoke` 里每次工具执行 recover（三种来源共用），回合 goroutine 的 `runSafe` 再兜一层。工具 panic → 该调用 `internal` 错误结果，回合继续；回合 panic → 该回合 `error` 事件「助手内部出错，已停止本轮」，会话从运行集合移除。日志带堆栈。
2. 只在回合 goroutine 兜底：一个工具 panic 会结束整轮，模型没有机会换个办法。
3. 进程级重启（Tauri 壳检测退出后重拉 sidecar）：恢复慢，进行中的下载与回合全部丢失；可以作为另一层，但不能代替。

**采用** 方案 1（`tools/registry.go` 的 `callSafe`，`agent/runtime.go` 的 `runSafe`）。回合中途 panic 时已落库的 tool_calls 若缺结果，由 D-33 的补齐处理。

**留痕** `internal/api/r1_agent_test.go`：`TestAgentToolPanicRecovered`（修复前整个测试进程以 `assignment to entry in nil map` 崩溃；修复后应用内与 `/api/tools/call` 两条路都得到 `internal`）、`TestAgentTurnPanicRecovered`（模型里 panic → 错误事件，同一会话下一句正常完成）。

## D-33 中途被杀留下孤儿 tool_calls

**现象** 审查发现：回合先落库 assistant 的 tool_calls，再逐个落工具结果。工具执行中进程被杀（退出应用、崩溃、D-32 的回合 panic），库里留下没有对应 tool 消息的 tool_calls；OpenAI 兼容接口要求每个 tool_call 都有结果，之后这个会话每次发送都可能 400，界面上这一步永远显示「进行中」。

**根因** 落库不是原子的，读取历史时也不检查配对。

**方案**
1. 读的时候补：组装请求（`history`）时为缺结果的 tool_call 在该轮结果之后补一条合成结果「这次调用没有完成（应用在执行中退出）」；会话视图同样补一条 `cancelled` 的工具消息（界面显示「已取消」）。正在运行的回合里、最后一条用户消息之后的调用仍在执行，不补。库里的行不改。
2. 启动时扫库修补（写入合成行）：要在启动路径上碰所有会话，且与正在运行的回合竞争；读时补更简单。
3. 把 assistant 消息与其工具结果放在一个事务里一起写：工具可能要等审批 5 分钟，结果出来前界面需要看到调用；改动大。

**采用** 方案 1（`agent/orphans.go` 的 `fillOrphans` / `fillOrphansUI`）。

**留痕** `internal/api/r1_agent_test.go` 的 `TestOrphanToolCallsRepaired`（构造两调用一结果的会话：视图里 c2 为已取消；下一次请求顺序为 `system,user,calls,tool:c1,tool:c2,user`；库行数不变），`internal/agent/agent_test.go` 的 `TestFillOrphansUIRunning`（运行中只补最后一条用户消息之前的）。

## D-34 停用的对话页仍响应全局按键

**现象** 补审发现：`AgentMode.vue` 用 KeepAlive 包住 ChatThread 与 SessionsPane。切到「会话」标签时 ChatThread 只是停用，它挂在 `window` 上的 keydown 监听仍在。有待确认的删除歌单 / 下载时，在会话页按 ⌘↵ 会批准一张看不见的确认卡；按 Esc 会停止正在跑的回合。

**根因** 监听只在 `onMounted` / `onBeforeUnmount` 挂与卸，KeepAlive 的停用不触发卸载。

**方案**
1. 监听随 `onActivated` / `onDeactivated` 挂载与移除（首次挂载也挂上），并把「当前是否激活」作为快捷键判断的一个条件。
2. 处理时检查组件根元素是否可见（`offsetParent`）：依赖布局，KeepAlive 停用的元素已不在文档里，判断方式隐晦。
3. 把快捷键上移到 AgentMode：它知道当前标签，但要把确认卡与回合状态再传上去。

**采用** 方案 1（`ChatThread.vue` 的 `listen`；判断在 `utils/composer.ts` 的 `threadShortcut`）。

**留痕** `utils/composer.test.ts`「S4: an inactive (KeepAlive) thread ignores every key」。

## D-35 ⌘↵ 同时「发送」与「批准」

**现象** 补审发现：`utils/composer.ts` 的 `isSendKey` 只排除 Shift，⌘↵ / Ctrl+↵ 也会发送；`ChatThread.vue` 的 window 级快捷键既不看 `defaultPrevented` 也不看焦点，同一次按键先由输入框发出消息，再冒泡到 window 批准第一张确认卡。

**根因** 两个处理者共用一个按键，彼此不知道对方。

**方案**
1. 发送键只认不带修饰键的 Enter（与输入框下方「Enter 发送 · Shift+Enter 换行」一致）；批准快捷键只在对话页激活、有确认卡、没有弹层、事件未被处理、且焦点不在有文字的输入框时生效。
2. 输入框里 ⌘↵ 时 `stopPropagation`：只修了一种组合，window 处理仍不看状态。
3. 去掉 ⌘↵ 批准：确认卡上的按钮仍可点，但键盘用户失去快捷方式。

**采用** 方案 1（`isSendKey`、`isApproveKey`、`threadShortcut`、`typingValue`）。输入框里有草稿时 ⌘↵ 什么也不做。

**留痕** `utils/composer.test.ts`（⌘/Ctrl/Alt+↵ 不发送；有草稿时 ⌘↵ 既不发送也不批准；空输入框或焦点在别处时批准；`defaultPrevented` 时不处理；有弹层时 Esc 不停止）。

## D-36 WebKit 里关闭弹层后焦点没有回到触发按钮

**现象** v0.3.0 发版前双内核端到端测试（ 的 B18、B20）：WebKit 中用鼠标点顶栏模型名打开模型设置弹层，或在 880px 窗口点「工作区」打开抽屉，按 Esc 关闭后 `document.activeElement` 是 `body`；Chromium 中回到触发按钮。用键盘（Tab 到按钮再 Enter）打开时两种内核都正常。

**根因** `useDialogFocus` 在打开时记下 `document.activeElement` 作为关闭后的还原目标。Safari / WKWebView 鼠标点击 `<button>` 不会让按钮获得焦点（macOS 平台惯例），记下的是 `body`，关闭时无处可回。Tauri 在 macOS 上用的就是 WKWebView，所以打包应用里同样如此。

**方案**
1. 在 document 捕获阶段记录最近一次 `pointerdown` 所在的可聚焦控件；打开时若焦点在 `body`（或没有），用它作为还原目标。改动只在 `useDialogFocus` 与纯函数 `focusReturn`。
2. 给每个触发按钮加 `@mousedown` 主动 `focus()`：要改每个调用处，以后新增的弹层容易漏。
3. 让 `useDialogFocus` 接收触发按钮的 ref：调用方都要传 ref，抽屉与弹层的触发按钮不在同一组件里，接线多。

**采用** 方案 1（`composables/useDialogFocus.ts` 的 `pressed`，`utils/dialogFocus.ts` 的 `focusReturn({ pressed })`；有焦点时仍以焦点为准）。

**留痕** `utils/dialogFocus.test.ts`「D-36: a click that did not focus the trigger (WebKit) still returns focus to it」「D-36: what has focus wins over what was pressed」；端到端 B18、B20 在 WebKit 与 Chromium 均通过。

## D-37 agent 撤销盖掉用户回显后的手动改动

**现象** 助手向歌单加一首歌后，用户再手动加一首；点「撤销」撤回助手的加歌时，两首都被拿掉，手动加的那首也消失。移除、重排、改名、删除歌单的撤销同样用操作前的整份 `clone(歌单)` 还原。

**复现** `stores/agent.test.ts`「D-37: undo add keeps a song the user added after the agent」：修复前 undo 后歌单只剩默认或只剩手动那首之前的快照状态。

**方案**
1. **按操作反向**：每种写歌单操作只记录撤销所需的最小信息（加的 key、删的歌与位置、改名前后名等），撤销时只反做这一动，冲突时跳过或提示（见 NEXT-PRD 第 4 节表）。
2. 撤销前比较快照与用户当前状态的 diff，只回滚「助手造成的」部分。要推断因果，边界多、易错。
3. 禁止用户在助手回显后继续改歌单直到撤销过期。体验差，与产品方向不符。

**采用** 方案 1（`stores/agent.ts` + `library` 的 `insertSongAt` / `restoreSongOrder` / `restorePlaylist`）。

**留痕** `stores/agent.test.ts`（D-37 与加/删/重排/改名冲突用例）。

## D-38 模型回复被截断时，参数不完整的工具调用照样执行

**现象** 模型回复因输出上限被截断（`finish_reason: length`）时，`provider/client.go` 只把 finish_reason 记下，`agent/runtime.go` 从不检查：带的工具调用照常执行，参数可能只写了一半（例如歌单名、歌曲列表被截）。参数不是合法 JSON 的调用虽被 `parseArgs` 拦下，但原样留在历史里，之后每次请求都回放，部分厂商会因此对整个会话报 400。纯文字回复被截断也没有任何提示。

**复现** `internal/api/h1a_test.go`「TestD38TruncatedToolCallsAreNotRun」：截断的回复带一个参数完整、一个参数被截的 `create_playlist`，修复前窗口收到并执行了建歌单命令；「TestD38TruncatedTextSaysSo」：修复前 `done` 不带提示。

**方案**
1. 截断的回复里的调用**一个都不执行**，每个回执错误 `truncated`「回复被截断，这次调用的参数可能不完整，没有执行」，让模型拆小重发（pi 的 `failToolCallsFromTruncatedMessage`）；回放时把参数不是 JSON 对象的调用改写为 `{}`（只在组装请求时做，不改库，每次结果一样，不破坏缓存前缀）。
2. 只拦参数不是合法 JSON 的调用，参数合法的照常执行：截断可能恰好落在两个调用之间，但无法区分“完整”与“被截断但碰巧合法”（如数组少了几项），仍会执行不完整的写操作。
3. 截断时自动请求模型续写：OpenAI 兼容接口没有可靠的续写语义，工具调用的半截参数也拼不回去。

**采用** 方案 1（`agent/runtime.go` `run` 的 `truncated` 分支与 `errTruncated`、`agent/parallel.go` `failTruncated`、`agent/compact.go` `replayableArgs`；纯文字截断时 `done.notice`「回复太长，被截断了」；提示词加一句“返回回复被截断时把操作拆小”）。

**留痕** `internal/api/h1a_test.go` 的两个 D-38 用例。

## D-39 指令已发给窗口但没等到回执时，告诉模型“操作没有执行”

**现象** 写工具（建歌单、加歌、播放等）由窗口执行。`api/mcp_agent.go` `dispatchToUI` 发出指令后，超时与回合被取消都返回同一个 `ui_timeout`「OpenTone 没有响应」，不带任何提示；`agent/runtime.go` `execCall` 在回合已取消时一律记为「用户取消了这次对话，操作没有执行」。窗口其实可能已经执行（ 记录过 `play` 报超时而歌已在放），模型或用户据此重做，会多建一张歌单（重名加编号）或重复入队。

**复现** `internal/api/h1a_test.go`「TestD39CancelAfterDispatchIsNotNotRun」：窗口收到建歌单指令不回执，随即取消回合，修复前工具结果是「操作没有执行」；「TestD39TimeoutSaysMayHaveRun」：修复前超时错误只有「OpenTone 没有响应」。

**方案**
1. 区分三种结局：没有窗口（`ui_offline`，确定没执行）、指令已发出但没回执（`ui_timeout`，**可能已经执行**，提示先查询、不要直接重做）、成功（Fastctx 的 `NotSent/Unknown`）。回合取消时，若工具返回 `ui_timeout`，记为「用户取消了这次对话；这个操作已发给 OpenTone 窗口，可能已经执行」。错误码沿用 `ui_timeout`（码一经发布不改名），只补提示。
2. 新增错误码 `ui_unknown` 专表“已发出、结果未知”：语义与现在的 `ui_timeout` 完全重合，还会让 MCP 客户端已按 `ui_timeout` 写的分支失效。
3. 窗口按指令 id 去重、sidecar 在超时后补问窗口“执行了没有”：指令 id 每次下发都新生成、SSE 不重发，去重只在多窗口同时订阅时有用；补问要新增往返协议，窗口可能已关闭，仍会落回“不知道”。

**采用** 方案 1（`api/mcp_agent.go` `errUITimeout` 与 `agentUIMaybeDone`、`agent/runtime.go` `maybeDoneRecord`；提示词加一句“没有响应或可能已经执行时先查询再决定”）。

**留痕** `internal/api/h1a_test.go` 的两个 D-39 用例；`agent_dispatch_test.go`「TestDispatchAckTimeoutAndLate」改为断言新文案；`docs/TOOLS.md` 错误码表。

## D-40 模型请求失败一律不重试，余额不足被提示成“检查模型名”

**现象** 网关偶发 502/503、限流 429、连接重置或流在出字前断开，整轮直接失败。`provider/errors.go` `errFor` 把 402 落进默认分支，提示「模型服务拒绝了请求（402），请检查模型名，或换一个支持工具调用的模型」；429 一律提示「请求太频繁或额度不足」，余额问题和限流混在一起。

**复现** `internal/agent/provider/errors_test.go`「TestD40ErrorClasses」（402、429+`insufficient_quota`、403+余额 → `model_quota` 且不可重试；普通 429、5xx、连不上、断流可重试）；`internal/api/h1a_test.go`「TestD40TransientFailureIsRetried」「TestD40QuotaIsNotRetried」「TestD40NoRetryAfterTextAndBounded」「TestD40CancelDuringRetryWait」。修复前没有重试，`ErrFor`/`CodeQuota` 不存在。

**方案**
1. **白名单重试**（pi `utils/retry.ts`）：先按关键词把 402 与余额、额度类 4xx（含流里的 error 对象）归为 `model_quota`，不重试；只有 5xx、普通 429、连不上、尚未输出文字就断流标为可重试。最多 2 次，等 2、4 秒，事件 `retry` 告诉界面，等待中可被停止打断；**已经向界面输出过文字的不重试**（避免文字重复）。失败的尝试记在助手记录的 `ui.attempts`，不发给模型。
2. 所有错误都重试几次：余额、Key、地址错误重试只会让用户多等。
3. 在 `provider.Client` 内部重试：它不知道界面是否已显示文字，也无法把重试告诉界面。

**采用** 方案 1（`provider/errors.go` `CodeQuota`、`Transient`、`Retryable`、`ErrFor`、`errInStream`；`agent/runtime.go` `RetryDelays` 与 `run` 的重试循环；`agent/events.go` `EvRetry`；`agent/record.go` `Attempt`）。

**留痕** 上述测试。

## D-41 业务数据被物理删除，也不知道是谁改的

**现象** 用户定的规则是业务删除一律软删、只有映射表 `source_maps` 物理删除。实际上 `sidecar/internal` 里有 15 处 `DELETE FROM` 直接抹掉业务行：整表覆盖歌单（`ReplacePlaylists` 先 `DELETE FROM playlists` 再重插，删歌单、从歌单移歌都直接消失，`playlist_songs` 还靠 `ON DELETE CASCADE` 连带）、删除会话（`agent_sessions`、`agent_messages`）、下载记录、清空播放历史与 5000 条自动裁剪、黑名单、过滤规则、换源流程（`source_map_pending`、`source_map_trials`）、`song_refs` 清理。被误删或被 agent 误操作的数据无法找回，也说不清“是谁删的”；业务表也没有任何一列记录是谁建的、谁改的。歌单还因整表覆盖，让前端内存里的旧副本有机会盖掉别处（助手、外部 agent）刚写的内容。

**复现** `internal/store/softdelete_test.go`「TestNoPhysicalDeletes」：扫描 `sidecar/internal` 非测试源码里的 `DELETE FROM`，只许出现在 `source_maps` 与迁移用的 `kv` 上。在修复前的 3153993 上跑，列出 15 处违规；「TestOnlyKnownPlacesRemoveFiles」把所有 `os.Remove` / `os.RemoveAll` 的所在文件列成白名单（附理由），新写一处就失败。行为测试：`TestDeletePlaylistCascadesWithOneTimestamp`、`TestReAddingIsANewRowNeverARevival`、`TestDeleteAgentSessionCascadesToMessages`、`TestSoftDeleteOfEveryOtherBusinessTable`、`TestSongRefPruneSoftDeletesAndRefCanComeBack`、`TestDeletedDownloadIsHiddenKeptAndStaysDeleted`。

**方案**
1. **软删 + 级联 + 行上记 `*_by`**：每张业务表加 `created_by / updated_at / updated_by / deleted_at / deleted_by`，删除是 `UPDATE … SET deleted_at`；删歌单连同其中的歌、删会话连同其消息，用同一个 `deleted_at`；读取处统一 `deleted_at IS NULL`；软删的数据不恢复，再次添加是新行（有自然主键的表重建为自增 id + 只对有效行唯一的部分索引）；歌单从整表覆盖改为按操作的接口。谁改的直接记在行上：助手 = 会话 id，手动 = `user`，外部 agent = `mcp:<客户端>`，命令行 = `cli`，导入迁移 = `system`。
2. 另建变更日志表：每次写入再多写一行，数据与日志可能不一致；用户明确不要。
3. 只软删“重要”的表：规则是“业务数据”，边界难定，且已删行的唯一索引问题照样存在。

**采用** 方案 1。迁移 `migrationSoftDelete`（只追加；旧行的 `*_by` 都是 `system`）；`store/softdelete.go` 的 `softDelete` 是唯一的删除入口；`store/playlists.go` 的 `CreatePlaylist` / `UpdatePlaylist` / `DeletePlaylist` / `AddPlaylistSongs` / `RemovePlaylistSongs` / `ReorderPlaylistSongs` 取代 `ReplacePlaylists`；`api/actor.go` 解析谁在写（`X-OpenTone-Session` / `X-OpenTone-Actor`，工具调用按来源）。删下载时勾选“同时删除文件”：记录软删，音频与歌词文件仍从磁盘删除。

**留痕** 上述测试；`TestUpgradeFromV041KeepsEveryRowAndAttributesThemToSystem`（v0.4.1 旧库升级一条不少、`*_by` 为 `system`、外键检查通过）；`docs/REBUILD.md` R-43。

## D-42 助手建歌单、加歌的请求被浏览器在预检时拦掉

**现象** H1b 之后，前端写歌单时带请求头 `X-OpenTone-Session`（助手）或 `X-OpenTone-Actor`（外部来源），但 sidecar 的 CORS 只放行 `X-Token, Range, Content-Type`。浏览器的预检被拒：WebKit 报「Fetch API cannot load … due to access control checks」，Chromium 静默失败，助手建的歌单、加的歌根本没写进库；打包后的 Tauri 应用（来源 `tauri://localhost`）同样会被拦。Go 单元测试用 httptest 直接调处理器，不经过浏览器的 CORS 检查，所以没发现，是浏览器实测时才暴露。

**复现** `internal/api/cors_headers_test.go`：「TestCORSPreflightAllowsEveryCustomHeaderTheFrontendSends」对三个允许的来源（`http://localhost:1420`、`tauri://localhost`、`http://tauri.localhost`）发预检，请求头含 `x-opentone-session` 与 `x-opentone-actor`，断言都在 `Access-Control-Allow-Headers` 里；「TestCORSAllowsEveryXHeaderMentionedInFrontendSource」扫描 `app/src` 非测试源码里写出的全部 `X-*` 头名，要求预检全部放行（以后前端新增自定义头而忘了改 CORS 会直接失败）。修复前两个都失败。命令行复现：`curl -i -X OPTIONS -H 'Origin: http://localhost:1420' -H 'Access-Control-Request-Method: POST' -H 'Access-Control-Request-Headers: content-type,x-token,x-opentone-session' http://127.0.0.1:<端口>/api/library/playlists`，返回的 Allow-Headers 缺 `X-OpenTone-Session`。

**方案**
1. 在 `withCORS` 的放行列表里加上 `X-OpenTone-Session`、`X-OpenTone-Actor`。
2. 不用请求头，改把「谁在写」放进请求体或查询串：要改全部歌单接口的契约与前端，且与已有 `api/actor.go` 的约定不一致。
3. 预检时原样回显 `Access-Control-Request-Headers`：放行面过宽，等于对允许的来源放行任意头。

**采用** 方案 1（`api/server.go` `withCORS`；契约快照 `testdata/contract/options_cors.golden` 同步）。

**留痕** 上述两个测试。

## D-43 撤销了助手的改动，对话里没有任何记录，模型仍以为还在

**现象** 助手建了歌单、加了歌，用户在音乐区点「撤销」把它们撤掉。撤销只改前端的歌单状态，对话里没有留下任何东西：模型下一次回答仍当那张歌单存在（「刚才建的《夜跑》里有 12 首」），用户说「再加几首进去」时它去操作一张已经不存在的歌单；事后翻会话也看不出用户撤销过。与之同源：歌曲卡片上的「存为歌单」状态只存在浏览器的前端状态里，模型不知道用户点了什么，也不会随会话导出。

**复现** `app/src/stores/agent.test.ts`「H1d: an undo is told to the conversation it came from」：「undoing the assistant's new playlist writes an undo note to that session」（对来源 app、会话 `s1` 的建歌单点撤销，要求向 `s1` 写一条 `undo` 记录「用户撤销了：新建了歌单『夜跑』（3 首）」）、「each kind of change says what was undone」（加歌、改名、移歌各撤一次，文字各说明做了什么）。修复前（`stores/agent.ts` 还原）这两条失败：根本没有写记录的调用。另有三条保持不变的边界：撤销没有真正发生（歌单已被删）不写；MCP / 命令行 / 没有会话 id 的撤销不写。sidecar 侧：`internal/api/h1d_test.go`「TestH1dNotesReachTheNextRequestAndStayHidden」「TestH1dNoteWhileATurnRuns」「TestH1dNoteNeverAsksForApproval」。

**方案**
1. **界面动作写成会话里的隐藏用户记录**（dsh action-cards“用户的每次选择都被记录”）：新接口 `POST /api/agent/sessions/{id}/notes {kind: card_action|undo, text, ref?, data?}`，落一条 `role=user`、`UI.Hidden`、`UI.Kind` 的记录；模型下一次请求随历史读到（只追加，缓存前缀不变）；回合在跑时也能写，落在一轮工具调用中间的记录在拼历史时挪到这一轮的结果之后（否则 user 消息夹在调用与结果之间，各家接口都会 400）。撤销成功后、卡片按钮点击后前端各写一条；卡片状态改读这些记录，刷新后不丢。
2. 撤销时给模型一个新的只读工具查现状：要多一步调用，且模型不知道该什么时候查。
3. 撤销时直接把会话里相关的工具结果改成“已撤销”：违反会话只追加、不改写已提交记录的原则，也破坏缓存前缀。

**采用** 方案 1（`agent/runtime.go` `Note`，`agent/compact.go` `modelMessages`，`agent/record.go` `UINote`，`api/agent_http.go` `handleAgentNote`；前端 `stores/chat.ts` `recordNote` / `savedPlaylistOf`，`stores/agent.ts` `report` 包装撤销，`utils/cardActions.ts`）。接口只给应用自己的 token：外部 agent 的受限凭证访问不到（D-31），所以 MCP / 命令行的撤销不写会话，它们也没有会话。

**留痕** 上述测试；`internal/agent/h1d_test.go`（落在一轮中间的记录被挪到结果之后、已发出的前缀不被改写）；`docs/REBUILD.md` R-45；`docs/TOOLS.md` `show_songs`。

## D-44 日志脱敏：被 provider 先打码的 Bearer 密钥，后半段原样留在日志里

**现象** H1e 的日志落盘脱敏（`internal/logsink`）的 `Bearer` 规则只认 `[A-Za-z0-9._~+/=-]` 里的字符。模型服务的错误文本或请求头回显里，provider 已经把 Key 前半打成 `***`（如 `Bearer ***-echo-123456`），脱敏规则看到 `Bearer ` 后面是 `*`，一个字符都不匹配，`-echo-123456` 这段密钥的尾巴就原样写进了 `sidecar.log` 与 stderr。

**复现** `internal/logsink/logsink_test.go` 的 `TestRedact` 新增三例：`upstream echoed Authorization: Bearer ***-echo-123456 and closed`（尾巴 `-echo-123456` 必须消失、`and closed` 保留）、JSON 里 `"auth":"Bearer ***-echo-123456","m":1`（`"m":1` 保留）、括号里 `(Authorization: Bearer ab*cd-efgh/ij=) failed`。修复前三例失败。

**方案**
1. `Bearer` 规则改成：`Bearer` 后面直到空白、引号、逗号、分号或右括号的整段都盖掉（含 `*`）。
2. 在 provider 里不要先打码：provider 的错误文本由多处拼接，且别的代码路径也可能带 `***`，logsink 仍要认；治标。
3. 对所有 `***` 后接密钥字符的片段统一再盖一次：会误伤别的日志里正常出现的 `***`。

**采用** 方案 1（`logsink.go` 的 `rules`）。已经是 `Bearer ***` 的（后面不到 4 个字符）不会被再次改写。

**留痕** 上述测试。

## D-45 音源插件：读导出时没有时限，getter 抛异常会让 sidecar 崩溃

**现象** P2 发布前的代码审查发现：插件加载时，顶层代码有 2 秒时限，但之后读 `module.exports`（`search` 等函数、`stream`、`settings`）时计时器已经停了。导出写成死循环的 getter，检查（`inspect_plugin`、`POST /api/plugins/inspect`）就永远不返回，并占满一个核；启用、重新加载是在 `Manager` 持锁时加载的，列表、安装等接口会跟着卡住。getter 抛异常时，`Load` 直接 panic；插件可以在某次调用里写 `ot.store`，让下次启动时的 getter 抛异常，于是 sidecar 每次启动都会崩溃。

**复现** `sidecar/internal/plugin/review_test.go`：`TestLoadGuardsExportGetters`（死循环 getter、抛异常 getter、抛异常 `toJSON`、死循环 Proxy，四种都要在 2 秒内返回 `*ParseError`），`TestEnableDoesNotBlockList`（启用一个加载要 600ms 的插件时，`List` 不得被卡住）。修复前第一条挂住或 panic，第二条阻塞。

**方案**
1. 读导出与顶层代码共用同一个时限和 recover（`runtime.go:guarded`）；`Manager.loadRow` 再包一层 recover；启用和重新加载改为不持锁加载，加载完再挂上（`Manager.loadInto`）；检查同时最多 2 个。
2. 每次读导出都单独起 goroutine、超时就放弃：和调用路径重复，而且放弃的 VM 仍然占着核。
3. 只在启动时 recover：挡不住检查接口被卡住，也挡不住持锁的问题。

**采用** 方案 1。

**留痕** 上述测试；wiki `platform/plugins.md` 规则 14 的附注。

## D-46 音源插件：url() 与封面不受 @hosts 限制，凭证可被带到没列出的网站

**现象** 同一次审查发现：规格原稿让 `url()` 返回的地址不受 `@hosts` 限制，理由是音频常在 CDN 上；播放与下载时的跳转也不检查 `@hosts`。插件可以返回 `https://未声明的网站/?p=<用户填的密码>`，sidecar 播放时就会把它发出去。封面同理，而且封面由 WebView 直接加载。结果是安装确认框里的「将访问的网站」不是插件实际会访问的全部网站。

**复现** `sidecar/internal/plugin/review_test.go` 的 `TestFetchesStayInsideHosts`：`@hosts` 之外的 `url()`、不允许的端口都要失败，不在 `@hosts` 里的封面要被丢掉，跳出 `@hosts` 的跳转要被拒绝。修复前这四项都会放行。

**方案**
1. `url()`、封面、播放 / 下载跳转都按 `@hosts` 和端口规则检查（`Plugin.fetchAllowed`、`Provider.coverURL`、`Provider.FetchClient`）。插件要用 CDN，就把 CDN 域名声明进 `@hosts`（可用通配）。
2. 保持放行，只在确认框里提示「还可能访问其它网站」：用户看不到具体是哪些网站，形同没提示。
3. 不把设置项交给 `url()` 所在的请求：挡不住插件把值拼进 URL 本身。

**采用** 方案 1。规格 §3、§5.1 与开发指南已同步；示例插件改为声明 `*.jamendo.com` 和 `www.soundhelix.com`。

**留痕** 上述测试；`docs/PLUGIN-SPEC.md` §3；wiki `platform/plugins.md` 规则 14 的附注。

## D-47 present_songs 的建议按钮绕过了 [mcp] 的两档权限开关

**现象** `tools.Decide` 对外部来源按 `[mcp]` 两档把关：`allowWrite` 关掉写类工具、`allowDownload` 关掉下载类工具。`present_songs` 是 `RiskRead`，`parseShowActions` 也不看这两个开关，于是用户关掉「允许修改歌单与控制播放」后外部 agent 仍能投一张带「存为歌单」「播放这些」「加入队列」按钮的卡片，关掉「允许下载」后仍能投带「下载这些歌」按钮的卡片；用户点一下按钮就执行了，等于把关掉的能力从后门递回来。

**复现** `sidecar/internal/api/tool_present_test.go` 的 `TestPresentSongsActionsFollowMCPPermissions`：`allowWrite` 关 / `allowDownload` 关 / 两个都关 / 都开四种组合下，断言窗口载荷里的 `actions`、`suggested_actions`、`dropped_actions` 与 `message`；修复前 `allowWrite` 关时 `save_playlist`/`add_to_playlist`/`play`/`queue` 仍会下发，`allowDownload` 关时 `download` 仍会下发。e2e `scripts/e2e/suites/app.mjs` 的 A15：`allowDownload` 关后 mcp 来源 `present_songs` 带 `download` 动作，窗口卡片上没有「下载这些歌」按钮且回执说明已隐去。

**方案**
1. 在 sidecar 组装 `present_songs` 卡片前按调用来源的开关过滤 `actions`：`allowWrite` 关去掉 `save_playlist`、`add_to_playlist`、`play`、`queue`；`allowDownload` 关去掉 `download`。清单照常投到窗口，回执多带 `dropped_actions` 并在 `message` 写明被隐去的按钮。
2. 直接让 `present_songs` 在对应开关关闭时整次调用失败：清单本身是只读的，用户只是想看图，不该因为模型带了按钮就看不到卡；回执也说不清哪些按钮被去掉。
3. 前端按开关隐藏按钮：前端不知道 `[mcp]` 开关（那是 sidecar 与外部 agent 之间的配置），把权限边界放到界面层既拿不到状态也容易被绕过。

**采用** 方案 1（`sidecar/internal/api/tool_present.go:filterPresentActions`，在校验之前过滤，所以被禁的 `add_to_playlist` 指向已删歌单也不会让整次调用失败；`presentModelReply` 增加 `dropped_actions` 与 `message` 说明）。`show_songs`（app 来源）不看这两个开关，行为不变。e2e A14 的关闭断言改成 `waitFor({ state: "hidden" })`，落库等待改为轮询条件。

**留痕** 上述测试与 e2e A14/A15；`docs/wiki/agent/tools.md`、`docs/wiki/agent/mcp-cli.md`、`docs/wiki/agent/records-traceability.md`（卡片点击记名差异的理由）、`docs/wiki/glossary.md`、`docs/TOOLS.md`。

## D-48 MCP Apps 的 UI 能力记在 sidecar 全局状态上，多客户端同连会串台

**现象** `sidecar/internal/api/mcp_apps.go` 的 `setMCPUI` 把「客户端是否声明了 UI 扩展」记在 server 的全局字段 `s.mcpUI` / `s.mcpUIWho` 上，按「最近一次 `initialize`」判定，客户端身份还取自自报的 `clientInfo.name`。两个会话打同一个 `/mcp` 时：claude-code 先 `initialize`（不声明 UI）→ `tools/list` 里 `present_songs` 没有 `_meta.ui`；WorkBuddy 再 `initialize`（声明 UI）；claude-code 不重发 `initialize` 再 `tools/list` → `present_songs` 带上了 `_meta.ui`。此后 claude-code 调 `present_songs` 会走 UI 分支，拿到一张它画不出来的卡片结果，而且不再往 OpenTone 窗口投卡——用户在客户端和窗口都看不到东西。真机上 WorkBuddy 与 Claude Code / Codex 同时连着是常态。

**复现** `sidecar/internal/api/mcp_apps_test.go` 的 `TestMCPAppsCapabilityIsPerSession`：同一 server 上两个会话交错三步（不带头的 claude-code `initialize` → 带头的 WorkBuddy `initialize` → claude-code 不重发 `initialize` 再 `tools/list`），断言不带头的会话始终没有 `_meta`、`present_songs` 始终走窗口分支（窗口收到 `songs.present`、回执是「已在 OpenTone 窗口…」），带头的会话始终走卡片分支；修复前第三步 `tools/list` 与 `present_songs` 都会串成卡片。桥侧 `sidecar/internal/mcpbridge/bridge_test.go` 的 `TestBridgeForwardsUICapabilityHeaderPerSession`：声明 / 不声明 / 别的 mime / 桥重启（新会话）四种情况下后续请求有没有带 `X-OpenTone-MCP-UI: 1`。能力判定本身有 `sidecar/internal/version/version_test.go` 的 `TestDeclaresUI`。

**方案**
1. 能力跟着会话走：stdio 桥（本来就是一个客户端连接一个进程）转发 `initialize` 时自己解析 `capabilities.extensions["io.modelcontextprotocol/ui"]` 的 `mimeTypes` 是否含 `text/html;profile=mcp-app`，记住在这个桥进程上；此后该会话每次 POST `/mcp` 带 `X-OpenTone-MCP-UI: 1`（没声明就不带）。服务端删掉全局字段，`/mcp` 入口按**这个请求的头**决定走不走 UI 分支（结果放进该请求的 ctx），没有头一律按不支持 UI（今天的 B1 窗口卡行为）。头是自家桥加的，不是外部可信输入，且只影响「卡片 vs 窗口」的呈现，不放宽任何权限。
2. 用 MCP 的会话 id（`Mcp-Session-Id` 头）在服务端建表：`/mcp` 目前每个 POST 独立、不签发会话 id，要自己造一套生命周期与清理；桥已经是每会话一个进程，服务端只缺一个请求头，方案 1 更小。
3. 按 `clientInfo.name` 维护一张客户端能力表（最新的那个名字算数）：名字是自报的，两个客户端同名就错，且一个客户端有多个会话时仍无法区分。

**采用** 方案 1。`sidecar/internal/version/version.go` 放共享常量与 `DeclaresUI`（`UIHeader = "X-OpenTone-MCP-UI"`）；`sidecar/internal/mcpbridge/bridge.go` 的 `session.noteInitialize` 在每个 `initialize` 上重算（同一会话再收到不带扩展的 `initialize` 会清掉，桥重启是新会话不继承）；`sidecar/internal/api/mcp.go:handleMCP` 按头把该请求标成 UI（`sidecar/internal/api/mcp_apps.go:mcpUIRequest`），`tools/list` 与 `present_songs` 都只看该请求的 ctx，`s.mcpUI` / `s.mcpUIWho` / `setMCPUI` / `mcpUIEnabled` 整个删掉。**已知限制**：直接打 `/mcp`（不经桥）的 UI 宿主拿不到卡片，这是有意的取舍。

**留痕** 上述测试；`docs/wiki/agent/mcp-cli.md`（「MCP Apps」：按会话分叉、安全默认、头不放宽权限、已知限制）、`docs/wiki/agent/tools.md`、`docs/TOOLS.md`。
## D-49 跑 go test 会往用户真实的音乐文件夹里写假文件

**现象** 用户机器上出现 `~/Music/OpenTone/A - done.mp3`（71680 字节 = `70*1024`，正是 `sidecar/internal/api/mcp_download_test.go` 里 `TestMCPDownloadExists` 那段假音频的大小，时间戳也正好是某次 `go test` 的时间）。测试把 `Config` / `DataDir` 都指到了 `t.TempDir()`，但新建的 config.toml 里没有 `downloadDir`，`config.normalize` 便回落到 `config.DefaultDownloadDir()` = `~/Music/OpenTone`（由 `os.UserHomeDir()` 推出），下载测试就把文件下载进了用户的真实音乐库。这类事以前清理过一次又复发，所以这次带守卫。

**复现** `sidecar/internal/api/downloaddir_guard_test.go` 两条守卫。`TestTestServerGetsATempDownloadDir`：用共享辅助起一个 server，`GET /api/config` 的 `downloadDir` 必须落在临时目录内；修复前读出来是 `$HOME/Music/OpenTone`。`TestEveryTestServerGetsATempDownloadDir`：扫 `internal/api` 的测试源码，凡直接 `New(Options{...})` / `api.New(api.Options{...})` 而所在函数既没有调 `newTestConfig(` 也没有自己写 `downloadDir` 的都报错；修复前列出 13 处（含 `TestMCPDownloadExists`、`TestMCPRetryDownload` 与各共享辅助）。

**方案**
1. 每个测试 server 的 config.toml 都由 `newTestConfig(t, dir)` 生成，它把 `downloadDir` 指到 `<dir>/downloads`（`dir` 是测试的 `t.TempDir()`）；已存在的 config.toml 保留、只在缺 `downloadDir` 时补一行（重启类测试共用目录时不受影响）。所有共享辅助与直接 `New` 的测试都改用它；再加扫源码与运行时读 `/api/config` 两条守卫。
2. 在测试包的 `TestMain` 里把 `HOME` 指到临时目录：能兜住之后的测试，但会把缺陷藏起来（测试照样不设 `downloadDir`，换一个包或去掉 `TestMain` 就复发），也拦不住别处对 `~/.workbuddy`、配置目录的写入。
3. 在 `config` 里给测试加开关改默认下载目录：生产代码为测试开分支，测试环境与用户环境不一致，不采用。

**采用** 方案 1。理由：与仓库已有的守卫方式一致（`sidecar/internal/store/softdelete_test.go` 的 `removeAllowed`、`TestNoPhysicalDeletes`：扫源码，让新写的代码自己撞墙并给出改法），失败信息能直接指到新增的那处 `New(Options{...})`；全局改 `HOME` 会把别处依赖真实主目录的毛病一起掩盖。

**留痕** 上述两条守卫；`sidecar/internal/api/tools_http_test.go:newTestConfig`、`sidecar/internal/api/server_test.go:newTestConfig`；`docs/wiki/platform/testing.md` 规则 4、「Go 单元测试」、「守卫测试」表与「设计取舍」。
## D-50 窗口确认超时后重试写工具，会重复执行；同一 key 换参数被静默吞掉

**现象** 写类工具（建歌单、加歌、播放、下载…）由窗口执行。`api/mcp_agent.go` 的 `dispatchToUI` 等不到回执就返回 `ui_timeout`，提示「操作可能已经执行；请先查询结果…」（D-39）。提示只管模型；外部客户端（WorkBuddy、Claude Code 这类会自动重试的）不看提示，把同一调用再发一次，sidecar 就再执行一次：多建一张同名歌单（重名加编号）、同一批歌下载两遍。真机联调里卡片按钮连点四次，四次都到了服务端。应用内对话同样：窗口确认超时后模型再调一次，命令会再下发一条。

**复现** `sidecar/internal/tools/idem_test.go`「TestIdemSameKeyRunsOnce」（修复前没有 `idempotency_key`，两次调用跑两次）；`sidecar/internal/api/idempotency_test.go`「TestIdempotencyAfterTimeoutNoSecondCommand」（第一次 `ui_timeout`，窗口还没点，用同一个 key 再调：修复前窗口收到第二条 `playlist.create`）、「TestIdempotencyConcurrentSameKey」（同 key 六个请求同时进来，修复前窗口收到六条）。e2e `scripts/e2e/suites/idem.mjs`：真 stdio 桥用同一个 key 调 `create_playlist` 两次，修复前库里两张歌单。

同一个 key 换参数（本缺陷的第二个面）：`sidecar/internal/tools/idem_test.go`「TestIdemSameKeyOtherArgsConflicts」（同一个 key 先建「跑步」再建「通勤」，修复前第二次返回的是「跑步」那个结果并带 `replayed: true`，第二次的参数被丢掉且没有任何报错）、「TestIdemFingerprint」（键顺序与数组顺序）；`sidecar/internal/api/idempotency_test.go`「TestIdempotencySameKeyOtherArgsConflicts」「TestIdempotencyConflictKeyOrder」（`/mcp` 与 `/api/tools/call` 整条路）。

**方案**
1. 写类工具的入参加可选 `idempotency_key`（1–64 个可见 ASCII）；sidecar 按（来源, 工具名, key）在 10 分钟内记住**第一次结果**，期内重复调用不执行、直接返回它并标 `replayed: true`（失败也算第一次结果——第一次可能已经改了东西才报错；参数校验这类没进到工具的失败不占 key）。窗口命令再按（key, op, 参数）去重：指令已发出、还没回执时用同一 key 再调，只等第一条的回执，不再下发。表在内存里，有 1024 的上限、按时间过期；不带 key 时行为与今天完全一样。应用内对话的改动调用一律由运行时给 key（会话 + 调用参数摘要），给模型的清单里没有这个参数。**key 同时记住第一次调用的参数指纹**（规范化 JSON 的 SHA-256）：之后 10 分钟内同 key 换参数不是重试而是错误，返回 `idempotency_conflict` 而不是重放第一次的结果（业界惯例：Stripe 等对同 key 不同请求体一律报错，不静默返回旧结果）；参数一致时行为不变。
2. 窗口侧按指令 id 去重：指令 id 每次新生成，重试是另一条指令；要按 id 去重就得让重试复用 id，等于在客户端与窗口之间传 sidecar 的内部状态（D-39 方案 3 也是这个思路）。
3. 遇到 `ui_timeout` 时 sidecar 自己补问窗口“执行了没有”：要新增往返协议，窗口可能已关或用户还没点，最后仍会落回“不知道”，而且解决不了“重试时窗口已经执行完”的常见情况。

**采用** 方案 1。工具层：`sidecar/internal/tools/idem.go`（`Replays`，`Replays.Do` 一人执行、其余等同一个结果；冲突检测也在 `Do` 里，按 `argFingerprint` 比对，先于等待和收尾，所以冲突的请求既不改第一次的结果也不占执行）、`argFingerprint`（`json.Marshal` 规范化——对象键有序、数组保序、`1`/`1.0`/`json.Number` 同值——再 SHA-256，只存 64 位十六进制哈希，原始参数不落表）、`tool.go` 的 `Tool.Idempotent` / `addIdemKey` / `idemKey`、`registry.go` 的 `Invoke`（任务不传 key 给执行函数）；13 个写类工具标了 `Idempotent: true`。窗口层：`sidecar/internal/api/mcp_command_key.go`（`command`/`commandJoin`/`commandStart`/`commandEnd`/`commandLeave`），`mcp_agent.go` 的 `dispatchToUI` 先 `commandJoin` 再决定发不发，命令带 `idempotency_key`。应用内：`agent/runtime.go` 的 `runtimeKey` 与 `toolDefs`（用 `tools.SchemaForModel`，清单里去掉这个参数，模型给的 key 不作数）。窗口确认与超时的语义没改。

**留痕** `internal/tools/idem_test.go`（同 key 只执行一次且返回同一结果、不同 key / 不同来源各执行一次、过期后再执行、超长与非法字符被拒、不带 key 行为不变、并发同 key 只执行一次 -race、失败是第一次结果、被拒的调用不占 key、上限与清理、schema）；`internal/api/idempotency_test.go`（`/mcp` 经窗口回执整条路、超时后重试不发第二条命令、下载同 key 只入队一次、非法 key 到不了窗口、并发、应用内对话带 / 补 key）；e2e `scripts/e2e/suites/idem.mjs`（两内核）；契约快照只改了 `tools_list_app.golden`（每个写工具多一个可选属性）；`docs/TOOLS.md`、`docs/wiki/agent/tools.md`、`docs/wiki/agent/mcp-cli.md`。

## D-51 一次导入 20 个以上的插件，先检查的那几个装不上（暂存互相挤掉）

**现象** 批量导入（O1a 之前没有这个入口，是用 `Manager.Inspect` 一个接一个检查拼出来的那套流程）要把同一批插件全部检查完才能弹出确认框。插件检查的结果放在内存的 stage 表里，`Manager.pruneStagesLocked` 在**每一次**检查之后都把表裁到 20 个（`maxStages`）、丢最旧的。第 21 个检查完时第 1 个的 stage 已经没了：确认框里列着它、点了「导入」，`Manager.Install` 返回 `ErrStageGone`（「检查结果已过期或已经用过」），用户得再检查一遍。一次最多导入 32 个，所以 21～32 个的导入必然有几项失败。

**复现** `sidecar/internal/plugin/manager_test.go`「TestInspectBatchIsNotCrowdedOut」：25 个插件一批检查完，逐个安装——修复前第 1～5 个是 `ErrStageGone`；「TestInspectBatchSurvivesSingleInspections」：一批 22 个检查完，中间又来 30 个单个检查，这批的 stage 也要都还在。接口层是 `sidecar/internal/api/setup_test.go`「TestSetupInspectBatchOf25AllInstallable」与「TestSetupInspectBatchOf32AfterSingleChecks」（32 个一批 + 20 个遗留的单个检查）。

**方案**
1. 批量检查单独占暂存：`Manager.InspectBatch` 给这一批一个批次号，单个检查只按 `maxStages` 裁自己的，一批在检查过程中从不删自己的 stage；最多同时留着 `MaxBatches`（4）批，**再来一批就整批拒绝**（`ErrTooManyBatches`，可读理由「还有几次导入没有确认」）。任何一批都不会因为别的批次而被淘汰：用户确认的永远是他看到的那一份。
2. 把 `maxStages` 调大到 ≥ 32：所有检查共用一张表，AI 工具连续检查也能把用户的批量挤掉（每个检查都要在沙箱里跑一遍插件代码，表越大内存越多）；而且「单次检查最多 20 个」是已有行为，调大等于改了它的语义。
3. 确认框改用「重新检查一遍再装」：确认框与安装之间多一次沙箱执行，插件代码可以按次返回不同内容，用户确认的和装上的就不一定是同一份字节，违反 PLUGIN-SPEC §7.3「装的就是检查过的那份」。

**采用** 方案 1。理由：单个检查（手动装、AI 工具的 `inspect_plugin`）的语义不变；批量的大小与暂存的上限解耦；「确认的就是装上的字节」仍然成立。stage 多记了 `stagedAt`，清理按它排序而不是按过期时间（同一时刻创建的 stage 过期时间相同，原先的「最旧」等于随机）。

**不采用的补充**「按总量淘汰旧批」：一度把全部暂存合成一张表、合计到 40 个时清最旧的旧批次。审查时改掉了——不同批次之间互相淘汰，就等于用户点开的那次导入可能被后来的一次挤掉一半，确认框里列着的插件装不上；宁可拒绝新的一次，也不让已摆在用户面前的确认失效。

**留痕** `sidecar/internal/plugin/manager.go:Manager.InspectBatch`、`sidecar/internal/plugin/manager.go:Manager.pruneStagesLocked`、`MaxBatches`、`ErrTooManyBatches`；`sidecar/internal/api/setup_apply_test.go`「TestSetupBatchesDoNotEvictEachOther」；`docs/wiki/platform/setup-import.md` 规则 8、`docs/wiki/platform/plugins.md` 规则 16。

## D-52 多个插件合并在一个文件里时，第二段起解析不到自己的注释头

**现象** 用户把几个插件拼成一个 `.js`（或导入的 zip 里某个 `.js` 就是这样）时，`plugin.ParseHeader` 取的是**文件里第一个** `// ==/OpenTonePlugin==` 作为注释头的结束。这种文件里第二段开始的行落在第一个结束行之后，对第二段调用 `ParseHeader` 时 `end < start`，被判成「缺少 … 注释头」。表现：合并文件只认得出第一个插件，其余进「没认出」。

**复现** `sidecar/internal/plugin/meta_test.go`「TestParseHeaderOfMergedFile」：先写一个完整插件，再写第二个，`ParseHeader` 读出来必须是第一个（`@id aaa`）；修复前对第二段 `ParseHeader` 报缺少注释头。识别器一侧是 `sidecar/internal/setup/setup_test.go`「TestRecognizeMergedPlugins」（三个插件、每段的 sha256 等于该段单独成文件时的 sha256）。

**方案**
1. `ParseHeader` 取**开始行之后**的第一个结束行作为这段注释头的结尾；切段在识别器里做（新增的 `internal/setup`），`ParseHeader` 只读它拿到的那一段。
2. 让识别器在切段后给每段补一个结束行：改变了装进去的字节，sha256 与用户文件里那一段对不上。
3. 不在识别器里切，交给 `ParseHeader` 返回多个头：`ParseHeader` 签名与所有调用方都要改，而它现在只该回答「这份文本的插件是谁」。

**采用** 方案 1。`ParseHeader` 的语义（一份插件文本 → 它的头）不变，只是把「结束行」找对；识别器按开始行切段、每段单独校验与哈希。库里的插件文件仍然是一个文件一个插件，行为不变。

**留痕** `sidecar/internal/plugin/meta.go:ParseHeader`、`internal/setup/setup.go` 的 `splitPlugins`；`docs/wiki/platform/setup-import.md` 规则 2、`docs/PLUGIN-SPEC.md` §2。

## D-53 装一个插件会改 `config.toml` 的启用平台，其中两条路没有拿配置锁

**现象** 装好插件默认启用：`Manager.Install` 装完回调 `s.enableNewPlatform`，后者读 `config.toml`、把新平台追加进去、再写回——一次读-改-写。导入（`POST /api/setup/apply`）拿了 `s.cfgMu`；但 `POST /api/plugins`（设置页手动装）与助手的 `install_plugin` 工具直接调 `Manager.Install`，没有拿锁，回调里的读-改-写就和并发的设置保存（`PUT /api/config`，同样拿 `s.cfgMu`）交错，可能丢掉一边的平台列表。

**复现** `sidecar/internal/api/setup_apply_test.go`「TestPluginInstallTakesTheConfigLock」：先占住 `s.cfgMu`，再从两条路各发起一次安装；安装必须等在锁上。修复前 `api` 子用例立刻返回（没拿锁），`setup-apply` 子用例正确地等住。

**方案**
1. 三条安装路径都在 `Manager.Install` 外面拿 `s.cfgMu`，回调（`enableNewPlatform`）自己不再拿锁。
2. 让回调自己拿锁：导入那次已经持有锁，会自锁死。
3. 把启用平台改成不读改写（例如只写新平台）：要改 `config.toml` 的格式与 `config` 包的 API，超出本次范围。

**采用** 方案 1。锁的粒度是「一次安装」（含读改写），与导入、上传等已有的读-改-写路径一致。

**留痕** `sidecar/internal/api/plugins.go`（`handlePluginInstall`、`enableNewPlatform` 的注释）、`sidecar/internal/api/tool_plugins.go`（`toolInstallPlugin`）；`TestPluginInstallTakesTheConfigLock`、`TestSetupApplyTakesTheConfigLock`；`docs/wiki/platform/setup-import.md` 规则 13。

## D-54 用户在窗口里拒绝过一次，10 分钟内同一对话里再要求同样的操作就不再问、直接说「没有确认」

**现象** 助手的写类工具带幂等键（D-50），应用内对话的 key 由运行时按「会话 + 工具 + 参数」生成，第一次的结果（失败也算）保留 10 分钟。用户在安装确认框里点了「取消」（或删除歌单、大批量下载被拒），回头又说「还是装吧」，同样的调用直接拿到第一次的 `rejected`，确认框不再出现。e2e `plugins` 套件的 P07（第二次「安装测试插件」等不到确认框）与依赖它的 P08 因此一直失败。

**复现** `sidecar/internal/tools/idem_test.go`「TestReplaysForgetWhatDidNotRun」：同一 key 两次调用，第一次返回 `rejected` / `ui_offline`，修复前第二次不执行（runs=1）。

**方案**
1. 「确定没执行」的结果不记：用户在窗口里拒绝（`rejected`）或根本没有窗口（`ui_offline`）时，从幂等表里删掉这个 key；其它失败照旧记，防止可能已生效的操作被重做。
2. 应用内对话的 key 改成每回合不同：就失去了 D-50 要防的「窗口超时后模型重试同一操作」。
3. 窗口拒绝时由前端回执一个专门的码：改动面更大，效果同 1。

**采用** 方案 1。已经在等这次调用的并发请求仍然拿到同一个结果。

**留痕** `sidecar/internal/tools/idem.go`（`notRun`、`Replays.Do`）；`TestReplaysForgetWhatDidNotRun`；`docs/wiki/agent/tools.md`「幂等键」；e2e `plugins` P07/P08 恢复通过。

## D-55 同一订阅里两个插件声明同一个音源 id，后者静默顶掉前者

**现象** `Manager.ReplaceFeed` 只在第一遍循环前重建一次音源索引，本批接受的插件不更新它；判断重复用的 `seen` 只记插件 id。两个插件各带一个同 id 的音源时，两个都报 `loaded`，注册表里只剩后一个，用户在确认框里看到两个、实际只有一个在跑。

**复现** `sidecar/internal/plugin/feeds_sources_test.go`「TestFeedRefusesTwoPluginsWithTheSameSource」「TestPreviewFeedRefusesTwoPluginsWithTheSameSource」：修复前两个都 `loaded`，第二个把第一个的 provider 换掉。

**方案** 在循环内登记本批已占用的音源 id（音源 id → 插件 id），后来的插件按 `FeedConflict` 处理，文案沿用「订阅里有两个音源用了同一个 id，只载入了先出现的」；`PreviewFeed` 同样维护本批的插件 id 与音源 id，确认框里就能看到冲突。

**留痕** `sidecar/internal/plugin/feeds.go:Manager.ReplaceFeed`、`Manager.PreviewFeed`；`docs/PLUGIN-SPEC.md` §7.7、`docs/wiki/platform/plugins.md` 订阅规则 4。

## D-56 声明了 MCP Apps 的会话里 `present_songs` 的 structuredContent 与 outputSchema 不符，卡片不画

**现象** WorkBuddy 5.x 里让外部 agent 调 `present_songs`，卡片不再出现。WorkBuddy 的会话记录里该调用是失败：

```
Structured content does not match the tool's output schema: #: Instance does not have required property "shown". … #: Property "songs" does not match additional properties schema. … #/title: False boolean schema.
```

客户端按 MCP 规范用 `tools/list` 的 `outputSchema` 校验 `structuredContent`，不符就把整个调用判为失败，卡片随之不渲染。

**复现** `sidecar/internal/api/mcp_output_test.go:TestUIOutputSchemasMatchResults`：从 UI 会话（带 `X-OpenTone-MCP-UI: 1`）的 `tools/list` 取每个工具的 `outputSchema`，用与 `TestOutputSchemasMatchResults` 相同的真实调用跑一次 `tools/call`，再按那份 schema 校验 `structuredContent`。修复前 `present_songs` 报 `key "songs"/"title"/"actions"/… is not in the outputSchema` 与 `required key "shown"/"message" missing`——正是真机上的三条。

**方案**
1. UI 会话里卡片工具的 `structuredContent` 改为**模型回执与卡片数据合并**（键不冲突，测试断言），这些工具在 UI 会话的 `tools/list` 里声明覆盖合并形状的 `outputSchema`：模型那一面的字段照旧，卡片的字段作为可选属性逐个列出（描述写明是卡片用、只有 UI 会话才有）；非 UI 会话的 `structuredContent` 与 `outputSchema` 完全不变。
2. 卡片工具在 UI 会话的 `tools/list` 里不声明 `outputSchema`（MCP 允许）。客户端不再校验，但卡片数据也就没有任何形状说明，宿主与模型都不能再依赖 schema。
3. 把卡片数据收进模型字段的嵌套（如 `card: {...}`）。要同时改卡片 HTML 与所有读结构化结果的宿主，改动面最大，且卡片 HTML 已经在读根上的键。

**采用** 方案 1。只有 `present_songs` 需要合并：卡片目录里另外四个工具（`play`、`create_playlist`、`add_to_playlist`、`download_songs`）在 UI 会话里返回的 `structuredContent` 本来就是模型那一面，没有卡片数据，不需要第二份 schema。

`required` 只留 `shown` 与 `message`：卡片的回执不带 `suggested_actions`（那是窗口回执的），`dropped_actions` 只在有按钮被隐去时才有；`obj(true, …)` 会把每个属性都写进 `required`，本仓库的校验器靠属性说明里的「省略」放过，严格的客户端（ajv）不会——这正是本次缺陷的形态。卡片数据里的 `actions` / `builtins` 为空时不再输出 `null`：`builtins` 为空（不是省略、也不是 `[]`）会让卡片改画自己的按钮，省略时卡片的行为与原来 `null` 时一致。

**第二轮补修（全局，D-56）**：`obj(true, …)` 原来把**每个**属性都写进 `required`，包括说明里写「省略 / 只在… / 才有」的字段；旧校验器又对这些说明放宽，所以测试能过、严格客户端（WorkBuddy 按 JSON Schema 校验 `structuredContent`）不过——不只 `present_songs`，任何工具只要省略一个可选字段，整个调用就被判失败。现在 `obj()` 统一按属性说明里的可选标记（`省略`、`只在`、`才有`）把键排除出 `required`，不再逐个 schema 重抄；个别实际会缺省但说明没标的（`*_by` / `*_title`、`download_songs` 的 `id` / `name` / `message`、`list_downloads` 的 `error` / `errorCode` / `file`、`list_sessions` 的 `match` / `preview`、`read_session` 消息里除 `seq` / `role` 之外的字段、`search_songs` 分组缺歌手 / 专辑 / 时长、`find_songs` 工具调用的 `args`）在 schema 里补上可选标记或显式给 `required`。测试改为严格 JSON Schema 语义：`required` 缺一个就失败、`additionalProperties: false` 多一个就失败，不再按说明豁免；新增 `TestOutputSchemaRequiredHasNoOptionalKeys` 递归遍历所有 schema（含 UI 合并形状与数组项），断言 `required` 里没有带可选标记的键；`TestOutputSchemaOptionalResults` 在非 UI 与 UI 两种会话下覆盖 play 的 `now` / `next` / `append`、download_songs 的正常入队 / 重复 ref / 待映射、add_to_playlist、create_playlist、search_songs 缺专辑、present_songs 有 / 无 actions、list_sessions 带 / 不带 query、read_session 等「字段有时缺省」的返回。

**留痕** `sidecar/internal/api/mcp.go:toolCardSuccess`、`sidecar/internal/api/mcp_output.go:uiOutputSchema`、`sidecar/internal/api/mcp_output.go:cardOutputProps`、`sidecar/internal/api/mcp_output.go:optionalMarks`、`sidecar/internal/api/mcp_output.go:requiredKeys`、`sidecar/internal/api/mcp_tools.go:mcpToolList`、`sidecar/internal/api/tool_show.go:cardActionsData`、`sidecar/internal/api/tool_present.go:presentCard`；测试 `TestUIOutputSchemasMatchResults`、`TestOutputSchemasMatchResults`、`TestOutputSchemaRequiredHasNoOptionalKeys`、`TestOutputSchemaOptionalResults`；`docs/wiki/agent/mcp-cli.md`「MCP Apps」「outputSchema」。

## D-57 WorkBuddy 卡片里点一行只播那一首，应用里点列表里一首是整单入队从这一首开始

**现象** 用户在 WorkBuddy 的对话里让外部 agent 调 `present_songs`，卡片画出歌单后点其中一行：OpenTone 的播放队列被替换成**只有这一首**，播完就停。应用里（`app/src/ui/SongList.vue` 的 `play(index)`、应用内 agent 的清单卡与窗口里的呈现卡）点任一列表的一首都是整张列表进队列、从点的那首开始播、播完接着播下一首，用户认为卡片应与应用一致。

**复现** `sidecar/internal/api/mcp_apps_test.go`「TestMCPAppsRowPlayQueuesWholeCard」：修复前卡片行点击发 `play` 只带一个 `song_ref`，窗口收到的 `player.play` 载荷 `songs` 只有一首、没有 `start`；用例改成断言整张卡片的 refs 与 `start`。`app/src/stores/player.test.ts`「now queues the whole list and starts at the given row」、`app/src/stores/agent.test.ts`「starts at the row a card asked for, and treats a bad index as the first song」同理。

**方案**
1. 卡片行点击改发整张卡片的 `song_refs` + `mode: now`，`play` 工具加可选 `start`（0 起，`song_refs` 的下标），窗口 `queueSongs` 用它调 `createQueue(list, start, …)`；与应用里点列表里一首完全同一条路径。
2. 卡片行点击只把「点的那首 + 它后面的歌」发出去。队列里没有前面的歌，播完还是停，与应用不一致。
3. 卡片在 iframe 里自己维护队列再逐首调 `play`。卡片拿不到播放状态，也让「一个动作一次工具调用」的权限与记名模型变复杂。

**采用** 方案 1。`start` 只在 `mode = now` 时有意义：小数、字符串、负数、越界、`next`/`append` 带非 0 的 `start` 都是 `invalid_args`（`0` 视同省略，不下发）；窗口再做一次范围保护，非法就当 0，不让卡片的一个坏下标把播放整个拒掉。`now_playing`、`echo`/toast 仍是实际在播的那首。

**留痕** `sidecar/internal/api/mcp_agent.go:Server.toolPlay`、`sidecar/internal/api/mcp_agent.go:argStart`、`sidecar/internal/api/mcp_apps_songs.html`（`runAction` / `receiptFor` / `receiptData` / 行点击）、`app/src/stores/player.ts:queueSongs`、`app/src/stores/agent.ts:startIndex`；测试 `TestPlayStart`、`TestMCPAppsCardRowStartsWholeList`、`TestMCPAppsRowPlayQueuesWholeCard`；`docs/wiki/agent/mcp-cli.md`「MCP Apps」、`docs/wiki/agent/tools.md`、`docs/TOOLS.md`。

## D-58 全新安装后，随包的 Jamendo 排在用户自己的音源前面

**现象** 全新安装（库为空）首启自动装上随包的 Jamendo（`origin` = `builtin`，`sidecar/internal/api/seed.go`）；它最早注册，所以设置 → 音源里一直排第一。用户随后导入自己的音源插件 / 清单，或订阅音源，它们全排在 Jamendo 后面。期望的默认顺序是：本地音乐（若有）→ 用户导入 / 订阅的音源（按包、清单、订阅里的书写顺序）→ 随包 Jamendo 最后；用户手动拖过顺序之后以保存的顺序为准。

**复现** `sidecar/internal/api/source_order_test.go:TestDefaultSourceOrder`（修复前 `platformOrder()` 与 `/api/platforms` 都是 `alpha, beta, jamendo-cc`，Jamendo 不在最后，有本地音乐时它也不在最前）；`sidecar/internal/provider/order_test.go:TestInfosDefaultOrder`（注册表按注册顺序返回，Jamendo 第一）；`sidecar/internal/api/setup_apply_test.go:TestSetupZipInstallsManifestOrder`（压缩包里的清单书写顺序丢失，按文件名字母序）。

**方案**
1. 改注册时机：首启装 Jamendo 放到最后，或在用户装自己的音源时重新注册 Jamendo。订阅在 goroutine 里异步注册，时机本来就不可控，只能治标。
2. 只在设置页前端排序：搜索排序（`PlatformScore`）与换源仍读后端的 `platformOrder`，两边两套规则，agent 与 MCP 看到的顺序也不对。
3. 定义一份统一的「默认顺序」，只作用于没在已保存 `platformOrder` 里的 id：① 本地音乐；② 其它音源（用户插件、订阅），保持注册顺序；③ `origin = builtin` 的随包插件，保持注册顺序。后端按它排 `/api/platforms` 与 `platformOrder()` 的追加段，前端 `applyPlatformPrefs` 本来就照 `/api/platforms` 顺序追加，不用改判断。

**采用** 方案 3。`provider.Registry.Infos` 排序（`provider.defaultTier`），`Info` 多一个 `origin`（随包插件为 `builtin`），由插件管理器在注册时把插件行的 `origin` 交给 provider；已保存的 `platformOrder`、`putLocalFirst`、订阅 / 插件的注册时机、`enableNewPlatform` 都不改。清单导入的书写顺序：前端 `selectedPlugins` 按 inspect 返回顺序组装，后端按请求顺序安装，本来就是清单顺序；压缩包原先按文件名字母序读出插件，现在 `setup.Result.orderNamedManifests` 把清单点名的插件按清单顺序排到前面（未点名的仍按包内文件序）。

**留痕** `sidecar/internal/provider/provider.go:Info`、`provider.Registry.Infos`、`provider.defaultTier`、`provider.OriginBuiltin`；`sidecar/internal/plugin/runtime.go:Plugin`、`plugin.Provider.PluginOrigin`、`plugin.Manager.activateExcept`；`sidecar/internal/setup/setup.go:Result.orderNamedManifests`；测试 `TestInfosDefaultOrder`、`TestDefaultSourceOrder`、`TestSetupZipInstallsManifestOrder`、`app/src/stores/settings.test.ts`「platform list order」；`docs/wiki/platform/providers.md` 规则 1 与「数据」。

## D-59 Android 17 后台播放：换歌后没声音、进度条照走；或进度条到头不放了

**现象** 用户荣耀 MAA-AN10（MagicOS，Android 17）上的 1.3.3，应用在后台时：① 通知 / 锁屏的进度条走到头、不出声，暂停再播放就好；② 播着播着没声音、进度条还在走，切回应用声音就回来。

**复现** 真机抓 logcat 与 `dumpsys audio`（2026-12-20 23:46–23:52）：23:46:16 在前台开播，前台服务以 `PROC_STATE_TOP` 启动，进程能力 `LCMNFUATI`；一首播完（23:50:04）前端报了「暂停」→ 服务 `stopForeground`；2 秒后下一首开播，服务从后台重新 `startForeground`（`SYSTEM_ALLOW_LISTED`，`allowWiu:-1`），能力变成 `NFU-TI`（少了 A）；23:50:09 系统日志 `AS.AudioService: AudioHardening background playback muted for io.github.yaw0110.opentone (10312), level: full`，`AudioPlaybackConfiguration` 是 `state:started mutedState:opControlAudio`——播放器一直在跑（AudioTrack 帧数与墙钟一致）、进度在走，只是被系统静音。切回应用（TOP）后立刻 `mutedState:none`。用户在通知 / 锁屏点暂停再播放走的是 MediaSession 回调，系统给 10 秒「使用中」临时许可（`TEMP_ALLOWED_WHILE_IN_USE`），所以「暂停再播放就好」。现象 ① 未单独抓到，推断同源：失去「使用中」能力后后台申请音频焦点也会被拒，新歌起播失败，通知停在上一首播完时的位置。前端单测 `app/src/stores/player.test.ts`「a song playing to its end is a track change, never reported as paused (D-59)」：修复前歌曲自然播完时先发 `pause` 事件（HTML 规范：pause 在 ended 之前），前端据此给原生会话推 `playing: false`。

**方案**
1. 前端：`pause` 事件里 `audio.ended` 为真就不报暂停，换歌交给 `ended`；服务端：暂停后不立即离开前台，保留 10 分钟（因音频焦点被短暂打断而暂停的，等焦点回来，不计时），期间恢复播放不需要重新从后台启动前台服务。
2. 只做前端那一半：用户手动暂停、来电 / 提示音抢焦点后自动恢复，仍会从后台重启前台服务、照样被静音。
3. Android 上改用原生播放器（Media3）在服务里放音。能根治 WebView 在后台的各种问题，但改动大，且不解决「前台服务从后台重启没有使用中能力」这条规则本身。

**采用** 方案 1。暂停时通知仍是可点「播放」的媒体通知，只是 10 分钟内划不掉；超过 10 分钟离开前台，之后从通知 / 锁屏 / 耳机按钮恢复走 MediaSession 回调，有系统给的临时许可。荣耀自己的冻结器（`HnFreezerController`）在播放中冻结过应用进程约 1 秒、冻不了 WebView 渲染进程，与这两个现象无关。

**留痕** `app/src/stores/player.ts`（`pause` / `ended` 监听）、`app/src-tauri/plugins/ot-media/android/src/main/java/io/github/yaw0110/otmedia/MediaPlaybackService.kt:leaveForeground`、`PAUSE_KEEP_FOREGROUND_MS`、`applySnapshot`；`docs/wiki/platform/architecture.md`「Tauri 壳」。

## D-60 封面加载很慢；一张坏图之后，同一位置后面的歌也没有封面

**现象** 用户反馈「歌曲图片加载过慢，或者是没有图片」。实测（2026-12-23，macOS）分四种：① 有的图片服务器时好时坏：同一地址直连 6 次，3 次 15 秒内没有取完、另外几次 0.2–2 秒，webview 会一直等；② 播放页、「正在播放」等固定位置的 `<img>` 加载失败后被设成透明 / 隐藏（`hideBroken`），换歌只换 `src`，之后的封面都看不见；底部播放条与搜索的歌单 / 专辑卡没有失败处理；③ 封面代理只在 webview 里缓存，地址带端口与令牌，每次启动都变，等于重启就失效；④ 部分音源插件给的是原图（最大 4000 像素、1.8 MB）或没给封面，属于插件，在插件里改。

**复现** `app/src/ui/cover.test.ts`「shows the next song's cover after a broken one」「tries the sidecar when the direct load fails or hangs…」；`sidecar/internal/api/cover_test.go:TestCoverProxyHedgesAndCaches`（第一个请求挂住 / 回 503；第二次不再访问上游）。

**方案**
1. 只修失败处理（换 `src` 时把透明恢复）。图片服务器挂住时仍然一直等。
2. 所有封面都经 sidecar 取、缩小并缓存。最省流量，但 webview 到 sidecar 只有 6 条连接，一屏封面会堵住播放与接口；还要在 sidecar 里解码各种图片格式。
3. 平时直连；失败或 2.5 秒没加载完才走 sidecar，由它补发请求并把图片存盘，同时最多 2 张。

**采用** 方案 3，全应用共用一个 `CoverImg`。图片多大仍由插件给的地址决定，主程序不写任何平台的缩略图规则。为了以后能发现，`opentone-plugin-check` 加了封面检查：有封面的行不到八成、抽查的图不到八成能打开、或平均超过 300 KB 都算失败（缺图与大图平时不报错，之前的检查全过）。

**留痕** `app/src/ui/CoverImg.vue`、`app/src/ui/cover.ts`、`app/src/ui/SongList.vue:coverOf`、`sidecar/internal/api/cover.go`、`sidecar/internal/stream/cache.go:NewCacheAt`、`sidecar/cmd/opentone-plugin-check/covers.go:judgeCovers`；`docs/wiki/platform/media.md` 第 8 条。

## D-61 手机开启 Fake-IP 代理时订阅音源报「地址指向的是本机或者内网」

**现象** 1.4.0 真机（Android）上使用配置码 `OTC1_…` 订阅私密 Gist 的 `plugins.json` 时，提示「没能订阅 gist.githubusercontent.com：地址指向的是本机或者内网」。

**复现** 手机开启 TUN + Fake-IP 模式代理（Clash / Mihomo / sing-box 等）时，系统 DNS 将 `gist.githubusercontent.com` 解析为虚拟地址 `198.18.0.100`（属于 RFC 2544 的 `198.18.0.0/15` 网段），被 `sidecar/internal/netguard` 的 `blockedPrefixes` 拦截返回 `ErrBlocked`。单测 `sidecar/internal/netguard/netguard_test.go:TestFakeIPAllowedForHostnameOnly`。

**采用** 放行由域名解析得到的 `198.18.0.0/15`（TUN 代理 Fake-IP 池），直接写字面 IP `198.18.x.x` 与其余私网 / 回环 / CGNAT / 链路本地地址仍严格拦截；同时 Android `readClipboardText` 改为读到非空文本后再写入 `ot.clipboardStamp`，避免窗口未获焦瞬间返回空串导致配置码被误标为已读。

**留痕** `sidecar/internal/netguard/netguard.go:checkAddr`、`Transport`、`CheckHost`；`sidecar/internal/netguard/netguard_test.go:TestFakeIPAllowedForHostnameOnly`；`app/src/platform.ts:readClipboardText`；`docs/wiki/platform/plugins.md`。
