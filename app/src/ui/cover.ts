import { onScopeDispose, ref, watch, type Ref } from "vue";
import { coverProxyUrl, coverSrc } from "../api";

/** A direct load that takes longer than this is also tried through the sidecar. */
export const SLOW_MS = 2500;
/** Covers loading through the sidecar at once: the webview opens 6 connections to it at most, and
 * the audio stream, the two event streams and every API call share them. */
export const MAX_PROXIED = 2;

/** Hosts whose images hung in this run: their covers go through the sidecar (retries, disk cache) first. */
const slowHosts = new Set<string>();
const waiting: (() => void)[] = [];
let running = 0;

/** Runs start when a slot is free. The returned function gives the slot (or the place in line) back. */
function takeSlot(start: () => void): () => void {
  let state: "waiting" | "running" | "over" = "waiting";
  const run = () => {
    state = "running";
    running++;
    start();
  };
  if (running < MAX_PROXIED) run();
  else waiting.push(run);
  return () => {
    if (state === "waiting") waiting.splice(waiting.indexOf(run), 1);
    else if (state === "running") {
      running--;
      waiting.shift()?.();
    }
    state = "over";
  };
}

function hostOf(u: string): string {
  try {
    return new URL(u).host;
  } catch {
    return "";
  }
}

/**
 * Loads one cover: straight from its host, and through the sidecar's cover proxy when that fails or
 * hangs. A new src starts over, so one broken cover never hides the next song's.
 */
export function useCover(src: () => string | null | undefined, near: Ref<boolean>) {
  const url = ref("");
  const show = ref(false);
  let onLoad = () => {};
  let onError = () => {};
  let timer: ReturnType<typeof setTimeout> | undefined;
  let release = () => {};

  function settle() {
    clearTimeout(timer);
    release();
    release = () => {};
  }
  function fail() {
    settle();
    show.value = false;
  }

  function direct(raw: string) {
    url.value = raw;
    onError = () => {
      clearTimeout(timer);
      proxied(raw, true);
    };
    timer = setTimeout(() => {
      slowHosts.add(hostOf(raw));
      proxied(raw, false);
    }, SLOW_MS);
  }

  /** directFailed: the direct address is known to be bad, so there is nothing left after this. */
  function proxied(raw: string, directFailed: boolean) {
    onError = () => (directFailed = true); // the direct load, still running while this one waits for a slot
    release = takeSlot(() => {
      url.value = coverProxyUrl(raw);
      onError = () => {
        slowHosts.delete(hostOf(raw));
        if (directFailed) return fail();
        settle(); // the sidecar cannot reach the host (e.g. only the system proxy can): give the webview all the time it needs
        url.value = raw;
        onError = fail;
      };
    });
  }

  watch(
    [() => coverSrc(src()), near],
    ([resolved]) => {
      settle();
      url.value = "";
      show.value = !!resolved;
      if (!resolved || !near.value) return;
      const raw = src() ?? "";
      onLoad = settle;
      if (/^http:/i.test(raw)) proxied(raw, true); // the webview may not load http images itself
      else if (!/^https:/i.test(raw)) {
        url.value = resolved;
        onError = fail;
      } else if (slowHosts.has(hostOf(raw))) proxied(raw, false);
      else direct(raw);
    },
    { immediate: true },
  );
  onScopeDispose(settle);

  return { url, show, onLoad: () => onLoad(), onError: () => onError() };
}
