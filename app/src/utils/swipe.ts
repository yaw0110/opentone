/** Swipe-to-dismiss for a toast: how far, how fast, and when a gesture counts as sideways. */
export const SWIPE = {
  /** Past this many px it goes. */
  distance: 80,
  /** Or a flick at least this fast (px/ms) in the direction it was pulled. */
  speed: 0.5,
  /** Movement before the gesture picks an axis; a vertical one is never a swipe. */
  lock: 8,
  /** A trackpad swipe has no "finger up"; this long without wheel events ends it. */
  idleMs: 240,
} as const;

/** Follows one gesture (pointer drag, touch drag or trackpad wheel) on one toast. */
export class SwipeTracker {
  offset = 0;
  private axis: "x" | "y" | null = null;
  private sx = 0;
  private sy = 0;
  private samples: { t: number; x: number }[] = [];

  get active() {
    return this.axis === "x";
  }
  /** Fades as it moves away; never fully invisible while still held. */
  get opacity() {
    return Math.max(0.2, 1 - Math.abs(this.offset) / (SWIPE.distance * 2));
  }

  reset() {
    this.offset = 0;
    this.axis = null;
    this.sx = this.sy = 0;
    this.samples = [];
  }

  /** Add a movement (px). True while the gesture is sideways (the caller then stops the page from scrolling). */
  move(dx: number, dy: number, t: number): boolean {
    if (this.axis === null) {
      this.sx += dx;
      this.sy += dy;
      if (Math.max(Math.abs(this.sx), Math.abs(this.sy)) < SWIPE.lock) return false;
      this.axis = Math.abs(this.sx) > Math.abs(this.sy) ? "x" : "y";
      if (this.axis !== "x") return false;
      this.offset = this.sx;
    } else if (this.axis === "x") this.offset += dx;
    else return false;
    this.samples.push({ t, x: this.offset });
    this.samples = this.samples.filter((s) => t - s.t <= 100);
    return true;
  }

  /** Far enough to go without waiting for the release (a trackpad swipe has none). */
  get passed() {
    return this.active && Math.abs(this.offset) >= SWIPE.distance;
  }

  /** Finger up: "dismiss", spring "back", or null for a gesture that never went sideways. */
  release(t: number): "dismiss" | "back" | null {
    if (!this.active) {
      this.reset();
      return null;
    }
    const first = this.samples.find((s) => t - s.t <= 100) ?? this.samples[0];
    const dt = first ? Math.max(1, t - first.t) : 1;
    const v = first ? (this.offset - first.x) / dt : 0;
    const flick = Math.abs(v) >= SWIPE.speed && Math.abs(this.offset) > 16 && Math.sign(v) === Math.sign(this.offset);
    return this.passed || flick ? "dismiss" : "back";
  }
}

/**
 * Which toast a pointer press belongs to (F10). Moves count only for the
 * pressed toast and pointer; the press ends on that pointer's up or cancel
 * wherever it lands (the caller listens on window), so a release outside the
 * toast never leaves a stale press that the next toast's moves would continue.
 */
export class PressGuard {
  private cur: { id: number; pid: number } | null = null;

  get active() {
    return this.cur !== null;
  }
  start(id: number, pid: number) {
    this.cur = { id, pid };
  }
  /** This event is part of the press in progress: same toast, same pointer. */
  owns(id: number, pid: number) {
    return !!this.cur && this.cur.id === id && this.cur.pid === pid;
  }
  /** That pointer went up (or was cancelled): the toast it pressed, or null when it is not ours. */
  end(pid: number): number | null {
    if (!this.cur || this.cur.pid !== pid) return null;
    const id = this.cur.id;
    this.cur = null;
    return id;
  }
}
