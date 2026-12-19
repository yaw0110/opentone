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

/**
 * What to do when the written entry is left switched off in the client's config
 * (`"disabled": true`). Only WorkBuddy has such a switch and a menu to turn it on;
 * the other clients get a line that does not send the user to a menu that is not there.
 * Same two sentences as the sidecar (clientsetup.Client.OffNoteText).
 */
export function mcpDisabledNote(id: MCPSetupId, name: string): string {
  if (id === "workbuddy") return workbuddyDisabledNote;
  return `这条在 ${name} 的配置里带着 disabled 字段，OpenTone 不替你改它；如果它在 ${name} 里不出现，删掉这个字段。`;
}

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

/** The clients whose config POST /api/mcp/install can write (the sidecar's clientsetup.Clients). */
export type MCPSetupId = "claude-desktop" | "cursor" | "workbuddy";

export function isMCPSetupId(id: MCPClientId): id is MCPSetupId {
  return id === "claude-desktop" || id === "cursor" || id === "workbuddy";
}

/** One-click clients with the entry body open in a config editor (the copy text is mcpServersJSON). */
export function mcpSetupSnippet(command: string, args: string[]): string {
  return workbuddySnippet(command, args);
}

/** GET /api/mcp/clients: what the settings page shows per client. */
export interface MCPClientState {
  id: MCPSetupId;
  name: string;
  path: string;
  /** The client's config directory exists (only then is 一键接入 offered first). */
  installed: boolean;
  /** The config already has an mcpServers.opentone entry. */
  written: boolean;
  writable: boolean;
  note?: string;
}

/**
 * Confirmation text of 一键接入. Master off: the same dialog says the external agent
 * switch is opened too. What the client may do with downloads is whatever
 * [mcp].allowDownload really says right now — after a write the client can still
 * download if the user had already allowed it, so the text never promises otherwise.
 */
export function mcpSetupConfirmText(name: string, masterOn: boolean, allowDownload = false): string {
  const can = allowDownload ? "也能发起下载" : "不能下载";
  let text = `接入后，${name} 可以搜索、播放和改歌单；${can}。`;
  if (allowDownload) text += "下载权限现在开着，保持不动；想关就在上面的「下载」开关里关。";
  if (!masterOn) text += "外部 agent 总开关现在是关的，确认后会一并打开；不点这个按钮，总开关不会被打开。";
  return text;
}

/** The 下载权限 row of the confirmation dialog, read from the current [mcp].allowDownload. */
export function mcpSetupDownloadText(allowDownload: boolean): string {
  if (!allowDownload) return "保持关闭，不会因为接入而打开";
  return "现在开着（你之前打开过），接入不会改它；不想让外部 agent 下载，就在设置里关掉";
}

/** The clients the guide's one ask is about: installed, writable, not connected yet. */
export function mcpPendingClients(clients: MCPClientState[]): MCPClientState[] {
  return clients.filter((c) => c.installed && c.writable && !c.written);
}

/**
 * The guide's single ask before 全部接入: what gets written, that the switch opens, and what the
 * clients may do afterwards. Download permission is stated as it is — the write never changes it.
 */
export function mcpBulkIntro(masterOn: boolean, allowDownload = false): string {
  const can = allowDownload ? "也能发起下载" : "不能下载";
  let text = `会往下面这些应用各自的配置文件里加一条 opentone；接入后它们能搜索、播放和改歌单，${can}。`;
  if (allowDownload) text += "下载权限现在开着，保持不动。";
  if (!masterOn) text += "外部 agent 总开关现在是关的，点「全部接入」会一并打开。";
  return text;
}

/** One line of the per-client result: written, already current, or why it failed. */
export function mcpBulkStatusText(r: { status?: string; error?: string }): string {
  if (r.error) return "没接入：" + r.error;
  if (r.status === "unchanged") return "内容已是最新";
  return "已接入";
}

/** Clients that only read their config at startup: the user has to quit and reopen them. */
export const mcpRestartClients: MCPSetupId[] = ["claude-desktop"];

/**
 * After a write the client must reconnect, or it keeps the old tool list. Claude
 * Desktop goes further: it only reads claude_desktop_config.json when it starts
 * (modelcontextprotocol.io「Connect to local MCP servers」: 「completely quit Claude
 * Desktop and restart it」), so its line asks for a restart of Claude Desktop.
 */
export function mcpReconnectText(name: string, id?: MCPSetupId): string {
  if (id && mcpRestartClients.includes(id)) {
    return `重启 ${name}（完全退出再打开），在 ${name} 里重新连接这个 MCP 服务（它只在启动时读配置；改完不重连拿不到最新的工具目录）。`;
  }
  return `在 ${name} 里重新连接这个 MCP 服务（改完配置要重连，否则拿不到最新的工具目录）。`;
}

export interface WorkBuddyInstall {
  path: string;
  status: "created" | "added" | "updated" | "unchanged";
  backup?: string;
  /** The merged entry still has "disabled": true in WorkBuddy's config. */
  disabled?: boolean;
  /** Present when the same request opened [mcp].enabled. */
  mcpEnabled?: boolean;
}

/** True when the written entry is still disabled in WorkBuddy's config. */
export function workbuddyEntryDisabled(result: WorkBuddyInstall): boolean {
  return result.disabled === true;
}

/** ~/Library/Application Support/… → ~/Library/Application Support/…, anywhere else stays as is. */
function shortPath(home: string | undefined, path: string): string {
  return home && path.startsWith(home + "/") ? "~/" + path.slice(home.length + 1) : path;
}

/**
 * The write result as one line. home is the isolated/real home directory when known;
 * without it the full path is shown.
 */
export function mcpInstallText(result: WorkBuddyInstall, home?: string): string {
  const where = shortPath(home, result.path);
  let text: string;
  if (result.status === "created") text = `文件不存在，已新建 ${where}`;
  else if (result.status === "updated") text = "已存在同名条目，已更新";
  else if (result.status === "added") text = `已写入 ${where}`;
  else text = "已存在同名条目，内容已是最新";
  if (result.backup) {
    const name = result.backup.split(/[\\/]/).pop() || result.backup;
    text += `（原文件备份为 ${name}）`;
  }
  return text;
}

/** Kept for the WorkBuddy tab: same line, path shown relative to the home directory. */
export function workbuddyInstallText(result: WorkBuddyInstall): string {
  const path = result.path;
  const home = path.endsWith("/.workbuddy/mcp.json") ? path.slice(0, -"/.workbuddy/mcp.json".length) : undefined;
  return mcpInstallText(result, home);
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
