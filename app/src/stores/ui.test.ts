import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";

const state = new Map<string, unknown>();
vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  getState: vi.fn(async (k: string) => (state.has(k) ? state.get(k) : null)),
  putState: vi.fn(async (k: string, v: unknown) => void state.set(k, v)),
}));

import { putState } from "../api";

describe("ui mode", () => {
  beforeEach(() => {
    state.clear();
    vi.mocked(putState).mockClear();
    vi.resetModules();
    setActivePinia(createPinia());
  });

  it("starts in App mode for people who never chose", async () => {
    const { useUiStore } = await import("./ui");
    const ui = useUiStore();
    await ui.init();
    expect(ui.mode).toBe("app");
    expect(ui.loaded).toBe(true);
  });

  it("persists the mode and restores it on the next start", async () => {
    const { useUiStore } = await import("./ui");
    const ui = useUiStore();
    await ui.init();
    ui.setMode("agent");
    expect(putState).toHaveBeenCalledWith("ui_mode", "agent");
    setActivePinia(createPinia());
    const again = useUiStore();
    await again.init();
    expect(again.mode).toBe("agent");
  });

  it("remembers the open session across a reload", async () => {
    const { useUiStore } = await import("./ui");
    const ui = useUiStore();
    await ui.init();
    ui.rememberSession("s42");
    ui.rememberSession("s42");
    expect(vi.mocked(putState).mock.calls.filter((c) => c[0] === "agent_last_session")).toHaveLength(1);
    setActivePinia(createPinia());
    const again = useUiStore();
    await again.init();
    expect(again.lastSession).toBe("s42");
  });

  it("the old /chat link opens Agent mode even before the saved mode loads", async () => {
    state.set("ui_mode", "app");
    const { requestAgentMode, useUiStore } = await import("./ui");
    requestAgentMode();
    const ui = useUiStore();
    await ui.init();
    expect(ui.mode).toBe("agent");
  });

  it("a model configured in the guide takes a never-chosen window into Agent mode and writes kv (R9)", async () => {
    const { useUiStore } = await import("./ui");
    const ui = useUiStore();
    await ui.init();
    ui.adoptAgentMode();
    expect(ui.mode).toBe("agent");
    expect(state.get("ui_mode")).toBe("agent");
  });

  it("a mode saved from before stays exactly as it is", async () => {
    state.set("ui_mode", "app");
    const { useUiStore } = await import("./ui");
    const ui = useUiStore();
    await ui.init();
    ui.adoptAgentMode();
    expect(ui.mode).toBe("app");
    expect(putState).not.toHaveBeenCalledWith("ui_mode", "agent");
  });

  it("a mode chosen in this window is not overridden by a later model", async () => {
    const { useUiStore } = await import("./ui");
    const ui = useUiStore();
    await ui.init();
    ui.setMode("app");
    vi.mocked(putState).mockClear();
    ui.adoptAgentMode();
    expect(ui.mode).toBe("app");
    expect(putState).not.toHaveBeenCalled();
  });
});
