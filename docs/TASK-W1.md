# W1 · 把 OpenTone 接成 WorkBuddy 的 agent 服务

> 本文件**不要提交**（公开仓库不收任务书，1.0.0 时已清空）。做完删掉或留在本机。
> 执行者：dsh。master（审查、合并、浏览器实测）由对话发起人负责。

## 背景

用户本机已有 **WorkBuddy 5.12.3**（腾讯 AI 工作台），模型与对话都在它那里。目标不是给 OpenTone 加能力，
而是把 OpenTone 现有的 33 个工具**打包成 WorkBuddy 里的一个 agent 服务**：WorkBuddy 当大脑负责理解与决策，
OpenTone 当手和播放器负责执行与呈现。

**已经实测确认（2026-12-15，不要重复论证）：**

- 形态就是「本机 MCP 服务」，现成的 `opentone-sidecar mcp` stdio 桥直接可用，**不需要改架构**。
  隔离环境里跑通：`initialize` → protocolVersion `2025-11-25`、serverInfo `{opentone, 1.0.1}`；
  `tools/list` → 28 个工具（33 减去 3 个 app 专属，再减去下载权限关掉的 2 个），带
  `readOnlyHint`/`openWorldHint`/`destructiveHint`；`tools/call list_plugins` → 文本 + `structuredContent` 两份都正常。
- WorkBuddy 的三种扩展形态：
  | 形态 | 位置 | 适用 |
  |---|---|---|
  | 自定义 MCP 服务 | `~/.workbuddy/mcp.json`（`mcpServers`，`command`/`args`/`env`/`disabled`） | ✅ 本任务走这条 |
  | 官方连接器目录 | `~/.workbuddy/connectors/default/mcp.json`，567 条 `connector:<id>`，多为 `type: streamableHttp` + 远程 `url` | ❌ 要公网服务与上架审核 |
  | Skill | `~/.workbuddy/connectors/skills/` | 🔸 本期不做 |
- 用户本机 `~/Library/Application Support/opentone/mcp-runtime.json` **不存在**，说明「外部 agent（MCP）」开关从未打开过。

## 不做什么（本期边界，越界先问）

- 不做无窗口 / headless 模式：写操作与播放继续经 `dispatchToUI` 下发给窗口（`sidecar/internal/api/mcp_agent.go:76`）。
- 不做远程传输、TLS、OAuth 2.1、streamable HTTP 的 GET 流；监听继续写死 `127.0.0.1`（`sidecar/internal/api/server.go:207`）。
- 不上架腾讯云 MCP 广场 / ChatGPT Apps。
- 不碰用户真实数据目录与真实 `~/.workbuddy/mcp.json`（测试一律用临时 `HOME` 或临时 `--config/--data`）。

---

## 阶段 A · 一键接入（先做，可独立交付）

### A1 设置页加 WorkBuddy

`app/src/views/SettingsView.vue` 的「外部 agent（MCP）」已有按客户端分页签的接入命令，加一个 **WorkBuddy** 页签：

- 展示要粘进 `~/.workbuddy/mcp.json` 的 JSON 片段（路径取当前运行的 sidecar 可执行文件，不要写死 `/Applications/...`）：
  ```json
  "opentone": { "command": "<sidecar 绝对路径>", "args": ["mcp"] }
  ```
- 一个「写入 `~/.workbuddy/mcp.json`」按钮：调下面 A2 的同一份实现。写入前后给明确提示（成功 / 文件不存在已新建 / 已存在同名条目已更新）。
- 旁注一行：需要 WorkBuddy 侧栏 插件 → MCP 服务器 里确认状态灯变绿。

### A2 `opentone-sidecar mcp --install workbuddy`

在 `sidecar/internal/mcpbridge`（或新建 `internal/clientsetup`）实现，`sidecar/cmd/opentone-sidecar/main.go:62` 的 `mcp` 分支加参数：

- `--install workbuddy` / `--uninstall workbuddy` / `--print workbuddy`。
- **合并式写入**：读原文件 → 只增改 `mcpServers.opentone` → 其余条目与字段原样保留（用户已有 `rhino` 条目，**绝不能丢**）。
- 幂等：重复执行结果一致。写入前把原文件复制成 `mcp.json.bak-<时间戳>`。文件不存在则新建，权限 0600，目录不存在则建。
- 目标路径可用 `--config-path` 覆盖，**测试必须用它指到临时目录**。
- 退出码：成功 0，无法写入非 0 并给中文原因。

### A3 文档

- `README.md`「外部 Agent 与 MCP」一节加 WorkBuddy 的一句话与片段。
- `docs/wiki/agent/mcp-cli.md` 加「WorkBuddy」小节（配置文件位置、一键命令、三种形态为什么选这条）。
- 同一提交里更新 wiki 的 `updated:` 与 `code:` 列表，提交前跑 `scripts/wiki-check.sh`。

---

## 阶段 B · 让外部大脑真正好用

按价值排序，可分成多个 PR。每条都要先写能复现的测试，缺陷编号续 `docs/DEFECTS.md`，改掉的旧行为记 `docs/REBUILD.md`。

### B1 外部 agent 也能「摆一张清单卡」（最重要）

现状：`show_songs` 只对 `app` 开放（`sidecar/internal/tools/tool_show.go:40`），理由是「外部 agent 没有对话，也不得读用户的对话」
（`docs/wiki/agent/mcp-cli.md` 规则 4）。结果是 WorkBuddy 只能用文字报菜名，用户没法点。

要做的是**新增**一个对 mcp/cli 开放的工具（建议 `present_songs`），语义是「把这批歌投到 OpenTone 窗口，显示成清单卡」：

- 经 `dispatchToUI` 下发（参考 `mcp_agent.go:355` 的 dispatchSongs），窗口显示与 `show_songs` 同款的清单卡，
  卡上按钮（播放这些 / 存为歌单 / 下载）仍走用户点击 + 原有审批，**不因为 agent 外置就放宽**。
- 不读、不写任何会话记录 —— 规则 4 关于「不得读对话」的约束保持不变，只放开「呈现」。wiki 规则 4 的措辞要同步改。
- 窗口不在时返回 `ui_offline`，文案沿用现有常量。

### B2 幂等键

现状：窗口确认超时返回 `ui_timeout` 并提示「操作可能已经执行」（`mcp_agent.go:37` 附近），但没有幂等键，
外部客户端一重试就可能建出两个同名歌单。

- 写类工具的入参加可选 `idempotency_key`（字符串，<=64）；sidecar 侧按 (工具名, key) 在短时窗口（建议 10 分钟）内记住结果，
  重复调用直接返回首次结果，不再执行。
- 存哪自己定（内存 + 库皆可），但要能在 sidecar 重启后不误判（重启后视为未执行是可接受的）。
- 工具说明里写清楚：重试同一次操作请带同一个 key。

### B3 MCP 的结构化错误码

现状：`/api/tools/call` 返回 `{ok:false,error:{code,message,hint}}`（`sidecar/internal/api/tools_http.go:37`），
但 MCP 这条路只有一段中文文本 + `isError`（`sidecar/internal/api/mcp.go:165`）。外部模型只能靠读中文猜怎么改。

- `tools/call` 出错时除文本外，补一份结构化内容（`structuredContent` 或 `_meta`，二选一并在 wiki 写明），至少含 `code` 与 `hint`。
- 不要改变现有的 `isError: true` + 文本，保持向后兼容。

### B4 协议与 schema 打磨

- `sidecar/internal/version` 的 `Negotiate` 目前回显到 `2025-11-25`；现行规范是 **2026-07-28**，增加对它的协商（内容上无需实现新特性，先把版本握手对上；不认识的版本仍回退到已支持的最高版）。
- `tools/list` 补 `outputSchema`（`mcp_tools.go:135` 附近），与各工具实际返回对齐。

---

## 阶段 C · 把架构图补进 wiki

wiki 的图**一律用 mermaid**（现有 27 页都是），不要贴 ASCII。本期补两张，**先读目标页，已有同义图就不要重复画**：

1. `docs/wiki/00-overview.md`：在现有「总体架构」图之后加一张「三个入口，同一套工具」——
   app / mcp / cli 三个来源经 `tools.Decide` 收敛到同一个注册表，标出各自可见的工具数（33 / 最多 30 / 同 mcp）与确认方式的差异。
2. `docs/wiki/agent/mcp-cli.md`：在现有时序图之前加一张外部客户端 → stdio 桥 → `/mcp` → 注册表 → 窗口的组件图，
   把 WorkBuddy、Claude Code、Cursor、Codex 并列画成「外部大脑」。

## 验收

每个 PR 都要跑并贴结果：

```bash
cd sidecar && go vet ./... && go test -race ./...
cd app && npx vue-tsc --noEmit && npx vitest run
scripts/e2e/run.sh                 # 默认集合，双内核，约 20 分钟，不联网
scripts/wiki-check.sh
```

另外：

- A2 要有单元测试覆盖「保留已有条目」「重复执行幂等」「备份生成」「目标文件不存在」四种情况，用临时目录。
- B1 要在 e2e 里加一条：外部来源调 `present_songs` → 窗口出现清单卡；`show_songs` 对 mcp 仍是 `unknown_tool`。
- B2 要有「同 key 重复调用只执行一次」的测试。
- 真实 WorkBuddy 的联调由 master 在用户机器上做，dsh 不要去改用户真实的 `~/.workbuddy/mcp.json`。

## 硬规则（必须遵守）

1. 改代码的**同一个提交**里改 wiki，提交前跑 `scripts/wiki-check.sh`（仓库 `CLAUDE.md`）。
2. 业务数据一律软删并级联，`*_by` 记来源；外部 agent 的改动记 `mcp:<客户端名>`。
3. 接口只监听 `127.0.0.1`；外部 agent 只拿受限凭证，不拿主令牌（D-31）。
4. 不存平台 Cookie；用户为插件填的凭证不进日志、会话、模型。
5. 样式只用 `app/src/styles/tokens.css` 的令牌。
6. 修缺陷先写能复现的测试，记入 `docs/DEFECTS.md`；改掉的旧逻辑记入 `docs/REBUILD.md`。

## 交付

- 在 `~/github/opentone-public` 开分支（建议 `feat/workbuddy-a`、`feat/workbuddy-b1` …），推送要走代理：
  `git -c http.proxy=http://127.0.0.1:7890 push`。
- 每阶段一个 PR 到 `main`，自己不合并，等 master 审查。
- 本任务书不提交。
