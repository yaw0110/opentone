---
title: opentone:// 链接与剪贴板
summary: 一条 opentone:// 链接（订阅音源、导入配置，或两样一起）怎么从系统到应用已有的确认框；回到前台时剪贴板里的链接怎么提示一次；Mac 与 Android 的登记方式；只送到确认框、不点确认什么也不做的规则。
code:
  - app/src/utils/openLink.ts
  - app/src/stores/openLink.ts
  - app/src/platform.ts
  - app/src/App.vue
  - app/src/views/SettingsView.vue
  - app/src-tauri/src/lib.rs
  - app/src-tauri/tauri.conf.json
  - app/src-tauri/capabilities/default.json
  - app/src-tauri/gen/android/app/src/main/java/io/github/yaw0110/opentone/MainActivity.kt
  - sidecar/internal/setup/code.go
  - sidecar/internal/sharecmd/sharecmd.go
  - sidecar/internal/api/setup.go
  - app/src/ui/SetupImportControl.vue
  - scripts/e2e/suites/links.mjs
related: [platform/plugins.md, platform/setup-import.md, platform/architecture.md, business/startup.md]
updated: 2026-12-24
---

# opentone:// 链接与剪贴板

## 是什么 / 用户看到什么

把音源或模型配置分享给别人时，不必让对方进设置页粘贴地址。两条路：

- **点链接**：`opentone://…` 链接由系统交给 OpenTone（没开着就先启动），应用直接弹出它本来就有的确认框。
- **复制链接**：聊天软件里点不动自定义链接时，复制后回到 OpenTone，应用提示「剪贴板里有一个 OpenTone … 链接（主机名）」，点提示上的按钮才进确认框。

写法（地址要百分号编码）：

| 链接 | 做什么 | 落到哪个确认框 |
|---|---|---|
| `opentone://subscribe?url=<订阅清单地址>` | 订阅音源（之后每次启动重新取） | 订阅确认框，见 platform/plugins.md「订阅」 |
| `opentone://import?url=<配置文件地址>` | 导入配置：模型服务，也可以是插件清单 / zip | 导入确认框，见 platform/setup-import.md |
| `opentone://setup?code=OTC1_…`，或只有 `OTC1_…` | 配置码：订阅地址、配置地址、配置文本里的任意几样，加密成一串，不用托管文件 | 按里面有什么依次弹 |
| `opentone://setup?subscribe=<…>&import=<…>` | 两样一起，两个参数各自可省 | 先订阅、确认或取消后再导入 |

给不同的人不同的内容，就是给每人各自的清单与配置文件、各自一条链接。

## 规则

- 链接与剪贴板**只把地址送到确认框**。不点确认框里的确认，不得安装、订阅或保存任何东西。
- 前端只判断形状（`app/src/utils/openLink.ts:parseOpenLink`）：动作认得、地址是 http(s)、有主机、不带用户名密码、不超过 `MAX_LINK_CHARS`。地址能不能取由 sidecar 的现有规则决定（https、内网拦截，见 platform/plugins.md），前端不重复实现。
- 配置码（`sidecar/internal/setup/code.go:SealCode`）= `OTC1_` + base64url(随机数 ‖ AES-256-GCM(deflate(JSON)))，不超过 64 KB；缺一个字符就整条拒绝。只有 sidecar 能解：`POST /api/setup/code` 只告诉页面两个地址和「有没有配置文本」，文本（可能带 Key）不返回，页面把码原样交给 `/api/setup/inspect`。解码不联网，所以剪贴板提示前可以先解。
- 剪贴板里的配置码是坏的（复制不全）时说一次；坏的链接不说。
- `setup` 链接里有一部分读不懂，整条拒绝：只做一半不是发链接的人的意思。
- 订阅地址是秘密：提示与报错只写主机名，不写地址；不进日志；不持久化。剪贴板内容只记 SHA-256（`localStorage` 的 `ot.clipboardSeen`，最多 30 条），用来保证同一内容只提示一次。
- 系统交来的链接立即处理（用户刚点过它）；剪贴板里的只提示，**点提示上的按钮之前不得发任何网络请求**。
- 剪贴板里只认两种内容：`opentone://` 链接或配置码（单独的，或夹在一整段消息里的第一条，`app/src/utils/openLink.ts:findOpenLink`），和路径以 `/plugins.json` 结尾的 https 地址（按订阅）。其他内容不保留、不提示；读不懂的 `opentone://` 链接也不提示。
- 导入控件的「粘贴文本」「从链接」里贴了链接或配置码，与点开它相同。
- 已经订阅的地址不提示（用 `app/src/utils/openLink.ts:feedIdOf` 算出与 sidecar `plugin.FeedID` 相同的 id，和订阅列表比对，不联网）。
- 两个确认框不同时出现：多条链接、`setup` 的两部分排队依次处理。
- 经链接导入的模型服务不顶替正在用的那个，除非确认框里选了「设为当前使用」或者此前一个都没有（导入本身的规则，见 platform/setup-import.md）。订阅清单里的模型仍然一律忽略。
- 设置里「识别剪贴板里的 OpenTone 链接」可关（kv `clipboard_links`，没写过即开）。

## 流程

```mermaid
flowchart TD
  A[系统交来 opentone:// 链接] --> B[platform.ts onOpenUrl]
  C[窗口回到前台] --> D[platform.ts readClipboardText]
  D --> E{clipboardLink 认得?}
  E -- 否 --> X[丢弃]
  E -- 是，没提示过，没订阅过 --> F[一条不自动消失的提示]
  F -- 点按钮 --> G
  B --> P{应用起来了吗}
  P -- 没有 --> Q[先存着，start 之后再处理]
  Q --> G
  P -- 起来了 --> G[parseOpenLink → 排队]
  G -- subscribe --> H[stores/feeds subscribe → 订阅确认框]
  G -- import --> I[stores/setup inspectURL → 导入确认框]
```

启动时 `app/src/App.vue:startOpenLinks` 先等首次启动引导决定好要不要出现，再放行存着的链接：确认框因此盖在引导之上（三者都 Teleport 到 body，后出现的在上）。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 读链接、读剪贴板文本、拼分享链接 | `app/src/utils/openLink.ts` | `parseOpenLink`、`clipboardLink`、`findOpenLink`、`buildOpenLink`、`buildSetupLink`、`feedIdOf` |
| 配置码的加解密 | `sidecar/internal/setup/code.go` | `SealCode`、`OpenCode` |
| 排队、分发到两个确认流程、剪贴板提示与记忆、开关 | `app/src/stores/openLink.ts` | `useOpenLinkStore` |
| 系统链接、回到前台、读剪贴板（壳层适配） | `app/src/platform.ts` | `onOpenUrl`、`onForeground`、`readClipboardText` |
| 接线 | `app/src/App.vue` | `startOpenLinks` |
| 壳层插件 | `app/src-tauri/src/lib.rs` | `tauri_plugin_deep_link`、`tauri_plugin_clipboard_manager` |
| Android 不读内容先问剪贴板是什么时候放进去的 | `app/src-tauri/gen/android/app/src/main/java/io/github/yaw0110/opentone/MainActivity.kt` | `clipboardStamp` |

## 系统登记

- **macOS**：`app/src-tauri/tauri.conf.json` 的 `plugins.deep-link.desktop.schemes` 写进打包后应用的 Info.plist。**只有打包后的 .app 被系统登记**，`tauri dev` 下点链接没有反应。应用已开着时系统把链接交给正在运行的那个，不会开第二个。
- **Android**：同一配置的 `mobile` 一项由 deep-link 插件的构建脚本写进 `AndroidManifest.xml`（`VIEW` + `BROWSABLE` 的 intent-filter，夹在自动生成的标记之间，随仓库提交）。`MainActivity` 是 `singleTask`，运行中收到的链接走插件的 `onNewIntent`。
- 权限：`app/src-tauri/capabilities/default.json` 的 `deep-link:default` 与 `clipboard-manager:allow-read-text`（只读文本，不给写）。

## 设计取舍

- **不新做确认界面**：链接只是已有两个确认流程的又一个入口，规则（要访问的网站逐项列出、Key 不出 sidecar）只有一份。
- **配置码的密钥写在代码里**：要求是对方开箱即用、不输密码，那应用自己就必须能解，而代码是公开的。所以它防的是聊天记录、截图里一眼看出 Key，不防拿到码的人有心去解；README 与命令输出都照实说。真要保密得另给口令，没有做。
- **生成配置码用命令行** `opentone-sidecar share`（`sidecar/internal/sharecmd/sharecmd.go`），应用里没有「把已保存的模型分享出去」：那要让 Key 离开 sidecar，与 platform/setup-import.md 的规则相反。配置只从文件或标准输入读，不留在 shell 历史里；认不出的配置当场拒绝。
- **剪贴板用提示而不是直接弹确认框**：弹确认框要先取清单，等于用户什么都没点就联网访问了剪贴板里的地址。
- **读剪贴板走壳层插件**：WebKit 的 `navigator.clipboard.readText` 每次都在指针下弹「粘贴」气泡。纯浏览器（开发、e2e）只在权限已经给过时才读，不去申请。
- **Android 每段文字只读一次**：Android 12 起读剪贴板会弹系统提示「已从剪贴板粘贴」。`clipboardStamp` 用剪贴板描述（不触发提示）取这段内容放进去的时间，不是文本不读，同一段文本读过一次后不再读（`localStorage` 的 `ot.clipboardStamp`）。所以每复制一段新文字后第一次回到 OpenTone 会有一次系统提示。没有用系统对文本的分类（网址 / 非网址）进一步收窄：模拟器实测它不把 `opentone://…` 认作网址，按它过滤会漏掉我们自己的链接。
- **提示出现即记住**：关掉提示就是不要，不会在下次回到前台时再出现；想要的话重新点链接或去设置里粘贴。

## 改动时注意

- 加新动作：`app/src/utils/openLink.ts` 的 `ACTIONS` 与 `app/src/stores/openLink.ts` 的 `dispatch` 一起改；旧版本对不认识的动作只提示「这个版本还不认识」，所以新动作不会在旧版本上做错事。
- `feedIdOf` 必须与 sidecar 的 `plugin.FeedID` 一致（地址去首尾空白后 SHA-256 的前 6 字节）。
- 所有 Tauri 调用只进 `app/src/platform.ts`（守卫测试 `app/src/platformBoundary.test.ts`）。
- 浏览器测试经 `__otOpenUrl` 注入链接（`scripts/e2e/suites/links.mjs`）；剪贴板用例只在 Chromium 跑（WebKit 不给读权限）。系统登记与唤起只能在打包后的应用和真机 / 模拟器上验：Mac `open 'opentone://…'`，Android `adb shell am start -a android.intent.action.VIEW -d 'opentone://…'`。
- Mac 上装过测试包后系统会记住它登记的 `opentone` 前缀；测完用 `lsregister -u <那个 .app 的完整路径>` 注销，不要按名字宽泛匹配。
