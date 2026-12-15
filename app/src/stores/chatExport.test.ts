import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";

const sessions = [{ id: "s1", title: "夜跑/歌单: 第2版?", createdAt: 1, updatedAt: 2 }];
vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  getState: vi.fn(async () => null),
  putState: vi.fn(async () => {}),
  listAgentSessions: vi.fn(async () => ({ sessions })),
  exportAgentSession: vi.fn(async () => ({ format: "opentone-session", messages: [{ seq: 1 }] })),
  saveAgentSessionExport: vi.fn(async (_id: string, path: string) => ({ ok: true, path, bytes: 10 })),
}));
const platform = vi.hoisted(() => ({
  pickSavePath: vi.fn<(name: string, ext: string) => Promise<string | null | undefined>>(),
  downloadTextFile: vi.fn(),
}));
vi.mock("../platform", async (orig) => ({ ...(await orig<typeof import("../platform")>()), ...platform }));

import { exportAgentSession, saveAgentSessionExport } from "../api";
import { toasts } from "./toast";
import { useChatStore } from "./chat";

describe("exporting a conversation", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    toasts.value = [];
    setActivePinia(createPinia());
  });

  async function chatWithSessions() {
    const chat = useChatStore();
    await chat.refreshSessions();
    return chat;
  }

  it("in the app: the system save dialog picks the file and the sidecar writes it", async () => {
    platform.pickSavePath.mockResolvedValue("/Users/me/夜跑.json");
    const chat = await chatWithSessions();
    await chat.exportSession("s1");
    // A file name that is safe on every system, and always .json.
    expect(platform.pickSavePath).toHaveBeenCalledWith("夜跑 歌单 第2版.json", "json");
    expect(saveAgentSessionExport).toHaveBeenCalledWith("s1", "/Users/me/夜跑.json");
    expect(exportAgentSession).not.toHaveBeenCalled();
    expect(toasts.value.at(-1)?.message).toBe("已导出到 /Users/me/夜跑.json");
  });

  it("cancelling the dialog does nothing", async () => {
    platform.pickSavePath.mockResolvedValue(null);
    const chat = await chatWithSessions();
    await chat.exportSession("s1");
    expect(saveAgentSessionExport).not.toHaveBeenCalled();
    expect(platform.downloadTextFile).not.toHaveBeenCalled();
    expect(toasts.value).toHaveLength(0);
  });

  it("without a save dialog (browser): downloads the JSON", async () => {
    platform.pickSavePath.mockResolvedValue(undefined);
    const chat = await chatWithSessions();
    await chat.exportSession("s1");
    expect(saveAgentSessionExport).not.toHaveBeenCalled();
    const [name, text] = platform.downloadTextFile.mock.calls[0]!;
    expect(name).toBe("夜跑 歌单 第2版.json");
    expect(JSON.parse(text as string)).toEqual({ format: "opentone-session", messages: [{ seq: 1 }] });
  });

  it("says so when it fails", async () => {
    platform.pickSavePath.mockResolvedValue("/x/y.json");
    vi.mocked(saveAgentSessionExport).mockRejectedValueOnce(new Error("boom"));
    const chat = await chatWithSessions();
    await chat.exportSession("s1");
    expect(toasts.value.at(-1)?.kind).toBe("error");
  });
});
