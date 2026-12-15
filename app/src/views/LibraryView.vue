<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import type { PlaylistSort, Song } from "../api";
import { DEFAULT_ID, useLibraryStore } from "../stores/library";
import { usePlayerStore } from "../stores/player";
import PlaylistSortSelect from "../ui/PlaylistSortSelect.vue";
import SongList from "../ui/SongList.vue";
import { normalizePlaylistSort, sortPlaylistSongs } from "../utils/playlistSort";
import { userPlaylistOrigin } from "../utils/queueOrigin";

const lib = useLibraryStore();
const player = usePlayerStore();
const route = useRoute();
const router = useRouter();

const current = computed(() => lib.find(String(route.query.id || DEFAULT_ID)) ?? lib.playlists[0]);

const sortMode = computed({
  get: () => normalizePlaylistSort(current.value?.sort),
  set: (v: PlaylistSort) => {
    if (current.value) lib.setSort(current.value.id, v);
  },
});

const displaySongs = computed(() => (current.value ? sortPlaylistSongs(current.value.songs, current.value.sort) : []));

const appFl = computed(() => {
  const e = lib.appEcho;
  return e && e.playlistId === current.value?.id ? e : null;
});
const flashKeys = computed(() => appFl.value?.added ?? []);
const focusKey = computed(() => appFl.value?.focusKey);
const focusTick = computed(() => appFl.value?.focusTick);

function select(id: string) {
  void router.replace({ query: { id } });
}

const newName = ref("");
function create() {
  const p = lib.create(newName.value);
  newName.value = "";
  if (p) select(p.id);
}

const editing = ref(false);
const editName = ref("");
const editInput = ref<HTMLInputElement>();
async function startRename() {
  editName.value = current.value.name;
  editing.value = true;
  await nextTick();
  editInput.value?.select();
}
function commitRename() {
  if (editing.value) lib.rename(current.value.id, editName.value);
  editing.value = false;
}
function cancelRename() {
  editing.value = false;
}

const confirmDel = ref(false);
function askDel() {
  const p = current.value;
  if (p.id === DEFAULT_ID) return;
  if (p.songs.length) {
    confirmDel.value = true;
    return;
  }
  doDel();
}
function doDel() {
  confirmDel.value = false;
  lib.remove(current.value.id);
  select(DEFAULT_ID);
}

function onKey(e: KeyboardEvent) {
  if (e.key === "Escape") confirmDel.value = false;
}
watch(confirmDel, (on) => {
  if (on) window.addEventListener("keydown", onKey);
  else window.removeEventListener("keydown", onKey);
});
onBeforeUnmount(() => window.removeEventListener("keydown", onKey));

const origin = computed(() => userPlaylistOrigin(current.value.id, current.value.name, current.value.id === DEFAULT_ID));

function playAll() {
  if (displaySongs.value.length) player.setQueue(displaySongs.value, 0, true, origin.value);
}
function queueAll() {
  void player.appendToQueue(displaySongs.value, origin.value);
}

function removeSong(s: Song) {
  lib.removeSong(current.value.id, s);
}
</script>

<template>
  <div class="page">
    <header class="page-head has-tabs">
      <h1>我的</h1>
    </header>
    <nav class="tab-row" aria-label="我的分区">
      <RouterLink to="/library" active-class="active">歌单</RouterLink>
      <RouterLink to="/local" active-class="active">本地音乐</RouterLink>
      <RouterLink to="/recent" active-class="active">最近播放</RouterLink>
    </nav>

    <div class="layout">
      <aside class="side">
        <button
          v-for="p in lib.playlists"
          :key="p.id"
          type="button"
          class="side-item"
          :class="{ active: p.id === current.id }"
          @click="select(p.id)"
        >
          <span class="ellipsis">{{ p.name }}</span>
          <span class="num faint">{{ p.songs.length }}</span>
        </button>
        <form class="new" @submit.prevent="create">
          <input v-model="newName" class="input" type="text" placeholder="新建歌单" aria-label="新建歌单" />
        </form>
      </aside>

      <section class="main-pane">
        <div class="toolbar">
          <input
            v-if="editing"
            ref="editInput"
            v-model="editName"
            class="input rename"
            type="text"
            aria-label="歌单名称"
            @keydown.enter="commitRename"
            @keydown.esc="cancelRename"
            @blur="commitRename"
          />
          <button
            v-else
            type="button"
            class="title-btn"
            title="点击重命名"
            @click="startRename"
          >
            {{ current.name }}
          </button>
          <span class="muted">{{ current.songs.length }} 首</span>
          <PlaylistSortSelect v-model="sortMode" />
          <span class="spacer" />
          <button type="button" class="btn primary" :disabled="!displaySongs.length" @click="playAll">
            播放全部
          </button>
          <button type="button" class="btn" :disabled="!displaySongs.length" @click="queueAll">追加到播放队列</button>
          <button
            v-if="current.id !== DEFAULT_ID"
            type="button"
            class="btn danger"
            @click="askDel"
          >
            删除歌单
          </button>
        </div>

        <SongList
          :songs="displaySongs"
          :origin="origin"
          removable
          :flash="flashKeys"
          :focus-key="focusKey"
          :focus-tick="focusTick"
          empty="在搜索、榜单或歌单里点歌曲的「收藏」，即可加入这里。"
          @remove="removeSong"
        />
      </section>
    </div>

    <div
      v-if="confirmDel"
      class="scrim"
      role="presentation"
      @click.self="confirmDel = false"
    >
      <div class="dialog" role="dialog" aria-modal="true" aria-labelledby="del-title">
        <h2 id="del-title">删除歌单「{{ current.name }}」？</h2>
        <p class="muted">其中 {{ current.songs.length }} 首歌会一并移除。</p>
        <div class="dialog-actions">
          <button type="button" class="btn ghost" @click="confirmDel = false">取消</button>
          <button type="button" class="btn danger" @click="doDel">删除</button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.layout {
  display: grid;
  grid-template-columns: 200px minmax(0, 1fr);
  gap: 24px;
  align-items: start;
}
.side {
  display: flex;
  flex-direction: column;
  gap: 2px;
  max-height: calc(100vh - var(--player-zone) - 140px);
  overflow: auto;
}
.side-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  min-width: 0;
  height: 36px;
  padding: 0 10px;
  border: 0;
  border-radius: calc(var(--r-s) + 3px);
  background: none;
  color: inherit;
  text-align: left;
  cursor: pointer;
  transition: background var(--fast) var(--ease);
}
.side-item:hover {
  background: var(--hover);
}
.side-item.active {
  background: var(--select);
  color: var(--text);
}
.new {
  margin-top: 6px;
}
.new .input {
  width: 100%;
}
.main-pane {
  min-width: 0;
}
.toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 10px;
  margin-bottom: 8px;
}
.title-btn {
  max-width: min(18rem, 100%);
  padding: 2px 6px;
  margin: -2px -6px;
  border: 0;
  border-radius: var(--r-s);
  background: none;
  color: inherit;
  font: 500 var(--fs-l) / 1.3 var(--font-display);
  text-align: left;
  cursor: text;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.title-btn:hover {
  background: var(--hover);
}
.rename {
  width: min(18rem, 100%);
  font-weight: 500;
  font-size: var(--fs-l);
}
@media (max-width: 640px) {
  .layout {
    grid-template-columns: 1fr;
  }
  .side {
    max-height: none;
    overflow: visible;
    flex-direction: row;
    flex-wrap: wrap;
  }
  .side-item {
    min-height: 44px;
    width: auto;
  }
  .new {
    flex: 1 0 100%;
  }
  .toolbar {
    gap: 6px 8px;
  }
}
</style>
