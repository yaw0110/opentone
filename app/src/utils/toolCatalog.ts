/** The 「工具」 panel: every tool the in-app agent has, grouped by risk, with what the approval mode allows. */
import type { ApprovalMode } from "./agentConfigForm";
import { toolAction } from "./agentStream";

export interface ToolInfo {
  name: string;
  description: string;
  risk: string;
}

export interface CatalogItem {
  name: string;
  action: string;
  blurb: string;
  /** Not usable now; `reason` says why. */
  disabled: boolean;
  reason: string;
  /** Usable, with this condition (「执行前询问」…). */
  note: string;
}

export const RISK_GROUPS: { risk: string; label: string }[] = [
  { risk: "read", label: "只读" },
  { risk: "write", label: "改动" },
  { risk: "destructive", label: "删除" },
  { risk: "download", label: "下载" },
];

/** First sentence of a tool description. */
export function blurbOf(description: string): string {
  const s = description.trim().split(/\n/)[0] ?? "";
  const m = /^(.+?[。！？])/.exec(s);
  return (m?.[1] ?? s).trim();
}

function gate(risk: string, mode: ApprovalMode): { disabled: boolean; reason: string; note: string } {
  if (risk === "read") return { disabled: false, reason: "", note: "" };
  if (mode === "readonly") return { disabled: true, reason: "只读模式下不可用", note: "" };
  if (mode === "ask") return { disabled: false, reason: "", note: "执行前询问" };
  if (risk === "destructive") return { disabled: false, reason: "", note: "执行前询问" };
  if (risk === "download") return { disabled: false, reason: "", note: "超过 10 首时询问" };
  return { disabled: false, reason: "", note: "直接执行" };
}

export function catalog(tools: ToolInfo[], mode: ApprovalMode) {
  const known = new Set(RISK_GROUPS.map((g) => g.risk));
  const groups = RISK_GROUPS.map((g) => ({ ...g, items: [] as CatalogItem[] }));
  for (const t of tools) {
    const risk = known.has(t.risk) ? t.risk : "write";
    const g = groups.find((x) => x.risk === risk)!;
    g.items.push({ name: t.name, action: toolAction(t.name), blurb: blurbOf(t.description), ...gate(risk, mode) });
  }
  return groups.filter((g) => g.items.length);
}
