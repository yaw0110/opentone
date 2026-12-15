import { describe, expect, it } from "vitest";
import { anchorGone, dropLayer, isTopLayer, pushLayer, takesEscape } from "./useAnchored";

const el = (isConnected: boolean, width: number, height: number) => ({ isConnected, getBoundingClientRect: () => ({ width, height }) });

describe("anchored popover (F11)", () => {
  it("closes when its anchor is removed or collapsed", () => {
    expect(anchorGone(el(false, 20, 20))).toBe(true);
    expect(anchorGone(el(true, 0, 0))).toBe(true);
    expect(anchorGone(el(true, 20, 20))).toBe(false);
    expect(anchorGone(el(true, 0, 20))).toBe(false);
  });

  it("only the top popover, or the one the key was pressed in, takes Esc", () => {
    const a = {};
    const b = {};
    pushLayer(a);
    pushLayer(b);
    expect(isTopLayer(b)).toBe(true);
    expect(takesEscape(a, false)).toBe(false);
    expect(takesEscape(a, true)).toBe(true);
    expect(takesEscape(b, false)).toBe(true);
    dropLayer(b);
    expect(takesEscape(a, false)).toBe(true);
    dropLayer(a);
    // closed: not on the stack, a stray Esc is not its
    expect(takesEscape(a, false)).toBe(false);
  });
});
