import { describe, expect, it } from "vitest";
import { DrawerPull, PULL } from "./drawerPull";

const W = 300;

describe("DrawerPull", () => {
  it("waits out the slop, then follows a rightward drag", () => {
    const p = new DrawerPull(W, false, 50, 400, 0);
    expect(p.move(55, 402, 10)).toBe(false);
    expect(p.state).toBe("waiting");
    expect(p.move(80, 405, 40)).toBe(true);
    expect(p.state).toBe("pulling");
    expect(p.share).toBeCloseTo(30 / W);
  });

  it("refuses a gesture that is more down than sideways (a scroll)", () => {
    const p = new DrawerPull(W, false, 50, 400, 0);
    expect(p.move(62, 420, 20)).toBe(false);
    expect(p.state).toBe("refused");
    expect(p.move(200, 420, 60)).toBe(false);
    expect(p.release(60)).toBe(false);
  });

  it("closed, a leftward drag is not a pull; open, a rightward one is not", () => {
    const closed = new DrawerPull(W, false, 200, 400, 0);
    closed.move(170, 400, 20);
    expect(closed.state).toBe("refused");
    const open = new DrawerPull(W, true, 100, 400, 0);
    open.move(130, 400, 20);
    expect(open.state).toBe("refused");
    expect(open.release(20)).toBe(true);
  });

  it("a slow release opens past a third, closes short of it", () => {
    const a = new DrawerPull(W, false, 0, 0, 0);
    a.move(20, 0, 100);
    a.move(W * 0.4, 0, 1000);
    a.move(W * 0.4, 0, 1200);
    expect(a.release(1210)).toBe(true);
    const b = new DrawerPull(W, false, 0, 0, 0);
    b.move(20, 0, 100);
    b.move(W * 0.25, 0, 1000);
    b.move(W * 0.25, 0, 1200);
    expect(b.release(1210)).toBe(false);
  });

  it("a flick decides by direction even when short", () => {
    const p = new DrawerPull(W, false, 0, 0, 0);
    p.move(15, 0, 10);
    p.move(40, 0, 30);
    expect(p.velocity(35)).toBeGreaterThanOrEqual(PULL.flick);
    expect(p.release(35)).toBe(true);
  });

  it("a fast drag that stopped before release is not a flick", () => {
    const p = new DrawerPull(W, false, 0, 0, 0);
    p.move(20, 0, 10);
    p.move(60, 0, 40);
    expect(p.velocity(840)).toBe(0);
    expect(p.release(840)).toBe(false);
  });

  it("pushing an open drawer left past a third closes it; the share is clamped", () => {
    const p = new DrawerPull(W, true, 250, 0, 0);
    p.move(230, 0, 100);
    p.move(250 - W * 0.5, 0, 1000);
    p.move(250 - W * 0.5, 0, 1200);
    expect(p.share).toBeCloseTo(0.5);
    expect(p.release(1210)).toBe(false);
    const q = new DrawerPull(W, false, 0, 0, 0);
    q.move(20, 0, 100);
    q.move(W * 3, 0, 1000);
    expect(q.share).toBe(1);
  });
});
