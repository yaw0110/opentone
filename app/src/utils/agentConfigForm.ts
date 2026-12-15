export type ApprovalMode = "readonly" | "ask" | "auto";

export interface AgentForm {
  baseURL: string;
  model: string;
  /** Empty means "leave the saved key alone". */
  apiKey: string;
  /** Send apiKey: "" so the sidecar clears it. */
  clearKey: boolean;
  approval: ApprovalMode;
  /** Blank = auto; number string sent as contextWindow */
  contextWindow: string;
}

/** Smallest context window users may set explicitly (0 = auto). Must match sidecar MinContextWindow. */
export const MIN_CONTEXT_WINDOW = 16384;

export const APPROVAL_OPTIONS: { id: ApprovalMode; label: string; note: string }[] = [
  { id: "readonly", label: "只读", note: "只能查歌、看歌单，不能改任何东西。" },
  { id: "ask", label: "每次询问", note: "改歌单、播放、下载之前，先在对话里问你。" },
  { id: "auto", label: "自动", note: "普通修改直接做；删除和一次超过 10 首的下载仍要确认。" },
];

/** Body for PUT /api/agent/config and the connectivity test. A blank key is omitted. */
export function agentConfigBody(form: AgentForm): Record<string, string | number> {
  const body: Record<string, string | number> = {
    baseURL: form.baseURL.trim(),
    model: form.model.trim(),
    approval: form.approval,
  };
  const cw = form.contextWindow.trim();
  if (cw === "") body.contextWindow = 0;
  else if (/^\d+$/.test(cw)) {
    let n = Number(cw);
    if (n > 0 && n < MIN_CONTEXT_WINDOW) n = MIN_CONTEXT_WINDOW;
    body.contextWindow = n;
  }
  if (form.clearKey) body.apiKey = "";
  else if (form.apiKey.trim()) body.apiKey = form.apiKey.trim();
  return body;
}

/** The form of one saved (or new) model service. */
export interface ServiceForm {
  baseURL: string;
  model: string;
  /** Empty means "leave the saved key alone" (or no key, for a new service). */
  apiKey: string;
  clearKey: boolean;
  /** Blank = auto. */
  contextWindow: string;
}

export function emptyServiceForm(): ServiceForm {
  return { baseURL: "", model: "", apiKey: "", clearKey: false, contextWindow: "" };
}

function windowValue(raw: string): number | undefined {
  const cw = raw.trim();
  if (cw === "") return 0;
  if (!/^\d+$/.test(cw)) return undefined;
  const n = Number(cw);
  return n > 0 && n < MIN_CONTEXT_WINDOW ? MIN_CONTEXT_WINDOW : n;
}

/** Body for POST/PUT /api/agent/services. A blank key keeps the saved one; clearKey removes it. */
export function serviceBody(form: ServiceForm): Record<string, string | number | boolean> {
  const body: Record<string, string | number | boolean> = { baseURL: form.baseURL.trim(), model: form.model.trim() };
  const cw = windowValue(form.contextWindow);
  if (cw !== undefined) body.contextWindow = cw;
  if (form.clearKey) body.clearKey = true;
  else if (form.apiKey.trim()) body.apiKey = form.apiKey.trim();
  return body;
}

/** Body for the connectivity test: over that saved service, or over nothing for a new one (never another key). */
export function serviceTestBody(form: ServiceForm, serviceId: string | null): Record<string, string | number | boolean> {
  const body: Record<string, string | number | boolean> = { baseURL: form.baseURL.trim(), model: form.model.trim() };
  if (serviceId) body.serviceId = serviceId;
  else body.new = true;
  if (form.clearKey) body.apiKey = "";
  else if (form.apiKey.trim()) body.apiKey = form.apiKey.trim();
  return body;
}

/** 「api.example.com」 from 「https://api.example.com/v1」; the raw text when it is not a URL. */
export function serviceHost(baseURL: string): string {
  try {
    return new URL(baseURL).host || baseURL;
  } catch {
    return baseURL;
  }
}
