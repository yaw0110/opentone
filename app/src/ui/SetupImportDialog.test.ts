// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import { createApp } from "vue";
import type { SetupInspectResult, SetupModel, SetupPlugin } from "../api";

/*
 * The confirmation itself (R4, docs/wiki/platform/setup-import.md「界面」): mounted for real, so what is
 * checked is what the user sees — the boxes and their state, the button's number, a downgrade left
 * unticked, and a model whose input had no name that cannot be ticked until one is chosen.
 */
vi.stubGlobal("ResizeObserver", class {
  observe() {}
  unobserve() {}
  disconnect() {}
});

const store = vi.hoisted(() => ({
  testModel: null as null | ((...a: unknown[]) => unknown),
  listModels: null as null | ((...a: unknown[]) => unknown),
  duplicateOf: null as null | ((...a: unknown[]) => unknown),
}));
vi.mock("../stores/setup", async () => {
  const { defineStore } = await import("pinia");
  return {
    useSetupStore: defineStore("setup", () => ({
      busy: false,
      last: null,
      testModel: (...a: unknown[]) => (store.testModel ? store.testModel(...a) : { ok: true }),
      listModels: (...a: unknown[]) => (store.listModels ? store.listModels(...a) : { models: [] }),
      duplicateOf: (...a: unknown[]) => (store.duplicateOf ? store.duplicateOf(...a) : ""),
    })),
  };
});

import SetupImportDialog from "./SetupImportDialog.vue";
import { askSetupImport, setupImportRequest, type SetupApply } from "./setupImport";

function plugin(id: string, over: Partial<SetupPlugin> = {}): SetupPlugin {
  return {
    stageId: `stage-${id}`,
    expiresAt: 0,
    id,
    name: `音源 ${id}`,
    version: "1.0.0",
    hosts: [],
    caps: { search: true, toplist: false, lyrics: false, url: true, download: false },
    settings: [],
    sha256: "0123456789abcdef",
    size: 10,
    origin: "file",
    kind: "install",
    newHosts: [],
    source: `${id}.js`,
    ...over,
  } as SetupPlugin;
}

function model(index: number, over: Partial<SetupModel> = {}): SetupModel {
  return {
    index,
    name: "服务",
    baseURL: "https://api.example.com/v1",
    host: "api.example.com",
    model: "m-1",
    hasKey: true,
    contextWindow: 0,
    needsModel: false,
    local: false,
    ...over,
  };
}

let mounted: { unmount: () => void } | null = null;

/** Mounts the dialog on its own (App.vue's slot in the real app) and returns its root element. */
function mount(): HTMLElement {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const app = createApp(SetupImportDialog);
  app.use(createPinia());
  app.mount(host);
  mounted = { unmount: () => app.unmount() };
  return host;
}

const host = () => document.body as HTMLElement;
const dialog = () => host().querySelector<HTMLElement>('[role="dialog"]');
const boxes = () => Array.from(host().querySelectorAll<HTMLInputElement>('input[type="checkbox"]'));
const button = () => host().querySelector<HTMLButtonElement>(".dialog-actions .btn.primary");
const text = () => host().textContent ?? "";

/** Waits for the dialog to render from the request it was given. */
async function tick() {
  for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0));
}

function inspect(over: Partial<SetupInspectResult> = {}): SetupInspectResult {
  return { stageId: "batch", expiresAt: 0, name: "我的配置", plugins: [], models: [], skipped: [], ...over };
}

/** Opens the confirmation on `r` and mounts the dialog; returns the promise the store would await. */
async function open(r: SetupInspectResult): Promise<{ done: Promise<SetupApply | null>; root: HTMLElement }> {
  setActivePinia(createPinia());
  const done = askSetupImport(r, { source: "settings" });
  const root = mount();
  await tick();
  return { done, root };
}

function set(el: HTMLInputElement, value: string) {
  el.value = value;
  el.dispatchEvent(new Event("input"));
}

afterEach(() => {
  mounted?.unmount();
  mounted = null;
  setupImportRequest.value = null;
  document.body.innerHTML = "";
});

describe("the confirmation shows what it is about to import", () => {
  it("the title counts plugins and models, and puts the name of the import under it", async () => {
    await open(inspect({ name: "e2e 的一套音源", plugins: [plugin("a"), plugin("b"), plugin("c")], models: [model(0)] }));
    expect(dialog()?.getAttribute("aria-label")).toBe("导入 3 个音源、1 个模型");
    expect(text()).toContain("e2e 的一套音源");
    expect(text()).toContain("音源 a");
    expect(text()).toContain("api.example.com");
    expect(text()).toContain("带 Key");
  });

  it("a plugin says what it needs to be filled in and what it will visit", async () => {
    await open(
      inspect({
        plugins: [plugin("a", { hosts: ["api.example.com"], newHosts: ["api.example.com"], settings: [{ key: "cookie", label: "Cookie", type: "password" }] })],
      }),
    );
    expect(text()).toContain("需要填写：Cookie");
    expect(text()).toContain("访问 api.example.com");
  });

  it("lists the sources of a plugin that brings several, and what an upgrade adds or drops", async () => {
    await open(
      inspect({
        plugins: [
          plugin("pack", {
            kind: "upgrade",
            oldVersion: "1.0.0",
            hosts: ["api.alpha.example", "beta.example"],
            sources: [
              {
                id: "alpha",
                name: "甲音源",
                hosts: ["api.alpha.example"],
                caps: { search: true, url: true, toplist: false, lyrics: false, download: false },
                settings: [{ key: "cookie", label: "Cookie", type: "password" }],
                newHosts: [],
              },
              { id: "beta", name: "乙音源", hosts: ["beta.example"], caps: { search: true, url: false, toplist: false, lyrics: false, download: false }, settings: [], newHosts: ["beta.example"] },
            ],
            addedSources: [{ id: "beta", name: "乙音源" }],
            removedSources: [{ id: "old", name: "旧音源" }],
            takeover: [{ id: "solo", name: "旧的单音源插件" }],
          }),
        ],
      }),
    );
    const rows = Array.from(host().querySelectorAll(".src-list li")).map((e) => e.textContent ?? "");
    expect(rows).toHaveLength(2);
    expect(rows[0]).toContain("甲音源");
    expect(rows[0]).toContain("api.alpha.example");
    expect(rows[1]).toContain("乙音源");
    expect(rows[1]).toContain("新增 beta.example");
    expect(text()).toContain("新增音源：乙音源");
    expect(text()).toContain("移除音源：旧音源");
    expect(text()).toContain("会接管已单独安装的：旧的单音源插件（它们的设置保留）");
  });

  it("the third-party warning is there, and the dialog can be left with 取消", async () => {
    const { done } = await open(inspect({ plugins: [plugin("a")] }));
    expect(text()).toContain("音源是第三方代码");
    (Array.from(host().querySelectorAll("button")).find((b) => b.textContent?.trim() === "取消") as HTMLButtonElement).click();
    await expect(done).resolves.toBeNull();
  });
});

describe("counting what is ticked", () => {
  it("everything new is ticked, and the button counts them", async () => {
    await open(inspect({ plugins: [plugin("a"), plugin("b")], models: [model(0)] }));
    expect(boxes().map((b) => b.checked)).toEqual([true, true, true]);
    expect(button()?.textContent?.trim()).toBe("导入所选（3）");
  });

  it("a downgrade starts unticked and is not counted; ticking it counts it", async () => {
    await open(inspect({ plugins: [plugin("a"), plugin("b", { kind: "downgrade", oldVersion: "2.0.0" })] }));
    expect(boxes().map((b) => b.checked)).toEqual([true, false]);
    expect(button()?.textContent?.trim()).toBe("导入所选（1）");
    expect(text()).toContain("降级 2.0.0 → 1.0.0");
    boxes()[1].click();
    await tick();
    expect(button()?.textContent?.trim()).toBe("导入所选（2）");
  });

  it("unticking one lowers the number; unticking all disables the button", async () => {
    await open(inspect({ plugins: [plugin("a"), plugin("b")] }));
    boxes()[0].click();
    await tick();
    expect(button()?.textContent?.trim()).toBe("导入所选（1）");
    boxes()[1].click();
    await tick();
    expect(button()?.textContent?.trim()).toBe("导入所选（0）");
    expect(button()?.disabled).toBe(true);
  });

  it("what was ticked is what the import gets", async () => {
    const { done } = await open(inspect({ plugins: [plugin("a"), plugin("b")], models: [model(0)] }));
    boxes()[1].click(); // plugin b off
    boxes()[2].click(); // the model off
    await tick();
    button()!.click();
    await expect(done).resolves.toEqual({ plugins: ["stage-a"], models: [] });
  });
});

describe("a model whose input had no name", () => {
  const env = () => inspect({ models: [model(0, { needsModel: true, model: "", name: "OpenAI" })] });

  it("cannot be ticked, counted or imported until a name is picked or typed", async () => {
    await open(env());
    expect(boxes()[0].checked).toBe(false);
    expect(boxes()[0].disabled).toBe(true);
    expect(button()?.textContent?.trim()).toBe("导入所选（0）");
    expect(button()?.disabled).toBe(true);
    expect(host().querySelector('input[aria-label="api.example.com 的模型名"]')).not.toBeNull();
  });

  it("typing a name ticks it and counts it; clearing the name takes both back", async () => {
    await open(env());
    const input = host().querySelector<HTMLInputElement>('input[aria-label="api.example.com 的模型名"]')!;
    set(input, "qwen3");
    await tick();
    expect(boxes()[0].checked).toBe(true);
    expect(boxes()[0].disabled).toBe(false);
    expect(button()?.textContent?.trim()).toBe("导入所选（1）");
    set(input, "");
    await tick();
    expect(boxes()[0].checked).toBe(false);
    expect(button()?.textContent?.trim()).toBe("导入所选（0）");
  });

  it("the name typed is what the import sends", async () => {
    const { done } = await open(env());
    set(host().querySelector<HTMLInputElement>('input[aria-label="api.example.com 的模型名"]')!, " qwen3 ");
    await tick();
    button()!.click();
    await expect(done).resolves.toEqual({ plugins: [], models: [{ index: 0, model: "qwen3" }] });
  });

  it("names the service lists are offered as candidates (POST /api/agent/models); a typed name still wins", async () => {
    store.listModels = async () => ({ models: ["qwen3", "qwen3-max"] });
    await open(env());
    const input = host().querySelector<HTMLInputElement>('input[aria-label="api.example.com 的模型名"]')!;
    input.dispatchEvent(new Event("focus"));
    await tick();
    const options = Array.from(host().querySelectorAll('datalist option')).map((o) => o.getAttribute("value"));
    expect(options).toEqual(["qwen3", "qwen3-max"]);
    expect(input.getAttribute("list")).toBeTruthy();
    store.listModels = null;
  });

  it("a service that does not list names says so and leaves the name to be typed", async () => {
    store.listModels = async () => ({ models: [], error: "这个服务没有列出模型" });
    await open(env());
    const button = Array.from(host().querySelectorAll("button")).find((b) => /取模型名/.test(b.textContent ?? "")) as HTMLButtonElement;
    button.click();
    await tick();
    expect(text()).toContain("请手填");
    expect(host().querySelector('input[aria-label="api.example.com 的模型名"]')).not.toBeNull();
    store.listModels = null;
  });
});

describe("设为当前使用", () => {
  it("is offered for a ticked model and is what the import asks to put in use", async () => {
    const { done } = await open(inspect({ models: [model(0), model(1, { host: "other.example.com", name: "其它" })] }));
    const radios = Array.from(host().querySelectorAll<HTMLInputElement>('input[type="radio"]'));
    expect(radios.length).toBe(2);
    expect(radios.every((r) => !r.checked)).toBe(true);
    radios[1].click();
    await tick();
    button()!.click();
    await expect(done).resolves.toEqual({ plugins: [], models: [{ index: 0 }, { index: 1 }], activate: 1 });
  });

  it("untouched, the request leaves it out (the sidecar then only uses one when none was)", async () => {
    const { done } = await open(inspect({ models: [model(0)] }));
    button()!.click();
    const got = await done;
    expect(got).not.toBeNull();
    expect("activate" in (got as object)).toBe(false);
  });
});

describe("the rest of the dialog", () => {
  it("what was not recognised is listed, folded away, with its reason", async () => {
    await open(inspect({ plugins: [plugin("a")], skipped: [{ name: "notes.md", message: "不是音源也不是模型配置" }, { name: "x.exe", message: "不认识的格式" }] }));
    const details = host().querySelector("details.skipped") as HTMLDetailsElement | null;
    expect(details).not.toBeNull();
    expect(details!.open).toBe(false);
    expect(text()).toContain("没认出的 2 项");
    expect(text()).toContain("不是音源也不是模型配置");
  });

  it("a name typed for a copy that brought none says whether it will update a saved service", async () => {
    const asked: unknown[][] = [];
    store.duplicateOf = async (...a: unknown[]) => {
      asked.push(a);
      return a[2] === "m-1" ? "s1a2b3c4" : "";
    };
    await open(inspect({ models: [model(0, { needsModel: true, model: "", name: "OpenAI", hasKey: false })] }));
    expect(text()).not.toContain("将更新已有服务");
    expect(text()).toContain("不带 Key");
    set(host().querySelector<HTMLInputElement>('input[aria-label="api.example.com 的模型名"]')!, "m-1");
    await tick();
    expect(asked).toEqual([["batch", 0, "m-1"]]);
    expect(text()).toContain("将更新已有服务");
    store.duplicateOf = null;
  });

  it("a saved service with the same address and model is marked as one that will be updated", async () => {
    await open(inspect({ models: [model(0, { duplicateOf: "s1" })] }));
    expect(text()).toContain("将更新已有服务");
  });

  it("测试 asks the sidecar about that service with the key the import brought and shows the answer", async () => {
    const calls: unknown[] = [];
    store.testModel = async (...a: unknown[]) => {
      calls.push(a);
      return { ok: false, message: "Key 无效或无权限" };
    };
    await open(inspect({ models: [model(0)] }));
    (Array.from(host().querySelectorAll("button")).find((b) => b.textContent?.trim() === "测试") as HTMLButtonElement).click();
    await tick();
    // the row's model name (the input's, or what was picked): the key stays in the sidecar
    expect(calls).toEqual([["batch", 0, "m-1"]]);
    expect(text()).toContain("Key 无效或无权限");
    store.testModel = null;
  });
});
