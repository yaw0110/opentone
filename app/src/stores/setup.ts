import { defineStore } from "pinia";
import { ref } from "vue";
import { applySetup, getAgentConfig, inspectSetup, listStageModels, pluginFailure, testStagedService, type SetupInspectResult } from "../api";
import { toast } from "./toast";
import { askSetupImport, setupSummary, type SetupSummary } from "../ui/setupImport";

/** One file, text or link the user hands in is at most 16 MB (setup.MaxInputBytes); refused here first. */
export const MAX_IMPORT_BYTES = 16 << 20;

/**
 * POST /api/setup/inspect's request. A file goes as base64 of its bytes, whatever it is: the sidecar tells
 * a zip from text; deciding here would have to read the same bytes twice.
 */
export type SetupInput = { text: string } | { data: string; filename: string } | { url: string } | { builtin: string };

/**
 * The result of one import (docs/wiki/platform/setup-import.md). "done" carries the per-item result;
 * "failed" is the whole request being refused (nothing was imported); "cancelled" and "empty" changed
 * nothing.
 */
export type SetupOutcome =
  | { kind: "done"; result: SetupInspectResult; summary: SetupSummary; builtin?: boolean }
  | { kind: "failed"; message: string }
  | { kind: "cancelled" }
  | { kind: "empty" };

/**
 * One import (R4): inspect → the one confirmation → apply, then refresh what the window shows.
 * Both 设置 → 音源 → 添加音源 and 还没有音源 go through here; a single plugin is a batch of one.
 */
export const useSetupStore = defineStore("setup", () => {
  const busy = ref(false);
  /** How the last import ended: the settings page shows a failure and any setting still to fill in. */
  const last = ref<SetupOutcome | null>(null);

  /** inspect, ask (source says which entry opened the confirmation), apply what was ticked. */
  async function run(input: SetupInput, source: string): Promise<SetupOutcome> {
    const outcome = await runOnce(input, source);
    if (outcome.kind === "done" && "builtin" in input) outcome.builtin = true;
    last.value = outcome;
    return outcome;
  }

  async function runOnce(input: SetupInput, source: string): Promise<SetupOutcome> {
    busy.value = true;
    let result: SetupInspectResult;
    try {
      result = await inspectSetup(input);
    } catch (err) {
      return { kind: "failed", message: pluginFailure(err) };
    } finally {
      busy.value = false;
    }
    return apply(result, source);
  }

  /** The one confirmation, then what was ticked: each item on its own, then one toast and one refresh. */
  async function apply(result: SetupInspectResult, source: string): Promise<SetupOutcome> {
    const pick = await askSetupImport(result, { source });
    if (!pick) return { kind: "cancelled" };
    const hasActiveBefore = (await getAgentConfig().catch(() => null))?.active !== "";
    try {
      const res = await applySetup({ stageId: result.stageId, ...pick });
      const summary = setupSummary(res, { activate: pick.activate, hasActiveBefore, models: result.models });
      show(summary);
      await refresh();
      // R9: a first model configured by an import enters Agent mode, unless a mode was already chosen.
      if (summary.modelsSaved) adoptAgentMode();
      return { kind: "done", result, summary };
    } catch (err) {
      return { kind: "failed", message: pluginFailure(err) };
    }
  }

  /** A file: whether it is a zip is the sidecar's business; only the 16 MB limit is checked here. */
  async function inspectFile(file: File, source = "settings"): Promise<SetupOutcome> {
    if (file.size > MAX_IMPORT_BYTES) return { kind: "failed", message: "文件超过 16 MB，一次最多 16 MB" };
    const data = base64(new Uint8Array(await file.arrayBuffer()));
    return run({ data, filename: file.name }, source);
  }

  async function inspectText(text: string, source = "settings"): Promise<SetupOutcome> {
    if (!text.trim()) return { kind: "empty" };
    return run({ text }, source);
  }

  async function inspectURL(url: string, source = "settings"): Promise<SetupOutcome> {
    const u = url.trim();
    if (!u) return { kind: "empty" };
    return run({ url: u }, source);
  }

  /** 装上 Jamendo (R10): the bundled plugin goes through the same inspect → confirm → apply. */
  async function installBuiltin(id: string, source = "settings"): Promise<SetupOutcome> {
    return run({ builtin: id }, source);
  }

  /**
   * The names a model service of the staged import lists (POST /api/agent/models with the key the
   * import brought), for a model that came without one. A service that refuses or stays silent gives
   * its reason and no names: then the row takes a typed name.
   */
  async function listModels(stageId: string, index: number): Promise<{ models: string[]; error?: string }> {
    try {
      const res = await listStageModels({ stageId, index });
      const models = (res.models ?? []).filter(Boolean);
      if (!models.length && res.error) return { models: [], error: res.error.message || "这个服务没有列出模型" };
      return { models };
    } catch (err) {
      return { models: [], error: pluginFailure(err) };
    }
  }

  /**
   * The saved service a name picked for a staged service would update (「将更新已有服务」), or "". The
   * inspect cannot know it: a copy that brought no name is only matched once one is chosen.
   */
  async function duplicateOf(stageId: string, index: number, model: string): Promise<string> {
    const name = model.trim();
    if (!name) return "";
    try {
      return (await listStageModels({ stageId, index, model: name })).duplicateOf ?? "";
    } catch {
      return "";
    }
  }

  /**
   * Test one service of the staged import with the key it brought (the confirmation's 「测试」): the
   * key stays in the sidecar, the answer is whether the service took a minimal request.
   */
  async function testModel(stageId: string, index: number, model = ""): Promise<{ ok: boolean; message?: string }> {
    try {
      const res = await testStagedService(model.trim() ? { stageId, index, model: model.trim() } : { stageId, index });
      if (res.ok) return { ok: true };
      const m = res.error?.message || "连不上模型服务";
      return { ok: false, message: res.error?.hint ? `${m}（${res.error.hint}）` : m };
    } catch (err) {
      return { ok: false, message: pluginFailure(err) };
    }
  }

  return { busy, last, inspectFile, inspectText, inspectURL, installBuiltin, listModels, duplicateOf, testModel };
});

/** R9: an import that saved a model may take a never-chosen window into Agent mode. */
function adoptAgentMode() {
  try {
    void import("./ui").then(({ useUiStore }) => useUiStore().adoptAgentMode());
  } catch {
    /* no pinia yet: nothing to switch */
  }
}

/** The one toast of an import. */
function show(s: SetupSummary) {
  toast(s.text, { kind: s.failed ? "error" : "success", sticky: s.failed });
}

/**
 * Plugins and models: the sidecar's lists and the window's own. An import may have changed either,
 * and a partly failed one still installed what came before the failure.
 */
async function refresh() {
  const [{ usePluginsStore }, { useSettingsStore }] = await Promise.all([import("./plugins"), import("./settings")]);
  await Promise.all([usePluginsStore().refresh(), useSettingsStore().init()]).catch(() => {});
}

/** base64 of some bytes, in slices: 16 MB spread into one call overflows the argument stack. */
function base64(bytes: Uint8Array): string {
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(s);
}
