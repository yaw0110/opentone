<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { useUiStore } from "../stores/ui";
import { clearToasts, dismissToast, pauseToast, resumeToast, TOAST_FOLD, toasts, type ToastAction } from "../stores/toast";
import Icon from "../ui/Icon.vue";
import { PressGuard, SWIPE, SwipeTracker } from "../utils/swipe";

const ui = useUiStore();
const router = useRouter();

/** A toast that links to a page also leaves Agent mode, or the page would open out of sight. */
function runAction(a: ToastAction) {
  if ("to" in a) {
    ui.setMode("app");
    a.onNavigate?.();
    void router.push(a.to);
  } else a.run();
}
const icon = {
  success: "check",
  error: "alert",
  warn: "alert",
  info: "check",
} as const;

/* More than TOAST_FOLD: the older ones fold into "还有 N 条" until opened. */
const expanded = ref(false);
watch(
  () => toasts.value.length,
  (n) => {
    if (n <= TOAST_FOLD) expanded.value = false;
  },
);
const folded = computed(() => (expanded.value ? 0 : Math.max(0, toasts.value.length - TOAST_FOLD)));
const shown = computed(() => toasts.value.slice(folded.value));

/*
 * Swipe to dismiss: a two-finger sideways swipe on a trackpad (wheel deltaX), a touch drag or
 * a mouse drag. The toast follows and fades; past SWIPE.distance (or a quick flick) it goes,
 * otherwise it springs back. Vertical scrolling never counts. Going this way only closes the
 * toast; it never runs its actions (an「撤销」toast swiped away does not undo).
 */
type Fx = { x: number; o: number; anim: boolean };
const fx = reactive(new Map<number, Fx>());
/** Swiped away: already out of sight, so it leaves without the slow fade and the others close up at once. */
const gone = reactive(new Set<number>());
const tracker = new SwipeTracker();
let current = 0;
let idle: ReturnType<typeof setTimeout> | undefined;
const SETTLE_MS = 220;

function styleOf(id: number) {
  const f = fx.get(id);
  if (!f) return undefined;
  return {
    transform: `translateX(${f.x}px)`,
    opacity: String(f.o),
    transition: f.anim ? `transform ${SETTLE_MS}ms var(--ease), opacity ${SETTLE_MS}ms var(--ease)` : "none",
  };
}
function follow(id: number) {
  fx.set(id, { x: tracker.offset, o: tracker.opacity, anim: false });
}
function fling(id: number, el: HTMLElement | null) {
  gone.add(id);
  const dir = Math.sign(tracker.offset) || 1;
  fx.set(id, { x: dir * ((el?.offsetWidth ?? 360) + 40), o: 0, anim: true });
  tracker.reset();
  current = 0;
  setTimeout(() => {
    dismissToast(id);
    // Kept a moment longer, so the leaving box still carries `swiped` when the group removes it.
    setTimeout(() => {
      fx.delete(id);
      gone.delete(id);
    }, 1000);
  }, SETTLE_MS);
}
function settle(id: number) {
  tracker.reset();
  current = 0;
  if (!fx.has(id)) return;
  fx.set(id, { x: 0, o: 1, anim: true });
  setTimeout(() => {
    if (fx.get(id)?.x === 0) fx.delete(id);
  }, SETTLE_MS);
}
function take(id: number) {
  if (current !== id) {
    tracker.reset();
    current = id;
  }
}

/* After a trackpad swipe sends one toast away, its momentum keeps coming; ignore it until the wheel goes quiet, or the toast that slides up under the pointer goes too. */
let coasting = false;
function onWheel(id: number, e: WheelEvent) {
  if (coasting || gone.has(id)) {
    e.preventDefault();
    clearTimeout(idle);
    idle = setTimeout(() => (coasting = false), SWIPE.idleMs);
    return;
  }
  take(id);
  // Content follows the fingers: a swipe to the left reports deltaX > 0.
  const sideways = tracker.move(-e.deltaX, -e.deltaY, e.timeStamp);
  clearTimeout(idle);
  idle = setTimeout(() => settle(id), SWIPE.idleMs);
  if (!sideways) return;
  e.preventDefault();
  follow(id);
  if (tracker.passed) {
    fling(id, e.currentTarget as HTMLElement);
    coasting = true;
    clearTimeout(idle);
    idle = setTimeout(() => (coasting = false), SWIPE.idleMs);
  }
}

let press: {
  id: number;
  pid: number;
  x: number;
  y: number;
  el: HTMLElement;
  captured: boolean;
} | null = null;
/** Which toast and pointer the press belongs to; its end is heard on window (F10). */
const guard = new PressGuard();
function listenUp(on: boolean) {
  if (on) {
    window.addEventListener("pointerup", onUp, true);
    window.addEventListener("pointercancel", onUp, true);
  } else {
    window.removeEventListener("pointerup", onUp, true);
    window.removeEventListener("pointercancel", onUp, true);
  }
}
function onDown(id: number, e: PointerEvent) {
  if (e.button !== 0 || gone.has(id) || (e.target as Element).closest("button, a, input")) return;
  if (press && press.id !== id) settle(press.id);
  take(id);
  tracker.reset();
  press = {
    id,
    pid: e.pointerId,
    x: e.clientX,
    y: e.clientY,
    el: e.currentTarget as HTMLElement,
    captured: false,
  };
  guard.start(id, e.pointerId);
  listenUp(true);
  pauseToast(id);
}
function onMove(id: number, e: PointerEvent) {
  const p = press;
  if (!p || !guard.owns(id, e.pointerId)) return;
  const sideways = tracker.move(e.clientX - p.x, e.clientY - p.y, e.timeStamp);
  p.x = e.clientX;
  p.y = e.clientY;
  if (!sideways) return;
  if (!p.captured) {
    p.captured = true;
    p.el.setPointerCapture?.(p.pid);
    window.getSelection()?.removeAllRanges();
  }
  follow(p.id);
}
function onUp(e: PointerEvent) {
  const p = press;
  if (!p || guard.end(e.pointerId) === null) return;
  press = null;
  listenUp(false);
  const r = tracker.release(e.timeStamp);
  if (r === "dismiss") fling(p.id, p.el);
  else {
    settle(p.id);
    // Touch has no hover to end the pause; a mouse still over it keeps it paused until it leaves.
    if (e.pointerType !== "mouse") resumeToast(p.id);
  }
}
onBeforeUnmount(() => listenUp(false));
function onFocusOut(id: number, e: FocusEvent) {
  if (!(e.currentTarget as HTMLElement).contains(e.relatedTarget as Node | null)) resumeToast(id);
}
</script>

<template>
  <div class="toasts" :class="{ many: toasts.length >= 2 }">
    <div v-if="toasts.length >= 2" class="toast-head">
      <button v-if="folded || expanded" type="button" class="tpill" :aria-expanded="expanded" @click="expanded = !expanded">
        <Icon :name="expanded ? 'up' : 'down'" :size="12" />{{ expanded ? "收起" : `还有 ${folded} 条` }}
      </button>
      <span class="grow" />
      <button type="button" class="tpill" @click="clearToasts()">全部清除</button>
    </div>
    <TransitionGroup name="toast" tag="div" class="toast-list" :class="{ scroll: expanded }" aria-live="polite">
      <!-- The group animates the outer box (it resets inline transforms on it); the swipe moves the inner one. -->
      <div v-for="t in shown" :key="t.id" class="toast-item" :class="{ swiped: gone.has(t.id) }">
        <div
          class="toast"
          :class="[t.kind, { held: fx.has(t.id) }]"
          role="status"
          :style="styleOf(t.id)"
          @mouseenter="pauseToast(t.id)"
          @mouseleave="resumeToast(t.id)"
          @focusin="pauseToast(t.id)"
          @focusout="onFocusOut(t.id, $event)"
          @wheel="onWheel(t.id, $event)"
          @pointerdown="onDown(t.id, $event)"
          @pointermove="onMove(t.id, $event)"
        >
          <Icon :name="icon[t.kind ?? 'info']" :size="16" class="toast-icon" />
          <div class="toast-body">
            <span>{{ t.message }}</span>
            <div v-if="t.actions?.length" class="toast-actions">
              <button
                v-for="(a, i) in t.actions"
                :key="i"
                type="button"
                class="link"
                @click="
                  runAction(a);
                  dismissToast(t.id);
                "
              >
                {{ a.label }}
              </button>
            </div>
          </div>
          <button type="button" class="icon-btn" aria-label="关闭" @click="dismissToast(t.id)">
            <Icon name="x" :size="14" />
          </button>
        </div>
      </div>
    </TransitionGroup>
  </div>
</template>

<style scoped>
.toasts {
  position: fixed;
  /* Above dialogs' scrim, below an open menu: a toast in the corner must not take the press that
     closes one (the menu and its items sit at 50). */
  z-index: 45;
  right: calc(16px + var(--safe-right));
  bottom: calc(var(--player-zone) + var(--tab-h) + 16px);
  display: flex;
  flex-direction: column;
  gap: 6px;
  width: min(360px, calc(100vw - 32px - var(--safe-left) - var(--safe-right)));
  pointer-events: none;
}
.toasts > * {
  pointer-events: auto;
}
.toast-head {
  display: flex;
  align-items: center;
  gap: 6px;
  animation: fade var(--slow) var(--ease);
}
.grow {
  flex: 1;
}
.tpill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 24px;
  padding: 0 10px;
  border: 0;
  border-radius: var(--r-full);
  background: var(--raised);
  box-shadow: var(--shadow);
  color: var(--text-2);
  font-size: var(--fs-xs);
  cursor: pointer;
  transition: color var(--fast) var(--ease);
}
.tpill:hover {
  color: var(--text);
}
.toast-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.toast-list.scroll {
  max-height: 60vh;
  margin: -12px;
  padding: 12px;
  overflow-y: auto;
  overscroll-behavior: contain;
}
.toast {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 11px 8px 11px 14px;
  border-radius: calc(var(--r-m) + 2px);
  background: var(--raised);
  box-shadow: var(--shadow);
  /* Vertical touch scrolls the page; sideways is ours to swipe. */
  touch-action: pan-y;
}
.toast.held {
  user-select: none;
}
.toast-icon {
  flex: none;
  margin-top: 2px;
  color: var(--text-2);
}
.toast.success .toast-icon {
  color: var(--ok);
}
.toast.warn .toast-icon {
  color: var(--warn);
}
.toast.error .toast-icon {
  color: var(--danger);
}
.toast-body {
  flex: 1;
  min-width: 0;
  user-select: text;
}
.toast.held .toast-body {
  user-select: none;
}
.toast-actions {
  display: flex;
  gap: 12px;
  margin-top: 4px;
}
.toast .icon-btn {
  width: 22px;
  height: 22px;
}
.toast-enter-active {
  transition:
    opacity var(--slow) var(--ease),
    transform var(--slow) var(--ease);
}
/* Going by itself: a slow fade (--toast-fade; 0 with reduced motion). */
.toast-leave-active {
  transition: opacity var(--toast-fade) var(--ease);
}
.toast-item.swiped.toast-leave-active {
  transition: none;
}
.toast-move {
  transition: transform var(--slow) var(--ease);
}
.toast-enter-from {
  opacity: 0;
  transform: translateX(16px);
}
.toast-leave-to {
  opacity: 0;
}
@media (max-width: 640px) {
  .toast .icon-btn {
    width: 44px;
    height: 44px;
  }
  .tpill {
    height: 32px;
  }
}
</style>
