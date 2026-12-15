/**
 * Pulling the phone's navigation drawer by hand, after Fastctx (gui/src/app/pulls.ts): a sideways
 * drag that starts anywhere on the page, not only at the screen's edge (the edge belongs to the
 * system's back gesture). It counts once the finger has moved SLOP px and clearly more sideways
 * than down; the drawer then follows the finger, and on release it goes the way a flick says, or
 * else open past a third of its width (closed past a third when it started open).
 */
export const PULL = {
  /** Movement before a gesture picks an axis. */
  slop: 10,
  /** Sideways must beat downwards by this factor, or the gesture is a scroll. */
  lean: 1.5,
  /** A flick at least this fast (px/ms) decides by its direction alone. */
  flick: 0.5,
  /** How far out (share of the width) a slow release has to be to stay open. */
  share: 1 / 3,
  /** Velocity is measured over the last this many ms. */
  window: 100,
} as const;

export type PullState = "waiting" | "pulling" | "refused";

/** Follows one touch from start to release. `share` is how far out the drawer is, 0 to 1. */
export class DrawerPull {
  state: PullState = "waiting";
  share: number;
  private sx: number;
  private sy: number;
  private samples: { t: number; x: number }[] = [];

  constructor(
    private readonly width: number,
    private readonly wasOpen: boolean,
    x: number,
    y: number,
    t: number,
  ) {
    this.share = wasOpen ? 1 : 0;
    this.sx = x;
    this.sy = y;
    this.samples.push({ t, x });
  }

  /** Feeds a move; true while the drawer follows the finger. */
  move(x: number, y: number, t: number): boolean {
    if (this.state === "refused") return false;
    const dx = x - this.sx;
    const dy = y - this.sy;
    if (this.state === "waiting") {
      if (Math.abs(dx) < PULL.slop && Math.abs(dy) < PULL.slop) return false;
      const sideways = Math.abs(dx) > PULL.lean * Math.abs(dy);
      // Closed, only a pull to the right opens it; open, only a push to the left closes it.
      const towards = this.wasOpen ? dx < 0 : dx > 0;
      if (!sideways || !towards) {
        this.state = "refused";
        return false;
      }
      this.state = "pulling";
    }
    this.share = Math.min(1, Math.max(0, (this.wasOpen ? 1 : 0) + dx / Math.max(1, this.width)));
    this.samples.push({ t, x });
    while (this.samples.length > 2 && t - this.samples[0].t > PULL.window) this.samples.shift();
    return true;
  }

  /**
   * px/ms over the last PULL.window ms before `now`, positive to the right. A finger that stopped
   * before letting go has no speed, however fast it moved earlier.
   */
  velocity(now: number): number {
    const recent = this.samples.filter((s) => now - s.t <= PULL.window);
    if (recent.length < 2) return 0;
    const a = recent[0];
    const b = recent[recent.length - 1];
    const dt = b.t - a.t;
    return dt > 0 ? (b.x - a.x) / dt : 0;
  }

  /** On release at `now`: whether the drawer ends open. A gesture that never pulled leaves it as it was. */
  release(now: number): boolean {
    if (this.state !== "pulling") return this.wasOpen;
    const v = this.velocity(now);
    if (Math.abs(v) >= PULL.flick) return v > 0;
    return this.wasOpen ? this.share > 1 - PULL.share : this.share > PULL.share;
  }
}

/** Elements a pull must not start from: fields, sliders, sheets and anything marked `.no-pull`. */
export const PULL_OWN =
  "input, textarea, select, [contenteditable], [role=dialog], [role=menu], .scrim, .toast, .no-pull";

/** Whether some ancestor of `el` (inclusive) scrolls sideways, so a sideways drag is its own. */
export function scrollsSideways(el: Element | null, stop: Element | null): boolean {
  for (let n = el; n && n !== stop; n = n.parentElement) {
    if (n.scrollWidth <= n.clientWidth + 1) continue;
    const ox = getComputedStyle(n).overflowX;
    if (ox === "auto" || ox === "scroll") return true;
  }
  return false;
}
