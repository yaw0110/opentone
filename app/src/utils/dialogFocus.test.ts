import { describe, expect, it, vi } from "vitest";
import { focusReturn, neighbourAfterRemoval, resizeDelta, RESIZE_STEP } from "./dialogFocus";

describe("dialog focus (F13)", () => {
  it("moves focus in on open and back to the trigger on close", () => {
    const trigger = { focus: vi.fn(), isConnected: true };
    const first = { focus: vi.fn() };
    const f = focusReturn({ active: () => trigger, first: () => first });
    f.opened();
    expect(first.focus).toHaveBeenCalled();
    f.closed();
    expect(trigger.focus).toHaveBeenCalledWith({ preventScroll: true });
  });

  it("does not focus a trigger that is gone", () => {
    const trigger = { focus: vi.fn(), isConnected: false };
    const f = focusReturn({ active: () => trigger, first: () => null });
    f.opened();
    f.closed();
    expect(trigger.focus).not.toHaveBeenCalled();
  });

  it("D-36: a click that did not focus the trigger (WebKit) still returns focus to it", () => {
    // Safari / WKWebView do not focus a <button> on mouse click: active() is null
    // (document.body), so the control last pressed is the way back.
    const trigger = { focus: vi.fn(), isConnected: true };
    const f = focusReturn({ active: () => null, first: () => null, pressed: () => trigger });
    f.opened();
    f.closed();
    expect(trigger.focus).toHaveBeenCalledWith({ preventScroll: true });
  });

  it("D-36: what has focus wins over what was pressed", () => {
    const focused = { focus: vi.fn(), isConnected: true };
    const pressed = { focus: vi.fn(), isConnected: true };
    const f = focusReturn({ active: () => focused, first: () => null, pressed: () => pressed });
    f.opened();
    f.closed();
    expect(focused.focus).toHaveBeenCalled();
    expect(pressed.focus).not.toHaveBeenCalled();
  });

  it("arrow keys resize the workspace (← wider)", () => {
    expect(resizeDelta("ArrowLeft")).toBe(RESIZE_STEP);
    expect(resizeDelta("ArrowRight")).toBe(-RESIZE_STEP);
    expect(resizeDelta("ArrowLeft", true)).toBe(RESIZE_STEP * 4);
    expect(resizeDelta("Enter")).toBe(0);
  });

  it("after a delete, focus goes to the next row, else the previous", () => {
    expect(neighbourAfterRemoval(["a", "b", "c"], "b")).toBe("c");
    expect(neighbourAfterRemoval(["a", "b", "c"], "c")).toBe("b");
    expect(neighbourAfterRemoval(["a"], "a")).toBe("");
    expect(neighbourAfterRemoval(["a"], "x")).toBe("");
  });
});
