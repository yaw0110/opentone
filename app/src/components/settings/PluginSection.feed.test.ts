// @vitest-environment jsdom
import { createPinia } from "pinia";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createApp } from "vue";
import type { PluginInfo } from "../../api";

/* A plugin a subscription provides lives in memory only: it is labelled 订阅 and has no switch and no 卸载. */
vi.stubGlobal("ResizeObserver", class {
  observe() {}
  unobserve() {}
  disconnect() {}
});

// jsdom has no layout: a menu's anchor would count as collapsed and close it at once
vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ width: 20, height: 20, left: 0, top: 0, right: 20, bottom: 20, x: 0, y: 0, toJSON() {} });

const srv = vi.hoisted(() => ({ plugins: [] as unknown[] }));
vi.mock("../../api", async (orig) => ({
  ...(await orig<typeof import("../../api")>()),
  listPlugins: async () => ({ plugins: srv.plugins, builtin: [] }),
}));
vi.mock("vue-router", () => ({ useRoute: () => ({ hash: "" }) }));

import PluginSection from "./PluginSection.vue";

function info(id: string, over: Partial<PluginInfo> = {}): PluginInfo {
  return {
    id,
    name: `音源 ${id}`,
    version: "1.0.0",
    hosts: ["api.example.com"],
    caps: { search: true, toplist: false, lyrics: false, url: true, download: false },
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
const q = <T extends Element = HTMLElement>(root: ParentNode, sel: string) => root.querySelector<T>(sel);
async function tick() {
  for (let i = 0; i < 6; i++) await new Promise((r) => setTimeout(r, 0));
}
async function mount() {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const a = createApp(PluginSection);
  a.use(createPinia());
  a.mount(host);
  app = a;
  await tick();
}
const rowOf = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="plugin-row"][data-origin="${id}"]`)!;

afterEach(() => {
  app?.unmount();
  app = null;
  document.body.innerHTML = "";
});

describe("a subscription's plugin in 设置 → 音源", () => {
  it("is tagged 订阅 and has no switch, while an installed one keeps its switch and no tag", async () => {
    srv.plugins = [info("mine"), info("fed", { origin: "feed", feed: "f1", sourceUrl: undefined })];
    await mount();
    const fed = rowOf("feed");
    const own = rowOf("url");
    expect(q(fed, '[data-testid="plugin-feed-tag"]')?.textContent).toBe("订阅");
    expect(q(fed, "input.switch")).toBeNull();
    expect(q(own, '[data-testid="plugin-feed-tag"]')).toBeNull();
    expect(q(own, "input.switch")).not.toBeNull();
  });

  it("its menu has 设置 (when it declares settings), 详情 and 重新加载 but no 卸载", async () => {
    srv.plugins = [
      info("mine"),
      info("fed", { origin: "feed", feed: "f1", sourceUrl: undefined, settings: [{ key: "uid", label: "uid", type: "text", set: false }] }),
    ];
    await mount();
    const menuText = async (row: HTMLElement) => {
      q<HTMLButtonElement>(row, ".icon-btn")!.click();
      await tick();
      const t = Array.from(document.body.querySelectorAll(".menu .menu-item")).map((e) => e.textContent?.trim());
      q<HTMLButtonElement>(row, ".icon-btn")!.click(); // closes it again
      await tick();
      return t;
    };
    expect(await menuText(rowOf("feed"))).toEqual(["设置", "详情", "重新加载"]);
    expect(await menuText(rowOf("url"))).toContain("卸载");
  });
});
