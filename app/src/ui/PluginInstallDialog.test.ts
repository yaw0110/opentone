// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { createApp } from "vue";
import type { PluginPreview } from "../api";

/* The install confirmation of a plugin that brings several sources (PLUGIN-SPEC §7.5). */
vi.stubGlobal("ResizeObserver", class {
  observe() {}
  unobserve() {}
  disconnect() {}
});

import PluginInstallDialog from "./PluginInstallDialog.vue";
import { askPluginInstall, pluginInstallRequest } from "./pluginInstall";

function preview(over: Partial<PluginPreview> = {}): PluginPreview {
  return {
    stageId: "s",
    expiresAt: 0,
    id: "demo-pack",
    name: "示例音源包",
    version: "2.0.0",
    oldVersion: "1.0.0",
    kind: "upgrade",
    hosts: ["api.alpha.example", "cdn.alpha.example", "beta.example"],
    newHosts: ["cdn.alpha.example"],
    caps: { search: true, url: true },
    settings: [],
    sha256: "0123456789abcdef",
    size: 10,
    origin: "file",
    sources: [
      {
        id: "alpha",
        name: "甲音源",
        hosts: ["api.alpha.example", "cdn.alpha.example"],
        newHosts: ["cdn.alpha.example"],
        caps: { search: true, url: true },
        settings: [{ key: "cookie", label: "Cookie", type: "password" }],
      },
      { id: "beta", name: "乙音源", hosts: ["beta.example"], newHosts: [], caps: { search: true }, settings: [] },
    ],
    addedSources: [{ id: "beta", name: "乙音源" }],
    removedSources: [{ id: "old", name: "旧音源" }],
    takeover: [{ id: "solo", name: "旧的单音源插件" }],
    ...over,
  } as PluginPreview;
}

let app: { unmount: () => void } | null = null;
function mount() {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const a = createApp(PluginInstallDialog);
  a.mount(host);
  app = a;
}
const text = () => document.body.textContent ?? "";
async function tick() {
  for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0));
}

afterEach(() => {
  app?.unmount();
  app = null;
  pluginInstallRequest.value = null;
  document.body.innerHTML = "";
});

describe("the install confirmation of a multi-source plugin", () => {
  it("lists every source with its own sites, new ones marked", async () => {
    askPluginInstall(preview());
    mount();
    await tick();
    expect(document.body.querySelector('[role="dialog"]')?.getAttribute("aria-label")).toBe("升级「示例音源包」 1.0.0 → 2.0.0");
    const alpha = document.body.querySelector('[data-testid="install-source-alpha"]');
    const beta = document.body.querySelector('[data-testid="install-source-beta"]');
    expect(alpha?.textContent).toContain("甲音源");
    expect(alpha?.textContent).toContain("api.alpha.example");
    expect(alpha?.querySelector(".fresh")?.textContent).toContain("cdn.alpha.example");
    expect(alpha?.textContent).toContain("Cookie（凭证）");
    expect(beta?.textContent).toContain("乙音源");
    expect(beta?.textContent).toContain("beta.example");
    expect(beta?.querySelector(".fresh")).toBeNull();
  });

  it("says what the upgrade adds and drops and what it takes over", async () => {
    askPluginInstall(preview());
    mount();
    await tick();
    const changes = document.body.querySelector('[data-testid="install-changes"]')?.textContent ?? "";
    expect(changes).toContain("新增音源：乙音源");
    expect(changes).toContain("移除音源：旧音源");
    expect(changes).toContain("会接管已单独安装的：旧的单音源插件（它们的设置保留）");
    expect(text()).toContain("这是第三方代码");
  });

  it("确认 settles the request", async () => {
    const done = askPluginInstall(preview());
    mount();
    await tick();
    const confirm = Array.from(document.body.querySelectorAll<HTMLButtonElement>(".dialog-actions .btn")).find((b) => b.textContent?.trim() === "升级")!;
    confirm.click();
    await expect(done).resolves.toBe(true);
  });
});
