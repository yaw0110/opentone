import { describe, expect, it } from "vitest";
import { claudeCodeLine, cliLinkCommand, cliToolsCommand, codexToml, formatLastClient, mcpAllowDownload, mcpDownloadNote, mcpServersJSON, mcpSnippet } from "./mcpSetup";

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

  it("formats the last client", () => {
    const now = Date.parse("2026-12-11T02:00:00Z");
    expect(
      formatLastClient({ name: "Claude Code", version: "2.1.x", at: "2026-12-11T01:55:00Z" }, now),
    ).toBe("最近连接：Claude Code 2.1.x · 5 分钟前");
    expect(formatLastClient(null, now)).toBe("尚未连接");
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
