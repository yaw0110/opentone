import { describe, expect, it } from "vitest";
import { edgeFades, revealScroll, stepIndex, wheelScroll } from "./scrollRow";

describe("wheelScroll", () => {
  it("maps a vertical mouse wheel to sideways scrolling", () => {
    expect(wheelScroll({ deltaX: 0, deltaY: 100 }, 0, 500)).toBe(100);
    expect(wheelScroll({ deltaX: 0, deltaY: -3, deltaMode: 1 }, 100, 500)).toBe(52);
  });
  it("uses a two-finger sideways swipe as is", () => {
    expect(wheelScroll({ deltaX: 40, deltaY: 3 }, 10, 500)).toBe(50);
  });
  it("clamps at both ends and gives the event back once there", () => {
    expect(wheelScroll({ deltaX: 0, deltaY: 900 }, 0, 500)).toBe(500);
    expect(wheelScroll({ deltaX: 0, deltaY: 50 }, 500, 500)).toBeNull();
    expect(wheelScroll({ deltaX: -50, deltaY: 0 }, 0, 500)).toBeNull();
  });
  it("does nothing when everything fits", () => {
    expect(wheelScroll({ deltaX: 0, deltaY: 100 }, 0, 0)).toBeNull();
  });
});

describe("edgeFades", () => {
  it("fades only the ends with hidden content", () => {
    expect(edgeFades(0, 800, 300)).toEqual({ left: false, right: true });
    expect(edgeFades(250, 800, 300)).toEqual({ left: true, right: true });
    expect(edgeFades(500, 800, 300)).toEqual({ left: true, right: false });
    expect(edgeFades(0, 300, 300)).toEqual({ left: false, right: false });
  });
});

describe("revealScroll", () => {
  it("scrolls left or right just enough, with a margin for the fade", () => {
    expect(revealScroll(600, 80, 0, 300)).toBe(600 + 80 + 32 - 300);
    expect(revealScroll(100, 80, 300, 300)).toBe(68);
    expect(revealScroll(400, 80, 300, 300)).toBeNull();
    expect(revealScroll(10, 80, 20, 300)).toBe(0);
  });
});

describe("stepIndex", () => {
  it("moves with arrows and clamps at the ends", () => {
    expect(stepIndex("ArrowRight", 2, 5)).toBe(3);
    expect(stepIndex("ArrowRight", 4, 5)).toBe(4);
    expect(stepIndex("ArrowLeft", 0, 5)).toBe(0);
    expect(stepIndex("End", 0, 5)).toBe(4);
    expect(stepIndex("Home", 3, 5)).toBe(0);
    expect(stepIndex("a", 3, 5)).toBeNull();
  });
});
