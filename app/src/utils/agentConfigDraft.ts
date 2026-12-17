import type { ServiceForm } from "./agentConfigForm";
import type { AgentDetectResult } from "../api";

/*
 * The model form's draft, kept in module memory (R5): no disk, no localStorage, no kv. A form the user
 * left half filled comes back as it was when the card is opened again - the key (typed or not shown)
 * included. Only a successful save or 「清空」 drops it; that is why nothing here is persisted: a key
 * must not outlive the process.
 *
 * Everything that is not the saved service itself is in the draft: the chosen provider card, the model
 * names the service listed (so a half typed address is not asked again on every mount) and what local
 * detection found when the card was opened.
 */

/** Where the offered model names came from: the service's /models, the catalogue, or nothing (hand typing). */
export type ModelsFrom = "service" | "catalog" | "none";

export interface ModelDraft {
  form: ServiceForm;
  /** The provider card the form was filled from ("" = 「其它」, a saved service, or none picked yet). */
  preset: string;
  models: string[];
  modelsFrom: ModelsFrom;
  /** What GET /api/agent/detect answered when the card was opened (null = not asked). */
  detect: AgentDetectResult | null;
}

const drafts = new Map<string, ModelDraft>();

const copy = (d: ModelDraft): ModelDraft => ({
  form: { ...d.form },
  preset: d.preset,
  models: [...d.models],
  modelsFrom: d.modelsFrom,
  detect: d.detect,
});

/** The draft under a card key ("new" or a service id), empty when nothing was typed yet. */
export function readModelDraft(key: string): ModelDraft {
  const d = drafts.get(key);
  return d ? copy(d) : { form: { baseURL: "", model: "", apiKey: "", clearKey: false, contextWindow: "" }, preset: "", models: [], modelsFrom: "none", detect: null };
}

export function rememberDraft(key: string, d: ModelDraft): void {
  drafts.set(key, copy(d));
}

/** A save went through: what was saved is not a draft any more. */
export function forgetDraft(key: string): void {
  drafts.delete(key);
}

/** 「清空」 (and tests): every draft of the form goes. Returns how many there were. */
export function clearModelDraft(): number {
  const n = drafts.size;
  drafts.clear();
  return n;
}
