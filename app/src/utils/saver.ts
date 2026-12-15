/**
 * Debounced, ordered saves to the sidecar: bursts of changes become one request, requests never
 * overlap (so an older write can't land after a newer one), and the value is read at send time.
 */
export function debouncedSaver(save: () => Promise<void>, ms = 400) {
  let timer: ReturnType<typeof setTimeout> | undefined;
  let dirty = false;
  let chain: Promise<void> = Promise.resolve();

  function flush(): Promise<void> {
    clearTimeout(timer);
    timer = undefined;
    if (!dirty) return chain;
    dirty = false;
    chain = chain.then(save).catch(() => {
      // Sidecar unreachable: the next change will try again with the full current state.
      dirty = true;
    });
    return chain;
  }

  function schedule() {
    dirty = true;
    clearTimeout(timer);
    timer = setTimeout(() => void flush(), ms);
  }

  return { schedule, flush };
}

/** Run `fn` until it succeeds, waiting `delayMs` between attempts (the sidecar may still be starting). */
export async function withRetry<T>(fn: () => Promise<T>, attempts = 5, delayMs = 1500): Promise<T> {
  for (let i = 1; ; i++) {
    try {
      return await fn();
    } catch (e) {
      if (i >= attempts) throw e;
      await new Promise((r) => setTimeout(r, delayMs));
    }
  }
}
