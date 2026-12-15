import { describe, expect, it } from "vitest";
import { allOpen, anchorDelta, escAction, foldable, toggleAll, toggleAllLabel, toggleOne } from "./fold";

describe("folding steps", () => {
  const steps = [
    { key: "a", phase: "done" },
    { key: "b", phase: "done" },
    { key: "c", phase: "approval" },
  ];

  it("全部展开 / 全部收起 can be toggled again and again and always says the truth", () => {
    const keys = foldable(steps);
    expect(keys).toEqual(["a", "b"]);
    let open: Set<string> = new Set();
    for (let i = 0; i < 4; i++) {
      expect(toggleAllLabel(keys, open)).toBe("全部展开");
      open = toggleAll(keys, open);
      expect(allOpen(keys, open)).toBe(true);
      expect(toggleAllLabel(keys, open)).toBe("全部收起");
      open = toggleAll(keys, open);
      expect(open.size).toBe(0);
    }
  });

  it("folding one step by hand flips the label back to 全部展开", () => {
    const keys = ["a", "b"];
    let open = toggleAll(keys, new Set());
    open = toggleOne("a", open);
    expect(toggleAllLabel(keys, open)).toBe("全部展开");
    open = toggleAll(keys, open);
    expect([...open].sort()).toEqual(["a", "b"]);
    open = toggleOne("b", toggleOne("a", open));
    expect(toggleAllLabel(keys, open)).toBe("全部展开");
    expect(toggleAllLabel([], new Set())).toBe("全部展开");
  });

  it("keeps keys of other groups when folding all", () => {
    expect([...toggleAll(["a"], new Set(["a", "z"]))]).toEqual(["z"]);
  });

  it("Esc stops a running turn, otherwise folds the innermost open thing", () => {
    expect(escAction({ running: true, inOpenStep: true, inOpenGroup: true })).toBe("cancel");
    expect(escAction({ running: false, inOpenStep: true, inOpenGroup: true })).toBe("step");
    expect(escAction({ running: false, inOpenStep: false, inOpenGroup: true })).toBe("group");
    expect(escAction({ running: false, inOpenStep: false, inOpenGroup: false })).toBeNull();
  });

  it("scrolls only when the header is stuck, by exactly how far it is above its place", () => {
    expect(anchorDelta(120, 0)).toBe(0);
    expect(anchorDelta(0, 0)).toBe(0);
    expect(anchorDelta(-400, 0)).toBe(-400);
    expect(anchorDelta(-400, 30)).toBe(-430);
    expect(anchorDelta(10, 30)).toBe(-20);
  });
});
