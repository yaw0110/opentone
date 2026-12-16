import { defineStore } from "pinia";
import { ref } from "vue";
import { showcaseOfPresented } from "../utils/showcase";
import type { PresentInput, PresentedCard } from "../utils/present";

/**
 * The song-list card an outside agent pushed into the window (present_songs). Kept apart from
 * the chat store on purpose: presenting never reads or writes a conversation (B1).
 */
export const usePresentStore = defineStore("present", () => {
  const card = ref<PresentedCard | null>(null);
  let seq = 0;

  /** Show a card; a newer one replaces the older. Returns the receipt the sidecar acks with. */
  function show(input: PresentInput, source?: string, by?: string) {
    card.value = {
      id: ++seq,
      card: showcaseOfPresented(input),
      ...(source ? { source } : {}),
      ...(by ? { by } : {}),
      at: Date.now(),
    };
    return { presented: true, shown: input.songs.length };
  }

  function close() {
    card.value = null;
  }

  return { card, show, close };
});
