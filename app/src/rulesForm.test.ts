import { describe, expect, it, vi } from "vitest";
import { fieldChange, opsFor, ruleError, ruleSummary, submitRule, type Draft } from "./rulesForm";
import type { FilterRule } from "./api";

const preset: FilterRule = {
  id: "preset-short",
  name: "时长少于 60 秒的片段",
  enabled: true,
  match: "all",
  action: "demote",
  conditions: [{ field: "duration", op: "lt", value: 60 }],
};

describe("rules form", () => {
  it("changes the operators when the field changes", () => {
    expect(opsFor("title")).toEqual(["contains", "not_contains", "equals", "regex"]);
    expect(opsFor("duration")).toEqual(["lt", "lte", "gt", "gte", "between"]);
    expect(opsFor("platform")).toEqual(["in", "not_in"]);
    expect(opsFor("vip")).toEqual(["is"]);
    const next = fieldChange({ field: "title", op: "contains", value: "DJ", valueTo: "" }, "duration");
    expect(next).toEqual({ field: "duration", op: "lt", value: "", valueTo: "" });
    const kept = fieldChange({ field: "title", op: "equals", value: "晴天", valueTo: "" }, "artist");
    expect(kept.op).toBe("equals");
    expect(kept.value).toBe("");
  });

  it("summarises the preset as a duration demotion", () => {
    expect(ruleSummary(preset)).toBe("时长 < 60 秒 → 降权");
  });

  it("save calls create, and an existing id calls update", async () => {
    const create = vi.fn(async () => ({ rules: [preset] }));
    const update = vi.fn(async () => ({ rules: [preset] }));
    const draft: Draft = {
      name: " 短片段 ",
      enabled: true,
      match: "all",
      action: "demote",
      conditions: [{ field: "duration", op: "lt", value: "60", valueTo: "" }],
    };
    await submitRule(draft, { create, update });
    expect(create).toHaveBeenCalledWith({
      name: "短片段",
      enabled: true,
      match: "all",
      action: "demote",
      conditions: [{ field: "duration", op: "lt", value: 60 }],
    });
    expect(update).not.toHaveBeenCalled();

    await submitRule({ ...draft, id: "preset-short" }, { create, update });
    expect(update).toHaveBeenCalledWith("preset-short", {
      name: "短片段",
      enabled: true,
      match: "all",
      action: "demote",
      conditions: [{ field: "duration", op: "lt", value: 60 }],
    });
    expect(ruleError({ body: JSON.stringify({ reason: "正则表达式无效" }) })).toBe("正则表达式无效");
  });
});
