---
title: 启动
summary: 启动、sidecar 拉起与就绪、主口令、壳守护与重启、界面的启动加载序列，以及首次启动引导的出现条件与关闭。没有激活与授权：装上就能用全部功能。
code:
  - app/src/stores/welcome.ts
  - app/src/ui/WelcomeGuide.vue
  - app/src-tauri/src/desktop.rs
  - app/src-tauri/src/lib.rs
  - app/src-tauri/src/embedded.rs
  - sidecar/internal/boot/boot.go
  - sidecar/cmd/opentone-sidecar/main.go
  - sidecar/internal/api/server.go
  - app/src/App.vue
  - app/src/stores/sidecar.ts
related: [business/downloads-export.md, business/settings-data.md, platform/api-conventions.md, glossary.md]
updated: 2026-12-18（O1d：首次启动引导）
---

# 启动

## 是什么 / 用户看到什么

用户打开 OpenTone：Tauri 壳在后台拉起本地服务 sidecar，界面向壳要到 sidecar 的地址和口令，然后直接进入应用。**没有激活、没有设备码、没有功能分档**：所有功能（下载、高音质、导出、Agent）对所有人开放。授权模块在 2026-12-14 开源化时整体删除，旧版留下的 `license.ot1` 文件不再被读取，也不需要清理。

## 规则

1. sidecar 每次启动随机端口、随机主口令；口令只在内存里，重启即失效。只监听 `127.0.0.1`。除 `/healthz` 外，所有 `/api/*` 都要主口令（`sidecar/internal/api/server.go:Server.auth`），外部 agent 的受限凭证只能走 `/mcp` 与 `/api/tools*`（`sidecar/internal/api/agent_cred.go:Server.toolAuth`，D-31）。
2. sidecar 监视自己的 stdin：壳退出（stdin 关闭）它就自行退出，不留孤儿进程（`sidecar/internal/api/server.go:WatchStdin`）。
3. sidecar 意外退出时壳自动重启它**一次**（`restart_used` 标志），并用事件 `sidecar://restarted` 把新地址推给界面；再挂就发 `sidecar://error` / `sidecar://exited`，界面把 `alive` 置 false。主动退出（`kill_sidecar`）时先把 `restart_used` 置位，避免被再拉起。
4. 壳给不出 sidecar 地址时（`sidecar_info` 失败），界面只显示「本地服务没有启动，请退出 OpenTone 再重新打开」（`app/src/App.vue` 的 `startFailed`）；之后若壳的重启事件带来地址，自动恢复并开始加载。
5. 界面拿到地址后只做一次启动加载（`app/src/App.vue:bootstrapApp`）：界面模式、平台与配置、下载事件、agent 指令通道，以及并行读歌单、播放队列、映射和黑名单。读库失败只提示一次，不阻塞界面。同一个启动序列里调 `useWelcomeStore().check()` 判断要不要显示首次启动引导（[设置项与数据位置](settings-data.md) 的 `welcome_done`）。
6. **首次启动引导（O1d R7）**：仅在「没有已安装插件、没有本地音乐文件夹、没有模型服务、kv `welcome_done` 未设」四项同时成立时出现；判断在界面（`app/src/stores/welcome.ts:welcomeNeeded` 是纯函数，有 vitest），读的是 `/api/plugins`、`/api/local`、`/api/agent/config` 与 `GET /api/state/welcome_done`。sidecar 没有回答时不显示，避免盖住一个能用的窗口。关闭（「跳过」或「进入」）写 `welcome_done=true`；设置 →「后台服务」里的「重新打开首次启动引导」只把 `open` 置真，不再改 kv。
7. 引导内容自上而下：一句说明、导入配置控件（复用 `SetupImportControl`，最显眼）、把 `~/Music` 加为本地音乐文件夹（Android 不显示；目录不存在不显示，加入后走现有扫描并显示首数）、装上 Jamendo、模型（本机探测 + 服务商卡片，复用 `SetupGuide`）、已在用别的 AI 客户端（`/api/mcp/clients` 探到才显示，一键接入沿用现有确认流程）、跳过。每项完成后显示已完成；≤640px 单列底部面板（[phone-shell.md](../platform/phone-shell.md)）。
8. 上次退出时没下完的下载/导出，这次启动在 `Queue.load` 里被标成「中断」错误，界面弹一条提示，可一键全部重试（见 [downloads-export.md](downloads-export.md)）。

## 流程

```mermaid
sequenceDiagram
  participant S as 壳（Tauri Rust）
  participant G as sidecar（Go）
  participant U as 界面（Vue）
  S->>G: 启动子进程 --port 0
  G-->>S: stdout 首行 {"event":"ready","url","token"}
  U->>S: invoke sidecar_info
  S-->>U: url + token
  par 启动加载（bootstrapApp）
    U->>G: 平台与配置（settings.init）
    U->>G: 歌单（library.init）
    U->>G: 播放队列（player.restore）
    U->>G: 映射（sourceMap.refresh）与黑名单
    U->>G: SSE /api/events 与 /api/agent/events
  end
```

移动端没有子进程：壳在进程内调 Go 库 `OtStart`（根目录 = 应用数据目录，`RootDir` 非空），之前先用 `OtSetPublicMusicDir` 告诉它系统音乐目录；这条路径同样返回 `{url, token}`，界面之后的流程完全一样。

## 代码地图

| 职责 | 文件 | 关键函数 / 类型 |
|---|---|---|
| 桌面拉起与守护 sidecar | `app/src-tauri/src/desktop.rs` | `app/src-tauri/src/desktop.rs:spawn_sidecar`、`app/src-tauri/src/desktop.rs:kill_sidecar`、`app/src-tauri/src/desktop.rs:watch_child`、`app/src-tauri/src/desktop.rs:parse_ready` |
| 壳对界面的接口 | `app/src-tauri/src/lib.rs` | `app/src-tauri/src/lib.rs:sidecar_info`、`app/src-tauri/src/lib.rs:start_backend`、`app/src-tauri/src/lib.rs:SidecarInfo` |
| 手机进程内启动 | `app/src-tauri/src/embedded.rs`、`app/src-tauri/src/android_sys.rs` | `app/src-tauri/src/embedded.rs:start`、`app/src-tauri/src/android_sys.rs:public_music_dir` |
| 启动 / 停止本地服务 | `sidecar/internal/boot/boot.go` | `sidecar/internal/boot/boot.go:Start`、`sidecar/internal/boot/boot.go:Stop`、`sidecar/internal/boot/boot.go:Options`、`sidecar/internal/boot/boot.go:Ready` |
| 命令行入口（首行 ready JSON） | `sidecar/cmd/opentone-sidecar/main.go` | `sidecar/cmd/opentone-sidecar/main.go:main` |
| 监视 stdin、路由与口令 | `sidecar/internal/api/server.go` | `sidecar/internal/api/server.go:WatchStdin`、`sidecar/internal/api/server.go:Server.auth` |
| 界面启动序列 | `app/src/App.vue` | `app/src/App.vue:bootstrapApp` |
| 首次启动引导 | `app/src/stores/welcome.ts`、`app/src/ui/WelcomeGuide.vue` | `welcomeNeeded`、`useWelcomeStore.check`、`close`、`reopen` |
| 取 sidecar 地址与重启事件 | `app/src/stores/sidecar.ts` | `app/src/stores/sidecar.ts:useSidecarStore` |

## 设计取舍

- **不做授权**：OpenTone 免费开源，没有激活、设备码、功能分档与付费。

## 改动时注意

- 新增接口用 `s.auth(...)` 注册；要让外部 agent 的受限凭证也能调，只能挂在 `/api/tools*` 或 `/mcp` 下（`toolAuth`）。
- 新增启动时的加载放进 `app/src/App.vue:bootstrapApp`，它只执行一次。
- 改了接口响应后跑契约快照：`cd sidecar && go test ./internal/api -run Contract -update`。
