/** A rectangle in viewport pixels (what getBoundingClientRect gives). */
export interface Box {
  left: number;
  top: number;
  right: number;
  bottom: number;
}

export interface Placement {
  left: number;
  top: number;
  /** Which side of the anchor the popover opened on. */
  side: "bottom" | "top";
  /** "end": right edges line up (the popover grows leftwards); "start": left edges line up. */
  align: "end" | "start";
  /** Set when neither side has room for the whole popover; scroll inside it. */
  maxHeight?: number;
}

const GAP = 4;

/**
 * Where a popover goes next to the button that opened it: below and right-aligned by default,
 * above when there is no room below, left-aligned when there is no room to the left, and always
 * pulled back inside `bounds` (the window, narrowed to the panel the button is in).
 */
export function placePopover(anchor: Box, size: { width: number; height: number }, bounds: Box, gap = GAP): Placement {
  const below = bounds.bottom - anchor.bottom - gap;
  const above = anchor.top - bounds.top - gap;
  let side: Placement["side"] = "bottom";
  let maxHeight: number | undefined;
  if (size.height > below) {
    if (size.height <= above) side = "top";
    else {
      side = above > below ? "top" : "bottom";
      maxHeight = Math.max(0, side === "top" ? above : below);
    }
  }
  const h = maxHeight ?? size.height;
  const top = side === "bottom" ? anchor.bottom + gap : anchor.top - gap - h;

  let align: Placement["align"] = "end";
  let left = anchor.right - size.width;
  if (left < bounds.left) {
    align = "start";
    left = anchor.left;
  }
  // Wider than the room on either side: keep it inside, preferring the left edge.
  left = Math.max(bounds.left, Math.min(left, bounds.right - size.width));
  return { left, top: Math.max(bounds.top, top), side, align, ...(maxHeight !== undefined ? { maxHeight } : {}) };
}

/** The part of `a` that is also inside `b` (the window and the panel a menu must stay in). */
export function intersect(a: Box, b: Box | null | undefined): Box {
  if (!b) return a;
  const out = { left: Math.max(a.left, b.left), top: Math.max(a.top, b.top), right: Math.min(a.right, b.right), bottom: Math.min(a.bottom, b.bottom) };
  // A panel scrolled out of view leaves nothing; fall back to the window rather than a zero box.
  return out.right - out.left < 40 || out.bottom - out.top < 40 ? a : out;
}

/** The window less a small margin. */
export function viewportBox(margin = 8): Box {
  return { left: margin, top: margin, right: window.innerWidth - margin, bottom: window.innerHeight - margin };
}
