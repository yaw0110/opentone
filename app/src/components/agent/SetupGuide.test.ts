// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import { createApp, nextTick, type App } from "vue";

/*
 * The model form (R5): the provider cards come from the sidecar (no provider here), picking one fills
 * its address and puts the cursor in the Key box, the catalogue greys a model that cannot call tools,
 * and the draft - key included - survives leaving the page and coming back (module memory, no disk).
 * A save drops it. The api is mocked: this is about the form, not the network.
 */
vi.mock("../../api", async () => {
  const actual = await vi.importActual<typeof import("../../api")>("../../api");
  return {
    ...actual,
    getAgentConfig: vi.fn(async () => ({ baseURL: "", model: "", approval: "auto", hasKey: false, active: "", services: [] })),
    getAgentPresets: vi.fn(async () => ({
      pinned: [{ id: "deepseek", name: "DeepSeek", api: "https://api.deepseek.com", env: ["DEEPSEEK_API_KEY"], doc: "https://api-docs.deepseek.com" }],
      providers: [],
      source: "https://models.dev/api.json",
      fetched: "2026-12-16",
    })),
    getAgentPreset: vi.fn(async () => ({
      id: "deepseek", name: "DeepSeek", api: "https://api.deepseek.com", env: ["DEEPSEEK_API_KEY"], doc: "https://api-docs.deepseek.com",
      models: [
        { id: "deepseek-chat", name: "DeepSeek Chat", tool_call: true },
        { id: "embed", name: "Embedding", tool_call: false },
      ],
    })),
    detectAgentModels: vi.fn(async () => ({ found: [] })),
    listStageModels: vi.fn(async () => ({ models: [] })),
    testAgentConfig: vi.fn(async () => ({ ok: true })),
    createAgentService: vi.fn(async () => ({ baseURL: "https://api.deepseek.com", model: "deepseek-chat", approval: "auto", hasKey: true, active: "s1", services: [{ id: "s1", baseURL: "https://api.deepseek.com", model: "deepseek-chat", hasKey: true }] })),
    updateAgentService: vi.fn(),
    deleteAgentService: vi.fn(),
  };
});
vi.mock("../../stores/chat", () => ({ useChatStore: () => ({ refreshConfig: vi.fn() }) }));
vi.mock("../../ui/Icon.vue", () => ({ default: { template: "<i />" } }));

import { forgetDraft, readModelDraft } from "../../utils/agentConfigDraft";
import SetupGuide from "./SetupGuide.vue";

let app: App | null = null;
let root: HTMLElement;
const flush = async () => { await new Promise((r) => setTimeout(r, 0)); await nextTick(); await flushMicro(); };
const flushMicro = async () => { for (let i = 0; i < 5; i++) await Promise.resolve(); };

async function mount() {
  root = document.createElement("div");
  document.body.appendChild(root);
  app = createApp(SetupGuide, { compact: true });
  app.use(createPinia());
  setActivePinia(createPinia());
  app.mount(root);
  await flush();
  return root;
}

function unmount() {
  app?.unmount();
  app = null;
  root.remove();
}

const key = () => root.querySelector('input[aria-label="API Key"]') as HTMLInputElement;
const model = () => root.querySelector('input[aria-label="模型名"]') as HTMLInputElement;
const modelSelect = () => root.querySelector('select[aria-label="模型名"]') as HTMLSelectElement;

describe("SetupGuide", () => {
  beforeEach(() => forgetDraft("new"));
  afterEach(() => { unmount(); forgetDraft("new"); });

  it("the sidecar's cards fill the address, focus the Key, and a tool_call:false model is greyed", async () => {
    await mount();
    const card = [...root.querySelectorAll("button")].find((b) => b.textContent?.includes("DeepSeek"))!;
    card.click();
    await flush();
    const url = root.querySelector('input[placeholder="https://…/v1"]') as HTMLInputElement;
    expect(url.value).toBe("https://api.deepseek.com");
    expect(document.activeElement).toBe(key());
    expect(root.textContent).toContain("去申请 Key");
    const embed = [...root.querySelectorAll("option")].find((o) => o.value === "embed")!;
    expect(embed.disabled).toBe(true);
    expect(embed.textContent).toContain("不支持工具调用，助手用不了");
  });

  it("keeps what was typed across an unmount and a mount, key included", async () => {
    await mount();
    ([...root.querySelectorAll("button")].find((b) => b.textContent?.includes("DeepSeek"))! as HTMLButtonElement).click();
    await flush();
    key().value = "sk-draft";
    key().dispatchEvent(new Event("input"));
    modelSelect().value = "deepseek-chat";
    modelSelect().dispatchEvent(new Event("change"));
    await flush();
    expect(readModelDraft("new").form.apiKey).toBe("sk-draft");
    unmount();
    await mount();
    expect(key().value).toBe("sk-draft");
    expect(model().value).toBe("deepseek-chat");
    // the catalogue is not in the draft: a remount asks it again, so the fallback list is still there
    expect(root.textContent).toContain("来自目录");
  });

  it("a save drops the draft", async () => {
    await mount();
    ([...root.querySelectorAll("button")].find((b) => b.textContent?.includes("DeepSeek"))! as HTMLButtonElement).click();
    await flush();
    key().value = "sk-save";
    key().dispatchEvent(new Event("input"));
    modelSelect().value = "deepseek-chat";
    modelSelect().dispatchEvent(new Event("change"));
    await flush();
    ([...root.querySelectorAll("button")].find((b) => b.textContent === "测试并保存")! as HTMLButtonElement).click();
    await flush();
    await new Promise((r) => setTimeout(r, 50));
    expect(readModelDraft("new").form.apiKey).toBe("");
    expect(readModelDraft("new").form.baseURL).toBe("");
  });
});
