import { nextTick, onBeforeUnmount, watch, type Ref } from "vue";
import { focusReturn } from "../utils/dialogFocus";

const FOCUSABLE = 'button:not([disabled]), [href], input:not([disabled]), select, textarea, [tabindex]:not([tabindex="-1"])';

// The control last pressed with the pointer. Safari / WKWebView leave focus on
// <body> when a button is clicked, so this is what opened the dialog (D-36).
let pressed: HTMLElement | null = null;
if (typeof document !== "undefined") {
  document.addEventListener(
    "pointerdown",
    (e) => {
      pressed = e.target instanceof Element ? e.target.closest<HTMLElement>(FOCUSABLE) : null;
    },
    true,
  );
}

/**
 * A dialog or drawer (F13): Esc closes it, opening moves focus into it, closing
 * puts focus back on the control that opened it. Esc is heard on window in the
 * bubble phase, so a popover inside (useAnchored, capture phase) closes first.
 */
export function useDialogFocus(
  open: () => boolean,
  root: Ref<HTMLElement | null | undefined>,
  close: () => void,
  /** False while something it opened is on top: Esc then reaches that layer instead. */
  canClose: () => boolean = () => true,
) {
  const f = focusReturn({
    active: () =>
      document.activeElement instanceof HTMLElement && document.activeElement !== document.body ? document.activeElement : null,
    pressed: () => (pressed?.isConnected ? pressed : null),
    first: () => root.value?.querySelector<HTMLElement>(FOCUSABLE) ?? root.value ?? null,
  });
  const onKey = (e: KeyboardEvent) => {
    if (e.key !== "Escape" || e.defaultPrevented || !canClose()) return;
    e.preventDefault();
    close();
  };
  watch(open, async (on, was) => {
    if (on === was) return;
    if (on) {
      await nextTick();
      f.opened();
      window.addEventListener("keydown", onKey);
    } else {
      window.removeEventListener("keydown", onKey);
      f.closed();
    }
  });
  onBeforeUnmount(() => window.removeEventListener("keydown", onKey));
}
