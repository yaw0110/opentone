---
title: OpenTone wiki：怎么读、怎么维护
summary: 给人和 agent 共用的活文档。业务流与代码的对应关系、平台工程设计、agent 工程设计都在这里；改代码时同步改这里。
updated: 2026-12-13
---

# OpenTone wiki

这是 OpenTone 的**活文档**：描述代码**现在**是什么样、为什么这样设计。给两类读者：

- **人**：想了解某个功能怎么工作、某个设计为什么这样做。
- **AI 编程助手**（Claude Code、Codex、Cursor 等）：接手任务前先读这里，找到要改的代码和必须遵守的规则，再动手。

从 [INDEX.md](INDEX.md) 开始：它列出每一页的一句话摘要，以及「我要改 X，该读哪几页」。

## 和其它文档的关系

| 文档 | 作用 | 会不会过时 |
|---|---|---|
| **docs/wiki/**（这里） | 现状：业务规则、代码位置、设计理由 | 不允许过时：改代码时同步改 |
| `CLAUDE.md` | 接手规则、常用命令（给 AI 编程助手与贡献者） | 维护者维护 |
| `docs/PLUGIN-API.md`、`docs/PLUGIN-SPEC.md`、`docs/TOOLS.md` | 写音源插件的指南、插件规格、agent 工具清单 | 随代码改 |
| `docs/DEFECTS.md` | 缺陷台账：现象、复现、三个方案、采用方案 | 只追加 |
| `docs/REBUILD.md` | 改掉的旧逻辑：原来、为什么不合理、改成、影响 | 只追加 |

wiki 里讲“为什么”时，引用 `D-xx`（DEFECTS）和 `R-xx`（REBUILD），而不是把那里的内容再抄一遍。

## 目录

- `00-overview.md`：产品与总体架构（一页看懂全局）
- `glossary.md`：术语表（换源、映射、试用、song_ref、来源组、回合、待处理输入、软删……）
- `business/`：**业务流**。每页一个功能：用户能做什么、规则是什么、数据怎么走、对应哪些代码。
- `platform/`：**平台工程**。进程与模块、HTTP API 约定、数据存储、平台接入、媒体、日志与安全、构建发版、测试体系。
- `agent/`：**agent 工程**。分层、回合生命周期、工具层、上下文与缓存、会话记录与可追溯、界面集成、MCP 与命令行、模型服务、设计取舍。

## 页面写法（必须遵守）

每页开头是 YAML 头：

```yaml
---
title: 页面标题
summary: 一句话说清这页讲什么（INDEX 里就用这句）
code:            # 这页涉及的主要代码（路径相对仓库根）
  - sidecar/internal/agent/runtime.go
  - app/src/stores/chat.ts
related: [agent/tools.md, business/library.md]
updated: 2026-12-13
---
```

正文建议按这个顺序（不适用的节可以省略）：

1. **是什么 / 用户看到什么**：一两段话。
2. **规则**：必须成立的约束，逐条写，能测试的写成“必须 / 不得”。
3. **流程**：一次典型操作从界面到 sidecar 到数据库怎么走。复杂的用 Mermaid（`sequenceDiagram` 或 `flowchart`）。
4. **代码地图**：表格，列出“职责 → 文件 → 关键函数 / 类型”。
5. **数据**：涉及的表、字段、kv 键、配置项。
6. **设计取舍**：为什么这样做、没选什么，引用 `D-xx` / `R-xx`。
7. **改动时注意**：改这块代码最容易踩的坑、要同步改的地方、要跑的测试。

### 代码引用格式（可被脚本校验）

- 引用文件写成反引号包住的仓库相对路径：`sidecar/internal/agent/runtime.go`
- 引用具体符号写成 `路径:符号`：`sidecar/internal/agent/runtime.go:finish`、`app/src/stores/chat.ts:queueInput`。方法写成 `类型.方法`：`sidecar/internal/agent/runtime.go:Runtime.Submit`。
- `scripts/wiki-check.sh` 会检查这些路径存在、符号能在文件里找到。改名、挪文件后跑一下，它会列出失效的引用。

### 其它约定

- 用中文写，术语与 `glossary.md` 一致；面向读者解释，不写开发过程（“先改了 A 又改了 B”不属于 wiki）。
- 不写任何密钥、Key、令牌；需要时只写它们**放在哪里**。
- 数字、上限、默认值写清楚并给出代码位置（例：步数上限 8 轮，`sidecar/internal/agent/runtime.go:DefaultMaxRounds`）。
- 一页讲一件事，篇幅以能读完为准；过长就拆页，并在 INDEX 里登记。

## 维护规则（给每个改代码的人和 agent）

1. **改代码的同一个提交里改 wiki**：行为、规则、默认值、接口、表结构变了，就改对应页面并更新 `updated`。
2. 新增功能或模块：新建页面，在 `INDEX.md` 登记一句话摘要和“改 X 读哪页”。
3. 提交前跑 `scripts/wiki-check.sh`，没有失效引用才提交。
4. 修缺陷仍然按 `CLAUDE.md`：先写复现测试、记 `DEFECTS.md`；wiki 里只在受影响的页面补一句规则并引用 `D-xx`。
