/** Whether a click on a song row starts playback.
 * `narrow` is the phone layout `(max-width: 640px)`: the same width that hides the
 * row actions and shows the ⋯ menu. A coarse pointer on a wider window still uses
 * the desktop row (click focuses, double-click plays).
 * A click on a button or link is left to that control.
 */
export function rowClickPlays(narrow: boolean, target: EventTarget | null): boolean {
  const el = target as { closest?: (sel: string) => unknown } | null;
  if (typeof el?.closest === "function" && el.closest("button, a")) return false;
  return narrow;
}
