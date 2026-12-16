import { afterEach, describe, expect, it } from "vitest";
import { askMCPSetup, mcpSetupRequest } from "./mcpSetup";

const claude = { id: "claude-desktop" as const, name: "Claude Desktop", path: "/h/Library/Application Support/Claude/claude_desktop_config.json", masterOn: false, allowDownload: false };

afterEach(() => {
  mcpSetupRequest.value = null;
});

describe("askMCPSetup", () => {
  it("resolves with the user's choice and clears the request", async () => {
    const p = askMCPSetup(claude);
    expect(mcpSetupRequest.value?.id).toBe("claude-desktop");
    expect(mcpSetupRequest.value?.masterOn).toBe(false);
    mcpSetupRequest.value!.choose(true);
    await expect(p).resolves.toBe(true);
    expect(mcpSetupRequest.value).toBeNull();
  });

  it("cancel resolves false", async () => {
    const p = askMCPSetup({ ...claude, id: "cursor", name: "Cursor" });
    mcpSetupRequest.value!.choose(false);
    await expect(p).resolves.toBe(false);
    expect(mcpSetupRequest.value).toBeNull();
  });

  it("a newer request declines the one still open", async () => {
    const first = askMCPSetup(claude);
    const second = askMCPSetup({ ...claude, id: "workbuddy", name: "WorkBuddy", masterOn: true });
    await expect(first).resolves.toBe(false);
    expect(mcpSetupRequest.value?.id).toBe("workbuddy");
    mcpSetupRequest.value!.choose(true);
    await expect(second).resolves.toBe(true);
  });

  it("carries the real download permission into the dialog", async () => {
    const p = askMCPSetup({ ...claude, id: "cursor", name: "Cursor", allowDownload: true });
    expect(mcpSetupRequest.value?.allowDownload).toBe(true);
    mcpSetupRequest.value!.choose(false);
    await expect(p).resolves.toBe(false);
    // Nothing is assumed when the caller does not know it: false, not undefined.
    const q = askMCPSetup(claude);
    expect(mcpSetupRequest.value?.allowDownload).toBe(false);
    mcpSetupRequest.value!.choose(false);
    await expect(q).resolves.toBe(false);
  });

  it("would not open the master switch when it is already on", async () => {
    const p = askMCPSetup({ ...claude, masterOn: true });
    expect(mcpSetupRequest.value?.masterOn).toBe(true);
    mcpSetupRequest.value!.choose(false);
    await expect(p).resolves.toBe(false);
  });
});
