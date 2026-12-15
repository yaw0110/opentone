import { describe, expect, it } from "vitest";
import { appendReturned, isApproveKey, isSendKey, threadShortcut, typingValue } from "./composer";

describe("composer keys", () => {
  it("sends on Enter, not on Shift+Enter", () => {
    expect(isSendKey({ key: "Enter" }, false)).toBe(true);
    expect(isSendKey({ key: "Enter", shiftKey: true }, false)).toBe(false);
    expect(isSendKey({ key: "a" }, false)).toBe(false);
  });

  it("never sends on ⌘↵ / Ctrl+↵ / Alt+↵ (S5: ⌘↵ approves)", () => {
    expect(isSendKey({ key: "Enter", metaKey: true }, false)).toBe(false);
    expect(isSendKey({ key: "Enter", ctrlKey: true }, false)).toBe(false);
    expect(isSendKey({ key: "Enter", altKey: true }, false)).toBe(false);
  });

  it("never sends while an input method is composing", () => {
    expect(isSendKey({ key: "Enter" }, true)).toBe(false);
    expect(isSendKey({ key: "Enter", isComposing: true }, false)).toBe(false);
    // Safari: the Enter that commits the candidate arrives with keyCode 229 after compositionend
    expect(isSendKey({ key: "Enter", keyCode: 229 }, false)).toBe(false);
  });

  it("approves with ⌘↵ or Ctrl+↵", () => {
    expect(isApproveKey({ key: "Enter", metaKey: true })).toBe(true);
    expect(isApproveKey({ key: "Enter", ctrlKey: true })).toBe(true);
    expect(isApproveKey({ key: "Enter" })).toBe(false);
  });
});

describe("thread shortcuts", () => {
  const on = { active: true, hasApproval: true, running: true, overlay: false };
  const area = (value: string) => ({ tagName: "TEXTAREA", value });

  it("S4: an inactive (KeepAlive) thread ignores every key", () => {
    const off = { ...on, active: false };
    expect(threadShortcut({ key: "Enter", metaKey: true }, off)).toBe(null);
    expect(threadShortcut({ key: "Escape" }, off)).toBe(null);
  });

  it("S5: ⌘↵ with a draft in the box neither sends nor approves", () => {
    const e = { key: "Enter", metaKey: true, target: area("下载这些") };
    expect(isSendKey(e, false)).toBe(false);
    expect(threadShortcut(e, on)).toBe(null);
  });

  it("⌘↵ approves from an empty box or outside a field", () => {
    expect(threadShortcut({ key: "Enter", ctrlKey: true, target: area("  ") }, on)).toBe("approve");
    expect(threadShortcut({ key: "Enter", metaKey: true, target: { tagName: "BUTTON" } }, on)).toBe("approve");
    expect(threadShortcut({ key: "Enter", metaKey: true }, { ...on, hasApproval: false })).toBe(null);
  });

  it("a key someone else handled is left alone", () => {
    expect(threadShortcut({ key: "Enter", metaKey: true, defaultPrevented: true }, on)).toBe(null);
    expect(threadShortcut({ key: "Escape", defaultPrevented: true }, on)).toBe(null);
  });

  it("Esc stops a running turn unless a dialog is open", () => {
    expect(threadShortcut({ key: "Escape" }, on)).toBe("cancel");
    expect(threadShortcut({ key: "Escape" }, { ...on, running: false })).toBe(null);
    expect(threadShortcut({ key: "Escape" }, { ...on, overlay: true })).toBe(null);
  });

  it("typingValue recognises text fields", () => {
    expect(typingValue({ tagName: "input", value: "x" })).toBe("x");
    expect(typingValue({ isContentEditable: true, textContent: "y" })).toBe("y");
    expect(typingValue({ tagName: "DIV" })).toBe(null);
    expect(typingValue(null)).toBe(null);
  });
});

describe("appendReturned", () => {
  it("fills an empty box and goes after what is typed, one line below", () => {
    expect(appendReturned("", "改听周杰伦")).toBe("改听周杰伦");
    expect(appendReturned("  \n", "改听周杰伦")).toBe("改听周杰伦");
    expect(appendReturned("先放这个", "改听周杰伦")).toBe("先放这个\n改听周杰伦");
    expect(appendReturned("先放这个\n", "改听周杰伦")).toBe("先放这个\n改听周杰伦");
    expect(appendReturned("先放这个", "")).toBe("先放这个");
  });
});
