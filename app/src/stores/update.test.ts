import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import type { UpdateState } from "../api";

/* The update store: offers a newer version once per run, lets the user choose, never decides itself. */
const srv = vi.hoisted(() => ({
  state: null as unknown as UpdateState,
  checks: [] as boolean[],
  skips: [] as string[],
  puts: [] as unknown[],
  opened: [] as string[],
}));

vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  getUpdate: async () => srv.state,
  checkUpdate: async (force: boolean) => {
    srv.checks.push(force);
    return srv.state;
  },
  skipUpdate: async (v: string) => {
    srv.skips.push(v);
    srv.state = { ...srv.state, skipped: v, notify: srv.state.latest?.version !== v && srv.state.available };
    return srv.state;
  },
  putConfig: async (c: unknown) => {
    srv.puts.push(c);
    return {};
  },
}));
vi.mock("../platform", async (orig) => ({
  ...(await orig<typeof import("../platform")>()),
  openExternal: async (u: string) => void srv.opened.push(u),
}));

import { toasts, clearToasts } from "./toast";
import { downloadLabel, installHint, updateKind, UPDATE_EVERY_MS, UPDATE_FIRST_MS, useUpdateStore } from "./update";

function newer(version = "1.9.0"): UpdateState {
  return {
    current: "1.3.5",
    auto: true,
    available: true,
    notify: true,
    checkedAt: 1,
    latest: {
      version,
      tag: `v${version}`,
      url: `https://github.com/yaw0110/opentone/releases/tag/v${version}`,
      asset: { name: `OpenTone_${version}_aarch64.dmg`, url: `https://github.com/x/${version}.dmg`, size: 1 },
    },
  };
}

beforeEach(() => {
  setActivePinia(createPinia());
  clearToasts();
  srv.checks = [];
  srv.skips = [];
  srv.puts = [];
  srv.opened = [];
  srv.state = newer();
});
afterEach(() => vi.useRealTimers());

describe("update store", () => {
  it("offers a newer version once per run with the three choices", async () => {
    const u = useUpdateStore();
    await u.check();
    await u.check();
    expect(toasts.value).toHaveLength(1);
    const t = toasts.value[0]!;
    expect(t.message).toContain("1.9.0");
    expect(t.sticky).toBe(true);
    expect(t.actions?.map((a) => a.label)).toEqual(["下载安装包", "更新内容", "跳过这个版本"]);

    const dl = t.actions![0]!;
    if ("run" in dl) dl.run();
    await Promise.resolve();
    expect(srv.opened).toEqual(["https://github.com/x/1.9.0.dmg"]);

    const skip = t.actions![2]!;
    if ("run" in skip) skip.run();
    await vi.waitFor(() => expect(srv.skips).toEqual(["1.9.0"]));
    expect(u.state?.notify).toBe(false);
  });

  it("does not toast without notify, and a manual check answers on the page only", async () => {
    srv.state = { ...newer(), notify: false, skipped: "1.9.0" };
    const u = useUpdateStore();
    await u.check();
    expect(toasts.value).toHaveLength(0);
    srv.state = newer("2.0.0");
    await u.check(true);
    expect(srv.checks).toEqual([false, true]);
    expect(toasts.value).toHaveLength(0);
    expect(u.state?.latest?.version).toBe("2.0.0");
  });

  it("timer: first call soon, then every few hours, never forced", async () => {
    vi.useFakeTimers();
    srv.state = { ...newer(), notify: false };
    const u = useUpdateStore();
    u.start();
    u.start();
    await vi.advanceTimersByTimeAsync(UPDATE_FIRST_MS);
    expect(srv.checks).toEqual([false]);
    await vi.advanceTimersByTimeAsync(UPDATE_EVERY_MS);
    expect(srv.checks).toEqual([false, false]);
    u.stop();
  });

  it("switching automatic checks saves config and checks when turned on", async () => {
    const u = useUpdateStore();
    await u.load();
    await u.setAuto(false);
    expect(srv.puts).toEqual([{ checkUpdates: false }]);
    expect(u.state?.auto).toBe(false);
    expect(srv.checks).toEqual([]);
    await u.setAuto(true);
    expect(srv.checks).toEqual([false]);
  });

  it("picks the words for each package", () => {
    const rel = newer().latest!;
    expect(updateKind(rel)).toBe("dmg");
    expect(installHint(rel)).toContain("应用程序");
    const apk = { ...rel, asset: { name: "OpenTone_1.9.0_arm64.apk", url: "u", size: 1 } };
    expect(downloadLabel(apk)).toBe("下载 APK");
    const none = { ...rel, asset: undefined };
    expect(downloadLabel(none)).toBe("打开发布页");
    expect(updateKind({ ...rel, asset: { name: "OpenTone_1.9.0_aarch64.app.zip", url: "u", size: 1 } })).toBe("zip");
  });
});
