import type { AgentDetected, AgentPreset, AgentPresetDetail, AgentPresetModel } from "../api";
import { serviceHost } from "./agentConfigForm";

/*
 * The model form's provider cards and model list (R5). The interface never carries a provider, an
 * address or a model name of its own: cards come from the sidecar's catalogue (GET /api/agent/presets),
 * model names from the service itself (GET {baseURL}/models) first, then the catalogue (GET
 * /api/agent/presets/{id}), then what the user types.
 */

/** The assistant needs tool calls: a model the catalogue says has none is greyed, with this reason. */
export const NO_TOOLS_NOTE = "不支持工具调用，助手用不了";

/** "其它（自己填地址）": not a service of the catalogue. */
export const OTHER_CARD: ModelCard = {
  id: "other",
  name: "其它（自己填地址）",
  host: "",
  baseURL: "",
  env: [],
  doc: "",
  local: false,
  needsKey: true,
};

/** A provider card as the 「选择服务」 step shows it. */
export interface ModelCard {
  id: string;
  name: string;
  /** The address without its scheme, for the second line of the card. */
  host: string;
  baseURL: string;
  env: string[];
  /** 「去申请 Key」 goes here; empty = no link. */
  doc: string;
  local: boolean;
  needsKey: boolean;
}

/** One row of the model list. */
export interface ModelOption {
  id: string;
  name: string;
  /** False: the catalogue says it cannot call tools (the row is greyed and cannot be picked). */
  tools: boolean;
  /** Why it is greyed; "" when it is offered. */
  note: string;
  source: "service" | "catalog" | "typed";
}

const card = (p: AgentPreset): ModelCard => ({
  id: p.id,
  name: p.name || p.id,
  host: serviceHost(p.api),
  baseURL: p.api,
  env: p.env ?? [],
  doc: p.doc ?? "",
  local: !!p.local,
  needsKey: !p.local,
});

/**
 * The cards: the pinned ones in the sidecar's order, then the others matching the search, then 「其它」.
 * A search only narrows 「更多」: the pinned services stay where they are (people look for them there).
 */
export function presetCard(view: { pinned: AgentPreset[]; providers: AgentPreset[] } | null, query: string): ModelCard[] {
  const pinned = (view?.pinned ?? []).map(card).filter((c) => c.id !== OTHER_CARD.id);
  const q = query.trim().toLowerCase();
  const more = (view?.providers ?? [])
    .map(card)
    .filter((c) => !q || c.id.toLowerCase().includes(q) || c.name.toLowerCase().includes(q) || c.host.toLowerCase().includes(q));
  return [...pinned, ...more, OTHER_CARD];
}

/** A preset's models in the sidecar's order, as rows (nothing greyed yet: modelOptions decides). */
export function presetModels(p: AgentPresetDetail | null): AgentPresetModel[] {
  return (p?.models ?? []).map((m) => ({ id: m.id, name: m.name || m.id, tool_call: m.tool_call }));
}

/**
 * The model rows: what the service itself listed (its own names, nothing greyed - the catalogue does
 * not describe that account), else the catalogue's models, else what was typed. Whatever is offered,
 * a model the catalogue knows cannot call tools stays greyed.
 */
export function modelOptions(opts: { listed: string[]; catalog: AgentPresetModel[]; typed: string }): ModelOption[] {
  const catalog = new Map(opts.catalog.map((m) => [m.id, m]));
  const tools = (id: string): boolean => catalog.get(id)?.tool_call !== false;
  const row = (id: string, name: string, source: ModelOption["source"]): ModelOption => {
    const ok = tools(id);
    return { id, name: name || id, tools: ok, note: ok ? "" : NO_TOOLS_NOTE, source };
  };
  const out: ModelOption[] = [];
  const seen = new Set<string>();
  const add = (id: string, name: string, source: ModelOption["source"]) => {
    if (!id || seen.has(id)) return;
    seen.add(id);
    out.push(row(id, name, source));
  };
  if (opts.listed.length > 0) {
    for (const id of opts.listed) add(id, catalog.get(id)?.name || id, "service");
  } else {
    for (const m of opts.catalog) add(m.id, m.name || m.id, "catalog");
  }
  add(opts.typed.trim(), opts.typed.trim(), "typed");
  return out;
}

/** A local service detection found, ready for「使用」. */
export interface DetectedPick {
  /** 「本机有 Ollama（本机），2 个模型」 */
  title: string;
  models: string[];
  pick: (model?: string) => {
    baseURL: string;
    model: string;
    preset: string;
    models: string[];
    modelsFrom: "service";
  };
}

/** The catalogue marks its local entries "（本机）"; inside 「本机有 …」 that would repeat. */
const localName = (name: string) => name.replace(/[（(]本机[)）]$/, "");

export function detectedPick(f: AgentDetected): DetectedPick {
  return {
    title: `本机有 ${localName(f.name)}，${f.models.length} 个模型`,
    models: f.models,
    pick: (model?: string) => ({
      baseURL: f.baseURL,
      model: model || f.models[0] || "",
      preset: f.id,
      models: [...f.models],
      modelsFrom: "service",
    }),
  };
}
