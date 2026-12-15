import type { FilterRule, RuleCondition, RuleInput } from "./api";

export type RuleField = "title" | "artist" | "album" | "duration" | "platform" | "vip";
export type RuleOp =
  | "contains"
  | "not_contains"
  | "equals"
  | "regex"
  | "lt"
  | "lte"
  | "gt"
  | "gte"
  | "between"
  | "in"
  | "not_in"
  | "is";

export const FIELDS: RuleField[] = ["title", "artist", "album", "duration", "platform", "vip"];

export const FIELD_LABEL: Record<RuleField, string> = {
  title: "歌名",
  artist: "歌手",
  album: "专辑",
  duration: "时长",
  platform: "平台",
  vip: "VIP",
};

export const OP_LABEL: Record<RuleOp, string> = {
  contains: "包含",
  not_contains: "不包含",
  equals: "等于",
  regex: "正则",
  lt: "小于",
  lte: "小于等于",
  gt: "大于",
  gte: "大于等于",
  between: "介于",
  in: "属于",
  not_in: "不属于",
  is: "是",
};

const FIELD_OPS: Record<RuleField, RuleOp[]> = {
  title: ["contains", "not_contains", "equals", "regex"],
  artist: ["contains", "not_contains", "equals", "regex"],
  album: ["contains", "not_contains", "equals", "regex"],
  duration: ["lt", "lte", "gt", "gte", "between"],
  platform: ["in", "not_in"],
  vip: ["is"],
};

const DUR: Partial<Record<RuleOp, string>> = { lt: "<", lte: "≤", gt: ">", gte: "≥" };
const ACTION: Record<FilterRule["action"], string> = { hide: "隐藏", demote: "降权" };

export interface DraftCondition {
  field: RuleField;
  op: RuleOp;
  value: string;
  valueTo: string;
}

export interface Draft {
  id?: string;
  name: string;
  enabled: boolean;
  match: "all" | "any";
  action: "hide" | "demote";
  conditions: DraftCondition[];
}

export function isField(v: string): v is RuleField {
  return (FIELDS as string[]).includes(v);
}

export function opsFor(field: RuleField): RuleOp[] {
  return FIELD_OPS[field];
}

/** Changing the field keeps the operator when the new field still allows it. */
export function fieldChange(cond: DraftCondition, field: RuleField): DraftCondition {
  if (field === cond.field) return cond;
  const ops = opsFor(field);
  const op = ops.includes(cond.op) ? cond.op : ops[0];
  return { field, op, value: "", valueTo: "" };
}

export function emptyDraft(): Draft {
  return {
    name: "",
    enabled: true,
    match: "all",
    action: "hide",
    conditions: [{ field: "title", op: "contains", value: "", valueTo: "" }],
  };
}

export function draftFrom(rule: FilterRule): Draft {
  return {
    id: rule.id,
    name: rule.name,
    enabled: rule.enabled,
    match: rule.match,
    action: rule.action,
    conditions: rule.conditions.map((c) => conditionToDraft(c)),
  };
}

function conditionToDraft(c: RuleCondition): DraftCondition {
  const field = isField(c.field) ? c.field : "title";
  const ops = opsFor(field);
  const op = ops.includes(c.op as RuleOp) ? (c.op as RuleOp) : ops[0];
  if (field === "duration" && op === "between" && Array.isArray(c.value)) {
    return { field, op, value: String(c.value[0] ?? ""), valueTo: String(c.value[1] ?? "") };
  }
  if (field === "platform" && Array.isArray(c.value)) {
    return { field, op, value: c.value.map(String).join(", "), valueTo: "" };
  }
  if (field === "vip") {
    return { field, op: "is", value: c.value === true || c.value === "true" ? "true" : "false", valueTo: "" };
  }
  return { field, op, value: c.value == null ? "" : String(c.value), valueTo: "" };
}

export function ruleSummary(rule: Pick<FilterRule, "match" | "action" | "conditions">): string {
  const joiner = rule.match === "any" ? " 或 " : " 且 ";
  const body = rule.conditions.map(condText).join(joiner);
  return `${body} → ${ACTION[rule.action]}`;
}

function condText(c: RuleCondition): string {
  const name = isField(c.field) ? FIELD_LABEL[c.field] : c.field;
  if (c.field === "duration") {
    if (c.op === "between" && Array.isArray(c.value)) return `时长介于 ${c.value[0]}–${c.value[1]} 秒`;
    return `时长 ${DUR[c.op as RuleOp] ?? c.op} ${c.value} 秒`;
  }
  if (c.field === "platform" && Array.isArray(c.value)) {
    const word = c.op === "not_in" ? "不属于" : "属于";
    return `平台${word} ${c.value.join("、")}`;
  }
  if (c.field === "vip") return c.value === true ? "VIP 是" : "VIP 否";
  const op = OP_LABEL[c.op as RuleOp] ?? c.op;
  return `${name}${op}「${c.value}」`;
}

export function buildRule(draft: Draft): { rule: RuleInput } | { reason: string } {
  const name = draft.name.trim();
  if (!name) return { reason: "请填写规则名称" };
  if (draft.conditions.length === 0) return { reason: "至少要有一个条件" };
  const conditions: RuleCondition[] = [];
  for (const c of draft.conditions) {
    const parsed = parseValue(c);
    if ("reason" in parsed) return parsed;
    conditions.push({ field: c.field, op: c.op, value: parsed.value });
  }
  return {
    rule: { name, enabled: draft.enabled, match: draft.match, action: draft.action, conditions },
  };
}

function parseValue(c: DraftCondition): { value: RuleCondition["value"] } | { reason: string } {
  if (c.field === "duration") {
    if (c.op === "between") {
      const a = Number(c.value);
      const b = Number(c.valueTo);
      if (!Number.isFinite(a) || !Number.isFinite(b)) return { reason: "区间需要两个数字" };
      if (a > b) return { reason: "区间的起始不能大于结束" };
      return { value: [a, b] };
    }
    const n = Number(c.value);
    if (!Number.isFinite(n)) return { reason: "时长需要数字" };
    return { value: n };
  }
  if (c.field === "platform") {
    const list = c.value.split(/[,，]/).map((s) => s.trim()).filter(Boolean);
    if (!list.length) return { reason: "请填写至少一个平台" };
    return { value: list };
  }
  if (c.field === "vip") return { value: c.value === "true" };
  const text = c.value.trim();
  if (!text) return { reason: "条件的值不能为空" };
  return { value: text };
}

export async function submitRule(
  draft: Draft,
  api: {
    create: (rule: RuleInput) => Promise<{ rules: FilterRule[] }>;
    update: (id: string, rule: RuleInput) => Promise<{ rules: FilterRule[] }>;
  },
): Promise<{ rules: FilterRule[] }> {
  const built = buildRule(draft);
  if ("reason" in built) throw new Error(built.reason);
  if (draft.id) return api.update(draft.id, built.rule);
  return api.create(built.rule);
}

export function ruleError(err: unknown): string {
  if (err && typeof err === "object" && "body" in err) {
    const body = String((err as { body: unknown }).body ?? "");
    try {
      const parsed = JSON.parse(body) as { reason?: string };
      if (parsed.reason) return parsed.reason;
    } catch {
      /* response was not JSON */
    }
    if (body) return body;
  }
  if (err instanceof Error && err.message) return err.message;
  return "保存失败";
}
