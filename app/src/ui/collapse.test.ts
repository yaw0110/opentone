import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { SETTLE_SLACK_MS, createCollapse, cssMs, expanded, nextPhase, rendered, type CollapsePhase } from "./collapse";

describe("nextPhase", () => {
  it("opens and closes through the animated phases", () => {
    expect(nextPhase("closed", "open", true)).toBe("opening");
    expect(nextPhase("opening", "end", true)).toBe("open");
    expect(nextPhase("open", "close", true)).toBe("closing");
    expect(nextPhase("closing", "end", true)).toBe("closed");
  });
  it("reverses midway", () => {
    expect(nextPhase("opening", "close", true)).toBe("closing");
    expect(nextPhase("closing", "open", true)).toBe("opening");
  });
  it("without motion goes straight to the end state", () => {
    expect(nextPhase("closed", "open", false)).toBe("open");
    expect(nextPhase("open", "close", false)).toBe("closed");
    expect(nextPhase("opening", "close", false)).toBe("closed");
    expect(nextPhase("closing", "open", false)).toBe("open");
  });
  it("ignores what changes nothing", () => {
    expect(nextPhase("open", "open", true)).toBe("open");
    expect(nextPhase("closed", "close", true)).toBe("closed");
    expect(nextPhase("open", "end", true)).toBe("open");
    expect(nextPhase("closed", "end", true)).toBe("closed");
  });
  it("closed is the only phase without content", () => {
    expect((["closed", "opening", "open", "closing"] as CollapsePhase[]).map(rendered)).toEqual([false, true, true, true]);
    expect((["closed", "opening", "open", "closing"] as CollapsePhase[]).map(expanded)).toEqual([false, true, true, false]);
  });
});

describe("cssMs", () => {
  it("reads ms and s, 0 for junk", () => {
    expect(cssMs("260ms")).toBe(260);
    expect(cssMs(" 0.26s")).toBe(260);
    expect(cssMs("0ms")).toBe(0);
    expect(cssMs("")).toBe(0);
    expect(cssMs(undefined)).toBe(0);
    expect(cssMs("fast")).toBe(0);
  });
});

describe("createCollapse", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  function make(open: boolean, ms = 260) {
    const seen: CollapsePhase[] = [];
    let dur = ms;
    const c = createCollapse(open, { duration: () => dur, onPhase: (p) => seen.push(p) });
    return { c, seen, setDuration: (n: number) => (dur = n) };
  }

  it("expands, then settles open on transitionend", () => {
    const { c, seen } = make(false);
    c.set(true);
    expect(c.phase).toBe("opening");
    c.end();
    expect(c.phase).toBe("open");
    expect(seen).toEqual(["opening", "open"]);
  });

  it("collapses and unmounts when the animation ends", () => {
    const { c } = make(true);
    c.set(false);
    expect(c.phase).toBe("closing");
    expect(rendered(c.phase)).toBe(true);
    c.end();
    expect(c.phase).toBe("closed");
    expect(rendered(c.phase)).toBe(false);
  });

  it("settles by itself when transitionend never fires", () => {
    const { c } = make(true);
    c.set(false);
    vi.advanceTimersByTime(260 + SETTLE_SLACK_MS - 1);
    expect(c.phase).toBe("closing");
    vi.advanceTimersByTime(1);
    expect(c.phase).toBe("closed");
    c.set(true);
    vi.advanceTimersByTime(1000);
    expect(c.phase).toBe("open");
  });

  it("reduced motion (0ms) applies at once, no timer", () => {
    const { c, seen } = make(true, 0);
    c.set(false);
    expect(c.phase).toBe("closed");
    c.set(true);
    expect(c.phase).toBe("open");
    expect(seen).toEqual(["closed", "open"]);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("fast clicks: only the last change wins, one timer at a time", () => {
    const { c } = make(false);
    c.set(true);
    vi.advanceTimersByTime(50);
    c.set(false);
    vi.advanceTimersByTime(50);
    c.set(true);
    vi.advanceTimersByTime(50);
    c.set(false);
    expect(c.phase).toBe("closing");
    expect(vi.getTimerCount()).toBe(1);
    vi.advanceTimersByTime(260 + SETTLE_SLACK_MS);
    expect(c.phase).toBe("closed");
    expect(vi.getTimerCount()).toBe(0);
  });

  it("a stale end after a reversal does not skip the new animation's settle", () => {
    const { c } = make(true);
    c.set(false);
    c.set(true); // reversed before the close settled
    expect(c.phase).toBe("opening");
    c.end(); // the transitionend of the reversed animation
    expect(c.phase).toBe("open");
    c.end();
    expect(c.phase).toBe("open");
  });

  it("repeated set with the same value is a no-op", () => {
    const { c, seen } = make(false);
    c.set(false);
    c.set(true);
    c.set(true);
    expect(seen).toEqual(["opening"]);
  });

  it("dispose drops the pending timer", () => {
    const { c } = make(true);
    c.set(false);
    c.dispose();
    expect(vi.getTimerCount()).toBe(0);
  });
});
