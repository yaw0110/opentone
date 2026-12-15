import { defineStore } from "pinia";
import { computed, ref } from "vue";
import {
  addBlacklistKeyword,
  addBlacklistSong,
  getBlacklist,
  removeBlacklistKeyword,
  removeBlacklistSong,
  type Blacklist,
  type BlacklistSong,
  type Song,
} from "../api";
import { withRetry } from "../utils/saver";
import { toast } from "./toast";

/** A blacklisted song: enough to block it (source + id) and to show it in the settings list. */
export type BlockedSong = BlacklistSong;

const keyOf = (s: { source: string; id: string }) => `${s.source}:${s.id}`;

/**
 * Things the user never wants offered: keywords (matched against title and artist) and single
 * songs — a substitute version turned down with 不是这首 is just one of those songs. The sidecar
 * stores the list and applies it to search results and substitute candidates. Each change waits
 * for that write and keeps the list the sidecar returns.
 */
export const useBlacklistStore = defineStore("blacklist", () => {
  const keywords = ref<string[]>([]);
  const songs = ref<BlockedSong[]>([]);
  const songKeys = computed(() => new Set(songs.value.map(keyOf)));

  function apply(saved: Blacklist) {
    keywords.value = saved.keywords ?? [];
    songs.value = saved.songs ?? [];
  }

  async function init() {
    apply(await withRetry(() => getBlacklist()));
  }

  async function addKeyword(raw: string): Promise<boolean> {
    const k = raw.trim().toLowerCase();
    if (!k || keywords.value.includes(k)) return false;
    apply(await addBlacklistKeyword(k));
    return true;
  }
  async function removeKeyword(k: string) {
    apply(await removeBlacklistKeyword(k));
  }
  const has = (s: Song) => songKeys.value.has(keyOf(s));
  async function addSong(s: Song, quiet = false) {
    if (has(s)) return;
    apply(await addBlacklistSong({ id: s.id, source: s.source, name: s.name, artist: s.artist }));
    if (!quiet) {
      toast(`已加入黑名单：${s.name}`, { kind: "info", actions: [{ label: "撤销", run: () => void removeSong(s) }] });
    }
  }
  async function removeSong(s: { source: string; id: string }) {
    apply(await removeBlacklistSong(keyOf(s)));
  }

  return { keywords, songs, songKeys, init, addKeyword, removeKeyword, has, addSong, removeSong };
});
