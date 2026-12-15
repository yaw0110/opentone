export const mcpDownloadNote = "下载会占用磁盘并访问音乐平台";

/** Download tools stay off unless the user turns this on. */
export function mcpAllowDownload(mcp?: { allowDownload?: boolean } | null): boolean {
  return mcp?.allowDownload === true;
}

export type MCPClientId = "claude-code" | "claude-desktop" | "cursor" | "codex" | "workbuddy" | "cli";

export const mcpClients: { id: MCPClientId; label: string; file: string }[] = [
  { id: "claude-code", label: "Claude Code", file: "" },
  { id: "claude-desktop", label: "Claude Desktop", file: "~/Library/Application Support/Claude/claude_desktop_config.json" },
  { id: "cursor", label: "Cursor", file: "~/.cursor/mcp.json" },
  { id: "codex", label: "Codex CLI", file: "~/.codex/config.toml" },
  { id: "workbuddy", label: "WorkBuddy", file: "~/.workbuddy/mcp.json" },
  { id: "cli", label: "命令行", file: "" },
];

/** WorkBuddy's MCP page is in the sidebar: 插件 → MCP 服务器 (status light must turn green). */
export const workbuddyNote = "需要 WorkBuddy 侧栏 插件 → MCP 服务器 里确认状态灯变绿。";

/** The existing entry has "disabled": true; the write keeps it and does not enable it. */
export const workbuddyDisabledNote =
  "这条在 WorkBuddy 里当前是停用状态，需要去 WorkBuddy 侧栏 插件 → MCP 服务器 里启用（OpenTone 不会替你改这个开关）。";

/** Copy-paste line: `"<command>" tools`. The app does not run it. */
export function cliToolsCommand(command: string): string {
  return quoteAlways(command) + " tools";
}

/** Symlink the sidecar to ~/.local/bin/opentone. The user runs this; the app does not. */
export function cliLinkCommand(command: string): string {
  return "mkdir -p ~/.local/bin && ln -sf " + quoteAlways(command) + " ~/.local/bin/opentone";
}

export const cliPathNote =
  "把 ~/.local/bin 加进 PATH 后即可使用 opentone。文件名是 opentone 时，opentone tools 与 opentone-sidecar tools 相同。请在终端自己执行，应用不会改这些文件。";

export function cliSetupText(command: string): string {
  return cliToolsCommand(command) + "\n" + cliLinkCommand(command);
}

/** Quote one shell argument. Safe tokens stay bare; everything else is double-quoted. */
export function quoteArg(s: string): string {
  if (/^[A-Za-z0-9_./:@%+=,-]+$/.test(s)) return s;
  return '"' + s.replace(/(["\\$`])/g, "\\$1") + '"';
}

function quoteAlways(s: string): string {
  return '"' + s.replace(/(["\\$`])/g, "\\$1") + '"';
}

export function claudeCodeLine(command: string, args: string[]): string {
  return ["claude mcp add opentone --", quoteAlways(command), ...args.map(quoteArg)].join(" ");
}

export function mcpServersJSON(command: string, args: string[]): string {
  return JSON.stringify({ mcpServers: { opentone: { command, args } } }, null, 2);
}

function tomlBasic(s: string): string {
  return '"' + s.replace(/\\/g, "\\\\").replace(/"/g, '\\"') + '"';
}

export function codexToml(command: string, args: string[]): string {
  const list = args.map(tomlBasic).join(", ");
  return ["[mcp_servers.opentone]", `command = ${tomlBasic(command)}`, `args = [${list}]`].join("\n");
}

/** The entry to paste into ~/.workbuddy/mcp.json; the settings button writes the same entry. */
export function workbuddySnippet(command: string, args: string[]): string {
  return `"opentone": { "command": ${JSON.stringify(command)}, "args": ${JSON.stringify(args)} }`;
}

export interface WorkBuddyInstall {
  path: string;
  status: "created" | "added" | "updated" | "unchanged";
  backup?: string;
  /** The merged entry still has "disabled": true in WorkBuddy's config. */
  disabled?: boolean;
}

/** True when the written entry is still disabled in WorkBuddy's config. */
export function workbuddyEntryDisabled(result: WorkBuddyInstall): boolean {
  return result.disabled === true;
}

export function workbuddyInstallText(result: WorkBuddyInstall): string {
  let text: string;
  if (result.status === "created") text = "文件不存在，已新建 ~/.workbuddy/mcp.json";
  else if (result.status === "updated") text = "已存在同名条目，已更新";
  else if (result.status === "added") text = "已写入 ~/.workbuddy/mcp.json";
  else text = "已存在同名条目，内容已是最新";
  if (result.backup) {
    const name = result.backup.split(/[\\/]/).pop() || result.backup;
    text += `（原文件备份为 ${name}）`;
  }
  return text;
}

export function mcpSnippet(id: MCPClientId, command: string, args: string[]): string {
  if (id === "cli") return cliSetupText(command);
  if (id === "claude-code") return claudeCodeLine(command, args);
  if (id === "codex") return codexToml(command, args);
  if (id === "workbuddy") return workbuddySnippet(command, args);
  return mcpServersJSON(command, args);
}

export function formatLastClient(
  client: { name: string; version: string; at: string } | null,
  now = Date.now(),
): string {
  if (!client?.name) return "尚未连接";
  const ver = client.version ? ` ${client.version}` : "";
  const at = Date.parse(client.at);
  if (Number.isNaN(at)) return `最近连接：${client.name}${ver}`;
  return `最近连接：${client.name}${ver} · ${ago(now - at)}`;
}

function ago(ms: number): string {
  const sec = Math.max(0, Math.floor(ms / 1000));
  if (sec < 60) return "刚刚";
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min} 分钟前`;
  const hr = Math.floor(min / 60);
  if (hr < 24) return `${hr} 小时前`;
  return `${Math.floor(hr / 24)} 天前`;
}
