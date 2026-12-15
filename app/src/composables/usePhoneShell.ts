import { onBeforeUnmount, onMounted, ref } from "vue";
import { onSystemBack } from "../platform";
import { usePlayerStore } from "../stores/player";
import { useUiStore } from "../stores/ui";
import { useWorkspaceStore } from "../stores/workspace";
import { DrawerPull, PULL_OWN, scrollsSideways } from "../utils/drawerPull";

/** The single phone breakpoint (base.css). */
export const PHONE_QUERY = "(max-width: 640px)";

/** Something lies over the page that Escape closes: a sheet, a menu, the queue, the player, the music panel. */
export function overlayOpen(): boolean {
  if (typeof document === "undefined") return false;
  if (document.querySelector('.scrim, [role="dialog"], [role="menu"]')) return true;
  const ws = useWorkspaceStore();
  return ws.narrow && ws.drawer;
}

/**
 * Phone shell behaviour, after Fastctx: the drawer follows a sideways drag that starts anywhere on
 * the page, and the system back closes what is on top (drawer, then any overlay via Escape) before
 * the WebView goes back a page. Returns whether the window is phone-sized.
 */
export function usePhoneShell() {
  const ui = useUiStore();
  const player = usePlayerStore();
  const phone = ref(false);
  let mq: MediaQueryList | null = null;
  let pull: DrawerPull | null = null;
  let id: number | null = null;

  const onMq = () => {
    phone.value = !!mq?.matches;
    if (!phone.value) ui.closeDrawer();
  };

  function width(): number {
    const el = document.querySelector(".phone-drawer");
    return el instanceof HTMLElement && el.offsetWidth > 0 ? el.offsetWidth : Math.min(window.innerWidth * 0.88, 344);
  }

  /** Drops the gesture and puts the drawer back where it was before it (a second finger, a cancel). */
  function reset() {
    if (pull) document.removeEventListener("touchmove", onMove);
    pull = null;
    ui.drawerPull = null;
  }

  function onStart(e: TouchEvent) {
    reset();
    if (!phone.value || e.touches.length !== 1) return;
    const t = e.touches[0];
    const target = e.target instanceof Element ? e.target : null;
    if (!ui.drawerOpen) {
      // Closed: the page's own controls, overlays and sideways scrollers keep their gestures.
      if (overlayOpen() || player.lyricsOpen) return;
      if (target?.closest(PULL_OWN) || scrollsSideways(target, document.body)) return;
    } else if (!target?.closest(".phone-drawer, .pd-scrim")) return;
    pull = new DrawerPull(width(), ui.drawerOpen, t.clientX, t.clientY, e.timeStamp);
    id = t.identifier;
    // Only a candidate pull listens to moves, and only it may hold the page's scroll back.
    document.addEventListener("touchmove", onMove, { passive: false });
  }

  function onMove(e: TouchEvent) {
    if (!pull) return;
    if (e.touches.length !== 1) return reset();
    const t = [...e.changedTouches].find((x) => x.identifier === id);
    if (!t) return;
    if (pull.move(t.clientX, t.clientY, e.timeStamp)) {
      if (e.cancelable) e.preventDefault();
      ui.drawerPull = pull.share;
    } else if (pull.state === "refused") reset();
  }

  function onEnd(e: TouchEvent) {
    if (!pull) return reset();
    const open = pull.release(e.timeStamp);
    reset();
    if (open) ui.openDrawer();
    else ui.closeDrawer();
  }

  function back(): boolean {
    if (ui.drawerOpen) {
      ui.closeDrawer();
      return true;
    }
    if (overlayOpen() || player.lyricsOpen) {
      // A text field keeps Escape for itself (the agent composer stops a running turn on it), so the
      // keyboard goes down and Escape is sent from the page instead.
      let target: HTMLElement = document.body;
      const active = document.activeElement;
      if (active instanceof HTMLElement && active.matches("input, textarea, [contenteditable]")) active.blur();
      else if (active instanceof HTMLElement) target = active;
      target.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
      return true;
    }
    return false;
  }

  onMounted(() => {
    mq = window.matchMedia(PHONE_QUERY);
    mq.addEventListener("change", onMq);
    onMq();
    document.addEventListener("touchstart", onStart, { passive: true });
    document.addEventListener("touchend", onEnd);
    document.addEventListener("touchcancel", onEnd);
    onSystemBack(back);
  });
  onBeforeUnmount(() => {
    mq?.removeEventListener("change", onMq);
    document.removeEventListener("touchstart", onStart);
    reset();
    document.removeEventListener("touchend", onEnd);
    document.removeEventListener("touchcancel", onEnd);
  });

  return { phone, back };
}
