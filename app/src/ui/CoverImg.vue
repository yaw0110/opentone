<script setup lang="ts">
/** The only way a cover is drawn: src is the raw `cover` of a song or list. No cover, or one that
 * cannot be loaded, shows the default slot, else an empty tile with the same class. */
import { onBeforeUnmount, ref, watch } from "vue";
import { useCover } from "./cover";

const props = defineProps<{ src?: string | null }>();
const el = ref<HTMLImageElement | null>(null);
// Not loading="lazy": useCover times the load, so it has to know when the load begins.
const near = ref(typeof IntersectionObserver === "undefined");
const { url, show, onLoad, onError } = useCover(() => props.src, near);

let io: IntersectionObserver | undefined;
const stop = () => {
  io?.disconnect();
  io = undefined;
};
watch(
  el,
  (img) => {
    stop();
    if (!img || near.value) return;
    io = new IntersectionObserver(
      (entries) => {
        if (!entries.some((x) => x.isIntersecting)) return;
        near.value = true;
        stop();
      },
      // scrollMargin: the same head start inside a scrolling pane (older webviews ignore it)
      { rootMargin: "200px", scrollMargin: "200px" } as IntersectionObserverInit,
    );
    io.observe(img);
  },
  { flush: "post" },
);
onBeforeUnmount(stop);
</script>

<template>
  <img v-if="show" ref="el" :key="src ?? ''" :src="url || undefined" alt="" decoding="async" referrerpolicy="no-referrer" @load="onLoad" @error="onError" />
  <slot v-else-if="$slots.default" />
  <div v-else aria-hidden="true" />
</template>
