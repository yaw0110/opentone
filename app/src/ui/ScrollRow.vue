<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { edgeFades, revealScroll, stepIndex, wheelScroll } from "./scrollRow";

/**
 * One row of capsules that scrolls sideways when it does not fit: two-finger swipe, mouse
 * wheel (vertical turns sideways), drag with the mouse, touch. The ends fade while there is
 * more past them, the selected capsule (`.active`) scrolls into view when `active` changes,
 * and ←/→ (Home/End) move along it — selecting as they go with `select-on-arrow`.
 * The `end` slot sits outside the scrolling part (a「全部」button).
 */
const props = defineProps<{ label: string; active?: unknown; selectOnArrow?: boolean }>();

const track = ref<HTMLElement>();
const fade = ref({ left: false, right: false });
const dragging = ref(false);

function update() {
  const t = track.value;
  if (t) fade.value = edgeFades(t.scrollLeft, t.scrollWidth, t.clientWidth);
}
const reduced = () => window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

function reveal(el?: HTMLElement | null, smooth = true) {
  const t = track.value;
  if (!t) return;
  const item = el ?? t.querySelector<HTMLElement>(".active");
  if (!item) return;
  const x = revealScroll(item.offsetLeft, item.offsetWidth, t.scrollLeft, t.clientWidth);
  if (x !== null) t.scrollTo({ left: x, behavior: smooth && !reduced() ? "smooth" : "auto" });
}

watch(
  () => props.active,
  () => void nextTick(() => reveal()),
  { flush: "post" },
);

function onWheel(e: WheelEvent) {
  const t = track.value;
  if (!t) return;
  const x = wheelScroll(e, t.scrollLeft, t.scrollWidth - t.clientWidth);
  if (x === null) return;
  e.preventDefault();
  t.scrollLeft = x;
}

/* Mouse drag; touch and pen scroll natively. A drag never ends in a click on the capsule under it. */
let drag: { x: number; left: number; id: number; moved: boolean } | null = null;
let swallow = false;
function onDown(e: PointerEvent) {
  if (e.pointerType !== "mouse" || e.button !== 0 || !track.value) return;
  drag = { x: e.clientX, left: track.value.scrollLeft, id: e.pointerId, moved: false };
}
function onMove(e: PointerEvent) {
  const t = track.value;
  if (!drag || !t || e.pointerId !== drag.id) return;
  const dx = e.clientX - drag.x;
  if (!drag.moved) {
    if (Math.abs(dx) < 5) return;
    drag.moved = true;
    dragging.value = true;
    t.setPointerCapture?.(drag.id);
  }
  t.scrollLeft = drag.left - dx;
}
function onUp() {
  if (drag?.moved) {
    swallow = true;
    setTimeout(() => (swallow = false));
  }
  drag = null;
  dragging.value = false;
}
function onClickCapture(e: MouseEvent) {
  if (!swallow) return;
  swallow = false;
  e.preventDefault();
  e.stopPropagation();
}

function onKey(e: KeyboardEvent) {
  const t = track.value;
  if (!t) return;
  const items = [...t.querySelectorAll<HTMLElement>("button:not(:disabled)")];
  const cur = items.indexOf(document.activeElement as HTMLElement);
  if (cur < 0) return;
  const i = stepIndex(e.key, cur, items.length);
  if (i === null) return;
  e.preventDefault();
  if (i === cur) return;
  items[i].focus({ preventScroll: true });
  reveal(items[i]);
  if (props.selectOnArrow) items[i].click();
}

let ro: ResizeObserver | null = null;
let mo: MutationObserver | null = null;
onMounted(() => {
  const t = track.value;
  if (!t) return;
  update();
  reveal(null, false);
  if (typeof ResizeObserver !== "undefined") {
    ro = new ResizeObserver(update);
    ro.observe(t);
  }
  mo = new MutationObserver(() => {
    update();
    reveal(null, false);
  });
  mo.observe(t, { childList: true });
});
onBeforeUnmount(() => {
  ro?.disconnect();
  mo?.disconnect();
});
defineExpose({ reveal });
</script>

<template>
  <div class="srow">
    <div
      ref="track"
      class="track"
      :class="{ fl: fade.left, fr: fade.right, dragging }"
      role="group"
      :aria-label="label"
      @wheel="onWheel"
      @scroll.passive="update"
      @pointerdown="onDown"
      @pointermove="onMove"
      @pointerup="onUp"
      @pointercancel="onUp"
      @click.capture="onClickCapture"
      @keydown="onKey"
    >
      <slot />
    </div>
    <slot name="end" />
  </div>
</template>

<style scoped>
.srow {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.track {
  position: relative;
  display: flex;
  flex: 1;
  gap: 6px;
  min-width: 0;
  padding: 2px;
  overflow-x: auto;
  overscroll-behavior-x: contain;
  scrollbar-width: none;
}
.track::-webkit-scrollbar {
  display: none;
}
.track.fl {
  mask-image: linear-gradient(to right, transparent, #000 32px);
}
.track.fr {
  mask-image: linear-gradient(to left, transparent, #000 32px);
}
.track.fl.fr {
  mask-image: linear-gradient(to right, transparent, #000 32px, #000 calc(100% - 32px), transparent);
}
.track.dragging {
  cursor: grabbing;
  user-select: none;
}
.track > :slotted(*) {
  flex: none;
}
/* One capsule style for every such row: quiet grey, the selected one a step brighter. */
.srow :slotted(.chip) {
  border-color: transparent;
  background: var(--hover);
  color: var(--text-2);
}
.srow :slotted(.chip:hover) {
  background: var(--select);
  color: var(--text);
}
.srow :slotted(.chip.active) {
  background: var(--select);
  color: var(--text);
  font-weight: 500;
}
</style>
