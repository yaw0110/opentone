import { nextTick, onBeforeUnmount, ref, watch, type Ref } from "vue";
import { intersect, placePopover, viewportBox, type Box, type Placement } from "../ui/anchor";

/**
 * The room a popover has: the window, narrowed to the panel marked `data-menu-bounds` that
 * the anchor sits in (the Agent workspace), so a menu never spills over the conversation.
 */
export function boundsFor(anchor: Element): Box {
  const panel = anchor.closest("[data-menu-bounds]")?.getBoundingClientRect();
  return intersect(viewportBox(), panel && { left: panel.left + 4, top: panel.top + 4, right: panel.right - 4, bottom: panel.bottom - 4 });
}

/** The anchor was removed or collapsed: there is nothing left to pin to (F11). */
export function anchorGone(a: { isConnected: boolean; getBoundingClientRect(): { width: number; height: number } }): boolean {
  if (!a.isConnected) return true;
  const r = a.getBoundingClientRect();
  return r.width === 0 && r.height === 0;
}

/** The open anchored popovers, oldest first: only the top one takes a stray Esc (F11). */
const layers: object[] = [];
export function pushLayer(token: object) {
  layers.push(token);
}
export function dropLayer(token: object) {
  const i = layers.indexOf(token);
  if (i >= 0) layers.splice(i, 1);
}
export function isTopLayer(token: object) {
  return layers.length > 0 && layers[layers.length - 1] === token;
}
/** Esc closes this popover when it was pressed inside it, or when it is the top one. */
export function takesEscape(token: object, inBox: boolean): boolean {
  return inBox || isTopLayer(token);
}

/**
 * A popover pinned to the element that opened it. The popover is teleported to <body> and
 * `position: fixed`, so its coordinates are the anchor's viewport rect, whatever transforms,
 * scrolling or containers the anchor lives in. It closes, rather than drift, when anything
 * the anchor is in scrolls, when the window resizes, or when the bounding panel changes size
 * (the workspace dragged wider), and when the anchor itself is removed or collapses (its row
 * re-rendered away); also on a press outside it and on Esc. Pressing the anchor
 * again is left to the anchor's own click handler (it toggles).
 */
export function useAnchored(anchor: Ref<HTMLElement | null | undefined>, box: Ref<HTMLElement | null | undefined>, close: () => void) {
  // Until placed: laid out but invisible (opacity, not visibility, so its input can take focus at once).
  const HIDDEN = { left: "0px", top: "0px", opacity: "0", pointerEvents: "none" };
  const style = ref<Record<string, string>>(HIDDEN);
  const placement = ref<Placement | null>(null);

  const layer = {};

  async function place() {
    const a = anchor.value;
    if (!a) return;
    await nextTick();
    const b = box.value;
    if (!b || anchor.value !== a) return;
    // Placing against a detached anchor would pin the box to the top-left corner.
    if (anchorGone(a)) {
      close();
      return;
    }
    b.style.maxHeight = "";
    // offset sizes: the opening animation scales the box, which getBoundingClientRect would include.
    const size = { width: b.offsetWidth, height: b.offsetHeight };
    const p = placePopover(a.getBoundingClientRect(), size, boundsFor(a));
    placement.value = p;
    const h = p.maxHeight ?? size.height;
    // Opened upwards it is pinned by its bottom edge, so content that shrinks (a filter) stays by the button.
    style.value = {
      left: `${p.left}px`,
      ...(p.side === "top" ? { top: "auto", bottom: `${window.innerHeight - (p.top + h)}px` } : { top: `${p.top}px`, bottom: "auto" }),
      ...(p.maxHeight !== undefined ? { maxHeight: `${p.maxHeight}px` } : {}),
      transformOrigin: `${p.align === "end" ? "right" : "left"} ${p.side === "top" ? "bottom" : "top"}`,
    };
  }

  const onDown = (e: PointerEvent) => {
    const t = e.target as Node | null;
    if (t && (box.value?.contains(t) || anchor.value?.contains(t))) return;
    // A press that opens another popover is that one's opening, not a press outside this one: both
    // would open on the same press and this one's rule would close the other at once.
    if (t instanceof Element && t.closest("[aria-haspopup]")) return;
    close();
  };
  const onKey = (e: KeyboardEvent) => {
    if (e.key !== "Escape") return;
    const t = e.target as Node | null;
    // Another popover above this one, or a dialog of its own, gets this Esc.
    if (!takesEscape(layer, !!(t && box.value?.contains(t)))) return;
    e.stopPropagation();
    const a = anchor.value;
    close();
    a?.focus({ preventScroll: true });
  };
  // Only a scroll that moves the anchor matters (a lyrics view scrolling elsewhere must not close it).
  const onScroll = (e: Event) => {
    const t = e.target as Node | null;
    const a = anchor.value;
    if (!t || !a || box.value?.contains(t)) return;
    if (anchorGone(a) || t === document || t.contains(a)) close();
  };
  const onResize = () => close();
  let ro: ResizeObserver | null = null;

  function attach(a: HTMLElement) {
    pushLayer(layer);
    document.addEventListener("pointerdown", onDown, true);
    document.addEventListener("keydown", onKey, true);
    window.addEventListener("scroll", onScroll, true);
    window.addEventListener("resize", onResize);
    const panel = a.closest("[data-menu-bounds]");
    if (panel && typeof ResizeObserver !== "undefined") {
      // Width only: the panel grows taller as content loads, which is no reason to close.
      let first: number | null = null;
      ro = new ResizeObserver(([entry]) => {
        const w = Math.round(entry!.contentRect.width);
        if (first === null) first = w;
        else if (w !== first) close();
      });
      ro.observe(panel);
    }
  }
  function detach() {
    dropLayer(layer);
    document.removeEventListener("pointerdown", onDown, true);
    document.removeEventListener("keydown", onKey, true);
    window.removeEventListener("scroll", onScroll, true);
    window.removeEventListener("resize", onResize);
    ro?.disconnect();
    ro = null;
  }

  watch(anchor, (a, old) => {
    if (old) detach();
    if (a) {
      style.value = HIDDEN;
      attach(a);
      void place();
    } else placement.value = null;
  });
  onBeforeUnmount(detach);

  return { style, placement, place };
}
