# opentone sidecar

Go sidecar for opentone：运行用户导入的音源插件，在 `127.0.0.1` 上提供本地 HTTP JSON API。

## 启动

```bash
go run ./cmd/opentone-sidecar --port 0
```

参数：

| 参数 | 默认 | 说明 |
|------|------|------|
| `--port` | `0` | `0` = 随机端口 |
| `--token` | 自动生成 | API 鉴权 token |
| `--config` | `os.UserConfigDir()/opentone/config.toml` | 配置文件（0600） |
| `--data` | `os.UserCacheDir()/opentone` | 试听缓存与日志（`logs/sidecar.log`）。桌面默认的数据库不在这里，而在 `os.UserConfigDir()/opentone/opentone.db`（macOS：`~/Library/Application Support/opentone/`）；显式给 `--data` 时数据库也放在 data 目录 |

启动成功后 **stdout 第一行** 为：

```json
{"event":"ready","url":"http://127.0.0.1:PORT","token":"..."}
```

之后日志走 stderr。stdin 关闭时进程退出。鉴权：`X-Token` 头或 `?token=`（给 `<audio src>`）。`/healthz` 免 token。

## 接口一览

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/healthz` | 健康检查 |
| GET | `/api/platforms` | 音源（平台）列表、能力与是否默认启用；音源全部是用户导入的插件，另有本地音乐 `local` |
| GET | `/api/search?q=&platforms=&page=&pageSize=` | 并发搜索（每平台 12s，成功结果缓存 5 分钟）→ `{results:[…]}` |
| GET | `/api/search?…&stream=1` | 同上，NDJSON：每个平台一返回就写一行结果，末行 `{"done":true}` |
| POST | `/api/match` | body `{song, exclude?, refresh?}` → `{candidates:[{song,score}], matchedAt}`；只搜已启用平台，候选存表 7 天（同时最多 4 个） |
| GET | `/api/toplists?platform=` · `/api/toplists/songs?platform=&id=` | 榜单与榜单歌曲 |
| GET | `/api/playlists/{search,recommend,categories,category,songs}` | 歌单：搜索 / 推荐 / 分类 / 分类下歌单 / 歌曲 |
| GET | `/api/albums/{search,songs}` | 专辑搜索与歌曲 |
| POST | `/api/lyrics` | body `{song}` → `{lrc[,from,fromSong]}`（本平台没有带时间轴的歌词时跨平台找） |
| POST | `/api/url` | body `{song}` → `{url,preview}` |
| GET | `/api/stream?s=<b64url song>&token=` | 播放代理（Range）/ 转码缓存 / 先缓存再播（音源声明 `cacheFirst`）；`mode=cache` 强制缓存 |
| GET | `/api/cover?u=&token=` | 封面代理（供取色） |
| POST | `/api/downloads` | body `{song}` → `{id}`；已完成且文件在则 `{id,exists:true}`；正在排队/下载则返回那条任务的 id |
| GET | `/api/downloads` · `/api/exports` | 下载 / 导出任务列表 |
| POST | `/api/downloads/{id}/retry` · `/api/downloads/{id}/notified` | 重试；标记结果已通知 |
| DELETE | `/api/downloads/{id}?deleteFile=1` | 移除记录；可选删文件 |
| POST | `/api/exports` | 批量转码导出（需要 ffmpeg） |
| GET | `/api/events?token=` | SSE：`snapshot` `{downloads,exports}`，之后 `task`（完整任务，`kind` 区分）与 `removed` `{id}` |
| GET/PUT | `/api/config` | `{downloadDir,downloadFormat,mp3Bitrate,writeLrc,embedLyrics,platforms,platformOrder,autoConfirm,autoConfirmHours,localFolders,mcp}`；`autoConfirm` / `autoConfirmHours` 默认 false / 24（1–720）；PUT 可只传要改的字段 |
| GET · POST/PUT/DELETE | `/api/library` · `/api/library/playlists…` | 用户歌单：GET 读整份；写按操作（建 / 改名 / 加歌 / 移除 / 排序 / 删），见 wiki `business/library.md` |
| GET · POST/PUT/DELETE | `/api/plugins…` | 音源插件：列表、安装预检（inspect）与安装、启停、卸载、重新加载、设置项，见 `docs/PLUGIN-API.md` |
| GET · POST | `/api/local` · `/api/local/scan` · `/api/local/tracks` · `/api/local/cover/{id}` | 本地音乐库：状态、重新扫描、列表、封面，见 wiki `business/local-library.md` |
| GET/POST/DELETE | `/api/history` | 最近播放 |
| GET · POST/DELETE | `/api/blacklist` · `/api/blacklist/keywords` · `/api/blacklist/songs` | 黑名单。GET 与每次增删都返回 `{keywords, songs:[{id,source,name,artist}]}`；过滤 `/api/search`、`/api/match`、`/api/substitute` |
| GET/PUT | `/api/state/{key}` | 界面状态键值（`player`、`player-prefs`） |
| GET/PUT/DELETE | `/api/source-maps` · POST/DELETE `/api/source-maps/pending` | 正式映射与待映射。PUT 同时删掉该歌的试用与待映射 |
| POST | `/api/substitute` | body `{song}` → `{kind, song?, candidates, matchedAt}`，`kind` 为 `mapped` / `trial` / `substitute` / `none` |
| GET · POST · DELETE | `/api/source-maps/trials` · `/api/source-maps/trials/confirm` | 试用列表；`{key}` 转正式映射；`?key=` 删除并回到待映射 |
| GET | `/api/source-maps/search?q=&recent=1&limit=50` | 在映射 / 试用 / 待映射里按歌名或歌手搜索 |

Song 为 `internal/model.Song` 的 JSON（含 `source`），可另带 `platform`。GET 里用 base64url(JSON)。

## 构建

```bash
../scripts/build-sidecar.sh              # host
../scripts/build-sidecar.sh desktop      # mac arm/amd + windows amd64
../scripts/build-mobile-lib.sh host      # 进程内库（开发机）
../scripts/build-mobile-lib.sh android   # 需 ANDROID_NDK_HOME；仅 arm64-v8a
```

桌面产物：`app/src-tauri/binaries/opentone-sidecar-<triple>[.exe]`。  
移动端：`app/src-tauri/mobile-libs/`（`OtStart` / `OtStop` C ABI，见 `sidecar/mobile`）。

## 测试

```bash
go vet ./... && go test ./...
```
