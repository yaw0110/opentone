import { describe, expect, it } from "vitest";
import { intersect, placePopover, type Box } from "./anchor";

const win: Box = { left: 8, top: 8, right: 1192, bottom: 792 };
const btn = (left: number, top: number): Box => ({ left, top, right: left + 30, bottom: top + 30 });
const size = { width: 200, height: 260 };

describe("placePopover", () => {
  it("opens below, right edges lined up with the button", () => {
    const p = placePopover(btn(900, 100), size, win);
    expect(p).toMatchObject({ side: "bottom", align: "end", left: 930 - 200, top: 134 });
    expect(p.maxHeight).toBeUndefined();
  });

  it("flips above when there is no room below", () => {
    const p = placePopover(btn(900, 700), size, win);
    expect(p.side).toBe("top");
    expect(p.top).toBe(700 - 4 - 260);
  });

  it("flips to start (grows rightwards) when there is no room to the left", () => {
    const p = placePopover(btn(20, 100), size, win);
    expect(p).toMatchObject({ align: "start", left: 20 });
  });

  it("stays inside the right edge of the panel", () => {
    const panel: Box = { left: 800, top: 60, right: 1100, bottom: 700 };
    // Button flush with the panel's right edge: right-aligned fits.
    expect(placePopover({ left: 1070, top: 100, right: 1100, bottom: 130 }, size, panel).left).toBe(900);
    // A popover wider than the panel is pinned to its left edge.
    expect(placePopover(btn(1000, 100), { width: 400, height: 100 }, panel).left).toBe(800);
  });

  it("caps the height on the roomier side when neither side fits", () => {
    const small: Box = { left: 0, top: 0, right: 600, bottom: 300 };
    const p = placePopover({ left: 300, top: 100, right: 330, bottom: 130 }, { width: 200, height: 400 }, small);
    expect(p.side).toBe("bottom");
    expect(p.maxHeight).toBe(300 - 130 - 4);
    const q = placePopover({ left: 300, top: 200, right: 330, bottom: 230 }, { width: 200, height: 400 }, small);
    expect(q.side).toBe("top");
    expect(q.maxHeight).toBe(196);
    expect(q.top).toBe(0);
  });

  it("flips both ways in the bottom-left corner", () => {
    const p = placePopover(btn(10, 760), size, win);
    expect(p).toMatchObject({ side: "top", align: "start", left: 10 });
  });
});

describe("intersect", () => {
  it("narrows the window to the panel", () => {
    expect(intersect(win, { left: 700, top: 0, right: 1200, bottom: 760 })).toEqual({ left: 700, top: 8, right: 1192, bottom: 760 });
  });
  it("ignores a panel that is out of view", () => {
    expect(intersect(win, { left: 1300, top: 0, right: 1600, bottom: 760 })).toEqual(win);
    expect(intersect(win, null)).toEqual(win);
  });
});
