import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import type { SetupInspectResult } from "../api";
import { setupImportRequest, type SetupApply } from "../ui/setupImport";

// No DOM here: the module-level listeners (ui/pluginInstall.ts's "the control pressed last") only
// need something to attach to.
vi.stubGlobal("window", { addEventListener() {}, removeEventListener() {} });
vi.stubGlobal("document", { addEventListener() {}, removeEventListener() {} });

/*
 * The store talks to the sidecar only through api.ts and shows the install confirmation through
 * ui/setupImport.ts; both are stand-ins here so the whole flow is exercised without a browser.
 */
const srv = vi.hoisted(() => ({
  inspected: [] as unknown[],
  applied: [] as unknown[],
  inspectError: null as Error | null,
  applyError: null as Error | null,
  inspectResult: null as unknown,
  applyResult: null as unknown,
  active: "s0",
  toast: [] as { message: string; kind?: string }[],
  listed: [] as unknown[],
  listError: null as Error | null,
  listModels: [] as string[],
  duplicate: "",
  tested: [] as unknown[],
  testError: null as Error | null,
  testResult: null as unknown,
  adopted: 0,
}));

vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  inspectSetup: async (input: unknown) => {
    srv.inspected.push(input);
    if (srv.inspectError) throw srv.inspectError;
    return srv.inspectResult;
  },
  applySetup: async (body: unknown) => {
    srv.applied.push(body);
    if (srv.applyError) throw srv.applyError;
    return srv.applyResult;
  },
  testStagedService: async (body: unknown) => {
    srv.tested.push(body);
    if (srv.testError) throw srv.testError;
    return srv.testResult;
  },
  getAgentConfig: async () => ({ active: srv.active, baseURL: "", model: "", approval: "ask", hasKey: false, services: [] }),
  listStageModels: async (body: { model?: string }) => {
    srv.listed.push(body);
    if (srv.listError) throw srv.listError;
    // a name picked for a copy that brought none: which saved service it would update
    return { models: srv.listModels, ...(body.model ? { duplicateOf: srv.duplicate } : {}) };
  },
  pluginFailure: (err: unknown) => `原因：${(err as Error).message}`,
}));
// after an import the store asks these two for fresh lists; they are not what this test is about
vi.mock("./plugins", () => ({ usePluginsStore: () => ({ refresh: async () => {} }) }));
vi.mock("./settings", () => ({ useSettingsStore: () => ({ init: async () => {} }) }));
vi.mock("./toast", () => ({ toast: (message: string, opts?: { kind?: string }) => void srv.toast.push({ message, kind: opts?.kind }) }));
// R9: a model saved by the import takes a window that never chose a mode into Agent mode.
vi.mock("./ui", () => ({ useUiStore: () => ({ adoptAgentMode: () => void srv.adopted++ }) }));

import { MAX_IMPORT_BYTES, useSetupStore } from "./setup";

const plugin = (id: string, over: Record<string, unknown> = {}): SetupInspectResult["plugins"][number] => ({
  stageId: `stage-${id}`,
  expiresAt: 0,
  id,
  name: `音源 ${id}`,
  version: "1.0.0",
  hosts: [],
  caps: { search: true, toplist: false, lyrics: false, url: true, download: false },
  settings: [],
  sha256: "abcdef0123456789",
  size: 10,
  origin: "file",
  kind: "install",
  newHosts: [],
  source: `${id}.js`,
  ...over,
}) as SetupInspectResult["plugins"][number];

const model = (index: number, over: Record<string, unknown> = {}) => ({
  index,
  name: "DeepSeek",
  baseURL: "https://api.deepseek.com",
  host: "api.deepseek.com",
  model: "deepseek-chat",
  hasKey: true,
  contextWindow: 0,
  needsModel: false,
  local: false,
  ...over,
});

function inspect(over: Partial<SetupInspectResult> = {}): SetupInspectResult {
  return { stageId: "batch", expiresAt: 0, name: "我的配置", plugins: [], models: [], skipped: [], ...over };
}

/** Start a pasted import; the confirmation is answered by answer(). */
function store_text() {
  return useSetupStore().inspectText("x");
}

/** Wait for the confirmation to open (inspect is a promise), then answer it as the dialog would. */
async function answer(apply: SetupApply | null) {
  for (let i = 0; i < 20 && !setupImportRequest.value; i++) await new Promise((r) => setTimeout(r, 0));
  const req = setupImportRequest.value!;
  req.choose(apply);
  await Promise.resolve();
  await Promise.resolve();
}

beforeEach(() => {
  setActivePinia(createPinia());
  srv.inspected = [];
  srv.applied = [];
  srv.inspectError = null;
  srv.applyError = null;
  srv.toast = [];
  srv.listed = [];
  srv.listError = null;
  srv.listModels = [];
  srv.tested = [];
  srv.testError = null;
  srv.testResult = null;
  srv.adopted = 0;
});
afterEach(() => {
  setupImportRequest.value = null;
});

describe("what is sent to inspect", () => {
  it("a file is base64 of its bytes, with its name", async () => {
    srv.inspectResult = inspect();
    const store = useSetupStore();
    const p = store.inspectFile(new File([new Uint8Array([0x50, 0x4b, 3, 4, 0xff])], "bundle.zip"));
    await answer(null);
    await p;
    expect(srv.inspected).toEqual([{ data: "UEsDBP8=", filename: "bundle.zip" }]);
  });

  it("pasted text goes as text; blank text is not sent", async () => {
    const store = useSetupStore();
    await expect(store.inspectText("   ")).resolves.toEqual({ kind: "empty" });
    expect(srv.inspected).toEqual([]);
    srv.inspectResult = inspect();
    const p = store.inspectText("OPENAI_API_KEY=sk-fake\n");
    await answer(null);
    await p;
    expect(srv.inspected).toEqual([{ text: "OPENAI_API_KEY=sk-fake\n" }]);
  });

  it("a link goes as url", async () => {
    const store = useSetupStore();
    await expect(store.inspectURL("")).resolves.toEqual({ kind: "empty" });
    srv.inspectResult = inspect();
    const p = store.inspectURL(" https://example.com/a.js ");
    await answer(null);
    await p;
    expect(srv.inspected).toEqual([{ url: "https://example.com/a.js" }]);
  });

  it("a file over 16 MB is refused here, without asking the sidecar", async () => {
    const store = useSetupStore();
    const big = { size: MAX_IMPORT_BYTES + 1, name: "big.zip" } as File;
    const r = await store.inspectFile(big);
    expect(r).toEqual({ kind: "failed", message: "文件超过 16 MB，一次最多 16 MB" });
    expect(srv.inspected).toEqual([]);
  });

  it("inspect failing gives its reason", async () => {
    srv.inspectError = new Error("没认出可导入的内容");
    const store = useSetupStore();
    expect(await store.inspectText("hello")).toEqual({ kind: "failed", message: "原因：没认出可导入的内容" });
  });
});

describe("confirming", () => {
  it("an import that was already in progress is counted as in use", async () => {
    srv.inspectResult = inspect({ models: [model(0)] });
    srv.active = "s0"; // a service the user already had
    srv.applyResult = { plugins: [], models: [{ index: 0, id: "s1", ok: true }] };
    const store = useSetupStore();
    const p = store.inspectText("x");
    await answer({ plugins: [], models: [{ index: 0 }], activate: -1 });
    const r = await p;
    expect(r.kind === "done" && r.summary.text).toBe("已导入 1 个模型");
    expect(srv.toast[0].message).toBe("已导入 1 个模型");
    srv.active = "";
  });

  it("the same import with nothing in use before puts the model in use", async () => {
    srv.inspectResult = inspect({ models: [model(0)] });
    srv.active = "";
    srv.applyResult = { plugins: [], models: [{ index: 0, id: "s1", ok: true }] };
    const store = useSetupStore();
    const p = store.inspectText("x");
    await answer({ plugins: [], models: [{ index: 0 }], activate: -1 });
    const r = await p;
    expect(r.kind === "done" && r.summary.text).toBe("已导入 1 个模型，模型已经在用");
  });

  it("the last outcome is kept for the settings page to show", async () => {
    const store = useSetupStore();
    srv.inspectResult = inspect({ plugins: [plugin("a", { settings: [{ key: "cookie", label: "Cookie", type: "password" }] })] });
    srv.applyResult = { plugins: [{ id: "a", name: "音源 a", ok: true, settingsToFill: ["Cookie"] }], models: [] };
    const p = store.inspectText("x");
    await answer({ plugins: ["stage-a"], models: [], activate: -1 });
    await p;
    expect(store.last).toMatchObject({ kind: "done", summary: { fill: [{ name: "音源 a", settings: ["Cookie"] }] } });
    srv.inspectError = new Error("没认出可导入的内容");
    await store.inspectText("hello");
    expect(store.last).toEqual({ kind: "failed", message: "原因：没认出可导入的内容" });
  });

  it("cancelling changes nothing and sends no apply", async () => {
    srv.inspectResult = inspect({ plugins: [plugin("a")] });
    const store = useSetupStore();
    const p = store.inspectText("x");
    await answer(null);
    await expect(p).resolves.toEqual({ kind: "cancelled" });
    expect(srv.applied).toEqual([]);
    expect(srv.toast).toEqual([]);
  });

  it("importing sends exactly the ticked items and reports success", async () => {
    srv.inspectResult = inspect({ plugins: [plugin("a")], models: [model(0)] });
    srv.applyResult = {
      plugins: [{ id: "a", name: "音源 a", ok: true }],
      models: [{ index: 0, id: "s1", ok: true }],
    };
    const store = useSetupStore();
    const p = store.inspectText("x");
    await answer({ plugins: ["stage-a"], models: [{ index: 0 }], activate: 0 });
    const r = await p;
    expect(srv.applied).toEqual([{ stageId: "batch", plugins: ["stage-a"], models: [{ index: 0 }], activate: 0 }]);
    expect(r).toMatchObject({ kind: "done", summary: { failed: false, text: "已导入 1 个音源、1 个模型，模型已经在用" } });
    expect(srv.toast).toEqual([{ message: "已导入 1 个音源、1 个模型，模型已经在用", kind: "success" }]);
  });

  it("a failure keeps its reason and asks for the settings still empty", async () => {
    srv.inspectResult = inspect({ plugins: [plugin("a", { settings: [{ key: "cookie", label: "Cookie", type: "password" }] })], models: [model(0)] });
    srv.applyResult = {
      plugins: [{ id: "a", name: "音源 a", ok: true, settingsToFill: ["Cookie"] }],
      models: [{ index: 0, ok: false, message: "接口地址要以 http:// 或 https:// 开头" }],
    };
    const store = useSetupStore();
    const p = store.inspectText("x");
    await answer({ plugins: ["stage-a"], models: [{ index: 0 }], activate: -1 });
    const r = await p;
    expect(r.kind).toBe("done");
    if (r.kind !== "done") return;
    expect(r.summary.failed).toBe(true);
    expect(r.summary.fill).toEqual([{ name: "音源 a", settings: ["Cookie"] }]);
    expect(r.summary.text).toBe("导入完成：1 项成功，1 项失败");
    expect(r.summary.models[0].message).toContain("http://");
    expect(srv.toast).toEqual([{ message: "导入完成：1 项成功，1 项失败", kind: "error" }]);
  });

  it("a model saved while nothing was in use is said to be in use: the sidecar puts the first one in use", async () => {
    srv.inspectResult = inspect({ models: [model(0)] });
    srv.active = "";
    srv.applyResult = { plugins: [], models: [{ index: 0, id: "s1", ok: true }] };
    const p = store_text();
    await answer({ plugins: [], models: [{ index: 0 }] });
    const r = await p;
    expect(r.kind === "done" && r.summary.modelInUse).toBe(true);
  });

  it("a saved model takes a never-chosen window into Agent mode; plugins alone do not (R9)", async () => {
    srv.inspectResult = inspect({ models: [model(0)] });
    srv.applyResult = { plugins: [], models: [{ index: 0, id: "s1", ok: true }] };
    const p = store_text();
    await answer({ plugins: [], models: [{ index: 0 }], activate: 0 });
    await p;
    await new Promise((r) => setTimeout(r, 0));
    expect(srv.adopted).toBe(1);

    srv.inspectResult = inspect({ plugins: [plugin("a")] });
    srv.applyResult = { plugins: [{ id: "a", name: "音源 a", ok: true }], models: [] };
    const q = store_text();
    await answer({ plugins: ["stage-a"], models: [], activate: -1 });
    await q;
    await new Promise((r) => setTimeout(r, 0));
    expect(srv.adopted).toBe(1);
  });

  it("apply failing at the request level is a failure with its reason", async () => {
    srv.inspectResult = inspect({ plugins: [plugin("a")] });
    srv.applyError = new Error("这次导入的检查结果已过期或已经用过");
    const store = useSetupStore();
    const p = store.inspectText("x");
    await answer({ plugins: ["stage-a"], models: [], activate: -1 });
    expect(await p).toEqual({ kind: "failed", message: "原因：这次导入的检查结果已过期或已经用过" });
  });
});

describe("listing a model's names", () => {
  it("asks for the staged import's own key, by stage and index", async () => {
    srv.listModels = ["qwen3", "qwen3-max"];
    const store = useSetupStore();
    await expect(store.listModels("batch", 1)).resolves.toEqual({ models: ["qwen3", "qwen3-max"] });
    expect(srv.listed).toEqual([{ stageId: "batch", index: 1 }]);
  });

  it("a refused listing gives its reason and no names (the row stays typeable)", async () => {
    srv.listError = new Error("连不上模型服务");
    const store = useSetupStore();
    await expect(store.listModels("batch", 0)).resolves.toEqual({ models: [], error: "原因：连不上模型服务" });
  });
});

describe("a name picked for a copy that brought none", () => {
  it("says which saved service the import would update", async () => {
    srv.duplicate = "s1a2b3c4";
    const store = useSetupStore();
    await expect(store.duplicateOf("batch", 0, " qwen3 ")).resolves.toBe("s1a2b3c4");
    expect(srv.listed).toEqual([{ stageId: "batch", index: 0, model: "qwen3" }]);
  });

  it("nothing for a name that is not saved yet, and nothing is asked without a name", async () => {
    srv.duplicate = "";
    const store = useSetupStore();
    await expect(store.duplicateOf("batch", 0, "qwen3")).resolves.toBe("");
    srv.listed = [];
    await expect(store.duplicateOf("batch", 0, "  ")).resolves.toBe("");
    expect(srv.listed).toEqual([]);
  });

  it("a refused answer is simply no match (the row still imports)", async () => {
    srv.listError = new Error("这次导入的检查结果已过期");
    const store = useSetupStore();
    await expect(store.duplicateOf("batch", 0, "qwen3")).resolves.toBe("");
  });
});

describe("testing a staged service", () => {
  it("tests it by stage and index, and reports the service's own words when it fails", async () => {
    srv.testResult = { ok: true };
    const store = useSetupStore();
    await expect(store.testModel("batch", 2)).resolves.toEqual({ ok: true });
    expect(srv.tested).toEqual([{ stageId: "batch", index: 2 }]);
    // a name typed in the confirmation is what gets tested
    await store.testModel("batch", 2, " qwen3 ");
    expect(srv.tested[1]).toEqual({ stageId: "batch", index: 2, model: "qwen3" });
    srv.testResult = { ok: false, error: { code: "model_auth", message: "Key 无效或无权限", hint: "请在模型设置里检查 Key" } };
    await expect(store.testModel("batch", 0)).resolves.toEqual({ ok: false, message: "Key 无效或无权限（请在模型设置里检查 Key）" });
    srv.testError = new Error("这次导入的检查结果已过期或已经用过");
    await expect(store.testModel("batch", 0)).resolves.toEqual({ ok: false, message: "原因：这次导入的检查结果已过期或已经用过" });
  });
});
