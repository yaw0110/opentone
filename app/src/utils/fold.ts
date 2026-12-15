/** Folding steps in the conversation: which are open, what 「全部展开」 says, what Esc does. Pure. */

/** Keys that 「全部展开」 opens: finished steps (an approval card is never folded). */
export function foldable<T extends { key: string; phase: string }>(steps: T[]): string[] {
  return steps.filter((s) => s.phase !== "approval").map((s) => s.key);
}

export function allOpen(keys: string[], open: ReadonlySet<string>): boolean {
  return keys.length > 0 && keys.every((k) => open.has(k));
}

/** The one button: says what a click will do, and always matches the steps' state. */
export function toggleAllLabel(keys: string[], open: ReadonlySet<string>): "全部展开" | "全部收起" {
  return allOpen(keys, open) ? "全部收起" : "全部展开";
}

export function toggleAll(keys: string[], open: ReadonlySet<string>): Set<string> {
  if (allOpen(keys, open)) return new Set([...open].filter((k) => !keys.includes(k)));
  return new Set([...open, ...keys]);
}

export function toggleOne(key: string, open: ReadonlySet<string>): Set<string> {
  const next = new Set(open);
  if (next.has(key)) next.delete(key);
  else next.add(key);
  return next;
}

/**
 * Esc in the conversation. While a turn runs it always stops the turn (as before). Otherwise it
 * folds the innermost open thing the focus is in: the step, else the group.
 */
export function escAction(o: { running: boolean; inOpenStep: boolean; inOpenGroup: boolean }): "cancel" | "step" | "group" | null {
  if (o.running) return "cancel";
  if (o.inOpenStep) return "step";
  if (o.inOpenGroup) return "group";
  return null;
}

/**
 * How far to scroll before folding `top` (the element's top, relative to the scroller's top) so its
 * header ends where it was stuck instead of the page jumping. 0 when the header is not stuck.
 */
export function anchorDelta(top: number, stickyTop: number): number {
  return top < stickyTop ? top - stickyTop : 0;
}

/**
 * Before folding a step or a group: if its header is stuck (the start of the element scrolled above
 * the top), scroll so the element starts right under the sticky area, and tell the thread not to
 * jump to the bottom while the height animates.
 */
export function anchorBeforeFold(el: HTMLElement | null | undefined, stickyTop = 0): void {
  const sc = el?.closest<HTMLElement>("[data-chat-scroll]");
  if (!el || !sc) return;
  const d = anchorDelta(el.getBoundingClientRect().top - sc.getBoundingClientRect().top, stickyTop);
  if (d) sc.scrollTop += d;
  sc.dispatchEvent(new CustomEvent("chat-hold"));
}
