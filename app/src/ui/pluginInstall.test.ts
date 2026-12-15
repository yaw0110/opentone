import { afterEach, describe, expect, it, vi } from "vitest";
import type { PluginPreview } from "../api";
import { askPluginInstall, pluginInstallRequest } from "./pluginInstall";

const pv = { stageId: "s", id: "demo", name: "示例", version: "1.0.0", kind: "install" } as PluginPreview;

afterEach(() => {
  vi.useRealTimers();
  pluginInstallRequest.value = null;
});

describe("askPluginInstall", () => {
  it("resolves with the user's choice and clears the request", async () => {
    const p = askPluginInstall(pv);
    expect(pluginInstallRequest.value?.preview.id).toBe("demo");
    pluginInstallRequest.value!.choose(true);
    await expect(p).resolves.toBe(true);
    expect(pluginInstallRequest.value).toBeNull();
  });

  it("an AI install times out as declined", async () => {
    vi.useFakeTimers();
    const p = askPluginInstall(pv, { source: "app", ms: 60_000 });
    expect(pluginInstallRequest.value?.source).toBe("app");
    vi.advanceTimersByTime(60_000);
    await expect(p).resolves.toBe(false);
  });

  it("a newer request declines the open one", async () => {
    const first = askPluginInstall(pv);
    const second = askPluginInstall({ ...pv, id: "other" });
    await expect(first).resolves.toBe(false);
    expect(pluginInstallRequest.value?.preview.id).toBe("other");
    pluginInstallRequest.value!.choose(false);
    await expect(second).resolves.toBe(false);
  });
});
