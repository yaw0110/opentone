import { beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({
  invoke: vi.fn(async (_cmd: string, _args?: unknown): Promise<unknown> => undefined),
  handlers: new Map<string, (e: { payload: unknown }) => void>(),
  unlisten: vi.fn(),
  listen: vi.fn(),
}));

vi.mock("@tauri-apps/api/core", () => ({
  invoke: (cmd: string, args?: unknown) => h.invoke(cmd, args),
}));
vi.mock("@tauri-apps/api/event", () => ({
  listen: (name: string, cb: (e: { payload: unknown }) => void) => h.listen(name, cb),
}));

const { sidecarInfo, onSidecarEvents, scanMediaFile, requestLegacyStorage } = await import("./platform");

beforeEach(() => {
  h.invoke.mockReset();
  h.handlers.clear();
  h.unlisten.mockClear();
  h.listen.mockReset();
  h.listen.mockImplementation(async (name: string, cb: (e: { payload: unknown }) => void) => {
    h.handlers.set(name, cb);
    return h.unlisten;
  });
});

describe("sidecar shell adapters", () => {
  it("sidecarInfo asks the shell and rejects when it cannot", async () => {
    h.invoke.mockResolvedValueOnce({ url: "http://127.0.0.1:1", token: "t", alive: true });
    await expect(sidecarInfo()).resolves.toEqual({ url: "http://127.0.0.1:1", token: "t", alive: true });
    expect(h.invoke).toHaveBeenCalledWith("sidecar_info", undefined);
    h.invoke.mockRejectedValueOnce(new Error("no tauri"));
    await expect(sidecarInfo()).rejects.toThrow("no tauri");
  });

  it("onSidecarEvents maps the three events and unlistens them all", async () => {
    const changed = vi.fn();
    const exited = vi.fn();
    const stop = await onSidecarEvents({ changed, exited });
    expect([...h.handlers.keys()].sort()).toEqual(["sidecar://error", "sidecar://exited", "sidecar://restarted"]);
    const info = { url: "http://x", token: "t", alive: true };
    h.handlers.get("sidecar://restarted")!({ payload: info });
    h.handlers.get("sidecar://error")!({ payload: undefined });
    h.handlers.get("sidecar://exited")!({ payload: "code 1" });
    expect(changed).toHaveBeenNthCalledWith(1, info);
    expect(changed).toHaveBeenNthCalledWith(2, undefined);
    expect(exited).toHaveBeenCalledTimes(1);
    stop();
    expect(h.unlisten).toHaveBeenCalledTimes(3);
  });

  it("onSidecarEvents gives back a no-op, and no half-registered listeners, when listening fails", async () => {
    h.listen.mockImplementationOnce(async (name: string, cb: (e: { payload: unknown }) => void) => {
      h.handlers.set(name, cb);
      return h.unlisten;
    });
    h.listen.mockRejectedValueOnce(new Error("no tauri"));
    const stop = await onSidecarEvents({ changed: () => {}, exited: () => {} });
    expect(h.unlisten).toHaveBeenCalledTimes(1);
    expect(() => stop()).not.toThrow();
    expect(h.unlisten).toHaveBeenCalledTimes(1);
  });

  it("scanMediaFile calls the command, skips an empty path and stays silent on failure", async () => {
    await scanMediaFile("/sdcard/Music/a.mp3");
    expect(h.invoke).toHaveBeenCalledWith("scan_media_file", { path: "/sdcard/Music/a.mp3" });
    h.invoke.mockClear();
    await scanMediaFile("");
    expect(h.invoke).not.toHaveBeenCalled();
    h.invoke.mockRejectedValueOnce(new Error("missing"));
    await expect(scanMediaFile("/x")).resolves.toBeUndefined();
  });

  it("requestLegacyStorage returns the answer, or undefined when the command is missing", async () => {
    h.invoke.mockResolvedValueOnce("denied");
    await expect(requestLegacyStorage()).resolves.toBe("denied");
    h.invoke.mockRejectedValueOnce(new Error("missing"));
    await expect(requestLegacyStorage()).resolves.toBeUndefined();
  });
});
