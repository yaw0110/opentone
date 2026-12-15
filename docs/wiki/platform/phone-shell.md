---
title: 手机界面（Fastctx 式外壳）
summary: 640px 以下（Android）的界面骨架：左侧抽屉代替底部标签栏、粘顶页头、浮起播放卡片、底部面板、Android 返回键与状态栏，以及 暖白 / 墨黑 两套主题（桌面也用这两套）；样式与布局照 Fastctx 的手机端。
code:
  - app/src/App.vue
  - app/src/components/PhoneDrawer.vue
  - app/src/composables/usePhoneShell.ts
  - app/src/utils/drawerPull.ts
  - app/src/stores/settings.ts
  - app/src/styles/tokens.css
  - app/src/styles/base.css
  - app/src/styles/fonts.css
  - app/src/platform.ts
  - app/src-tauri/gen/android/app/src/main/java/io/github/yaw0110/opentone/MainActivity.kt
related: [platform/architecture.md, business/settings-data.md, platform/build-release.md, platform/testing.md]
updated: 2026-12-14（0.6.0）
---

# 手机界面（Fastctx 式外壳）

## 是什么

窗口宽度在 **640px 以下**（全应用唯一的手机断点，见 `app/src/styles/base.css`）时，界面换成 Fastctx 手机端的样子（参考的是 Fastctx 的 `gui/src/app/shell.css`、`pulls.ts`、`sheet.css` 与 `design/tokens.css`）：

- **没有底部标签栏。** 所有导航都在**左侧抽屉**里：主入口（搜索、发现、我的、下载、有待处理时的待映射）、「Agent」分组（新对话、最近 8 个会话、「全部 N」打开会话列表）、「我的歌单」分组、底部的设置。抽屉宽 `min(88vw, 344px)`。
- **页头**：52px，粘在滚动区顶上，状态栏的高度算在页头里；左边是菜单按钮（有下载在进行或有待映射时带一个强调色小点），然后是页面标题，右边是页面自己的操作。发现、我的这类带分区标签的页面，标签本身就是页头（胶囊形，选中的填浅灰）；歌单详情这类自带返回按钮的页面，返回按钮占菜单按钮的位置，页头不粘顶。
- 底部播放区整体高度是令牌 `--player-zone`（桌面 = `--player-h`；手机 = 卡片高 + 上 8px + 下 10px + 手势条），贴底的面板（Agent 的音乐区抽屉与遮罩、提示条、确认条）都停在它上面，不压住播放卡片。
- **播放条**是浮在底部、离开手势条的一张卡片（16px 圆角、唯一的柔和阴影），进度是卡片底边的一条细线。Agent 页的输入框也是同样的浮起卡片。
- **弹层**一律从底部升起（上圆角）；歌曲的「更多」面板每行前面有图标，按组用细线隔开。提示条贴在播放卡片上方，左右各留 16px。
- **Agent 模式**：页头是这次对话的标题 + 新对话 + 音乐区按钮；没有模式开关和「对话 / 会话」标签，切换都在抽屉里。

## 规则

- 手机布局只由 640px 断点决定（浏览器窄窗口也一样），桌面布局不受影响。
- 抽屉可以从**页面任何位置**横向拉出，不限屏幕边缘（边缘留给系统返回手势）：手指移动超过 10px 且横向超过纵向的 1.5 倍才算拉动；松手时按甩动方向（≥ 0.5px/ms），否则拉出超过 1/3 就打开（`app/src/utils/drawerPull.ts:PULL`）。输入框、滑块、弹层、菜单、提示条、`.no-pull` 元素和**本身能横向滚动的区域**（平台胶囊行、分区标签行）里开始的拖动不拉抽屉（`app/src/utils/drawerPull.ts:PULL_OWN`、`app/src/utils/drawerPull.ts:scrollsSideways`）。
- **返回键**（Android）先关最上面的东西：抽屉 → 任何弹层 / 菜单 / 正在播放 / 音乐区（对它们派发 Escape）→ 都没有时交还 WebView 后退一页 → 已在第一页则应用退到后台（播放继续）。只有确实有东西开着才派发 Escape，否则 Agent 输入框会把 Escape 当成「停止回合」。
- **主题**：桌面与 Android 都只有 Fastctx 的两套样子 **暖白 / 墨黑** 和「跟随系统」（默认：系统浅色用暖白、深色用墨黑；`app/src/stores/settings.ts:themeChoices`）。原来的飞书浅色 / 飞书深色 / 量化线场与用过一天的暖黑已删除，**不迁移**：存过的值不再认，落回跟随系统（`app/src/stores/settings.ts:validChoice`）。基础令牌（裸 `:root`）就是暖白，墨黑是唯一的覆盖组。桌面上窗口与侧栏用比纸面深一档的 `--bg`（Fastctx 的 bg-sunken：暖白 #f1efe9、墨黑 #141516），内容面板是纸面 `--surface`；手机上 `tokens.css` 的 640px 段把 `--bg` 拨回纸面，全屏一张纸。
- Fastctx 主题的设计要点写在 `app/src/styles/tokens.css` 里：窗口与面板同一张暖色「纸」，卡片 / 面板是比纸深或浅一档的实心填充、**不描边**；强调色赤陶色（墨黑里是浅灰）；拉丁字母用 IBM Plex Serif（`app/src/styles/fonts.css`，两档字重随包，约 40 KB，OFL），中文用系统黑体；圆角 6 / 10 / 16；只有浮起的东西有阴影。经典主题的外观不变：输入框、胶囊、卡片的描边与浮起阴影都由令牌决定（`--field-line-w`、`--field-bg`、`--search-bg`、`--chip-bg`、`--card-line-w`、`--float-shadow`、`--shadow-card`），组件里不写主题选择器。
- 「跟随系统」同时听两路：`prefers-color-scheme` 与 Android 壳在夜间模式切换时直接调用的 `__otSystemDark`（`MainActivity.kt` 的 `onConfigurationChanged`；页面启动时也读 `OpenToneWindow.systemDark()`）。只靠媒体查询时，Android 16 模拟器上深色切回浅色收不到变化（`app/src/platform.ts:onSystemDarkChange`、`app/src/platform.ts:shellSystemDark`）。
- 状态栏与导航栏图标的深浅跟主题走：每次主题生效时 `app/src/platform.ts:paintSystemBars` 把 `color-scheme` 与 `--bg` 交给 Android 壳；启动时窗口先用 `res/values*/ot_colors.xml` 的暖白 / 墨黑垫底，不闪白。

## 流程

```mermaid
sequenceDiagram
  participant 用户
  participant 壳 as MainActivity.kt
  participant 页 as usePhoneShell
  用户->>壳: 系统返回
  壳->>页: evaluateJavascript("__otBack()")
  alt 抽屉 / 弹层开着
    页-->>壳: true（已关掉最上面的）
  else 什么都没开
    页-->>壳: false
    壳->>壳: WebView 能后退就后退，否则 moveTaskToBack
  end
```

Tauri 的 app 插件会在 `onCreate` 之后再登记自己的返回回调；页面登记 `__otBack` 时调用 `OpenToneWindow.armBack()`，让我们的回调重新排到最后（最先收到返回）。

## 代码地图

| 职责 | 文件 | 关键符号 |
|---|---|---|
| 抽屉内容与动作 | `app/src/components/PhoneDrawer.vue` | 导航、新对话、打开会话、歌单 |
| 拉动判定（纯逻辑，有单测） | `app/src/utils/drawerPull.ts` | `app/src/utils/drawerPull.ts:DrawerPull`、`app/src/utils/drawerPull.ts:PULL` |
| 触摸监听、返回键、手机判定 | `app/src/composables/usePhoneShell.ts` | `app/src/composables/usePhoneShell.ts:usePhoneShell`、`app/src/composables/usePhoneShell.ts:overlayOpen` |
| 菜单按钮、去掉侧栏、提示条位置 | `app/src/App.vue` | `.menu-btn`、`showMenu` |
| 抽屉开关、会话列表视图 | `app/src/stores/ui.ts` | `drawerOpen`、`drawerPull`、`agentView` |
| 页头、胶囊标签头、`.phone-only` | `app/src/styles/base.css` | 640px 段 |
| 主题清单与默认 | `app/src/stores/settings.ts` | `app/src/stores/settings.ts:THEMES`、`app/src/stores/settings.ts:themeChoices`、`app/src/stores/settings.ts:validChoice`、`app/src/stores/settings.ts:resolveTheme` |
| 系统栏与返回的桥 | `app/src/platform.ts` | `app/src/platform.ts:paintSystemBars`、`app/src/platform.ts:onSystemBack` |
| Android 壳 | `app/src-tauri/gen/android/app/src/main/java/io/github/yaw0110/opentone/MainActivity.kt` | `OnBackPressedCallback`、`WindowBridge`（页面里叫 `OpenToneWindow`） |

## 测试

- 单测：`app/src/utils/drawerPull.test.ts`（拉动判定）、`app/src/stores/settings.test.ts`（主题清单、默认、旧值落回跟随系统、色块与令牌一致）。
- 浏览器：`scripts/e2e/run.sh phone`（双内核）：C01 抽屉与粘顶页头、C02 平台行与「更多」面板与返回键与浮起播放条、C03 Agent 与音乐区与会话列表、C04 跟手拉动（只在 Chromium，经 CDP 注入触摸）、C05 返回键顺序、C06 两套主题、暖黑迁移与 Android 设置页只列 Fastctx 主题、D01 桌面深色总览。
- 真机 / 模拟器：拉出、推回、返回键关抽屉、首页返回退到后台、状态栏图标深浅。
