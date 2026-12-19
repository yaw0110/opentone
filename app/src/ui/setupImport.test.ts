import { afterEach, describe, expect, it } from "vitest";
import type { SetupInspectResult, SetupModel, SetupPlugin, SetupResult } from "../api";
import {
  askSetupImport,
  importTitle,
  initialPicks,
  isBlocked,
  keyLabel,
  needsModelChoice,
  pluginKindLabel,
  selectedCount,
  selectedModelIndexes,
  selectedModels,
  selectedPlugins,
  setupImportRequest,
  setupSummary,
  togglePick,
  type SetupPicks,
} from "./setupImport";

function plugin(id: string, over: Partial<SetupPlugin> = {}): SetupPlugin {
  return {
    stageId: `stage-${id}`,
    expiresAt: 0,
    id,
    name: `音源 ${id}`,
    version: "1.0.0",
    hosts: [],
    caps: { search: true, toplist: false, lyrics: false, url: true, download: true },
    settings: [],
    sha256: "0123456789abcdef",
    size: 100,
    origin: "file",
    kind: "install",
    newHosts: [],
    source: `${id}.js`,
    ...over,
  };
}

function model(index: number, over: Partial<SetupModel> = {}): SetupModel {
  return { index, name: `服务 ${index}`, baseURL: "https://api.example.com/v1", host: "api.example.com", model: "m-1", hasKey: true, contextWindow: 0, needsModel: false, local: false, ...over };
}

function inspect(over: Partial<SetupInspectResult> = {}): SetupInspectResult {
  return { stageId: "batch", expiresAt: 0, name: "我的配置", plugins: [], models: [], skipped: [], ...over };
}

/** The picks of a confirmation, as the dialog holds them. */
const picks = (plugins: boolean[], models: boolean[], names: string[] = []): SetupPicks => ({ picked: { plugins, models }, models: names });

afterEach(() => {
  setupImportRequest.value = null;
});

describe("the confirmation's title and button", () => {
  it("counts 音源 and models, dropping the zero parts", () => {
    expect(importTitle(inspect({ plugins: [plugin("a"), plugin("b"), plugin("c")], models: [model(0)] }))).toBe("导入 3 个音源、1 个模型");
    expect(importTitle(inspect({ plugins: [plugin("a")] }))).toBe("导入 1 个音源");
    expect(importTitle(inspect({ models: [model(0), model(1)] }))).toBe("导入 2 个模型");
  });

  it("the button says how many are ticked", () => {
    const r = inspect({ plugins: [plugin("a"), plugin("b")], models: [model(0)] });
    expect(selectedCount(r, picks([true, false], [true]))).toBe(2);
    expect(selectedCount(inspect(), picks([], []))).toBe(0);
  });

  it("a model that has no name yet does not count until one is picked", () => {
    const r = inspect({ models: [model(0, { needsModel: true, model: "" })] });
    // the box may even be ticked (a keyboard can do it): without a name it is not imported and not counted
    expect(selectedCount(r, picks([], [true], [""]))).toBe(0);
    expect(selectedCount(r, picks([], [true], ["qwen3"]))).toBe(1);
  });
});

describe("what is ticked to begin with", () => {
  it("everything, except a downgrade", () => {
    const p = initialPicks(
      inspect({
        plugins: [plugin("a"), plugin("b", { kind: "downgrade", oldVersion: "2.0.0" }), plugin("c", { kind: "upgrade" })],
        models: [model(0), model(1), model(2, { needsModel: true, model: "" })],
      }),
    );
    expect(p.picked.plugins).toEqual([true, false, true]);
    expect(p.picked.models).toEqual([true, true, false]);
  });

  it("a model whose input had no name starts unticked, with nothing picked", () => {
    expect(initialPicks(inspect({ models: [model(0, { needsModel: true, model: "" }), model(1)] }))).toEqual(
      picks([], [false, true], ["", "m-1"]),
    );
  });
});

describe("a model whose input had no name", () => {
  const r = inspect({ models: [model(0, { needsModel: true, model: "" })] });

  it("cannot be imported until a name is picked or typed", () => {
    expect(needsModelChoice(model(0, { needsModel: true, model: "" }), "")).toBe(true);
    expect(needsModelChoice(model(0, { needsModel: true, model: "" }), "  ")).toBe(true);
    expect(needsModelChoice(model(0, { needsModel: true, model: "" }), "qwen3")).toBe(false);
    // a model that came with a name never needs a choice
    expect(needsModelChoice(model(0), "")).toBe(false);
    expect(selectedModels(r, initialPicks(r))).toEqual([]);
    expect(isBlocked(r, initialPicks(r))).toBe(true);
  });

  it("typing a name ticks the row and sends it; clearing it again unticks", () => {
    const p = initialPicks(r);
    togglePick(p, r, "models", 0, true, "qwen3");
    expect(p.picked.models[0]).toBe(true);
    expect(selectedModels(r, p)).toEqual([{ index: 0, model: "qwen3" }]);
    expect(isBlocked(r, p)).toBe(false);
    togglePick(p, r, "models", 0, false, "");
    expect(p.picked.models[0]).toBe(false);
    expect(selectedModels(r, p)).toEqual([]);
  });

  it("a tick with no name is refused (it cannot be imported)", () => {
    const p = initialPicks(r);
    togglePick(p, r, "models", 0, true, "");
    expect(p.picked.models[0]).toBe(false);
  });
});

describe("toggling", () => {
  const r = inspect({ plugins: [plugin("a"), plugin("b")], models: [model(0), model(1)] });

  it("ticks and unticks plugins and models", () => {
    const p = initialPicks(r);
    togglePick(p, r, "plugins", 0, false);
    expect(p.picked.plugins).toEqual([false, true]);
    expect(selectedPlugins(r, p)).toEqual(["stage-b"]);
    togglePick(p, r, "models", 1, false);
    expect(selectedCount(r, p)).toBe(2); // 音源 b and 服务 0
    expect(selectedModelIndexes(r, p)).toEqual([0]);
    togglePick(p, r, "plugins", 0, true);
    expect(selectedCount(r, p)).toBe(3);
  });

  it("a named model is sent as it came, or with the name typed in its place", () => {
    const p = initialPicks(r);
    expect(selectedModels(r, p)).toEqual([{ index: 0 }, { index: 1 }]);
    togglePick(p, r, "models", 0, true, "deepseek-reasoner");
    expect(selectedModels(r, p)).toEqual([{ index: 0, model: "deepseek-reasoner" }, { index: 1 }]);
  });

  it("nothing ticked: the import is blocked", () => {
    const p = initialPicks(r);
    togglePick(p, r, "plugins", 0, false);
    togglePick(p, r, "plugins", 1, false);
    togglePick(p, r, "models", 0, false);
    togglePick(p, r, "models", 1, false);
    expect(isBlocked(r, p)).toBe(true);
    expect(selectedCount(r, p)).toBe(0);
  });
});

describe("how a row reads", () => {
  it("new / upgrade / downgrade / reinstall", () => {
    expect(pluginKindLabel(plugin("a"))).toBe("新装");
    expect(pluginKindLabel(plugin("a", { kind: "upgrade", oldVersion: "0.9.0", version: "1.0.0" }))).toBe("升级 0.9.0 → 1.0.0");
    expect(pluginKindLabel(plugin("a", { kind: "downgrade", oldVersion: "2.0.0", version: "1.0.0" }))).toBe("降级 2.0.0 → 1.0.0");
    expect(pluginKindLabel(plugin("a", { kind: "reinstall" }))).toBe("重新安装");
  });

  it("a model's key", () => {
    expect(keyLabel(model(0))).toBe("带 Key");
    expect(keyLabel(model(0, { hasKey: false }))).toBe("不带 Key");
    expect(keyLabel(model(0, { hasKey: false, local: true }))).toBe("本机服务，不需要 Key");
  });
});

describe("askSetupImport", () => {
  const r = inspect({ plugins: [plugin("a")], models: [model(0)] });

  it("resolves with what was ticked and the model to put in use", async () => {
    const p = askSetupImport(r, { source: "settings" });
    expect(setupImportRequest.value?.result.name).toBe("我的配置");
    expect(setupImportRequest.value?.source).toBe("settings");
    setupImportRequest.value!.choose({ plugins: ["stage-a"], models: [{ index: 0 }], activate: 0 });
    await expect(p).resolves.toEqual({ plugins: ["stage-a"], models: [{ index: 0 }], activate: 0 });
    expect(setupImportRequest.value).toBeNull();
  });

  it("leaving 设为当前使用 out is not a negative index (the sidecar refuses those)", async () => {
    const p = askSetupImport(r);
    setupImportRequest.value!.choose({ plugins: [], models: [{ index: 0 }] });
    const got = await p;
    expect(got).toEqual({ plugins: [], models: [{ index: 0 }] });
    expect("activate" in (got as object)).toBe(false);
  });

  it("null means cancelled", async () => {
    const p = askSetupImport(r);
    setupImportRequest.value!.choose(null);
    await expect(p).resolves.toBeNull();
  });

  it("a newer import cancels the one still open", async () => {
    const first = askSetupImport(r);
    const second = askSetupImport(r);
    await expect(first).resolves.toBeNull();
    setupImportRequest.value!.choose(null);
    await expect(second).resolves.toBeNull();
  });
});

describe("the summary after importing", () => {
  const ok = (over: Partial<SetupResult> = {}): SetupResult => ({ plugins: [], models: [], ...over });

  it("says what was installed", () => {
    const s = setupSummary(
      ok({ plugins: [{ id: "a", name: "音源 A", ok: true }], models: [{ index: 0, id: "s1", ok: true }] }),
      { activate: 0, hasActiveBefore: false },
    );
    expect(s.text).toBe("已导入 1 个音源、1 个模型，模型已经在用");
    expect(s.failed).toBe(false);
    expect(s.fill).toEqual([]);
  });

  it("a model is not said to be in use when another one already was", () => {
    const s = setupSummary(ok({ models: [{ index: 0, id: "s1", ok: true }] }), { activate: -1, hasActiveBefore: true });
    expect(s.text).toBe("已导入 1 个模型");
    const t = setupSummary(ok({ models: [{ index: 0, id: "s1", ok: true }] }), { activate: 0, hasActiveBefore: true });
    expect(t.text).toBe("已导入 1 个模型，模型已经在用");
  });

  it("a plugin whose settings are still empty asks the user to fill them in", () => {
    const s = setupSummary(ok({ plugins: [{ id: "a", name: "音源 A", ok: true, settingsToFill: ["Cookie"] }] }), { activate: -1 });
    expect(s.fill).toEqual([{ name: "音源 A", settings: ["Cookie"] }]);
    expect(s.text).toBe("已导入 1 个音源");
  });

  it("a plugin with several sources lists every source's settings to fill", () => {
    const s = setupSummary(
      ok({ plugins: [{ id: "p", name: "音源包", ok: true, settingsToFill: ["甲音源：Cookie", "乙音源：Token"] }] }),
      { activate: -1 },
    );
    expect(s.fill).toEqual([{ name: "音源包", settings: ["甲音源：Cookie", "乙音源：Token"] }]);
  });

  it("failures are kept, with their reasons, and named by what the confirmation showed", () => {
    const s = setupSummary(
      ok({
        plugins: [
          { id: "a", name: "音源 A", ok: true },
          { name: "", ok: false, message: "与清单里的校验码不符" },
        ],
        models: [{ index: 1, ok: false, message: "接口地址要以 http:// 或 https:// 开头" }],
      }),
      { activate: 0, models: [model(0), model(1, { name: "DeepSeek", host: "api.deepseek.com" })] },
    );
    expect(s.failed).toBe(true);
    expect(s.text).toBe("导入完成：1 项成功，2 项失败");
    expect(s.plugins[1].ok).toBe(false);
    expect(s.plugins[1].name).toContain("第 2 个音源");
    expect(s.models[0].name).toContain("DeepSeek");
    expect(s.models[0].message).toContain("http://");
  });

  it("nothing succeeded says so plainly", () => {
    const s = setupSummary(ok({ plugins: [{ name: "A", ok: false, message: "x" }] }), {});
    expect(s.text).toBe("一项都没有导入");
    expect(s.failed).toBe(true);
  });
});
