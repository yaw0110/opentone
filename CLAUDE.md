# OpenTone

本机运行的开源音乐播放器（桌面 Mac + Android）：播放、下载、搜索规则与音乐 agent。**主程序不内置任何商业音乐平台**；在线音源由用户导入的 JS 音源插件提供，另随安装包附带一个开源免费（CC 授权）的 Jamendo 音源（首次启动自动安装并启用，只做一次；卸载后不会装回；公开的公用 `client_id` 可换成自己的）。许可证 GPL-3.0。

**接手先读 [`docs/wiki/README.md`](docs/wiki/README.md) 与 [`docs/wiki/INDEX.md`](docs/wiki/INDEX.md)**：业务流与代码的对应、平台工程设计、agent 工程设计都在 wiki 里，按“改 X 读哪页”找到要读的页面再动手。

## 架构

```text
app/src/        Vue3 + Pinia UI；所有后端调用只走 api.ts，Tauri 插件只走 platform.ts
  styles/       tokens.css 设计令牌（三套主题只是三组变量）+ base.css 通用类；其余样式写在各组件 scoped 里
  ui/           Icon、SongList（全应用唯一的歌曲列表）
  stores/       player / library / downloads / sourceMap / settings / sidecar / toast / blacklist / ui / chat / agent / workspace / plugins / local
  utils/        queue + queueOrigin（播放队列与来源分组）、lrc、events（/api/events）、agentChannel（/api/agent/events）、agentStream / toolSteps / resultView / cardActions（agent 界面）…
app/src-tauri/  Tauri 薄壳：桌面起 sidecar 子进程，移动端进程内 OtStart
sidecar/        Go 本地 HTTP API（仅 127.0.0.1，X-Token 鉴权）
  internal/api       路由按域分文件：search（含流式、rank、pages）/ substitute（换源决策）/ catalog（泛型）/ media /
                     downloads（含 /api/events）/ userdata / blacklist / sourcemap / plugins / local
  internal/rank      搜索结果的打分、排序与去重合并（前端只按返回的 rank 组装，不自己排）
  internal/provider  音源层：Provider 接口与注册表；换源打分、歌词回退
  internal/plugin    音源插件运行时（goja 沙箱、宿主接口 ot.*、安装与设置）
  internal/model     Song / TopList / PlaylistCategory（JSON 键是存储格式，不改名）
  internal/local     本地音乐：文件夹扫描进 local_tracks，作为唯一的内置音源 local（有 localFolders 才注册）
  internal/netguard  替插件发请求时拒绝本机与内网地址
  internal/sse       下载事件与 agent 指令共用的 SSE
  internal/download  下载与导出共用的队列、校验（事件走 internal/sse）
  internal/store     SQLite：迁移只追加（PRAGMA user_version）、软删与 *_by、守卫测试
  internal/tools     agent 工具注册表（风险、来源关卡、两份结果）；internal/agent 回合循环与会话记录；internal/agent/provider 模型客户端；
                     internal/agent/catalog 内置的服务商目录（models.dev 快照，scripts/gen-model-catalog.py 生成）
  internal/setup     设置导入的识别器（插件、插件清单、zip、.env / LiteLLM / agent.toml → 插件与模型服务）与暂存；
                     internal/api/setup.go 是 POST /api/setup/inspect 与 /api/setup/apply（只认主令牌）
  internal/mcpbridge MCP 桥；internal/logsink 日志落盘与脱敏；internal/rules 过滤规则
docs/           wiki/（现状的活文档，见上）；PLUGIN-API.md 写插件的指南、PLUGIN-SPEC.md 插件规格、TOOLS.md agent 工具清单；
                DEFECTS.md 缺陷台账、REBUILD.md 重构记录（只追加）；MULTI-PLATFORM.md 多端构建
```

「哪首歌、哪个版本、排第几」的规则（换源门槛与优先级、黑名单、搜索排序）只写在 sidecar；前端只管交互状态与展示。

## 硬规则

- 主程序不收集平台 Cookie 或账号，也不内置任何商业音乐平台（不要再引入平台接口库；新平台 = 写一个音源插件）。唯一允许硬编码随包附带的是开源免费的音乐平台音源——目前只有 Jamendo（CC 授权音乐，`jamendo-cc.js` 嵌进 sidecar，首次启动自动安装并启用，只做一次，用户可停用或卸载；公用 `client_id` 可替换）；不得借此附带任何商业平台插件。用户为音源插件填写的凭证（插件设置项）只存本机 `plugin-settings.json`，不进数据库、日志、会话导出，不给模型看（见 `docs/PLUGIN-SPEC.md` §5.1）。
- 不静默换源：自动换源的版本先进试用、当场提示可拒绝；只有用户在设置里开启「自动确认」后，试用到期才自动转为映射；下载仍须有正式映射。
- 平台（音源）列表与开关以 sidecar 为准（`/api/platforms` + `config.toml`），前端不硬编码平台 id。
- 没有授权与付费：不要再加激活、设备码、功能分档或发布包混淆。
- Android 签名密钥库与口令永不提交、不打印、不重建（换密钥后装着旧包的手机无法覆盖升级）。
- 样式只用 `tokens.css` 里的变量；不写死颜色，不写 `[data-theme]` 选择器去覆盖组件。
- 修缺陷先写能复现的测试，再记入 `docs/DEFECTS.md`（现象、复现、三个方案、采用方案）；改掉不合理的旧逻辑记入 `docs/REBUILD.md`。
- **业务数据删除一律软删**（`deleted_at` / `deleted_by`），父子一起级联；软删的数据不恢复，再次添加是新行；只有 `source_maps` 物理删除（删下载时勾选的音频与歌词文件也物理删除）。谁改的记在行上（`created_by / updated_by / deleted_by` = 会话 id 或 `user` / `mcp:<客户端>` / `cli` / `system`），不建变更日志表。`sidecar/internal/store` 的守卫测试禁止新写 `DELETE FROM`。详见 `docs/wiki/platform/data-store.md`。
- **改代码的同一个提交里改 wiki**（行为、规则、默认值、接口、表结构变了就改对应页面），提交前跑 `scripts/wiki-check.sh`。

## 常用命令

```bash
# 测试（改完都要跑）
cd sidecar && go vet ./... && go test -race ./...
cd app && npx vue-tsc --noEmit && npx vitest run
# 改了接口的响应：cd sidecar && go test ./internal/api -run Contract -update，然后看 testdata/contract 的 diff 是否都是有意的
# 改了 wiki 或挪了代码：scripts/wiki-check.sh（检查 wiki 里引用的路径与符号都还在）
# 改了界面行为 / 发版前：scripts/e2e/run.sh（浏览器端到端，双内核，约 20 分钟，不联网；用法见 scripts/e2e/README.md）

# 纯浏览器调界面（不经 Tauri）：先手动起 sidecar，再让 vite 指过去
cd sidecar && go run ./cmd/opentone-sidecar --port 18765 --token dev
cd app && VITE_SIDECAR_URL=http://127.0.0.1:18765 VITE_SIDECAR_TOKEN=dev npm run dev
# 注意：vite 必须在 1420 端口（sidecar 的 CORS 只放行它）；sidecar 的 stdin 关闭就会退出，后台跑要 `tail -f /dev/null | …`
# 给 sidecar 传 --config / --data 指到临时目录并改掉下载目录，否则测试下载会落进真实的下载目录

# 写音源插件时逐项检查它（对真实接口调用）
cd sidecar && go run ./cmd/opentone-plugin-check -q 晴天 /path/to/plugin.js

# Mac 打包（beforeBuildCommand 会先 go build 编 sidecar，再 vite build）
cd app && npm run tauri -- build --bundles app,dmg
```

## 构建与发版

步骤、检查与取舍见 [`docs/wiki/platform/build-release.md`](docs/wiki/platform/build-release.md)；Android 的环境与签名见该页「Android」一节。要点：

- 版本号四处同改：`app/package.json`、`app/src-tauri/tauri.conf.json`、`app/src-tauri/Cargo.toml`（及 `Cargo.lock` 里的 `opentone`）、`sidecar/internal/version/version.go`。Android 的 `versionName` / `versionCode` 由 `tauri.conf.json` 的 `version` 生成，不要另外写。
- 发版前把生产前端在浏览器里逐页点一遍：`E2E_SIDECAR_BIN=<包里的 sidecar> scripts/e2e/run.sh prod`。
- zip 要去掉扩展属性：`ditto -c -k --norsrc --noextattr --noacl --keepParent OpenTone.app OpenTone_<ver>_aarch64.app.zip`。

## 已知坑

- dmg 打包报 `hdiutil: couldn't unmount … 资源忙`：先退出 OpenTone，`hdiutil detach` 残留的 `rw.*.dmg` 后重打。
- 屏幕锁定时 Tauri 的 `bundle_dmg.sh` 会因 Finder AppleEvent 超时失败：只打 `--bundles app`，dmg 用 `hdiutil create -volname OpenTone -srcfolder <含 OpenTone.app 和 /Applications 软链的目录> -format UDZO` 生成。
- 应用只做 ad-hoc 签名、未公证：别的机器首次打开需「系统设置 → 隐私与安全性 → 仍要打开」。
- 桌面目前只出 Apple 芯片包；Windows 需在 Windows 上打 NSIS。
- Gradle 去拉 Maven 时如果经过系统代理会卡死：打包前 `unset http_proxy https_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY all_proxy`，或配可用的镜像。
- AGP 发现缺 SDK 组件会自己去下，经常卡住。缺包先用 `sdkmanager` 装好（NDK 27.2.12479018、对应 build-tools 和 platform）再打包。
- Android 模拟器用 `-gpu host`；debug 与 release 签名不同，切换要卸载重装（清数据）。
