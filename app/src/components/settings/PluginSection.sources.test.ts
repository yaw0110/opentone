// @vitest-environment jsdom
import { createPinia, setActivePinia } from "pinia";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createApp } from "vue";
import type { PluginInfo, PluginSourceInfo } from "../../api";
import { useSettingsStore } from "../../stores/settings";

/* 设置 → 音源: one card per plugin, one line per source (PLUGIN-SPEC §7.5). */
vi.stubGlobal("ResizeObserver", class {
  observe() {}
  unobserve() {}
  disconnect() {}
});
vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ width: 20, height: 20, left: 0, top: 0, right: 20, bottom: 20, x: 0, y: 0, toJSON() {} });

const srv = vi.hoisted(() => ({ plugins: [] as unknown[] }));
vi.mock("../../api", async (orig) => ({
  ...(await orig<typeof import("../../api")>()),
  listPlugins: async () => ({ plugins: srv.plugins, builtin: [] }),
  putConfig: async () => ({}),
}));
vi.mock("vue-router", () => ({ useRoute: () => ({ hash: "" }) }));

import PluginSection from "./PluginSection.vue";

function source(id: string, over: Partial<PluginSourceInfo> = {}): PluginSourceInfo {
  return {
    id,
    name: `音源 ${id}`,
    hosts: [`${id}.example`],
    caps: { search: true, url: true, toplist: false, lyrics: false, download: false },
    running: true,
    settings: [],
    ...over,
  };
}

function info(id: string, over: Partial<PluginInfo> = {}): PluginInfo {
  return {
    id,
    name: `插件 ${id}`,
    version: "1.0.0",
    sources: [source(id)],
    hosts: [`${id}.example`],
    caps: { search: true, url: true, toplist: false, lyrics: false, download: false },
    enabled: true,
    running: true,
    origin: "url",
    sourceUrl: "https://x.example/a.js",
    sha256: "0123456789abcdef",
    installedAt: 1,
    updatedAt: 1,
    createdBy: "user",
    updatedBy: "user",
    settings: [],
    ...over,
  } as PluginInfo;
}

let app: { unmount: () => void } | null = null;
let pinia = createPinia();
async function tick() {
  for (let i = 0; i < 6; i++) await new Promise((r) => setTimeout(r, 0));
}
async function mount() {
  const host = document.createElement("div");
  document.body.appendChild(host);
  pinia = createPinia();
  setActivePinia(pinia);
  const a = createApp(PluginSection);
  a.use(pinia);
  a.mount(host);
  app = a;
  await tick();
}
const rowOf = (origin: string) => document.body.querySelector<HTMLElement>(`[data-testid="plugin-row"][data-origin="${origin}"]`)!;
const switches = (root: ParentNode) => Array.from(root.querySelectorAll<HTMLInputElement>("input.switch"));

afterEach(() => {
  app?.unmount();
  app = null;
  document.body.innerHTML = "";
});

describe("a plugin with several sources", () => {
  it("is one card, with a line per source for its switch, sites and settings", async () => {
    srv.plugins = [
      info("pack", {
        name: "示例音源包",
        sources: [
          source("alpha", { name: "甲", settings: [{ key: "cookie", label: "Cookie", type: "password", set: false }] }),
          source("beta", { name: "乙", hosts: ["beta.example", "cdn.beta.example"] }),
        ],
        hosts: ["alpha.example", "beta.example", "cdn.beta.example"],
      }),
    ];
    await mount();
    const row = rowOf("url");
    const lines = Array.from(row.querySelectorAll<HTMLElement>('[data-testid="plugin-source-row"]'));
    expect(lines).toHaveLength(2);
    expect(lines[0].textContent).toContain("甲");
    expect(lines[0].textContent).toContain("alpha");
    expect(lines[0].textContent).toContain("alpha.example");
    expect(lines[1].textContent).toContain("beta.example、cdn.beta.example");
    // one settings button, on the source that declares a setting
    expect(lines[0].querySelectorAll("button")).toHaveLength(1);
    expect(lines[1].querySelectorAll("button")).toHaveLength(0);
    // one 搜索 switch per source, one 启用 switch for the plugin
    expect(switches(row)).toHaveLength(3);
  });

  it("each source's switch is the platform switch (config.toml platforms)", async () => {
    srv.plugins = [info("pack", { sources: [source("alpha", { name: "甲" }), source("beta", { name: "乙" })] })];
    await mount();
    const settings = useSettingsStore();
    settings.selectedPlatforms = ["alpha"];
    await tick();
    const row = rowOf("url");
    const a = row.querySelector<HTMLInputElement>('input[aria-label="在搜索和榜单里启用 甲"]')!;
    const b = row.querySelector<HTMLInputElement>('input[aria-label="在搜索和榜单里启用 乙"]')!;
    expect(a.checked).toBe(true);
    expect(b.checked).toBe(false);
    b.click();
    expect(settings.selectedPlatforms).toContain("beta");
  });

  it("the switches are greyed out while the whole plugin is disabled", async () => {
    srv.plugins = [info("pack", { enabled: false, running: false, sources: [source("alpha", { name: "甲" }), source("beta", { name: "乙" })] })];
    await mount();
    const row = rowOf("url");
    expect(Array.from(row.querySelectorAll<HTMLInputElement>('input[aria-label^="在搜索和榜单里启用"]')).every((s) => s.disabled)).toBe(true);
    expect(row.querySelector<HTMLInputElement>('input[aria-label="启用 插件 pack"]')).not.toBeNull();
  });
});

describe("a plugin with one source", () => {
  it("folds it into the card header instead of adding a second line", async () => {
    srv.plugins = [info("solo", { name: "单音源", sources: [source("hello", { name: "Hello" })] })];
    await mount();
    const row = rowOf("url");
    expect(row.querySelectorAll('[data-testid="plugin-source-row"]')).toHaveLength(0);
    const head = row.querySelector('[data-testid="plugin-source-single"]');
    expect(head?.textContent).toContain("hello");
    expect(head?.textContent).toContain("hello.example");
    // both the source's 搜索 switch and the plugin's 启用 switch stay reachable
    expect(row.querySelector('input[aria-label="在搜索和榜单里启用 Hello"]')).not.toBeNull();
    expect(row.querySelector('input[aria-label="启用 单音源"]')).not.toBeNull();
  });

  it("a subscription's plugin keeps its source switch but has no plugin switch", async () => {
    srv.plugins = [info("fed", { origin: "feed", feed: "f1", sourceUrl: undefined, sources: [source("fed", { name: "订阅音源" })] })];
    await mount();
    const row = rowOf("feed");
    expect(row.querySelector('input[aria-label="在搜索和榜单里启用 订阅音源"]')).not.toBeNull();
    expect(row.querySelector('input[aria-label="启用 插件 fed"]')).toBeNull();
  });
});
