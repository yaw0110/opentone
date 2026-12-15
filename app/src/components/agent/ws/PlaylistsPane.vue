<script setup lang="ts">
import { computed } from "vue";
import { coverSrc, type PlaylistSort, type Song } from "../../../api";
import { DEFAULT_ID, useLibraryStore } from "../../../stores/library";
import { usePlayerStore } from "../../../stores/player";
import { useWorkspaceStore } from "../../../stores/workspace";
import Icon from "../../../ui/Icon.vue";
import PlaylistSortSelect from "../../../ui/PlaylistSortSelect.vue";
import SongList from "../../../ui/SongList.vue";
import { normalizePlaylistSort, sortPlaylistSongs, songRowKey } from "../../../utils/playlistSort";
import { userPlaylistOrigin } from "../../../utils/queueOrigin";

const lib = useLibraryStore();
const player = usePlayerStore();
const ws = useWorkspaceStore();
const open = computed(() => (ws.playlistId ? lib.find(ws.playlistId) : undefined));
const key = (s: Song) => songRowKey(s);
const fl = computed(() => (ws.flash && open.value && ws.flash.playlistId === open.value.id ? ws.flash : null));

const sortMode = computed({
  get: () => normalizePlaylistSort(open.value?.sort),
  set: (v: PlaylistSort) => {
    if (open.value) lib.setSort(open.value.id, v);
  },
});

/** Sorted for display; struck removed rows stay visible until the highlight ends. */
const rows = computed<Song[]>(() => {
  const p = open.value;
  if (!p) return [];
  const gone = fl.value?.removed ?? [];
  const base = sortPlaylistSongs(p.songs, p.sort);
  if (!gone.length) return base;
  const keys = new Set(base.map(key));
  const missing = gone.filter((g) => !keys.has(key(g.song)));
  if (!missing.length) return base;
  if (normalizePlaylistSort(p.sort) === "default") {
    // Storage order: struck rows go back where they were (indexes are positions before the removal).
    const out = [...base];
    for (const g of [...missing].sort((a, b) => a.index - b.index)) out.splice(Math.min(g.index, out.length), 0, g.song);
    return out;
  }
  return sortPlaylistSongs([...base, ...missing.map((g) => g.song)], p.sort);
});

const origin = computed(() => (open.value ? userPlaylistOrigin(open.value.id, open.value.name, open.value.id === DEFAULT_ID) : undefined));
const flashKeys = computed(() => fl.value?.added ?? []);
const struckKeys = computed(() => (fl.value?.removed ?? []).map((g) => key(g.song)));
const focusKey = computed(() => fl.value?.focusKey);
const focusTick = computed(() => fl.value?.focusTick);

const recentFirst = computed(() => [...lib.playlists].sort((a, b) => (a.id === DEFAULT_ID ? -1 : b.id === DEFAULT_ID ? 1 : b.createdAt - a.createdAt)));
function coverOf(songs: Song[]) {
  return coverSrc(songs.find((s) => s.cover)?.cover);
}
const hideBroken = (e: Event) => ((e.target as HTMLImageElement).style.opacity = "0");
</script>

<template>
  <div class="pl">
    <template v-if="open">
      <div class="head">
        <button type="button" class="icon-btn" aria-label="返回歌单列表" @click="ws.playlistId = ''"><Icon name="back" /></button>
        <div class="ht">
          <div class="name ellipsis">{{ open.name }}</div>
          <div class="faint num">{{ open.songs.length }} 首</div>
        </div>
        <PlaylistSortSelect v-model="sortMode" />
        <button type="button" class="cap sm primary" :disabled="!rows.length" @click="player.setQueue(rows, 0, true, origin)"><Icon name="play" :size="12" filled />播放</button>
        <button type="button" class="cap sm" :disabled="!rows.length || !origin" title="追加到播放队列" @click="origin && player.appendToQueue(rows, origin)"><Icon name="queue" :size="13" />追加</button>
      </div>
      <SongList
        :songs="rows"
        :origin="origin"
        removable
        :flash="flashKeys"
        :struck="struckKeys"
        :focus-key="focusKey"
        :focus-tick="focusTick"
        empty="这个歌单还是空的"
        @remove="(s) => lib.removeSong(open!.id, s)"
      />
    </template>
    <template v-else>
      <TransitionGroup name="pl" tag="ul" class="list">
        <li v-for="p in recentFirst" :key="p.id">
          <button type="button" class="item" :class="{ fresh: ws.flash?.playlistId === p.id }" @click="ws.playlistId = p.id">
            <span class="cv">
              <img v-if="coverOf(p.songs)" :src="coverOf(p.songs)" alt="" referrerpolicy="no-referrer" @error="hideBroken" />
              <Icon v-else name="heart" :size="18" />
            </span>
            <span class="tx">
              <span class="name ellipsis">{{ p.name }}</span>
              <span class="faint num">{{ p.songs.length }} 首</span>
            </span>
            <Icon name="chevron" :size="14" class="faint" />
          </button>
        </li>
      </TransitionGroup>
    </template>
  </div>
</template>

<style scoped>
.pl {
  padding: 10px 8px 20px;
}
.head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 8px;
  margin-bottom: 8px;
  padding: 0 2px;
}
.ht {
  flex: 1;
  min-width: 0;
}
.name {
  font-weight: 600;
}
.ht .faint {
  font-size: var(--fs-xs);
}
.list {
  list-style: none;
  margin: 0;
  padding: 0;
}
.item {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 6px 8px;
  border: 0;
  border-radius: calc(var(--ag-r-card) - 4px);
  background: none;
  text-align: left;
  cursor: pointer;
  transition: background var(--fast) var(--ease);
}
.item:hover {
  background: var(--hover);
}
.item.fresh {
  animation: fresh var(--flash-ms) var(--ease) both;
}
@keyframes fresh {
  0%,
  60% {
    background: var(--flash);
  }
}
.cv {
  display: grid;
  place-items: center;
  flex: none;
  width: 42px;
  height: 42px;
  overflow: hidden;
  border-radius: var(--r-s);
  background: var(--hover);
  color: var(--text-3);
}
.cv img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}
.tx {
  display: grid;
  flex: 1;
  min-width: 0;
}
.tx .faint {
  font-size: var(--fs-xs);
}
.pl-enter-active,
.pl-leave-active {
  transition: opacity var(--enter) var(--ease-out), transform var(--enter) var(--ease-out);
}
.pl-enter-from,
.pl-leave-to {
  opacity: 0;
  transform: translateY(-6px);
}
</style>
