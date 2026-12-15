/** Pixels per wheel "line" when a mouse reports lines instead of pixels (Firefox, some mice). */
const LINE = 16;

/**
 * Where a horizontal strip scrolls to for one wheel event, or null when the event is not
 * the strip's (nothing to scroll, or already at that end — let the page scroll instead).
 * A plain mouse wheel (vertical only) scrolls the strip sideways.
 */
export function wheelScroll(e: { deltaX: number; deltaY: number; deltaMode?: number }, scrollLeft: number, maxScroll: number): number | null {
  if (maxScroll <= 0) return null;
  const unit = e.deltaMode === 1 ? LINE : e.deltaMode === 2 ? 400 : 1;
  const d = (Math.abs(e.deltaX) >= Math.abs(e.deltaY) ? e.deltaX : e.deltaY) * unit;
  if (!d) return null;
  const next = Math.max(0, Math.min(maxScroll, scrollLeft + d));
  return next === scrollLeft ? null : next;
}

/** Which ends still have something hidden past them (they get a fade). */
export function edgeFades(scrollLeft: number, scrollWidth: number, clientWidth: number) {
  return { left: scrollLeft > 1, right: scrollLeft + clientWidth < scrollWidth - 1 };
}

/** scrollLeft that brings [itemLeft, itemLeft+itemWidth) into view with `margin` to spare, or null if already in view. */
export function revealScroll(itemLeft: number, itemWidth: number, scrollLeft: number, viewWidth: number, margin = 32): number | null {
  if (itemLeft - margin < scrollLeft) return Math.max(0, itemLeft - margin);
  if (itemLeft + itemWidth + margin > scrollLeft + viewWidth) return itemLeft + itemWidth + margin - viewWidth;
  return null;
}

/** Arrow keys move along the strip; Home/End jump to its ends. */
export function stepIndex(key: string, current: number, count: number): number | null {
  if (!count) return null;
  if (key === "ArrowRight") return Math.min(count - 1, current + 1);
  if (key === "ArrowLeft") return Math.max(0, current < 0 ? 0 : current - 1);
  if (key === "Home") return 0;
  if (key === "End") return count - 1;
  return null;
}
