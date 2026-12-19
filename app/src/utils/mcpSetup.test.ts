import { describe, expect, it } from "vitest";
import { claudeCodeLine, cliLinkCommand, cliToolsCommand, codexToml, formatLastClient, isMCPSetupId, mcpAllowDownload, mcpBulkIntro, mcpBulkStatusText, mcpClients, mcpDisabledNote, mcpDownloadNote, mcpInstallText, mcpPendingClients, mcpReconnectText, mcpServersJSON, mcpSetupConfirmText, mcpSetupDownloadText, mcpSetupSnippet, mcpSnippet, workbuddyDisabledNote, workbuddyEntryDisabled, workbuddyInstallText, workbuddyNote, workbuddySnippet } from "./mcpSetup";
import type { MCPClientState } from "./mcpSetup";

const spaced = "/Users/a/My Apps/opentone-sidecar";
const cfg = "/tmp/my config/config.toml";
const args = ["mcp", "--config", cfg];

describe("mcp client config", () => {
  it("quotes a command and args that contain spaces", () => {
    const line = claudeCodeLine(spaced, args);
    expect(line).toBe(
      'claude mcp add opentone -- "/Users/a/My Apps/opentone-sidecar" mcp --config "/tmp/my config/config.toml"',
    );
    expect(mcpSnippet("claude-code", spaced, args)).toBe(line);
  });

  it("still quotes a command path that has no spaces", () => {
    expect(claudeCodeLine("/usr/local/bin/opentone-sidecar", ["mcp"])).toBe(
      'claude mcp add opentone -- "/usr/local/bin/opentone-sidecar" mcp',
    );
  });

  it("keeps spaces inside JSON and toml strings", () => {
    const json = mcpServersJSON(spaced, args);
    const parsed = JSON.parse(json);
    expect(parsed.mcpServers.opentone.command).toBe(spaced);
    expect(parsed.mcpServers.opentone.args).toEqual(args);
    expect(mcpSnippet("cursor", spaced, args)).toBe(json);
    expect(mcpSnippet("claude-desktop", spaced, args)).toBe(json);

    const toml = codexToml(spaced, args);
    expect(toml).toContain('[mcp_servers.opentone]');
    expect(toml).toContain('command = "/Users/a/My Apps/opentone-sidecar"');
    expect(toml).toContain('"/tmp/my config/config.toml"');
  });

  it("quotes a command path that contains spaces for the cli tab", () => {
    expect(cliToolsCommand(spaced)).toBe('"/Users/a/My Apps/opentone-sidecar" tools');
    expect(cliLinkCommand(spaced)).toBe(
      'mkdir -p ~/.local/bin && ln -sf "/Users/a/My Apps/opentone-sidecar" ~/.local/bin/opentone',
    );
    expect(mcpSnippet("cli", spaced, args)).toBe(
      '"/Users/a/My Apps/opentone-sidecar" tools\nmkdir -p ~/.local/bin && ln -sf "/Users/a/My Apps/opentone-sidecar" ~/.local/bin/opentone',
    );
    expect(cliToolsCommand("/usr/local/bin/opentone-sidecar")).toBe(
      '"/usr/local/bin/opentone-sidecar" tools',
    );
  });

  it("gives WorkBuddy the entry that the button writes", () => {
    expect(mcpSnippet("workbuddy", spaced, args)).toBe(workbuddySnippet(spaced, args));
    expect(workbuddySnippet(spaced, ["mcp"])).toBe(
      `"opentone": { "command": "/Users/a/My Apps/opentone-sidecar", "args": ["mcp"] }`,
    );
    const parsed = JSON.parse(`{${workbuddySnippet(spaced, args)}}`);
    expect(parsed.opentone.command).toBe(spaced);
    expect(parsed.opentone.args).toEqual(args);
    expect(mcpClients.find((c) => c.id === "workbuddy")?.file).toBe("~/.workbuddy/mcp.json");
    expect(workbuddyNote).toContain("状态灯变绿");
  });

  it("formats the WorkBuddy write result", () => {
    expect(workbuddyInstallText({ path: "/h/.workbuddy/mcp.json", status: "created" })).toBe(
      "文件不存在，已新建 ~/.workbuddy/mcp.json",
    );
    expect(workbuddyInstallText({ path: "/h/.workbuddy/mcp.json", status: "added" })).toBe(
      "已写入 ~/.workbuddy/mcp.json",
    );
    expect(workbuddyInstallText({ path: "/h/.workbuddy/mcp.json", status: "updated" })).toBe(
      "已存在同名条目，已更新",
    );
    expect(workbuddyInstallText({ path: "/h/.workbuddy/mcp.json", status: "unchanged" })).toBe(
      "已存在同名条目，内容已是最新",
    );
    expect(
      workbuddyInstallText({
        path: "/h/.workbuddy/mcp.json",
        status: "updated",
        backup: "/h/.workbuddy/mcp.json.bak-20261215-120000",
      }),
    ).toBe("已存在同名条目，已更新（原文件备份为 mcp.json.bak-20261215-120000）");
  });

  it("warns when the written WorkBuddy entry stays disabled", () => {
    expect(workbuddyEntryDisabled({ path: "/h/.workbuddy/mcp.json", status: "updated" })).toBe(false);
    expect(
      workbuddyEntryDisabled({ path: "/h/.workbuddy/mcp.json", status: "updated", disabled: false }),
    ).toBe(false);
    expect(
      workbuddyEntryDisabled({ path: "/h/.workbuddy/mcp.json", status: "updated", disabled: true }),
    ).toBe(true);
    expect(
      workbuddyEntryDisabled({ path: "/h/.workbuddy/mcp.json", status: "unchanged", disabled: true }),
    ).toBe(true);
    expect(workbuddyDisabledNote).toContain("停用状态");
    expect(workbuddyDisabledNote).toContain("启用");
    expect(workbuddyDisabledNote).toContain("不会替你改这个开关");
  });

  it("formats the last client", () => {
    const now = Date.parse("2026-12-11T02:00:00Z");
    expect(
      formatLastClient({ name: "Claude Code", version: "2.1.x", at: "2026-12-11T01:55:00Z" }, now),
    ).toBe("最近连接：Claude Code 2.1.x · 5 分钟前");
    expect(formatLastClient(null, now)).toBe("尚未连接");
  });
});

describe("the guide's one ask", () => {
  const client = (id: MCPClientState["id"], installed: boolean, written: boolean): MCPClientState => ({
    id,
    name: id,
    path: `/${id}.json`,
    installed,
    written,
    writable: true,
  });

  it("only offers the clients that are installed, writable and not connected yet", () => {
    expect(mcpPendingClients([])).toEqual([]);
    const list = [client("claude-desktop", true, false), client("cursor", true, true), client("workbuddy", false, false)];
    expect(mcpPendingClients(list).map((c) => c.id)).toEqual(["claude-desktop"]);
    expect(mcpPendingClients([{ ...client("cursor", true, false), writable: false }])).toEqual([]);
  });

  it("says what is written, what the clients may do, and when the switch opens", () => {
    const on = mcpBulkIntro(true, false);
    expect(on).toContain("配置文件里加一条 opentone");
    expect(on).toContain("搜索、播放和改歌单");
    expect(on).toContain("不能下载");
    expect(on).not.toContain("总开关");
    const off = mcpBulkIntro(false, false);
    expect(off).toContain("总开关现在是关的");
    expect(off).toContain("一并打开");
    // Download already allowed: never promise 不能下载 and never touch the switch.
    expect(mcpBulkIntro(true, true)).toContain("也能发起下载");
    expect(mcpBulkIntro(true, true)).toContain("保持不动");
    expect(mcpBulkIntro(true, true)).not.toContain("不能下载");
  });

  it("reports each client as written, current, or failed", () => {
    expect(mcpBulkStatusText({ status: "added" })).toBe("已接入");
    expect(mcpBulkStatusText({ status: "created" })).toBe("已接入");
    expect(mcpBulkStatusText({ status: "unchanged" })).toBe("内容已是最新");
    expect(mcpBulkStatusText({ error: "不是合法的 JSON 对象" })).toBe("没接入：不是合法的 JSON 对象");
  });
});

describe("one-click clients", () => {
  it("only the three writable clients get the one-click entry", () => {
    for (const id of ["claude-desktop", "cursor", "workbuddy"] as const) expect(isMCPSetupId(id)).toBe(true);
    for (const id of ["claude-code", "codex", "cli"] as const) expect(isMCPSetupId(id)).toBe(false);
    // Same entry body as WorkBuddy's, under the same "mcpServers" key.
    expect(mcpSetupSnippet(spaced, args)).toBe(workbuddySnippet(spaced, args));
    expect(JSON.parse(`{${mcpSetupSnippet(spaced, args)}}`).opentone.args).toEqual(args);
    expect(mcpClients.find((c) => c.id === "claude-desktop")?.file).toBe(
      "~/Library/Application Support/Claude/claude_desktop_config.json",
    );
    expect(mcpClients.find((c) => c.id === "cursor")?.file).toBe("~/.cursor/mcp.json");
  });

  it("says download stays off when it is off, and mentions the master switch only when it is off", () => {
    const on = mcpSetupConfirmText("Cursor", true, false);
    expect(on).toBe("接入后，Cursor 可以搜索、播放和改歌单；不能下载。");
    const off = mcpSetupConfirmText("Claude Desktop", false, false);
    expect(off).toContain("接入后，Claude Desktop 可以搜索、播放和改歌单；不能下载。");
    expect(off).toContain("总开关");
    expect(off).toContain("不点这个按钮，总开关不会被打开");
    // Never a word about downloads being enabled.
    expect(off.toLowerCase()).not.toContain("允许下载");
  });

  // O1e review: the dialog used to promise "不能下载" whatever the switch said.
  it("never promises 不能下载 when downloads are already allowed", () => {
    const on = mcpSetupConfirmText("Cursor", true, true);
    expect(on).not.toContain("不能下载");
    expect(on).toContain("接入后，Cursor 可以搜索、播放和改歌单；也能发起下载。");
    expect(on).toContain("下载权限现在开着，保持不动");
    // The master-switch sentence still follows when it is off.
    const off = mcpSetupConfirmText("WorkBuddy", false, true);
    expect(off).toContain("也能发起下载");
    expect(off).toContain("总开关现在是关的");
    // And the download row of the dialog follows the same value.
    expect(mcpSetupDownloadText(true)).toContain("现在开着");
    expect(mcpSetupDownloadText(true)).not.toContain("保持关闭");
    expect(mcpSetupDownloadText(false)).toBe("保持关闭，不会因为接入而打开");
  });

  it("asks the user to reconnect in the client after writing, and to restart Claude Desktop", () => {
    expect(mcpReconnectText("Cursor", "cursor")).toBe(
      "在 Cursor 里重新连接这个 MCP 服务（改完配置要重连，否则拿不到最新的工具目录）。",
    );
    // Claude Desktop reads its config only at startup (官方文档), so it gets a restart line.
    expect(mcpReconnectText("Claude Desktop", "claude-desktop")).toContain("重启 Claude Desktop");
    expect(mcpReconnectText("Claude Desktop", "claude-desktop")).not.toBe(mcpReconnectText("Claude Desktop"));
    expect(mcpReconnectText("WorkBuddy", "workbuddy")).not.toContain("重启");
  });

  // O1e review: WorkBuddy's 停用 hint used to be shown for every client.
  it("gives the disabled hint per client", () => {
    expect(mcpDisabledNote("workbuddy", "WorkBuddy")).toBe(workbuddyDisabledNote);
    for (const [id, name] of [["claude-desktop", "Claude Desktop"], ["cursor", "Cursor"]] as const) {
      const note = mcpDisabledNote(id, name);
      expect(note).not.toContain("WorkBuddy");
      expect(note).not.toContain("状态灯");
      expect(note).toContain(name);
      expect(note).toContain("disabled");
    }
  });

  it("formats the result line for any client, shortening a known home", () => {
    const home = "/Users/a";
    expect(mcpInstallText({ path: `${home}/Library/Application Support/Claude/claude_desktop_config.json`, status: "created" }, home)).toBe(
      "文件不存在，已新建 ~/Library/Application Support/Claude/claude_desktop_config.json",
    );
    expect(mcpInstallText({ path: `${home}/.cursor/mcp.json`, status: "added" }, home)).toBe("已写入 ~/.cursor/mcp.json");
    // Without a home the full path is shown rather than a wrong ~.
    expect(mcpInstallText({ path: `${home}/.cursor/mcp.json`, status: "added" })).toBe(`已写入 ${home}/.cursor/mcp.json`);
    expect(mcpInstallText({ path: `${home}/.cursor/mcp.json`, status: "unchanged" }, home)).toBe(
      "已存在同名条目，内容已是最新",
    );
    // WorkBuddy's call site keeps the old, home-relative wording.
    expect(workbuddyInstallText({ path: `${home}/.workbuddy/mcp.json`, status: "created" })).toBe(
      "文件不存在，已新建 ~/.workbuddy/mcp.json",
    );
    expect(workbuddyInstallText({ path: `${home}/.workbuddy/mcp.json`, status: "updated" })).toBe("已存在同名条目，已更新");
  });
});

describe("download permission", () => {
  it("stays off unless allowDownload is true", () => {
    expect(mcpAllowDownload(undefined)).toBe(false);
    expect(mcpAllowDownload(null)).toBe(false);
    expect(mcpAllowDownload({})).toBe(false);
    expect(mcpAllowDownload({ allowDownload: false })).toBe(false);
    expect(mcpAllowDownload({ allowDownload: true })).toBe(true);
    expect(mcpDownloadNote).toBe("下载会占用磁盘并访问音乐平台");
  });
});
