# 重构记录

记录这次重建里「原来那样不合理，所以改了」的地方。每条：原来怎样 → 为什么不合理 → 改成什么 → 对使用者的影响。
缺陷另见 [DEFECTS.md](DEFECTS.md)。

## 后端（sidecar）

### R-01 每个请求都起一个子进程算设备码
- **原来** 所有业务接口先过激活检查，检查里每次都重新算设备码；在 macOS 上就是每个请求 `exec ioreg` 一次。封面图也走这个检查，一屏 30 张封面就是 30 个子进程。
- **不合理** 设备码在进程存活期间不会变。实测任何本地接口都被它拖到约 9.3 ms。
- **改成** 每个授权存储对象只算一次——一个进程只有一个，所以就是每进程一次（失败不缓存，下次重试）。
- **影响** 本地接口 9.3 ms → 0.2 ms。行为不变。

### R-02 找 ffmpeg 每次都重新找
- **原来** 每次转码、导出、校验都挨个候选路径执行 `ffmpeg -version`；`stream` 和 `transcode` 两个包里各有一份几乎一样的查找代码。
- **改成** 只留一份；找到后记住，没找到 30 秒内不再重找（给用户装 ffmpeg 留出生效时间）。
- **影响** 行为不变，少起进程。

### R-03 缓存只进不出
- **原来** 榜单、歌单、匹配结果的缓存是个只增不减的 map，键里带用户输入的搜索词；播放地址缓存是另一份同样的实现。
- **改成** 统一成一个有上限（512 项）的 TTL 缓存 `internal/cache`。
- **影响** 行为不变，内存不再随使用时间增长。

### R-04 读歌单是 N+1 次查询
- **原来** 先查歌单表，再对每个歌单各查一次歌曲。
- **改成** 一条 JOIN。
- **影响** 行为不变。

### R-05 搜索不能取消
- **原来** `Provider.Search` 不接收 context。上层为了能超时，每次搜索套两层 goroutine；超时后底下的请求还在跑。
- **改成** `Search(ctx, …)`；自写搜索的 HTTP 请求带 ctx，可真正取消。经 music-lib 的搜索取消不了（库不支持），超时后放弃等待，由库自己的 HTTP 超时收尾。
- **影响** 行为不变。

### R-06 平台适配：按平台名写 switch，回退代码抄了四遍
- **原来** `musiclib.go` 的 `Search` 是一个按平台 id 分支的 switch，qq / kugou / kuwo / migu 四段回退代码逐字相同；每个平台对象同时存着 `client`、`soda`、`raw` 三个指向同一对象的引用；另有一层 `minimalLib` 包装。每个搜索函数都带一个永远为空的 `cookie` 参数。
- **不合理** 「不带 Cookie」是硬规则，cookie 参数是走不到的路径；三个引用是同一个东西。
- **改成** 一张平台描述表（名称、UA、Referer、能力、客户端构造、自写搜索、是否回退、是否仅试听）。可选能力一律对同一个客户端做类型断言。555 行 → 约 380 行。
- **影响** 行为不变，平台清单与能力矩阵逐项相同（契约快照测试 `platforms.golden` 保证）。

### R-07 汽水搜索：一整份永远执行不到的实现
- **原来** `search_soda.go` 实现了带 Cookie 的汽水搜索（请求、解析、测试、测试数据共约 300 行），而没有 Cookie 时第一行就返回「需要登录」。
- **不合理** 应用永远不带 Cookie，这段代码永远不会运行。
- **改成** 删除，只保留那条错误。
- **影响** 无。汽水本来就默认关闭，搜索一直是这条报错。

### R-08 下载与导出：两条事件流，每个事件后前端再全量拉一次
- **原来** `/api/downloads/events` 和 `/api/exports/events` 各占一条长连接，可两条流推的其实是同一批事件（没按类型分）；前端每收到一个事件就再 `GET /api/downloads` 和 `GET /api/exports` 各一次。进度事件每秒 4 个，等于每个任务每秒 8 次全量请求。
- **不合理** 事件里本来就是完整的任务对象，回头再拉是白拉；WebKit 对同一主机只有 6 条连接，两条常驻流占掉三分之一。
- **改成** 合成一条 `GET /api/events`：先发 `snapshot`（`{downloads, exports}`），之后是 `task`（完整任务，`kind` 区分下载/导出）和 `removed`（`{id}`）。前端直接应用事件。旧的两个事件接口删除。
- **影响** 界面行为不变；下载时不再有轮询式的全量请求。旧做法顺带的好处是漏收事件也能自己纠正，新做法为此加了一条：某个连接漏收事件后，sidecar 在它追上时补发一份完整快照。

### R-09 下载任务每次状态变化都把整张表重写一遍
- **原来** 任意一个任务入队、开始、结束、标记已通知，都把所有任务序列化后整表 upsert，而且是在持有队列锁时写库。
- **改成** 只写变化的那一行，写库在锁外。进度本来就不落库，没变。
- **影响** 行为不变。历史任务越多，差别越大。

### R-10 封面临时文件写在下载目录里
- **原来** 写标签用的封面先下载到用户的下载目录（`cover-*.jpg`），进程中途退出就留在那儿。
- **改成** 写到系统临时目录。
- **影响** 下载目录里不会再出现残留的封面文件。

### R-11 旧版 downloads.json 的一次性导入
- **原来** 启动时如果数据库里没有下载记录，就去读 SQLite 之前那一版的 `downloads.json` 并导入。
- **不合理** 两个已发版本（v0.1.0、v0.1.1）都已经是 SQLite；本机的文件也早已导入并改名为 `.bak`。这段代码不会再有输入。
- **改成** 删除。
- **影响** 无。从 v0.1.0 之前的开发版直接升上来的数据不会被导入——没有这样的安装。

### R-12 歌单/榜单/专辑：8 个接口各写一遍同样的流程
- **原来** `catalog.go` 里 8 个 handler 各自重复「取平台 → 查能力 → 取参数 → 查缓存 → 调平台 → 不支持则返回空 → 写 JSON」。榜单的两个还把缓存检查放在了平台校验之前。
- **改成** 一个泛型函数 + 一张路由表（258 行 → 约 110 行）。
- **影响** 行为不变（契约快照逐条相同），只有一条报错文案更准确：`/api/toplists/songs` 缺 id 时从 `missing platform or id` 变为 `missing id`。

### R-13 保存设置要先读后写两次请求
- **原来** `PUT /api/config` 要求传完整配置，漏传的字段会被重置成默认值；所以前端每次改平台勾选都得先 GET 再 PUT。
- **改成** 没传的字段保持原值。
- **影响** 行为不变，保存一次往返。

### R-14 旧名 MusicHub 的目录与数据库迁移
- **原来** `config/migrate.go`（262 行）在每次启动时检查并迁移 `~/.config/music-hub`、缓存目录、`musichub.db`，以及 `~/.config/opentone` → 系统配置目录。
- **不合理** 已发布的两个版本都在改名之后、都已使用系统配置目录；本机旧目录也已迁完。没有还需要它的安装。
- **改成** 删除。仍保留一条：`~/Music/OpenTone` 为空而 `~/Music/MusicHub` 有文件时继续用旧下载目录（本机目前就是这种情况）。
- **影响** 无。

### R-15 冒烟命令 cmd/smoke
- **原来** 一个联网逐平台跑搜索/榜单/播放/下载的命令（306 行）。
- **不合理** 它从不激活授权，而业务接口未激活一律返回 402，所以它在加了激活之后就只能全部失败；没有任何脚本或 CI 调用它。
- **改成** 删除。逐路由的行为由 `api/contract_test.go` 的 56 条契约快照守着（不联网）；联网实测用 `bench.py`。
- **影响** 无。

## 前端数据层

### R-16 localStorage 里旧数据的一次性导入
- **原来** 播放队列、歌单、平台勾选各有一段「如果后端没数据就从 localStorage 的 `mh:*` 导入，然后删掉」的代码。
- **不合理** 这些数据在 v0.1.0 之前就已搬进 SQLite / config.toml；两个已发版本都会在首次启动时完成导入。
- **改成** 删除（含对应测试）。主题仍存在 localStorage 的 `mh:theme`，没动。
- **影响** 无。

### R-17 调一下音量就把整个播放队列写一遍库
- **原来** 音量和队列存在同一个键 `player` 里；拖音量条的每一步都触发整个队列（可能上千首歌）序列化落库。
- **改成** 音量单独存 `player-prefs`；队列与模式仍在 `player`。读取时若没有 `player-prefs`，沿用 `player` 里旧的音量值，所以已有数据不丢。
- **影响** 行为不变。

### R-18 大数组用了深层响应式
- **原来** 播放队列、下载列表、导出列表都是 `ref`，Vue 会给里面每一首歌的每个字段建代理。
- **改成** 这些数组本来就是整体替换、从不原地修改，改用 `shallowRef`。原先唯一一处原地修改（`enqueueNext` 里直接改 `currentIndex`）随 D-08 的修复一起消除。
- **影响** 行为不变；大歌单下切歌、收事件更省。

### R-19 下载事件：前端的轮询回退与全量重拉
- **原来** `sseDownloads.ts` 在事件流出错时改为每秒轮询全量列表，并且每个事件之后都全量重拉（见 R-08）。
- **改成** `utils/events.ts`：只做带退避的重连；每次连上都会先收到完整快照，所以不需要轮询，也不需要单独的「刷新」按钮。
- **影响** 行为不变。

## 界面

### R-20 样式：一个 2591 行的全局文件，主题靠整段覆盖
- **原来** 全部样式在 `styles.css`；「量化线场」主题有 335 行专门的选择器去覆盖各个组件；打包了三套网络字体（约 0.7 MB）。
- **不合理** 改任何一处都要在全局文件里找；主题越多覆盖越多；字体占了安装包前端部分的大半。
- **改成** `styles/tokens.css`（约 100 行设计令牌：颜色、圆角、字体、动效；三套主题只是三组变量值）+ `styles/base.css`（按钮、输入框、分段切换、标签、弹层等通用类）+ 各组件自己的 scoped 样式。字体改用系统字体；线场主题的衬线标题与等宽数字用系统自带的衬线/等宽字体表达。
- **影响** 三套主题都在，线场主题的字形与原先的 Instrument Serif / JetBrains Mono 略有不同。前端产物 1.0 MB → 0.34 MB。

### R-21 侧栏 8 项
- **原来** 搜索、我的歌单、最近播放、歌单广场、榜单、下载、待映射、设置，平铺 8 项。
- **改成** 5 项：搜索 / 发现（歌单广场 ⇄ 榜单）/ 我的（歌单 ⇄ 最近播放）/ 下载 / 设置。「待映射」只在有待确认的歌时出现在侧栏底部并带数量。原有地址（`/toplist`、`/recent` 等）都还在。
- **影响** 入口位置变了，功能没少。

### R-22 歌曲列表：表格 + 一排文字链接
- **原来** 每行是表格行，操作是「播放 下一首 链接 下载 收藏」一排文字链接；封面不显示；窗口化滚动依赖列表自带的滚动容器。
- **改成** `ui/SongList.vue`：封面 + 歌名/歌手两行、平台标签、悬停才出现的图标操作（已收藏、下载中/已下载的状态常显）、正在播放的行高亮；行可用键盘聚焦，回车播放；跟随页面滚动做窗口化；封面懒加载，加载失败显示占位。无权播放的歌整行变淡并标注 VIP / 无权。
- **影响** 操作与双击播放不变。

### R-23 浏览器自带的确认框
- **原来** 删除歌单用 `window.confirm`。
- **改成** 应用内的对话框，Esc 或点遮罩取消。
- **影响** 行为不变。

### R-24 纯浏览器调试
- **原来** 不在 Tauri 里时界面拿不到 sidecar 地址，`npm run dev` 只能看到空壳。
- **改成** 开发模式下可用环境变量 `VITE_SIDECAR_URL`、`VITE_SIDECAR_TOKEN` 指向一个手动启动的 sidecar；正式构建不走这条路径。
- **影响** 仅开发时。

### R-25 界面上的几处小变化
- 全屏播放页不再用模糊的封面做背景，改用主题底色（三套主题下都保持可读）。
- 歌曲没有时长信息时，时长一栏留空，原来显示 `--:--`。
- 搜索页切换「单曲 / 歌单 / 专辑」会用当前关键词立即重搜，原来要再点一次搜索。
- 新建歌单的名字限制 64 个字。
- 下载页去掉了「刷新」按钮（列表是实时推送的，见 R-19）。

## 播放

### R-26 无权播放的歌：从「跳过，等你去映射」改为「先播替代版本，再问你」
- **原来** 播到无权的歌就提示并跳到下一首，同时记入「待映射」；要听这首歌得自己去「待映射」页选来源、确认，再回来重播。
- **不合理** 大多数时候替代来源是明确的（同名同歌手），却要用户中断听歌去做一次表单操作。
- **改成**（2026-12-10，按用户要求）播到无权的歌且没有确认过的映射时，立刻播放其它平台上分数 ≥ 150 的最佳候选，并弹出提示「以后都用这个 / 不是这首 / 换一个」。没有够格的候选，或用户对这首歌点过「不是这首」，仍按原来的方式跳过。实现：`stores/sourceMap.ts › suggest / accept / decline`，`stores/player.ts › trySubstitute`。
- **同时** 匹配规则里，伴奏 / 纯音乐 / instrumental / karaoke / KTV / off vocal / 消音 / 无人声 / 片段 / 试听 的候选直接排除（原来只扣 50 分，仍会出现在候选里甚至排第一）。「片段 / 试听」不在用户原话里，是我加的：自动播放一个 30 秒片段比跳过更糟。Live、DJ、翻唱、remix 仍保留为扣分候选。
- **影响** 这改变了「不静默换源」这条规则的含义：换源仍然不是静默的（每次都明确提示、可一键拒绝、不点「以后都用这个」就不会记住），但不再要求**事先**确认。`CLAUDE.md` 的硬规则和  的对应条目已按用户确认的措辞改写。下载的行为没变。

### R-27 黑名单（新增，2026-12-10，按用户要求）
- **是什么** 用户维护的「不要给我这些」清单：关键词（匹配歌名和歌手）+ 歌曲（平台 + id）。被拒绝的替代版本就是一条歌曲条目。
- **作用范围** 搜索结果和替代来源候选。歌单、榜单、播放队列不过滤——那些是你自己放进去或平台给出的列表。
- **取代了什么** R-26 里「不是这首」原本只在本次运行期间记住，而且是整首歌不再自动换源。现在改为：被拒绝的那个版本永久进黑名单，并立刻换下一个够格的版本；都拒绝完了才跳过。
- **没动什么** 匹配规则里写死的排除词（伴奏、纯音乐、KTV、消音、片段、试听）仍然只作用于替代来源，不在黑名单里，也不影响搜索。想让搜索结果也不出现伴奏，把「伴奏」加进黑名单关键词即可。
- **实现** `sidecar/internal/api/blacklist.go`（读取与过滤，在缓存之后应用）；`app/src/stores/blacklist.ts`；设置页「黑名单」一节；`SongList` 的 `bannable`。没有改数据库结构，复用了已有的状态键值表。

### R-28 换源决策收拢到 sidecar
- **原来** 分数门槛（150）、去掉不可播、按平台优先级排序都在前端 `sourceMap.ts`。播放要先登记待映射，再请求 `/api/match`，再在前端挑第一名。`/api/match` 只按分数排，不看用户的平台顺序。
- **不合理** 同一套规则写了两处，播放要来回好几次；下载和播放要用同一规则时会对不齐。
- **改成**（2026-12-10）`POST /api/substitute` 在 sidecar 一次做完：已确认映射、登记待映射、匹配、去掉不可播和黑名单、按启用平台优先级排序、分数 ≥ 150 才自动换。`/api/match` 的候选走同一套过滤和排序，待映射页不再自己排。前端只按返回的 `kind` 播放或提示。
- **没动什么** 播放器仍先用本地已确认映射换歌（省一次请求）。不静默换源：自动播放的版本仍会当场提示，点「以后都用这个」才记成映射。下载仍不自动换源。

### R-29 黑名单从整块 JSON 改成表

- **原来** 前端把整份 `{keywords, songs}` 用 `PUT /api/state/blacklist` 覆盖写。sidecar 每次过滤都读这个键。
- **不合理** 两个窗口或连续两次增删会互相盖掉。哪些歌、哪些词不该出现，是 sidecar 的规则数据，不该由界面整块托管。
- **改成**（2026-12-10）`blacklist_keywords`、`blacklist_songs`。`GET /api/blacklist` 列出；关键词和歌曲各自 `POST` / `DELETE`。写操作返回最新整份，界面用返回值替换本地状态。启动时若状态键里还有旧黑名单，导入两张表后删掉该键；同一份再导入不会多出条目。过滤规则不变：关键词小写、去空白；用户这次搜索或匹配的标题里含有该关键词则不挡。
- **没动什么** `/api/state/{key}` 还在，给播放器状态用。搜索页仍按歌曲键把刚拉黑的行藏起来；关键词过滤只在 sidecar。

### R-30 搜索排序和去重收到 sidecar

- **原来** 流式搜索每个平台一行原始结果。前端 `utils/rank.ts` 按标题、原唱、平台优先级打分排序，`utils/mergeSongs.ts` 把同名同歌手并成一行。「加载更多」只请求一个平台的下一页，再在前端拼回去重排。
- **不合理** 排序和换源、黑名单不在一处；翻页之后的名次只能在界面里重算。
- **改成**（2026-12-10）`internal/rank` 使用同一套打分和合并。`/api/search` 每一行（非流式则在顶层）带 `rank`：`order` 是 `[平台, 该平台 songs 下标]`，`groups` 是合并分组，组内第一个是主条目（可播的换到前面）。`pages=netease:2,kuwo:3` 表示这些平台要前 N 页，拼好再排序；不带 `pages` 时，`page` 仍是单页。`GET /api/rank/weights` 返回 50 / 30 / 20。前端只按返回的下标取歌、组装合并行。
- **没动什么** 单平台标签仍是该平台自己的顺序。刚拉黑的歌仍由搜索页按歌曲键立刻藏起来。歌单和专辑搜索仍在前端排序，改成按 `platformOrder` 的下标，不再套用打分公式。排序用的平台顺序来自 config，和设置页保存的是同一份（拖完大约 0.3 秒后写入；这之前开搜会用上一份顺序）。

### R-31 候选存表、只搜启用平台、试用期，数据库搬到配置目录

- **原来** 匹配结果放在榜单那个 5 分钟内存缓存里，重启就没了；匹配会去搜注册表里每一个能搜的平台，包括用户关掉的。播放自动换上的版本不算映射，下次还要再问一次。桌面端数据库跟缓存放在一起（`~/Library/Caches/opentone/opentone.db`），清缓存会把映射和播放记录一起清掉。
- **不合理** 同一首歌几分钟内反复匹配；关着的平台仍被请求；自动换上的版本要么立刻变成永久映射，要么每次都当新的来问，没有中间态。数据库和缓存放在一处，跟激活文件、配置不在一个目录。
- **改成**（2026-12-10）原始候选进 `match_candidates`（7 天；读出来再按当前黑名单、可播性和平台优先级过滤）。`provider.Match` 只搜 `enabledByPriority()` 给出的平台。自动换上的版本先写入 `source_map_trials`；`PUT /api/source-maps` 或确认接口写成正式映射时，同一事务里删掉试用和待映射。`autoConfirm` 默认关；打开后启动时和每 10 分钟把到期试用转正。桌面端没传 `--data`、也不是移动端 RootDir 时，数据库放到与配置、激活文件同目录（macOS 为 `~/Library/Application Support/opentone/opentone.db`），启动时若新位置没有而旧的缓存目录里有，把 `opentone.db` 和 `-wal`、`-shm` 一起搬过去（跨卷则复制后删除）。显式 `--data` 和移动端仍把库放在 data 目录。
- **没动什么** 下载仍只认正式映射。分数门槛、黑名单、平台优先级的过滤方式不变。前台匹配仍最多 4 路；后台补齐单独一路。播放换源没做「高优先级平台已经够分就不等其它平台」的提前返回：各平台是一起搜的，先回来的往往是优先级更低的那个，这时停会漏掉还没回来的更高优先级平台。

### R-32 数据库搬家改为复制校验，失败留在旧库

- **原来** 桌面端把缓存目录里的 `opentone.db` 连同 `-wal`、`-shm` 直接 rename 到配置目录；跨卷则复制后删除源文件。任一步失败，启动直接报错。
- **不合理** rename 或复制中断时，主库和 WAL 可能不在同一边；WAL 里还没写回主库的页会丢。失败时应用起不来，用户也无法退回旧文件。
- **改成**（2026-12-10）先 `PRAGMA wal_checkpoint(TRUNCATE)`，把数据收进主库；再复制到新目录的 `opentone.db.tmp`，`PRAGMA integrity_check` 必须是 `ok`，然后改名为 `opentone.db`。旧库不删，改名为 `opentone.db.migrated-<日期>`（还在的 `-wal`、`-shm` 一并改名）。新位置已经有库则不动。任何一步失败都删掉临时文件，记日志，继续用旧库启动。
- **没动什么** 显式 `--data` 和移动端 RootDir 仍把库放在 data 目录，不搬家。

### R-33 「是不是原版录音」有两份词表

- **原来** 搜索排序用 `rank.notOriginal`（环绕、8D、教学、钢琴、加速、降调、合集都在里面）。自动换源的 `ScoreMatch` 另有一份更短的 `modifierTokens`，扣 50 分。
- **不合理** 同一件事两处维护，短的那份漏词。括号里的「3D环绕版」标题归一化后和原曲相同，再加歌手和时长，分数到 170，自动换源就选中它。歌手一多，固定扣 50 分也压不到 150 以下。
- **改成**（2026-12-10）只留 `rank.NotOriginalRecording`。`ScoreMatch` 和歌词回退都用它：候选因此不是原版、原曲是原版时扣 50，并且把分数压到自动替代门槛以下。伴奏、纯音乐、KTV、消音、片段、试听仍是直接排除，不进候选。
- **没动什么** 搜索排序的 0 / 0.5 / 1 不变（「国风版」这类正式改编仍是半分，不挡自动换源）。非原版仍出现在换版本和待映射里，只是不能被自动选中。

### R-34 黑名单判断改成过滤规则

- **原来** 哪些歌不给用户，写死成两类：关键词（歌名和歌手拼在一起、小写包含）和单曲（平台 + id）。短于一分钟的片段要不要靠后，只能改排序代码。
- **不合理** 「晴天 周杰伦」的第一名可以是一首 30 秒翻唱：标题、歌手、平台都对得上，时长不参与排序。下一类限制（只要某平台、不要 VIP）还是得再改一处判断。
- **改成**（2026-12-11）`internal/rules` 按用户规则评估。`hide` 从搜索、换源候选和待映射 best 里去掉；`demote` 在搜索里排到未降权结果之后，换源时把分数压到自动替代门槛以下（与 D-17 同一做法），换版本仍可手选。关键词表和单曲表原样保留，读的时候当成内置规则。预置「时长少于 60 秒 → 降权」只在新库播种一次，用键值 `filter_rules_seeded` 记住，删了不会再长出来。
- **没动什么** `/api/blacklist*` 的路径和返回不变。「不是这首」和歌曲行的拉黑仍写单曲表。歌单、榜单、播放队列仍不过滤。

### R-35 Android 下载改到系统音乐目录

- **原来** 移动端 `RootDir` 一把下载目录定成应用私有 `downloads/`。落盘先在同一目录写 `.part` 再 `rename`。设置页可以选目录；没有 ffmpeg 时提示去安装。
- **不合理** 私有目录在系统「音乐」和其它播放器里看不见。Android 11+ 的 `Music/` 不允许 `.part`，私有缓存和共享存储也不是同一个文件系统，`rename` 会失败。手机上装不了 ffmpeg。
- **改成**（2026-12-11）壳把系统音乐目录传给 Go，默认 `<DIRECTORY_MUSIC>/OpenTone`。`.part` 写缓存，完成时复制过去。API 24–28 首次下载请求写存储权限，拒绝则退回私有目录。Android 上藏起目录选择、在文件夹中显示、转码和导出。
- **没动什么** 桌面端仍是 `~/Music/OpenTone`（旧的 `MusicHub` 目录还在就继续用）。没有 HQ 授权时下载仍按 mp3 128k 执行；手机转不了就留下原文件，并写「手机版保存原始格式」。封面暂存改到应用缓存（系统临时目录和 `Music/` 都写不了 jpg）。手机上没有 ffprobe 时不再弹出英文探测提示。

### R-36 Android 发布库改为默认 garble，只出 arm64

- **原来** `build-mobile-lib.sh` 用普通 `go build` 出 c-shared，注释写明不走 garble；默认 ABI 含 `armeabi-v7a` 和 `x86_64`。`LICENSE.md` 也写着移动端不是 garble 那条链路。
- **不合理** 桌面 sidecar 已经藏起授权明文和公钥字节，手机上的同一套代码却以明文进 APK。32 位没有发布计划，多编两份 ABI 只增加混淆和校验的面。
- **改成**（2026-12-11）Android 默认 `garble -literals -tiny`（Go 1.27 的查找和 `build-sidecar.sh` 共用 `scripts/garble-toolchain.sh`）。`OPENTONE_NO_OBFUSCATE=1` 仍是普通 `go build`。默认 ABI 只剩 `arm64-v8a`，`ANDROID_ABIS` 可覆盖。`verify-obfuscation.sh` 接受 APK，检查 `.so`、`app/dist` 和发布证书指纹。
- **没动什么** 主机上的 c-shared 冒烟构建仍是普通 `go build`。桌面 sidecar 的 garble 参数不变。

### R-37 工具出错时把底层错误原文交给外部 agent

- **原来** MCP 工具失败时把 Go 的 `err.Error()` 拼进文案：`搜索失败：qq: <上游原文>`、`获取歌词失败：<原文>`、`读取歌单失败：<sqlite 原文>`、`download_songs` 每行的 `下载失败：<原文>`；`list_downloads` 的 `error` 字段是去掉目录的原文。
- **不合理** 原文里可能有上游 URL、签名参数、本机路径，模型也看不懂；PRD 约定「一句中文 + 下一步」。
- **改成**（2026-12-11，A1）工具错误一律是 `tools.ToolError{Code, Message, Hint}`。平台失败 → `upstream_failed`「…失败，平台暂时无法访问，请稍后重试」；我们自己的失败 → `internal`「…失败，请稍后重试」；下载失败按 `download.ClassifyError` 的 errorCode 给与窗口相同的中文（`app/src/utils/downloadStatus.ts` 同一张表），未分类的只说「下载失败」。原文只进日志。执行函数若返回非 `ToolError` 的错误，注册表统一换成「操作没有完成，请稍后重试」。
- **影响** 上述几类失败的 MCP 文案变了；其余文案逐字不变。

### R-38 song_ref 只在内存里活 24 小时

- **原来** `song_ref → 歌曲` 存在进程内 24 小时、4096 条的 LRU 里。应用一重启，外部 agent 手里的 ref 全部失效。
- **不合理** agent 会话常跨越应用重启；PRD 要求 ref 落库。
- **改成**（2026-12-11，A1）新表 `song_refs(ref, song, updated_at)`。内存仍在前面；新 ref、歌曲内容变了、或一天没写过的 ref 排进队列，约 200 ms 后一个事务写入（一次搜索最多约 180 个 ref，不在请求路径上逐条提交）；退出时把队列写完。ref 被签发或被解析都会刷新时间。保留 30 天内用过的、最多 20000 条，打开时和此后每小时清一次。
- **影响** 重启后旧 ref 仍可用；30 天没用过的 ref 失效，提示不变（「song_ref 已失效，请重新搜索」）。

### R-39 读我的歌单用 `id`，改歌单用 `playlist_id`

- **原来** `get_my_playlist` 的参数叫 `id`，`add_to_playlist`、`rename_playlist`、`delete_playlist` 等写类工具叫 `playlist_id`。两边都是 `list_my_playlists` 返回的那张歌单。
- **不合理** 同一个概念两套参数名，模型会把上一张歌单的 id 填错字段。
- **改成**（2026-12-11，A2）`get_my_playlist` 的参数改为 `playlist_id`。平台榜单、平台歌单、专辑仍用 `id`（那是平台资源，不是本地歌单）。
- **影响** 已经按 `id` 调用 `get_my_playlist` 的外部 agent 会收到「缺少参数 playlist_id」。返回里的歌单 `id` 字段没改。

### R-40 助手从一个页面改成独立的 Agent 模式

- **原来** 助手是 App 侧栏里的 `/chat` 页：左边常驻会话列，工具调用只显示成「正在 搜索歌曲…」和结果卡片，agent 改了歌单只有 toast；刷新后不回到原来的会话。
- **不合理** 用户试用后的原话：「潦草、不够丝滑、窗口太小、工具没暴露」。改动看不到发生在哪里，也看不出 agent 调了哪个工具、用了什么参数。
- **改成**（2026-12-11，C2）Agent 模式与 App 模式两套布局，开关在侧栏底部；Agent 模式里会话放进标签页、工具调用是可展开的步骤、右侧工作区回显 agent 的改动；`/chat` 只做重定向；「待映射」挪进 App 侧栏导航。见 FLOWS 第 13 节。
- **影响** 默认仍是 App 模式；老用户看到的变化只有侧栏底部多了开关、「助手」导航项没了。toast 在 Agent 模式下移到顶部居中，工作区可见时由回显条代替。

### R-41 给模型的搜索结果与界面的一样大，历史只在超预算时才压

- **原来** `search_songs` 给模型与给界面的是同一份：默认 10 组、每组最多 6 个版本、每个版本带 `playable`/`vip` 与空专辑；榜单 / 歌单 / 专辑给模型最多 100 首整行。模型知道要哪几首歌时也只能逐首搜。历史裁剪只在超过 60k 字符后把最早的工具结果换成「（较早的工具结果已省略）」。
- **不合理** 实测一问「适合写代码的中文歌」用了 81k prompt token：12 次 search_songs，每次约 7KB，每一步都把之前所有结果再发一遍。
- **改成**（2026-12-11，D1）新增 `find_songs` 一次找齐；给模型的歌曲列表精简（search 默认 5 组 × 3 个版本、空字段与 `playable:true`/`vip` 不给、列表最多 50 首），界面那份不变（`tools.Shown`）；被 `show_songs` / 写操作用过的较早列表压成一行摘要，超过预算的 75% 就开始压最早的工具结果；预算可在 `agent.toml` 的 `contextChars` 里按模型设置。
- **影响** MCP 与命令行拿到的 `search_songs` 及歌曲列表也是精简的那份（有意的输出变更。

### R-42 步数按「轮」计，用满后保留一轮 show_songs 收尾
- **原来** 每回合最多 20 次工具调用，按单次调用计；超出的调用回 `step_limit`，下一轮不再给任何工具。
- **不合理** DeepSeek 一次回复会并行发 10 个调用，两三轮就用光 20 次；master 实测「周杰伦冷门好歌」撞上限后没机会调 `show_songs`，只能把歌名写成纯文本。模型拿到 `find_songs` 结果后还逐首 `search_songs` / `search_albums` 核对，白耗步数。
- **改成**（2026-12-11，D2）每回合最多 8 轮、单轮最多 12 个调用、总数兜底 60（`agent.toml` 可改）；用满后给一轮只有 `show_songs` 的收尾；`find_songs` 给模型的每条带 `match`（exact/close/unsure），工具说明与系统提示写明 exact/close 不用再核对。界面灰字按理由分行：「已用满 8 轮，后面的 N 次调用没有执行」。
- **影响** `find_songs` 给模型（MCP / 命令行同一份）的 `unsure` 字段换成 `match`；界面那份仍有 `unsure`，另加 `match`。。

### R-43 歌单从“整表覆盖”改为按操作追加，业务删除全部改软删

- **原来** 前端在内存里改整份歌单列表，防抖后整体 `PUT /api/library`；`store.ReplacePlaylists` 先 `DELETE FROM playlists`（`playlist_songs` 随 `ON DELETE CASCADE`）再整表重插。删除会话、下载记录、播放历史、黑名单、过滤规则、换源流程表、`song_refs` 也都是 `DELETE`。
- **不合理** 删了就没了，无法找回，也无从追溯；整表覆盖让内存里的旧副本可能盖掉别处刚写的数据；业务行不记谁建的、谁改的，助手改了哪张歌单、外部 agent 删了什么都查不到。
- **改成**（2026-12-13，H1b）
  - 新增按操作的接口：`POST /api/library/playlists`（新建，可带歌与位置）、`PUT /api/library/playlists/{id}`（改名、排序方式）、`DELETE …/{id}`（软删歌单与其中的歌）、`POST …/{id}/songs`（末尾或指定位置插入新行）、`POST …/{id}/songs/remove`（软删那一行）、`PUT …/{id}/order`（只改 position）。`PUT /api/library` 与 `ReplacePlaylists` 删除，`GET /api/library` 只返回有效行。前端 `stores/library.ts` 每次变更排一个操作，按序一个个发，同一歌单里连续的加歌/移歌合成一次请求；失败时提示并按服务端的内容重新载入。
  - 所有业务删除改软删（`deleted_at` / `deleted_by`），级联（歌单→歌曲、会话→消息）用同一个时间；软删的数据不恢复，再次添加是新行（所以撤销“删歌单/移歌”是按原位置**插入新行**，撤销后的歌单有新的 id）；自然主键的表（`playlist_songs`、黑名单、`song_refs`、换源流程）重建为自增 id + 只对有效行唯一的部分索引。只有 `source_maps` 与内部 `kv` 仍物理删除，守卫测试保证新代码不会再加。
  - 每个业务行记 `created_by / updated_by / deleted_by`：助手的改动填会话 id，用户手动 `user`，外部 agent `mcp:<客户端>`，命令行 `cli`，导入迁移 `system`；`get_my_playlist` / `list_my_playlists` 给模型的结果带上这些字段（会话 id 时附标题）。会话可以导出为 JSON。
- **影响** 外部直接调用 `PUT /api/library` 的脚本会得到 405，要改用上面的接口。数据库里会留着已删除的行（体积只增不减，`song_refs` 与播放历史的清理也只是软删）。删除会话的确认文案改为“删除后不能恢复”（这里的“不能恢复”指界面上没有恢复入口，行本身仍在库里）。

### R-44 回合进行中再发消息：从 409 拒绝改为排队（H1c）

- **原来** 回合在跑时 `POST /api/agent/sessions/{id}/messages` 返回 409 `busy`；界面输入框在回合期间根本不接受回车（`Composer` 的 `canSend` 含 `!chat.running`），没有任何提示。步数用满后回合只是停下，界面没有原因，用户得自己猜着发「继续」。
- **不合理** 想中途改方向（「只要现场版」）或追加任务只能先停止再重发，或者干等；回车没反应像是坏了。「步数用满」与「被截断」「报错」「被停止」在终止事件里分不出来。
- **改成**（2026-12-13，H1c）回合在跑时返回 `202 {queued:true,text}`，每个对话最多一条待处理输入，下一轮模型请求前作为普通用户消息交给模型，回合结束时仍有则立即开新回合；`DELETE …/pending` 撤回。`done`、`error` 带 `reason`（completed / limit / truncated / cancelled / failed）。界面：运行中可回车发送，输入框上方显示「待发送：…」与「撤回」；步数用完时消息下方显示「这一轮步数用完了，已先停下」与「继续」按钮。
- **影响** 直接调 `POST …/messages` 的客户端需要处理 202（没有 ndjson 流）。待处理输入只在 sidecar 内存里，重启后丢失（回合本身也随重启中断）。MCP 与命令行不走这条接口，不受影响。

### R-45 卡片「已存为歌单」从浏览器内存状态改为会话记录，歌曲卡片可带建议操作（H1d）

- **原来** `show_songs` 卡片上的「存为歌单」点完后，把 `会话:步骤` → 新歌单存在前端状态表 `showcase_saved`（`/api/state`），模型不知道用户点了什么；「播放全部 / 加入队列」更是纯本地。助手要建议存歌单，只能直接调 `create_playlist`/`add_to_playlist`（ask 模式弹审批，auto 模式不经用户同意就写）。工作区「撤销」也只改前端，对话里没有痕迹。
- **不合理** 模型之后的回答与用户的实际操作脱节；「建议存成歌单」要么多一次审批、要么先斩后奏；状态绑在这台机器的这个浏览器里，导出会话时也看不到；撤销了的歌单模型仍以为在。
- **改成**（2026-12-13，H1d）`show_songs` 新增 `actions`（建议操作，卡片上显示为主按钮，点了才执行）；用户在卡片上的每次点击与每次成功的撤销，写成会话里的隐藏用户记录（`POST …/notes`），下一次请求告诉模型；卡片的「已存为歌单」等状态读自这些记录（`chat.notes`，随 `GET …/sessions/{id}` 的 `notes` 恢复），前端 `showcase_saved` 状态不再读写。提示词改为：找到歌后优先用 `show_songs` 给建议操作，只有用户明确要求「直接存/直接加」才调写工具。
- **影响** 升级前已存的 `showcase_saved` 不迁移：旧会话里的卡片会重新显示「存为歌单」（再点一次会按重名规则新建一张带编号的歌单）。`/api/state/showcase_saved` 里的旧值留着不再用。外部 agent 与命令行的撤销不写会话。

### R-46 歌单广场没有启用平台时不再兜底写死网易云

- **原来** `views/PlaylistsView.vue` 用 `ref(settings.enabledByPriority()[0] || "netease")` 选平台：设置还没加载完、或没有启用任何平台时，页面照样去请求网易云的歌单；启用列表之后变了（设置晚到、当前平台被关掉）也不会跟着换。
- **不合理** 平台清单与开关以 sidecar 为准、前端不硬编码（硬规则），这里却在前端点名了一个平台；用户没启用它也会向它发请求，页面显示的平台与「启用平台」标签对不上。慢的旧请求还可能盖掉新选平台的结果。
- **改成**（2026-12-14）逻辑抽成 `composables/usePlaylistSquare.ts`（与 `useToplists` 同一做法）：没有启用平台时 `platform` 为空、不发任何请求，页面显示「还没有启用任何平台」与「去设置」入口；启用列表变化时，当前平台不在其中就切到第一个（或回到空）；只有最新一次请求的结果会写入。测试 `composables/usePlaylistSquare.test.ts`。
- **影响** 无接口变化；设置加载完之前显示加载中（`usePlaylistSquare` 的 `ready` 跟随 `settings.loaded`），不会闪出空状态，加载后自动选第一个启用平台。

### R-47 Tauri 调用全部收进 `platform.ts`，加守卫测试

- **原来** `stores/sidecar.ts` 直接 `import { invoke } from "@tauri-apps/api/core"`、`listen`；`stores/downloads.ts` 动态 `import("@tauri-apps/api/core")` 调 `scan_media_file`、`request_legacy_storage`。文档里把它们登记为“已知例外”。
- **不合理** 「Tauri 只走 `platform.ts`」是前端分层规则，例外一多就没有规则：浏览器与 vitest 里没有 Tauri，store 因此带着静态 `@tauri-apps` 导入（生产构建里也多一份非按需加载的依赖），测试要 mock 插件才能载入 store。
- **改成**（2026-12-14）`platform.ts` 新增 `sidecarInfo()`、`onSidecarEvents({changed, exited})`（返回取消函数，失败时返回空操作）、`scanMediaFile(path)`、`requestLegacyStorage()`，全部按需 `import()`，失败时静默/退化；两个 store 只调这些函数，非 Tauri 环境的 `VITE_SIDECAR_URL` 开发回退仍留在 `sidecar.ts`。守卫测试 `app/src/platformBoundary.test.ts`：`app/src` 里除 `platform.ts` 与测试文件外出现 `@tauri-apps/` 就失败。新函数的测试在 `app/src/platform.sidecar.test.ts`。
- **影响** 行为不变；今后新增 Tauri 命令、事件、插件都必须先在 `platform.ts` 封装。

### R-48 `/api/stream` 不再按平台 id 写分支，播放策略由平台表声明

- **原来** `api/media.go:handleStream` 里写着 `song.Source == "soda"`（必须先缓存再播）与缓存缺省扩展名 `soda → m4a、其余 → mp3` 两处平台 id 分支。
- **不合理** 平台能力的唯一来源是 `provider/musiclib.go` 的平台表；加一个同类（加密流）平台要去改 `media.go`，漏改就会走直通代理而播不出声。同名的假 provider 也会被误当作 soda。
- **改成**（2026-12-14）平台表新增内部字段 `stream StreamPolicy{CacheFirst, DefaultExt}`（soda：缓存优先、m4a；未声明：直通代理、mp3），provider 包的 `StreamPolicyOf(p)` 对外查询（`Fake` 也可声明，供测试）；`handleStream`/`serveCached` 只问策略。策略是内部字段，**不进** `/api/platforms`，契约快照不变。测试：`provider/stream_policy_test.go`（soda 的策略来自平台表、其余平台默认且只有一个缓存优先）、`api/stream_policy_test.go`（按声明走缓存/代理，同名 soda 的假 provider 未声明就代理，`mode=cache` 缺省 mp3）。
- **影响** 无接口与行为变化。

### R-49 删除授权模块与发布包混淆（开源化 P1）

- **原来** 第一次打开要用设备码（机器标识哈希；Android 由壳经 JNI 读 `ANDROID_ID`）换 Ed25519 签名的 `OT1` 激活码；未激活时业务接口一律 402，激活码按 basic/std/full 分档，缺 `download`/`export` 返回 403，缺 `hq` 时下载强制 MP3 128k，下载与导出执行时再独立验签；工具层有 `not_activated`/`feature_missing`。发布包用 garble 混淆 sidecar 与手机库、javascript-obfuscator 混淆前端，`verify-obfuscation.sh` 检查。
- **不合理** 用户决定 OpenTone 免费开源、不做付费（2026-12-14）。离线授权挡不住逆向、限时试用可靠改设备码续杯；测试源码里的签发私钥与内嵌公钥配对（见旧 wiki `platform/license.md` 的「已知风险」）；混淆拖慢构建、增加排错成本，开源后毫无意义。
- **改成**（2026-12-14，分支 `oss`）删除 `internal/license`、`cmd/opentone-license`、`/api/license/*`、`gated`/`feature` 闸（业务路由一律 `auth`，`toolGated` 改名 `toolAuth`）、下载队列的 `Authorizer`/`SetAllowHQ`、错误码 `unauthorized`/`not_activated`/`feature_missing`、日志里 OT1 的脱敏规则、Go 的 `OtSetDeviceSeed` 与 Rust 读 `ANDROID_ID` 的代码（`android_id.rs` 改名 `android_sys.rs`）、前端激活页与 `stores/license.ts` 及各处按功能禁用的按钮；去掉 garble、`garble-toolchain.sh`、前端混淆插件与依赖、`verify-obfuscation.sh`，CI 的 Go 版本改跟 `go.mod`。壳给不出 sidecar 地址时界面显示「本地服务没有启动」（原来由激活页兜着）。新测试 `api/routes_auth_test.go`：每条路由都包了 `s.auth`/`s.toolAuth`（扫源码）、不带口令一律 401、下载与导出不再有闸、「原始格式」保留源文件。
- **影响** 所有人都能用全部功能。旧版留下的 `license.ot1` 不再读取、不必清理；旧库里错误码为 `unauthorized` 的失败任务显示「下载失败：未授权」，重试即可。Android 正式签名密钥仍不能换（否则旧包无法覆盖升级）。

### R-50 内置平台移出主程序，平台全部由音源插件提供（开源化 P3）

- **原来** sidecar 经 `github.com/guohuiyuan/music-lib`（AGPL-3.0）内置十二个平台：`provider/musiclib.go` 的平台表、`search_*.go` 自写分页搜索与 music-lib 回退 / 熔断、汽水的原生下载与解密（下载阶段 `decrypting`）、`defaultDisabled`（apple、soda）；歌曲类型 `model.Song` 等也来自 music-lib；插件的 `@id` 不得与内置平台重名；歌词回退写死网易云、酷我、酷狗、QQ。
- **不合理** 开源版不能静态链接 AGPL 的库，平台接口也不该随主程序分发（用户 2026-12-14 定：直接删除、不保留自用版，平台改由用户导入的插件提供）。
- **改成**（2026-12-15，分支 `oss`）删掉平台表、自写搜索、回退与熔断、汽水原生下载 / 解密与 `decrypting` 阶段、`BuiltinIDs` 与插件重名检查（只剩保留名 `local`）；自写 `internal/model`（`Song`、`TopList`、`PlaylistCategory`，字段与 JSON 键与旧数据一致）；所有音源 `defaultEnabled` 为真；歌词回退改为按用户音源优先级取前 4 个其他音源（`FallbackLyrics` 多一个 `sources` 参数）；前端去掉三处写死的平台文字，搜索 / 榜单 / 歌单广场在一个音源都没有时显示「还没有音源 → 去导入音源」（`components/NoSources.vue`）；e2e 除 `plugins` 外每套环境装 8 个假目录音源，整个 e2e 不再联网。`go list -deps ./...` 里没有 music-lib。
- **影响** 没装插件时只能用本机已有的歌单、下载与 Agent 的非搜索功能；装上与旧数据同 id 的插件（如自用插件仓库里的 `netease`）后旧歌单的歌直接接上；没装的音源的歌仍在歌单里，播放时按换源规则找别的版本。数据库无迁移。

### R-51 外部 agent 也能把清单卡投到窗口（B1）

- **原来** `show_songs` 的 `Sources` 只有 `app`，外部 agent（MCP / 命令行）只能把歌名写成文字告诉用户；用户看到一堆字，点不了。放开 `show_songs` 又不行：它的结果属于对话（`tool_result` 落库、卡片状态读 `chat.notes`、点击经 `POST …/notes` 写隐藏记录、歌单行记 `user`）。
- **不合理** WorkBuddy / Claude Code 这类外部大脑当大脑时，OpenTone 是手和播放器，却没法把挑好的歌「摆」到窗口里让用户点；而「外部 agent 不得读用户的对话」这条边界（规则 4）本身是对的，不该为了呈现而拆掉。
- **改成**（2026-12-16，B1）新增只给 `mcp` / `cli` 的 `present_songs`（`Sources` 限定，`app` 仍用 `show_songs`）；入参与 `show_songs` 共用 `parseShowCard`（`song_refs` 1–50、`title`?、`note`?、`actions`? 最多 4 个）。经 `dispatchToUI` 下发 `songs.present`，载荷只有整首歌、标题、说明、校验过的 `actions`，**没有 session**（`dispatchToUI` 只对 `app` 带 `session`，对 mcp / cli 带 `by`）。窗口把它放进独立的 `app/src/stores/present.ts`，由 `app/src/components/PresentCard.vue` 用同一个 `SongsCard.vue` 画出来（App / Agent 两种模式可见，标题写「来自 外部 agent · <客户端名> / 命令行」）；呈现模式不读 `chat.notes`、不调 `chat.recordNote`、没有 note。卡片按钮仍走 `runCardAction`：用户点击才执行，下载 >10 首照旧确认；点击写入的歌单 / 加歌行记 `by`（`mcp:<客户端名>` / `cli`，经 `lib.as` 带 `X-OpenTone-Actor`），播放 / 队列进 `externalOrigin` 组。窗口没开 `ui_offline`、无回执 `ui_timeout`、窗口拒绝 `rejected`，文案沿用现有常量。wiki 规则 4 的措辞改为「会话只属于窗口里的对话」，同步写明只放开呈现。
- **影响** `app` 的工具清单仍是 33 个（`tools_list_app.golden` 与前端 33 个工具的视图表不变）；`mcp` / `cli` 最多从 30 个变为 31 个。`show_songs` 对 mcp 仍是 `unknown_tool`。前端新增 `app/src/stores/present.ts`、`app/src/utils/present.ts`、`app/src/components/PresentCard.vue` 与 `showcaseOfPresented`；`SongsCard` 支持 `present` 模式与 `by` 记名。测试：`sidecar/internal/api/tool_present_test.go`（三种来源可见性、离线、拒绝、超时、载荷与记名）、前端 `app/src/utils/present.test.ts`、`agent.test.ts` 的 `songs.present`、e2e `app` 套件 A14。

### R-52 支持 MCP Apps：声明了 UI 扩展的客户端把歌曲清单卡画在自己的对话里（W2）

- **原来** 外部 agent 只能把歌曲清单投到 OpenTone 窗口（B1）。WorkBuddy 5.12.3、ChatGPT Apps 这类支持 MCP Apps（SEP-1865）的客户端明明能在自己的对话里渲染界面，却只能看到一句文字回执，用户还得切回 OpenTone 窗口点按钮。
- **不合理** 用户与模型都在 WorkBuddy 里，卡片却出现在另一个窗口；不支持界面的客户端（Claude Code、Codex）又确实需要窗口卡。两件事不能互相顶替。
- **改成**（2026-12-17，W2，分支 `feat/mcp-apps`）sidecar 新增 resources 能力：`initialize` 声明 `resources`（`listChanged:false, subscribe:false`）；实现 `resources/list`、`resources/read`、`resources/templates/list`；资源只有一个只读 UI 资源 `ui://opentone/songs`（mime `text/html;profile=mcp-app`，自包含 HTML `sidecar/internal/api/mcp_apps_songs.html`，`go:embed`），不把任何用户数据做成资源。**按能力分叉**：`initialize` 的 `capabilities.extensions["io.modelcontextprotocol/ui"]` 带 `mimeTypes: ["text/html;profile=mcp-app"]` 时，`tools/list` 给 `present_songs`、`play`、`create_playlist`、`add_to_playlist`、`download_songs` 加 `_meta.ui.resourceUri = "ui://opentone/songs"`（同一 catalog，方案 B），`present_songs` 不投窗口而返回卡片结果（`structuredContent` 放卡片数据，`content` 放回执，`_meta` 两种写法都给）；没声明的客户端保持原样（窗口卡、无 `_meta`、B1 回执逐字不变，`ui_offline`/`ui_timeout`/`rejected` 照旧）。卡片经 `parent.postMessage` 跑 MCP Apps 协议：`ui/initialize` / `ui/notifications/initialized`、收 `tool-result`/`tool-input`/`tool-input-partial`/`tool-cancelled`/`host-context-changed`、发 `ui/notifications/size` 与 `size-changed`（宿主要靠它调 iframe 高度）；只有用户点击才发 `tools/call`，回调的是**现有工具**（`play` 的 now/append、`create_playlist`、`add_to_playlist`、`download_songs`），成功后用 `ui/update-model-context` 把回执写回模型上下文、`ui/message` 在对话里留一条可见回执。权限沿用：`allowWrite`/`allowDownload` 关掉时服务端在卡片数据里过滤 `actions` 并把 `permissions.{write,download}` 置 false（卡片据隐藏自带按钮、`dropped_actions` 照旧），即使硬发回调也被 `tools.Decide` 拒绝；>10 首下载确认与 `mcp:<客户端名>` 记名不变。卡片第一版纯文字（歌名/歌手/时长/音源），不加载外链封面（宿主 CSP 未验证）；不含令牌、路径、会话内容。stdio 桥在 sidecar 没运行时对 `resources/list`/`resources/templates/list` 也兜底回空清单。
- **影响** `mcp` 清单的工具数不变（仍最多 31 个），`tools_list_app.golden` 不变；`initialize` 对所有客户端多声明了 `resources`。新增 `sidecar/internal/api/mcp_apps.go`、`sidecar/internal/api/mcp_apps_songs.html`、`sidecar/internal/api/mcp_apps_test.go`（resources 内容与 mime、有/无 UI 扩展下 `present_songs` 与 `tools/list` 的差异、权限过滤、卡片回调的权限与记名、宿主流程脚本、HTML 自包含静态断言）。
- **原来**（W2 卡片的第一版，真机上跑通之后用户提的）卡片只有一排「播放全部 / 加入队列 / 存为歌单」，单首歌没法播，而应用里双击一行就播这一首，这是最自然的动作；模型另给 `actions` 时卡片又原样再画一遍「存为歌单《…》/ 播放这些歌 / 加入播放队列」，同样三件事出现两次；`present_songs` 在 UI 模式的回执写「已在客户端对话里向用户展示…」，可服务端只把结果交给了宿主，宿主画没画它根本不知道。
- **不合理** 一排里没有最自然的动作，反而把同一个动作画了两遍——表格越描越乱，用户看图第一句就是「按钮重复了一排」。回执打包票更糟：真机上宿主升级应用后 MCP Apps 目录没刷新，卡片没画，模型照着回执告诉用户「清单卡已经摆出来了」，用户看不到卡片、也猜不到该做什么。
- **改成**（2026-12-18，W2c，分支 `feat/mcp-apps`）三件事：
  1. **点一行播这一首**：卡片列表每一行是真正的 `<button>`（Tab 可达、回车/空格触发），悬停或键盘聚焦时行首浮出播放图标（纯 CSS 三角，不加载图片）。点击只发 `tools/call play {song_refs: [这一首], mode: "now"}`，与「播放全部」同一个工具、同一套 `tools.Decide` 与 `mcp:<客户端名>` 记名；`allowWrite` 关掉时卡片数据 `row_play: false`、行不可点，旧卡片硬发也被 `permission_off` 拒绝。卡片仍然自包含：`tools/call` 只有 `runAction` 一处，只由点击触发，没有自动播放。
  2. **一排按钮**：`sidecar/internal/api/tool_show.go:cardButtons` 在服务端合并——模型具名的建议（带歌单名的 `save_playlist`、`add_to_playlist`）顶掉卡片自带的同名按钮，光秃秃的 `play` / `queue` 就是卡片自带的那两个，`download` 是纯建议；合并结果拆成 `actions`（模型给的，带 `label`）+ `builtins`（卡片还要自己画的），另加 `play_button`、`row_play`、`actions_handle`。卡片按它画一排、同一个动作只出现一次；老载荷（没有 `builtins`）照旧。`show_songs` 的界面结果也带上 `builtins` / `actions_handle`，回执的 `suggested_actions` 数的是这一排实际的按钮数。卡片自带的「加入歌单」不再拿模型写的标题当歌单名：客户端卡片发 `card_default_playlist`，服务端按固定名「推荐歌曲」找/建歌单；窗口呈现卡的自带「存为歌单」同理用固定名。
  3. **回执不打包票**：UI 那条路的回执改为「已把清单发给客户端渲染「…」N 首。卡片上的按钮由用户点击才执行…如果用户说没看到卡片，请让他…在客户端里把 opentone 这个 MCP 服务重连一次以刷新 MCP Apps 目录，然后重新调用 present_songs。」字段只留 `shown` / `message`（没有 `suggested_actions`）与 `dropped_actions`；`present_songs` 的 UI 版描述同步。窗口那条路（没有 UI 头）逐字不变——它等的是窗口的回执。
- **影响** 真机上那一排重复消失，卡片上能直接点一首来播。`present_songs` 的 UI 回执文案变了（`TestMCPAppsCardReceiptDoesNotPromise`），卡片数据多了 `builtins` / `play_button` / `row_play` / `actions_handle`；`show_songs` 的界面结果多了 `builtins` / `actions_handle`，带具名建议时回执条数按合并后的算。`play` 与 `add_to_playlist` 的 schema 多了可选的 `builtins` / `card_default_playlist`（`add_to_playlist` 因此不再要求 `playlist_id`，改由「`playlist_id` 或 `card_default_playlist` 二选一」在调用处校验），`tools_list_app.golden` 随之更新；工具数与权限模型不变。新增测试：`TestCardButtonsMerge`、`TestMCPAppsCardRowsPlayOneSong`、`TestMCPAppsCardButtonsAreMergedOneRow`、`TestMCPAppsRowPlayCallsPlayWithOneSong`、`TestMCPAppsRowPlayFollowsWriteSwitch`、`TestMCPAppsCardReceiptDoesNotPromise`。wiki 的「MCP Apps」一节补了「排错：升级 OpenTone 后卡片不出现」。
### R-52 MCP 的工具错误改成结构化，参数拼错不再被当成「缺参数」

- **原来** `/api/tools/call` 早就有 `{ok:false, error:{code, message, hint}}`，但 `/mcp` 那条路（`sidecar/internal/api/mcp.go` 的 `rpcToolError`）只回一段中文文本加 `isError`。外部模型只能读中文猜怎么改：master 实测时把参数名写成 `song_ids`，拿回来的只有一句「缺少参数 song_refs，按工具说明补上再调用」，模型既不知道 `song_refs` 才是要补的，也不知道自己写错了哪个键。另外 `tools.Validate` 对 schema 里没有的键**静默忽略**——写错的参数名就这么没了，只留下「缺参数」。`tools/list` 也只给 `inputSchema`，模型不知道成功时结果长什么样。
- **不合理** 错误码本来就存在于工具层（`ToolError.Code`，`docs/TOOLS.md` 的错误码表），只是没走 MCP 这一站；拼错的参数名正是模型最容易自我纠正的地方，恰恰被吞掉了。没有 `outputSchema`，客户端也没法校验结果、模型只能从描述里猜字段。
- **改成**（2026-12-17，B3+B4，分支 `feat/mcp-protocol`）①失败的 `tools/call` 保持 `isError: true` 与原来的文本**逐字不变**，另在同一结果的 `_meta["opentone.io/error"]` 给出 `{ok:false, error:{code, message, hint, fix?}}`，字段与 `/api/tools/call` 的 `error` 同形；未知工具仍是 JSON-RPC `-32602`，`error.data` 里也带 `unknown_tool`。②`ToolError` 新增 `Fix`（`action`/`param`/`values`/`other`/`status`），`tools.Validate` 的缺参数、类型、枚举、未知参数都挂上它，`hint` 由它生成（拼错时是「缺少参数 song_refs，按工具说明补上再调用」，`fix.param = song_refs`）。③`tools.Validate` 改为拒绝 schema 之外的键（`invalid_args` + `fix.action = unknown_param`）；不限额外键的 schema 用 `additionalProperties: true` 声明，所以 `outputSchema` 本身不受影响。④`tools/list` 每个工具带手写的 `outputSchema`（`sidecar/internal/api/mcp_output.go`，不引 schema 生成库），描述 `structuredContent` 的形状，34 个工具一个不少。⑤协议版本认到 `2026-07-28`（`version.Negotiate` 改成按 `supported` 表判断，不认识的回退到表里最后一项），`2026-07-28` 只对齐握手、不实现它的新特性（去 `initialize`、`server/discover`、`resultType` 等，见 wiki）。
- **影响** 外部 agent 出错时能直接按 `code` 与 `fix` 纠正，WorkBuddy 这类只读文本的客户端看到的文本与此前一样；`/api/tools/call` 的 `error` 多出可选的 `fix`（契约快照 `tools_call_bad_args.golden` 因此有 diff）。参数名写错从此报 `unknown_param`/`missing_param` 而不是被默默忽略——有自定义脚本往工具里塞多余参数的要改掉。客户端报 `2026-07-28` 会收到 `2026-07-28`；报 `2025-11-25` 的（WorkBuddy 实测）一字不变。新增 `scripts/mcp-replay.sh`：起一个临时 sidecar，用脚本扮演客户端跑 initialize → tools/list → tools/call（含一次故意的 `song_ids` 错误）并检查 `_meta` 里的 `code`，顺带验五种协议版本。

### R-53 模型服务的上下文窗口多了一层「内置目录」，Key 也不再靠页面上手抄

- **原来** 模型服务的地址、模型名、上下文窗口全靠用户在表单里填；上下文窗口只按模型名查一张写死的表（`builtinContextWindow`）；设置导入要按环境变量名反查服务商（`DEEPSEEK_API_KEY` → 地址）时没有数据可查，只能让用户自己写一行 `XXX_BASE_URL`。
- **不合理** 服务商只有几十个、模型只有几百个，但名字、地址与环境变量名都是公开的、会变的；写死在代码里就每加一个服务商改一次代码，也回答不了「这个模型支持工具调用吗、上下文多大」。
- **改成**（2026-12-16，O1a）构建时从 models.dev 的 `api.json` 生成一份裁剪快照（`scripts/gen-model-catalog.py` → `sidecar/internal/agent/catalog/catalog.json`，`go:embed`，≤ 1 MB，MIT，署名进 `README.md`），内容是 OpenAI 兼容的服务商与它们的模型：`id` / `name` / `api` / `env` / `doc`，模型的 `id` / `name` / `tool_call` / `limit.context`；models.dev 里没有 `api` 的一方服务商由脚本里的小表补地址，另加 Ollama 与 LM Studio 两个本机条目。上下文窗口的查表顺序改为：用户设置 → 目录里该服务商该模型的 `limit.context` → 按模型名的旧表（保留作兜底）→ 兜底 131072。设置导入用它按环境变量名反查服务商与地址（`docs/wiki/platform/setup-import.md`）。
- **影响** 已知模型（如 DeepSeek）的上下文窗口按目录取值，可能比旧的写死表更准；表单与导入多了一个数据来源，但都不联网、不含任何 Key。`sidecar/internal/agent/compact.go:ContextWindow` 的签名不变，所有调用点不变。

### R-54 随包音源从「从不自动安装」改为「首次启动自动安装」

- **原来** 随安装包附带的 Jamendo（`plugin.Builtins()`，`origin` 为 `builtin`）只有用户在设置或首次启动引导里点「装上 Jamendo」才会装；全新安装打开后一个音源都没有，搜索、榜单、歌单广场先看到空状态。
- **不合理** 用户 2026-12-19 定了「开箱即用」：主程序不内置商业平台，但随包的这个 CC 音乐音源应当第一次打开就能搜、能播，而不是要用户先做一步配置。也不能每次启动都补装——用户卸载是明确的决定。
- **改成**（2026-12-19，O1f）sidecar 打开数据库后、监听前跑一次 `sidecar/internal/api/seed.go:Server.seedDefaults`：只有 `plugins` 表从来没有过任何行（`sidecar/internal/store/plugins.go:DB.PluginRowsEver`，卸载后的行也算）且没有任何订阅的库，才用与导入相同的 inspect → install 装上 `plugin.Builtins()`（记 `system`、`origin` `builtin`、默认启用）；其它情况只写 kv 标记 `defaults_seeded`，写过不再清，卸载后不会装回。安装失败不写标记，下次启动再试。应用默认开启（`boot.Start`），Go 测试直接 `api.New` 时默认关闭，e2e 与 `scripts/mcp-replay.sh` 用隐藏参数 `--no-default-sources` 关闭（`welcome` 套件除外）。首次启动引导的出现条件不再把 `builtin` 插件算成用户自己的配置，引导照旧出现。
- **影响** 全新数据目录第一次启动后 `/api/plugins` 与 `/api/platforms` 就有启用的 Jamendo，卸载后重启不再出现。没有数据库迁移；老库（有过插件或订阅）不会被补装。文档与引导文案同步改写；`CLAUDE.md` 硬规则里「不自动安装」一句随之更新。

### R-55 一个插件带多个音源，安装与管理按插件

- **原来** 一个 `// ==OpenTonePlugin==` 文件只能是一个音源，插件 id 就是音源 id：装三个同一家平台的音源就要写三个文件、装三次，设置页三张卡、卸载三次；它们共用的签名、请求封装和设置只能各抄一份。反过来，用户想「一个音源包」一起升级也做不到。
- **不合理** 同一来源的多个音源本来就是一个整体：同一份代码、同一批网站、同一个版本；逐文件管理只是把实现细节漏给了用户。歌曲里的 `source`、歌单、映射、下载记录又都按音源 id 存，不能为了合并管理而改 id、迁移数据。
- **改成**（2026-12-19，分支 `feat/plugin-sources`）文件格式新增 `@api 2`：插件头（id、名字、版本、作者、主页、更新地址）下可以写多个 `// ==OpenToneSource==` 段，每段有自己的 `@id`、`@name`、`@hosts`、`@description`、设置项与能力；第一个音源段之前的代码是共用前置代码，会先在每个音源的沙箱里执行。每个音源仍是独立沙箱（自己的 VM 池、hosts 白名单、`ot.store` 前缀、设置分节），音源 id 全局唯一。安装、升级、启停、卸载按插件：装一个插件带来一批音源，升级可以增删音源，新增的默认启用，删掉的清掉它的 `ot.store` 与设置。冲突按音源 id 判：新插件的音源 id 撞上另一个多音源插件或订阅插件就拒绝；撞上已单独安装的旧单音源插件（`@api 1`，音源 id = 插件 id）则接管——旧插件软删、删文件，但设置、`ot.store` 与 `platforms` / `platformOrder` 里的位置保留，新插件接着用。`@api 1` 单音源插件与已有用户数据完全照旧，不需要迁移。数据库迁移 13 给 `plugins` 加 `sources` 列（旧行读出按单音源处理）；`plugin.Info` / `Preview` / 订阅与批量导入结果加音源清单；新增 `GET/PUT /api/plugins/{id}/sources/{sid}/settings`，多音源插件的旧设置路由返回 400 并提示带音源；`provider.Info` 加 `pluginId`；AI 工具输出加 `sources` / `added_sources` / `removed_sources` / `takeover`；设置页一张卡一个插件、卡内逐音源一行，安装 / 批量导入 / 订阅确认框逐个列出音源与网站。
- **影响** 用户可以一次装、一次升、一次卸一组同源音源；旧单音源插件、旧库、旧歌单、旧设置与 `ot.store` 数据都不受影响。随包的 Jamendo 仍是 `@api 1`。多音源插件的顶层 `settings` 为空数组（设置在各自音源下），读旧路由会拿到 400；前端 `PluginInfo.sources`、`Preview.sources` 等字段由后端总是给出。冲突与接管只在管理器里判（音源 id 索引），没有另建表。

### R-56 WorkBuddy 里歌曲列表更多地以卡片出现（A+B+C）

- **原来** WorkBuddy（声明了 MCP Apps UI 扩展）里，模型全程用文字列专辑和 45 首歌：`present_songs` 的说明延迟加载、没被模型看到，整单读取工具的结果从不画卡，`play` 在 UI 会话也只回 `count/mode/now_playing` 的小回执。
- **不合理** 用户明确要「列出来」「播放这个专辑」时，客户端支持画卡片却看不到可点的歌单；只有模型主动调用 `present_songs` 才有卡，而较弱的模型未必会调。
- **改成**（2026-12-20，分支 `feat/card-lists`）三处：A. UI 会话里 `get_album_songs`、`get_playlist_songs`、`get_toplist_songs`、`get_my_playlist` 直接返回卡片，模型那份 JSON 不变，卡片只补 `title`（拿不到真名时用「专辑曲目 / 歌单 / 榜单 + 平台名」）、`permissions`、`row_play`、`play_button`、`actions_handle`，不重复 `songs`；描述补一句「结果会自动画成卡片，不要再用 present_songs 展示同一份」。B. `initialize` 的 `instructions` 按会话 UI 能力分叉：UI 会话让模型用 `present_songs` 画卡片、整单读取已自动成卡；其它客户端仍是投 OpenTone 窗口。C. UI 会话的 `play` 也返回卡片，列出这次入队的歌（按 `song_refs` 顺序）、标题、`current`（now 时的 `start`），不放播放全部 / 加入队列按钮，行点击仍从该行再播整单。
- **影响** 声明 UI 扩展的客户端在「列专辑 / 歌单 / 榜单 / 我的歌单」和「播放」时都能直接看到可点的歌曲卡片；非 UI 会话（Claude Code 等）的描述、结果与 outputSchema 逐字节不变。`uiCatalogTools` 从「卡片能调的工具」扩成「带卡片 `_meta` 的工具」，多出的四个只读工具同属 read 风险，权限仍由 `tools.Decide` 与 `[mcp]` 开关判定。
