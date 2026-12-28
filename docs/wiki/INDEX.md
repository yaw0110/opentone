---
title: 总目录
summary: 每一页的一句话摘要，以及“我要改 X，该读哪几页”。人和 agent 的入口。
updated: 2026-12-18（O1d：首次启动引导、随包 Jamendo、审批默认 auto）
---

# 总目录

先读 [README.md](README.md)（怎么读、怎么写、怎么维护），再按需要读下面的页面。

## 全局

| 页面 | 讲什么 |
|---|---|
| [00-overview.md](00-overview.md) | 产品是什么、三个进程三层、桌面与手机的差异、数据放在哪、硬规则 |
| [glossary.md](glossary.md) | 术语表 |

## 业务流 `business/`

| 页面 | 讲什么 |
|---|---|
| [startup.md](business/startup.md) | 启动、sidecar 拉起与就绪、界面启动加载、首次启动引导的出现条件与关闭（没有激活与授权） |
| [search.md](business/search.md) | 多平台流式搜索、排序与合并重复、平台失败的展示 |
| [playback-substitute.md](business/playback-substitute.md) | 播放、失败跳过、跨平台换源（试用 / 提示 / 不静默替换） |
| [source-maps.md](business/source-maps.md) | 待映射：试用中 / 待确认 / 已映射，候选与重新匹配，自动确认 |
| [discover.md](business/discover.md) | 歌单广场与榜单 |
| [library.md](business/library.md) | 我的歌单与最近播放：按操作追加写、重名编号、排序方式、软删与“谁改的” |
| [queue.md](business/queue.md) | 播放队列：按来源分组、追加到组末尾、下一首播放、保存与恢复 |
| [downloads-export.md](business/downloads-export.md) | 下载队列、格式与音质、校验、失败提示、导出与转码 |
| [filter-rules.md](business/filter-rules.md) | 过滤规则、关键词与歌曲黑名单 |
| [settings-data.md](business/settings-data.md) | 设置项与它们存在哪里、数据目录一览 |
| [local-library.md](business/local-library.md) | 本地音乐：文件夹扫描、标签与时长、作为内置音源 `local` 参与搜索 / 换源 / 播放 |

## 平台工程 `platform/`

| 页面 | 讲什么 |
|---|---|
| [architecture.md](platform/architecture.md) | 进程与模块：前端分层、Tauri 壳、sidecar 各包、手机进程内运行 |
| [api-conventions.md](platform/api-conventions.md) | HTTP API 约定：鉴权、CORS、错误码、流式（SSE / ndjson）、契约快照 |
| [data-store.md](platform/data-store.md) | SQLite 表、迁移规则、软删与级联、`*_by`、kv 状态、守卫测试 |
| [providers.md](platform/providers.md) | 音源层：Provider 接口与注册表、歌曲形状、播放策略、换源打分、歌词回退、排序 `rank` |
| [plugins.md](platform/plugins.md) | 音源插件：goja 沙箱、宿主接口 `ot.*`、超时与卡死的 VM、适配层、本机 / 内网防护（netguard）、安装与管理、设置项、给 AI 的插件工具、订阅（运行时载入、不落盘、新网站要重新确认） |
| [media.md](platform/media.md) | 播放流、试听缓存、转码（ffmpeg） |
| [logging-security.md](platform/logging-security.md) | 日志落盘与脱敏、令牌、外部 agent 受限凭证、本机监听 |
| [build-release.md](platform/build-release.md) | 构建与发版：Tauri 打包、Android、校验与发布 |
| [update-check.md](platform/update-check.md) | 检查更新：每周问一次 GitHub 最新 Release，有新版本时提示由用户选择（下载 / 更新内容 / 跳过），设置里手动检查与开关；不自动下载安装 |
| [phone-shell.md](platform/phone-shell.md) | 手机界面（Fastctx 式）：左侧抽屉、粘顶页头、浮起播放卡片、返回键与状态栏、Android 的 暖白 / 墨黑 主题 |
| [testing.md](platform/testing.md) | 测试体系：单测、契约快照、守卫、浏览器 E2E 与假模型、真模型基准 |
| [open-link.md](platform/open-link.md) | `opentone://` 链接与剪贴板：订阅 / 导入 / 两样一起的链接怎么到已有的确认框、剪贴板里的链接提示一次、Mac 与 Android 的系统登记、只送到确认框的规则 |
| [setup-import.md](platform/setup-import.md) | 设置导入：认出文件/文本/链接里的音源插件与模型服务（沿用的公开格式）、两个只认主令牌的接口、暂存与 Key；界面上的导入控件、唯一的导入确认框与结果 |

## agent 工程 `agent/`

| 页面 | 讲什么 |
|---|---|
| [architecture.md](agent/architecture.md) | 三层：工具注册表、运行时、模型客户端；三个入口：应用内、MCP、命令行 |
| [turn-lifecycle.md](agent/turn-lifecycle.md) | 回合状态机：轮与步数、插话排队与接续、重试、截断、审批、取消、`reason` |
| [tools.md](agent/tools.md) | 工具定义、风险与关卡、两份结果、窗口执行与回执三态、建议操作 |
| [context-cache.md](agent/context-cache.md) | 系统提示、只追加历史、缓存键、压缩与上下文窗口 |
| [records-traceability.md](agent/records-traceability.md) | 会话记录结构、隐藏记录（收尾提示、卡片、撤销）、模型与请求指纹、导出、读历史会话 |
| [ui-integration.md](agent/ui-integration.md) | 事件协议、步骤与页脚、歌曲卡片、待发送条、音乐区回显与撤销 |
| [mcp-cli.md](agent/mcp-cli.md) | 外部 agent：MCP 桥、受限凭证、权限开关、命令行 |
| [model-services.md](agent/model-services.md) | 模型服务配置（多服务）、OpenAI 兼容客户端、错误分类、思考模式结论 |
| [design-decisions.md](agent/design-decisions.md) | agent 设计取舍汇总（为什么这样、没选什么），链接 D-xx / R-xx |

## 我要改 X，该读哪几页

| 要改的 | 先读 |
|---|---|
| 搜索结果的排序 / 合并 | business/search.md、platform/providers.md |
| 音源插件（运行时、宿主接口、安装） | platform/plugins.md、`docs/PLUGIN-SPEC.md` |
| 订阅一个插件清单（每次启动重新取、只放内存） | platform/plugins.md「订阅」 |
| 导入配置文件 / 一段文本（插件清单、zip、.env、LiteLLM）或随包 Jamendo | platform/setup-import.md（含界面：导入控件与确认框）、platform/plugins.md、`docs/PLUGIN-SPEC.md` |
| 分享链接（`opentone://`）、剪贴板识别、系统登记 | platform/open-link.md |
| 首次启动引导（出现条件、内容、重开） | business/startup.md、`app/src/stores/welcome.ts`、`app/src/ui/WelcomeGuide.vue`、platform/phone-shell.md |
| 审批默认值 / 界面模式自动切换 | agent/turn-lifecycle.md、agent/design-decisions.md、business/settings-data.md |
| 换源、映射、试用的规则 | business/playback-substitute.md、business/source-maps.md |
| 歌单的增删改、撤销 | business/library.md、platform/data-store.md、agent/ui-integration.md |
| 播放队列 | business/queue.md |
| 下载、导出、ffmpeg | business/downloads-export.md、platform/media.md |
| 加一张表或一个字段 | platform/data-store.md（迁移只追加、软删、`*_by`、守卫测试） |
| 加一个 HTTP 接口 | platform/api-conventions.md（鉴权、CORS 放行头、契约快照） |
| 加一个 agent 工具 | agent/tools.md、agent/context-cache.md（工具清单变了会影响缓存） |
| 改 agent 回合逻辑 | agent/turn-lifecycle.md、agent/records-traceability.md |
| 改提示词 | agent/context-cache.md、agent/design-decisions.md |
| 手机 / Android 界面 | platform/phone-shell.md |
| 发版 | platform/build-release.md、`CLAUDE.md`「发 Release」 |
| 检查更新（提示、跳过、开关） | platform/update-check.md |
| 写或跑浏览器测试 | platform/testing.md |
| 外部客户端一键接入（Claude Desktop / Cursor / WorkBuddy） | agent/mcp-cli.md（「一键接入」一节）、business/settings-data.md |
