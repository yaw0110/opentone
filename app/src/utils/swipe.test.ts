import { describe, expect, it } from "vitest";
import { PressGuard, SWIPE, SwipeTracker } from "./swipe";

function drag(s: SwipeTracker, steps: [number, number][], dt = 16) {
  let t = 0;
  for (const [dx, dy] of steps) s.move(dx, dy, (t += dt));
  return t;
}

describe("SwipeTracker", () => {
  it("dismisses past the distance, either way", () => {
    const s = new SwipeTracker();
    const t = drag(s, Array(10).fill([10, 0]), 50);
    expect(s.offset).toBe(100);
    expect(s.release(t + 300)).toBe("dismiss");
    const l = new SwipeTracker();
    drag(l, Array(10).fill([-9, 1]), 50);
    expect(l.passed).toBe(true);
  });

  it("springs back when short and slow", () => {
    const s = new SwipeTracker();
    const t = drag(s, Array(5).fill([8, 0]), 60);
    expect(s.offset).toBe(40);
    expect(s.passed).toBe(false);
    expect(s.release(t + 200)).toBe("back");
  });

  it("dismisses a quick flick that is short of the distance", () => {
    const s = new SwipeTracker();
    const t = drag(s, [[10, 0], [15, 0], [20, 0]], 16);
    expect(s.offset).toBeLessThan(SWIPE.distance);
    expect(s.release(t + 4)).toBe("dismiss");
  });

  it("does not dismiss a flick back towards where it started", () => {
    const s = new SwipeTracker();
    let t = drag(s, Array(6).fill([10, 0]), 80);
    s.move(-20, 0, (t += 16));
    expect(s.release(t + 4)).toBe("back");
  });

  it("ignores a vertical scroll, even if it drifts sideways later", () => {
    const s = new SwipeTracker();
    expect(s.move(1, 12, 16)).toBe(false);
    expect(s.move(60, 0, 32)).toBe(false);
    expect(s.move(60, 0, 48)).toBe(false);
    expect(s.offset).toBe(0);
    expect(s.release(60)).toBeNull();
  });

  it("waits for a few px before deciding, then counts them", () => {
    const s = new SwipeTracker();
    expect(s.move(3, 0, 16)).toBe(false);
    expect(s.move(6, 1, 32)).toBe(true);
    expect(s.offset).toBe(9);
  });

  it("fades as it moves and resets", () => {
    const s = new SwipeTracker();
    drag(s, Array(4).fill([10, 0]));
    expect(s.opacity).toBeCloseTo(0.75);
    s.reset();
    expect(s.offset).toBe(0);
    expect(s.active).toBe(false);
  });
});

describe("press guard (F10)", () => {
  it("moves on another toast are not the pressed toast's", () => {
    const g = new PressGuard();
    g.start(1, 7);
    expect(g.owns(1, 7)).toBe(true);
    expect(g.owns(2, 7)).toBe(false);
    expect(g.owns(1, 8)).toBe(false);
  });

  it("the press ends on its pointer's up wherever it lands, and nothing is left over", () => {
    const g = new PressGuard();
    g.start(1, 7);
    expect(g.end(8)).toBe(null);
    expect(g.active).toBe(true);
    expect(g.end(7)).toBe(1);
    expect(g.active).toBe(false);
    // the next toast's moves with the same (mouse) pointer id do not continue it
    expect(g.owns(1, 7)).toBe(false);
    expect(g.end(7)).toBe(null);
  });
});
