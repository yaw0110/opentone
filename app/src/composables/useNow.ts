import { onBeforeUnmount, ref, watch, type Ref } from "vue";

/** A clock that ticks (every 100 ms) only while `active` is true. For live durations. */
export function useNow(active: () => boolean): Ref<number> {
  const now = ref(Date.now());
  let timer: ReturnType<typeof setInterval> | undefined;
  function stop() {
    clearInterval(timer);
    timer = undefined;
  }
  watch(
    active,
    (on) => {
      stop();
      if (on) {
        now.value = Date.now();
        timer = setInterval(() => (now.value = Date.now()), 100);
      }
    },
    { immediate: true },
  );
  onBeforeUnmount(stop);
  return now;
}
