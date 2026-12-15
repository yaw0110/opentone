/** Focus and keys for dialogs, drawers and the panel divider (F13). Pure, so it can be tested without a DOM. */

export type Focusable = { focus(opts?: { preventScroll?: boolean }): void; isConnected?: boolean };

/**
 * Opening moves focus into the dialog (its first control); closing puts it back
 * on whatever had it before (the button that opened it), if that is still there.
 * `pressed` is the control last pressed with the pointer: Safari / WKWebView do
 * not focus a button on click, so when nothing has focus it is the way back (D-36).
 */
export function focusReturn(env: { active(): Focusable | null; first(): Focusable | null; pressed?(): Focusable | null }) {
  let back: Focusable | null = null;
  return {
    opened() {
      back = env.active() ?? env.pressed?.() ?? null;
      env.first()?.focus();
    },
    closed() {
      const b = back;
      back = null;
      if (b && b.isConnected !== false) b.focus({ preventScroll: true });
    },
  };
}

export const RESIZE_STEP = 16;

/**
 * Arrow keys on the divider between the conversation and the workspace. The
 * workspace is on the right, so ← makes it wider. Shift moves four steps.
 * 0 for any other key.
 */
export function resizeDelta(key: string, shift = false): number {
  const step = shift ? RESIZE_STEP * 4 : RESIZE_STEP;
  if (key === "ArrowLeft") return step;
  if (key === "ArrowRight") return -step;
  return 0;
}

/**
 * Where focus goes after a row leaves a list (deleted): the row after it, else
 * the one before, else nothing (the caller then focuses the list itself).
 */
export function neighbourAfterRemoval(ids: string[], removed: string): string {
  const i = ids.indexOf(removed);
  if (i < 0) return "";
  return ids[i + 1] ?? ids[i - 1] ?? "";
}
