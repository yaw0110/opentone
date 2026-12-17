/**
 * One import (R4, docs/wiki/platform/setup-import.md): what the confirmation shows, which items are
 * ticked to begin with, what gets sent, and how the result reads. Pure, so it is tested without a DOM;
 * the dialog (SetupImportDialog.vue) and the store (stores/setup.ts) only render and call.
 */
import { ref } from "vue";
import type { SetupInspectResult, SetupModel, SetupPlugin, SetupResult } from "../api";

/** What the user chose. null = cancelled: nothing is installed. */
export interface SetupApply {
  /** stage ids of the ticked plugin checks. */
  plugins: string[];
  /** the ticked model services; `model` is what was picked for one that came without a name. */
  models: { index: number; model?: string }[];
  /**
   * The model to put in use (an index of the result's models). Left out when 「设为当前使用」 was not
   * picked: then only an import that finds nothing in use puts its first service in use (the sidecar's
   * rule — it refuses a negative index, so "none" is the field being absent).
   */
  activate?: number;
}

/** A ticked plugin or model, kept so the rows can show what was imported. */
export interface SetupPicks {
  picked: { plugins: boolean[]; models: boolean[] };
  /** the model name of each row: the input's, or what the user picked. */
  models: string[];
}

export interface SetupImportReq {
  result: SetupInspectResult;
  /** Where it was started from: "settings" or "nosources" (a hint for the dialog, not the origin). */
  source?: string;
  choose: (apply: SetupApply | null) => void;
}

/** The one import confirmation (SetupImportDialog, mounted in App.vue). */
export const setupImportRequest = ref<SetupImportReq | null>(null);

/** Closes the confirmation still open. A newer request cancels the old one. */
export function cancelSetupImport() {
  setupImportRequest.value?.choose(null);
}

/**
 * Ask the user to confirm an inspected import. Resolves null on cancel (and when the import had
 * nothing left to import); otherwise with exactly what was ticked.
 */
export function askSetupImport(result: SetupInspectResult, opts: { source?: string } = {}): Promise<SetupApply | null> {
  cancelSetupImport();
  return new Promise((resolve) => {
    let done = false;
    const finish = (apply: SetupApply | null) => {
      if (done) return;
      done = true;
      if (setupImportRequest.value?.choose === finish) setupImportRequest.value = null;
      resolve(apply);
    };
    setupImportRequest.value = { result, source: opts.source, choose: finish };
  });
}

/** 「导入 3 个音源、1 个模型」: the zero parts are left out. */
export function importTitle(r: Pick<SetupInspectResult, "plugins" | "models">): string {
  const parts: string[] = [];
  if (r.plugins.length) parts.push(`${r.plugins.length} 个音源`);
  if (r.models.length) parts.push(`${r.models.length} 个模型`);
  return `导入 ${parts.join("、")}`;
}

/**
 * Everything ticked to begin with, except a downgrade (the old version stays until the user says
 * so) and a model that came without a name (nothing to pick until one is chosen).
 */
export function initialPicks(r: SetupInspectResult): SetupPicks {
  return {
    picked: {
      plugins: r.plugins.map((p) => p.kind !== "downgrade"),
      models: r.models.map((m) => !m.needsModel),
    },
    models: r.models.map((m) => m.model),
  };
}

/** True when the input had no model name and none was picked or typed: the row cannot be ticked. */
export function needsModelChoice(m: { needsModel: boolean }, picked: string): boolean {
  return m.needsModel && !picked.trim();
}

/**
 * What the button counts: the rows that will actually be imported. A model that came without a name
 * and has none yet is left out even if its box is ticked — it could not be saved.
 */
export function selectedCount(r: SetupInspectResult, picks: SetupPicks): number {
  return selectedPlugins(r, picks).length + selectedModels(r, picks).length;
}

/**
 * Tick or untick one row. A model whose input had no name cannot be ticked without a name (`name` is
 * what is typed for it); typing one ticks it, clearing it unticks it again.
 */
export function togglePick(picks: SetupPicks, r: SetupInspectResult, kind: "plugins" | "models", i: number, on: boolean, name?: string) {
  if (kind === "models") {
    if (name !== undefined) picks.models[i] = name;
    const m = r.models[i];
    if (on && m && needsModelChoice(m, picks.models[i] ?? "")) {
      picks.picked.models[i] = false;
      return;
    }
  }
  picks.picked[kind][i] = on;
}

/** What apply sends for the models: the ticked ones, with the name picked for those that had none. */
export function selectedModels(r: SetupInspectResult, picks: SetupPicks): SetupApply["models"] {
  const out: SetupApply["models"] = [];
  r.models.forEach((m, i) => {
    if (!picks.picked.models[i] || needsModelChoice(m, picks.models[i] ?? "")) return;
    const name = (picks.models[i] ?? "").trim();
    // the input's own name is not sent again: the sidecar already has it
    out.push(name && name !== m.model ? { index: m.index, model: name } : { index: m.index });
  });
  return out;
}

/** The models that are ticked: the ones 「设为当前使用」 chooses from. */
export function selectedModelIndexes(r: SetupInspectResult, picks: SetupPicks): number[] {
  return selectedModels(r, picks).map((m) => m.index);
}

export function selectedPlugins(r: SetupInspectResult, picks: SetupPicks): string[] {
  return r.plugins.filter((_, i) => picks.picked.plugins[i]).map((p) => p.stageId);
}

/** Nothing ticked that can be imported: the button stays disabled. */
export function isBlocked(r: SetupInspectResult, picks: SetupPicks): boolean {
  return selectedPlugins(r, picks).length === 0 && selectedModels(r, picks).length === 0;
}

/** A plugin row's one-line reason for being new / an upgrade / a downgrade. */
export function pluginKindLabel(p: Pick<SetupPlugin, "kind" | "oldVersion" | "version">): string {
  switch (p.kind) {
    case "upgrade":
      return `升级 ${p.oldVersion ?? ""} → ${p.version}`;
    case "downgrade":
      return `降级 ${p.oldVersion ?? ""} → ${p.version}`;
    case "reinstall":
      return "重新安装";
    default:
      return "新装";
  }
}

/** 「带 Key」/「不带 Key」; a service on this machine needs none. */
export function keyLabel(m: Pick<SetupModel, "hasKey" | "local">): string {
  if (m.local && !m.hasKey) return "本机服务，不需要 Key";
  return m.hasKey ? "带 Key" : "不带 Key";
}

// ---- after importing ----

/** One line of the result, whatever part of the import it is about. */
export interface SetupResultRow {
  /** what failed or what was done: 「音源 A」「服务 1（api.example.com）」 */
  name: string;
  ok: boolean;
  message?: string;
  /** a plugin: the settings still empty (fill them in 设置 → 音源) */
  settingsToFill?: string[];
}

export interface SetupSummary {
  /** one sentence for the toast or the title of the result list */
  text: string;
  failed: boolean;
  /** a model service was saved */
  modelsSaved: boolean;
  /** ...and it is the one in use */
  modelInUse: boolean;
  plugins: SetupResultRow[];
  models: SetupResultRow[];
  /** plugins that need a setting filled in before they work fully */
  fill: { name: string; settings: string[] }[];
}

/**
 * How the result of apply reads. `hasActiveBefore` is true when a model was already in use: then a
 * new one is only in use if it was chosen with 「设为当前使用」 (activate), which is what the sidecar
 * does too (it puts the first saved service in use only when nothing was).
 */
export function setupSummary(
  res: SetupResult,
  o: { activate?: number; hasActiveBefore?: boolean; models?: SetupModel[] },
): SetupSummary {
  const plugins: SetupResultRow[] = res.plugins.map((p, i) => ({
    name: p.ok ? p.name || p.id || `第 ${i + 1} 个音源` : p.name || `第 ${i + 1} 个音源`,
    ok: p.ok,
    message: p.message,
    settingsToFill: p.ok ? p.settingsToFill : undefined,
  }));
  const models: SetupResultRow[] = res.models.map((m) => {
    const src = o.models?.find((x) => x.index === m.index);
    const who = src ? (src.name || src.host) : `第 ${m.index + 1} 个模型`;
    return { name: `模型 ${who}`, ok: m.ok, message: m.message };
  });
  const rows = [...plugins, ...models];
  const okN = rows.filter((r) => r.ok).length;
  const badN = rows.length - okN;
  const nPlugins = plugins.filter((r) => r.ok).length;
  const nModels = models.filter((r) => r.ok).length;
  const inUse = (o.activate ?? -1) >= 0 || !o.hasActiveBefore;
  const done: string[] = [];
  if (nPlugins) done.push(`${nPlugins} 个音源`);
  if (nModels) done.push(`${nModels} 个模型`);
  let text: string;
  if (badN === 0) text = `已导入 ${done.join("、")}${nModels && inUse ? "，模型已经在用" : ""}`;
  else if (okN === 0) text = "一项都没有导入";
  else text = `导入完成：${okN} 项成功，${badN} 项失败`;
  return {
    text,
    failed: badN > 0,
    modelsSaved: nModels > 0,
    modelInUse: nModels > 0 && inUse,
    plugins,
    models,
    fill: plugins
      .filter((p) => p.ok && p.settingsToFill?.length)
      .map((p) => ({ name: p.name, settings: p.settingsToFill! })),
  };
}
