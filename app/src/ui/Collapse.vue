<script setup lang="ts">
/**
 * A fold whose state is the DOM: closed means the slot is not rendered at all. Height animates on
 * open and close when motion is on (`--enter`), and settles by a fallback timer when `transitionend`
 * never comes; with reduced motion it opens and closes at once. See `collapse.ts`.
 */
import { nextTick, onBeforeUnmount, ref, watch } from "vue";
import { createCollapse, cssMs, rendered, type CollapsePhase } from "./collapse";

const props = defineProps<{ open: boolean }>();
const emit = defineEmits<{ settled: [open: boolean] }>();
const el = ref<HTMLElement | null>(null);
const phase = ref<CollapsePhase>(props.open ? "open" : "closed");

function duration(): number {
  if (typeof window === "undefined" || typeof getComputedStyle !== "function") return 0;
  if (window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return 0;
  return cssMs(getComputedStyle(document.documentElement).getPropertyValue("--enter"));
}

function clear(e: HTMLElement) {
  e.style.removeProperty("height");
  e.style.removeProperty("overflow");
  e.style.removeProperty("transition");
}

/** Run the height animation for a phase that has just been rendered. */
function paint(p: CollapsePhase) {
  const e = el.value;
  if (p === "open" || p === "closed") {
    if (e) clear(e);
    emit("settled", p === "open");
    return;
  }
  if (!e) return;
  const ms = duration();
  // Start from what is on screen now: 0 for a fresh open, the current height when reversing.
  const from = p === "opening" && !e.style.height ? 0 : e.getBoundingClientRect().height;
  e.style.transition = "none";
  e.style.overflow = "hidden";
  e.style.height = `${from}px`;
  void e.offsetHeight; // commit the start height before the transition
  e.style.transition = `height ${ms}ms var(--ease-out)`;
  e.style.height = p === "opening" ? `${e.scrollHeight}px` : "0px";
}

const ctl = createCollapse(props.open, {
  duration,
  onPhase: (p) => {
    phase.value = p;
    void nextTick(() => paint(p));
  },
});
watch(
  () => props.open,
  (v) => ctl.set(v),
);
function onEnd(e: TransitionEvent) {
  if (e.target === el.value && e.propertyName === "height") ctl.end();
}
onBeforeUnmount(() => ctl.dispose());
</script>

<template>
  <div v-if="rendered(phase)" ref="el" class="ot-collapse" :data-phase="phase" @transitionend="onEnd">
    <slot />
  </div>
</template>
