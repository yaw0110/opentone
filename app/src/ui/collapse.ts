/**
 * Folding with the DOM as the truth. A closed fold has no content in the DOM at all, so no CSS rule
 * (or engine quirk) can leave it showing; opening and closing animate the height when motion is on,
 * and every animation settles on its own after a fallback timer even if `transitionend` never comes.
 *
 * closed ──open──▶ opening ──end──▶ open ──close──▶ closing ──end──▶ closed
 *            ▲          │close                         │open
 *            └──────────┴──────── (reverses midway) ───┘
 * Without motion `open` goes straight to open and `close` straight to closed.
 */
export type CollapsePhase = "closed" | "opening" | "open" | "closing";
export type CollapseEvent = "open" | "close" | "end";

export function nextPhase(p: CollapsePhase, e: CollapseEvent, animate: boolean): CollapsePhase {
  if (e === "open") {
    if (p === "open") return "open";
    return animate ? "opening" : "open";
  }
  if (e === "close") {
    if (p === "closed") return "closed";
    return animate ? "closing" : "closed";
  }
  if (p === "opening") return "open";
  if (p === "closing") return "closed";
  return p;
}

/** Content is in the DOM in every phase but closed. */
export function rendered(p: CollapsePhase): boolean {
  return p !== "closed";
}

/** Whether the target state of a phase is open (what aria-expanded and the chevron should say). */
export function expanded(p: CollapsePhase): boolean {
  return p === "opening" || p === "open";
}

/** A CSS time (`260ms`, `0.26s`) in ms; 0 for anything unreadable. */
export function cssMs(v: string | null | undefined): number {
  const s = (v ?? "").trim();
  const n = parseFloat(s);
  if (!Number.isFinite(n) || n <= 0) return 0;
  return s.endsWith("ms") ? n : s.endsWith("s") ? n * 1000 : n;
}

/** How long past the transition the fallback timer waits before settling anyway. */
export const SETTLE_SLACK_MS = 80;

export interface CollapseDeps {
  /** Animation length in ms for the next change; 0 = no motion (reduced motion, no support). */
  duration: () => number;
  onPhase: (p: CollapsePhase) => void;
  setTimer?: (fn: () => void, ms: number) => unknown;
  clearTimer?: (t: unknown) => void;
}

/**
 * The state machine with its clock. `set(open)` on every prop change, `end()` on `transitionend`;
 * the fallback timer calls `end()` when the event never comes. Fast toggling restarts the timer, so
 * only the last change settles.
 */
export function createCollapse(initialOpen: boolean, deps: CollapseDeps) {
  const setT = deps.setTimer ?? ((fn, ms) => setTimeout(fn, ms));
  const clearT = deps.clearTimer ?? ((t) => clearTimeout(t as ReturnType<typeof setTimeout>));
  let phase: CollapsePhase = initialOpen ? "open" : "closed";
  let timer: unknown = null;

  function stop() {
    if (timer !== null) clearT(timer);
    timer = null;
  }
  function go(p: CollapsePhase) {
    if (p === phase) return;
    phase = p;
    deps.onPhase(p);
  }
  function end() {
    stop();
    go(nextPhase(phase, "end", true));
  }
  function set(open: boolean) {
    const ms = deps.duration();
    const p = nextPhase(phase, open ? "open" : "close", ms > 0);
    if (p === phase) return;
    stop();
    go(p);
    if (p === "opening" || p === "closing") timer = setT(end, ms + SETTLE_SLACK_MS);
  }
  return {
    get phase() {
      return phase;
    },
    set,
    end,
    dispose: stop,
  };
}
