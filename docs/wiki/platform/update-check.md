---
title: 检查更新
summary: 应用每周问一次 GitHub 最新 Release；有新版本时提示，由用户选「下载 / 更新内容 / 跳过这个版本」或关掉（下次启动再提醒）；设置「版本与更新」里手动检查与开关。只检查，不自动下载或安装。
code:
  - sidecar/internal/update/update.go
  - sidecar/internal/api/update.go
  - app/src/stores/update.ts
  - app/src/views/SettingsView.vue
  - scripts/e2e/suites/update.mjs
related: [platform/build-release.md, business/settings-data.md, platform/testing.md]
updated: 2026-12-24（新增）
---

# 检查更新

## 是什么 / 用户看到什么

- 启动约 8 秒后，如果 GitHub 上有比当前更新的正式版本（且用户没跳过它），右下角出现一条常驻提示「OpenTone x.y.z 已发布（你现在用的是 …）」，三个按钮：
  - **下载安装包 / 下载 APK**：在浏览器里打开本平台的安装包（Apple 芯片 Mac → `.dmg`，没有 dmg 时 `.app.zip`；Android → `.apk`）；其它平台没有包，按钮是「打开发布页」。
  - **更新内容**：到设置「版本与更新」，看更新说明和替换方法。
  - **跳过这个版本**：这个版本不再提醒；更新的版本出来会再提醒。
  - 直接关掉提示 = 以后再说：本次运行不再提，下次启动再提醒。
- 设置「版本与更新」：当前版本、上次检查时间、「自动检查更新」开关（默认开）、「检查更新」按钮（开关关着也能用）、查到的新版本与更新说明、下载 / 打开发布页 / 跳过这个版本（跳过后变成「不再跳过」）、检查失败的原因。
- 应用**不会**自己下载或安装：Mac 包未公证、Android 要用户点安装，替换由用户完成（歌单与设置在数据目录里，换应用不受影响；Android 同签名覆盖安装保留数据）。

## 代码在哪

| 部分 | 位置 |
|---|---|
| 取最新 Release、比版本、挑本平台的包、只认 GitHub 链接 | `sidecar/internal/update/update.go:Fetch`、`sidecar/internal/update/update.go:Newer`、`sidecar/internal/update/update.go:PickAsset` |
| 什么时候该问 | `sidecar/internal/update/update.go:Due` |
| 接口与存储 | `sidecar/internal/api/update.go:Server.handleUpdateCheck`、`sidecar/internal/api/update.go:Server.updateState` |
| 开关 | `sidecar/internal/config/config.go:File.AutoCheckUpdates`（`config.toml` 的 `checkUpdates`） |
| 定时、提示、用户的选择 | `app/src/stores/update.ts:useUpdateStore` |
| 设置页一节 | `app/src/views/SettingsView.vue`（`#update`） |

## 规则

- **是否到期、是否算新版本由 sidecar 定**，前端只按 `notify` 提示。前端启动 8 秒后调一次 `POST /api/update/check`，之后每 6 小时一次（`UPDATE_FIRST_MS` / `UPDATE_EVERY_MS`）；sidecar 只在自动检查开着且到期时才真去问 GitHub：上次成功满 7 天（`sidecar/internal/update/update.go:Interval`，手动检查也算一次），或上次失败满 1 小时（实际在下一次 6 小时的定时里重试）。`{"force":true}` 是用户点「检查更新」，总会去问。
- 只认 GitHub `releases/latest`（不含草稿与预发布）；标签须形如 `v1.2.3`。比较只看三段数字。
- 打开的链接只能是 `https://github.com/…`（发布页与包的下载地址），别的一律丢掉；更新说明截到 4000 字、按纯文本显示。
- 一次失败不清掉上次查到的新版本：界面同时显示失败原因和已知的新版本。
- 跳过只记一个版本号；跳过的版本在设置里仍显示（标「已跳过」），只是不再弹提示。
- 手动检查的结果只在设置页显示，不再弹提示。

## 数据

- `config.toml` 的 `checkUpdates`（缺省为开）。
- kv `update.last`：上次尝试时间、上次成功时间、查到的版本、失败原因；kv `update.skip`：跳过的版本。
- 发给 GitHub 的只有一个匿名 GET（`User-Agent: OpenTone-update-check`），不带设备或用户信息；走环境变量里的代理（`HTTPS_PROXY`）。

## 接口

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/update` | 存着的结果，不联网 |
| POST | `/api/update/check` | `{"force":bool}`，见上 |
| POST | `/api/update/skip` | `{"version":"1.3.6"}`；空字符串取消跳过 |

三者都回同一个形状：`current`、`auto`、`latest`（`version / tag / name / notes / url / publishedAt / asset{name,url,size}`，或 null）、`available`、`skipped`、`notify`、`checkedAt`、`error`。只认主令牌（`s.auth`）。

## 测试

- Go：`sidecar/internal/update/update_test.go`（版本比较、挑包、链接过滤、到期）、`sidecar/internal/api/update_test.go`（到期与强制、跳过、失败重试、关掉自动检查、手机挑 APK）。
- 前端：`app/src/stores/update.test.ts`。
- e2e：套件 `update`（U01-U04）。**所有套件的 sidecar 都带隐藏参数 `--update-url` 指到假服务器**（`scripts/e2e/fake/model.mjs` 的 `/update/latest`，默认 404），e2e 从不问 GitHub；`update` 套件经 `/update/set` 设定「最新版本」。

## 发版时

发版流程不用改：只要 Release 是正式版（非草稿、非预发布）、标签是 `v<版本>`、附件名保持 `OpenTone_<版本>_aarch64.dmg` / `.app.zip` / `OpenTone_<版本>_arm64.apk`，旧版本就能查到并挑对包。Release 说明正文就是用户在设置里看到的更新内容。
