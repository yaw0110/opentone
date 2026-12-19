import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";

const srv = vi.hoisted(() => ({
  state: new Map<string, unknown>(),
  plugins: [] as { origin?: string }[],
  folders: 0,
  services: 0,
  fail: false,
  writes: [] as [string, unknown][],
}));

vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  getState: vi.fn(async (k: string) => (srv.state.has(k) ? srv.state.get(k) : null)),
  putState: vi.fn(async (k: string, v: unknown) => {
    srv.state.set(k, v);
    srv.writes.push([k, v]);
  }),
  listPlugins: vi.fn(async () => {
    if (srv.fail) throw new Error("sidecar down");
    return { plugins: srv.plugins, builtin: [] };
  }),
  localStatus: vi.fn(async () => {
    if (srv.fail) throw new Error("sidecar down");
    return { folders: Array.from({ length: srv.folders }, () => "/m"), count: 0, scanning: false, added: 0, updated: 0, removed: 0 };
  }),
  getAgentConfig: vi.fn(async () => {
    if (srv.fail) throw new Error("sidecar down");
    return { active: "", services: Array.from({ length: srv.services }, () => ({})) };
  }),
}));

import { ownPlugins, welcomeNeeded } from "./welcome";

describe("ownPlugins", () => {
  it("counts the user's plugins, not the bundled source", () => {
    expect(ownPlugins([])).toBe(0);
    expect(ownPlugins([{ origin: "builtin" }])).toBe(0);
    expect(ownPlugins([{ origin: "builtin" }, { origin: "file" }])).toBe(1);
    expect(ownPlugins([{ origin: "builtin" }, {}, { origin: "feed" }])).toBe(2);
  });
});

describe("who sees the guide", () => {
  it("needs all three empty and welcome_done unset", () => {
    expect(welcomeNeeded({ welcomeDone: false, plugins: 0, localFolders: 0, services: 0 })).toBe(true);
    expect(welcomeNeeded({ welcomeDone: true, plugins: 0, localFolders: 0, services: 0 })).toBe(false);
    expect(welcomeNeeded({ welcomeDone: false, plugins: 1, localFolders: 0, services: 0 })).toBe(false);
    expect(welcomeNeeded({ welcomeDone: false, plugins: 0, localFolders: 1, services: 0 })).toBe(false);
    expect(welcomeNeeded({ welcomeDone: false, plugins: 0, localFolders: 0, services: 1 })).toBe(false);
  });
});

describe("welcome store", () => {
  beforeEach(() => {
    srv.state.clear();
    srv.writes = [];
    srv.plugins = [];
    srv.folders = 0;
    srv.services = 0;
    srv.fail = false;
    vi.resetModules();
    setActivePinia(createPinia());
  });

  it("opens on a fresh install", async () => {
    const { useWelcomeStore } = await import("./welcome");
    const w = useWelcomeStore();
    await w.check();
    expect(w.open).toBe(true);
    expect(w.checked).toBe(true);
  });

  it("still opens when only the bundled Jamendo is installed", async () => {
    srv.plugins = [{ origin: "builtin" }];
    const { useWelcomeStore } = await import("./welcome");
    const w = useWelcomeStore();
    await w.check();
    expect(w.open).toBe(true);
  });

  it("stays away for someone who has anything configured or already saw it", async () => {
    const { useWelcomeStore } = await import("./welcome");
    srv.state.set("welcome_done", true);
    await useWelcomeStore().check();
    expect(useWelcomeStore().open).toBe(false);

    srv.state.clear();
    srv.plugins = [{ origin: "builtin" }, { origin: "file" }];
    setActivePinia(createPinia());
    await useWelcomeStore().check();
    expect(useWelcomeStore().open).toBe(false);
  });

  it("closing writes welcome_done once, and a later start does not open it", async () => {
    const { useWelcomeStore } = await import("./welcome");
    const w = useWelcomeStore();
    await w.check();
    w.close();
    expect(w.open).toBe(false);
    expect(srv.state.get("welcome_done")).toBe(true);
    expect(srv.writes).toEqual([["welcome_done", true]]);
    w.close();
    expect(srv.writes).toHaveLength(1);

    setActivePinia(createPinia());
    const again = useWelcomeStore();
    await again.check();
    expect(again.open).toBe(false);
  });

  it("设置 can reopen it; closing again does not rewrite the kv", async () => {
    const { useWelcomeStore } = await import("./welcome");
    const w = useWelcomeStore();
    await w.check();
    w.close();
    w.reopen();
    expect(w.open).toBe(true);
    w.close();
    expect(srv.writes).toHaveLength(1);
  });

  it("a failed read never covers a working window", async () => {
    srv.fail = true;
    const { useWelcomeStore } = await import("./welcome");
    const w = useWelcomeStore();
    await w.check();
    expect(w.open).toBe(false);
  });
});
