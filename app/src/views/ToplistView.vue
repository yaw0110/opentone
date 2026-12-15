<script setup lang="ts">
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { coverSrc } from "../api";
import NoSources from "../components/NoSources.vue";
import { useToplists } from "../composables/useToplists";
import { platformInfos } from "../platforms";
import { usePlayerStore } from "../stores/player";
import SongList from "../ui/SongList.vue";
import { toplistOrigin } from "../utils/queueOrigin";

const player = usePlayerStore();
const { tabs, platform, lists, listId, songs, loading } = useToplists();
const origin = computed(() => toplistOrigin(platform.value, listId.value, lists.value.find((l) => l.id === listId.value)?.name));

function playAll() {
  if (songs.value.length) player.setQueue(songs.value, 0, true, origin.value);
}
function queueAll() {
  void player.appendToQueue(songs.value, origin.value);
}

const hideBroken = (e: Event) => ((e.target as HTMLImageElement).style.opacity = "0");
</script>

<template>
  <div class="page">
    <header class="page-head has-tabs">
      <h1>发现</h1>
    </header>
    <nav class="tab-row" aria-label="发现分区">
      <RouterLink to="/playlists" active-class="active">歌单广场</RouterLink>
      <RouterLink to="/toplist" active-class="active">榜单</RouterLink>
    </nav>

    <div class="toolbar">
      <div class="chips" aria-label="平台">
        <button
          v-for="p in tabs"
          :key="p.id"
          type="button"
          class="chip"
          :class="{ active: platform === p.id }"
          :aria-pressed="platform === p.id"
          @click="platform = p.id"
        >
          {{ p.label }}
        </button>
      </div>
    </div>

    <div v-if="lists.length" class="layout">
      <div class="side" role="listbox" aria-label="榜单列表">
        <button
          v-for="l in lists"
          :key="l.id"
          type="button"
          class="side-item"
          role="option"
          :aria-selected="l.id === listId"
          :class="{ active: l.id === listId }"
          @click="listId = l.id"
        >
          <img
            v-if="coverSrc(l.cover)"
            :src="coverSrc(l.cover)"
            alt=""
            loading="lazy"
            decoding="async"
            referrerpolicy="no-referrer"
            @error="hideBroken"
          />
          <span class="ellipsis">{{ l.name }}</span>
        </button>
      </div>
      <div class="main-pane">
        <div class="toolbar">
          <button type="button" class="btn primary" :disabled="!songs.length" @click="playAll">播放全部</button>
          <button type="button" class="btn" :disabled="!songs.length" title="接到播放队列里这个榜单的歌后面" @click="queueAll">追加到播放队列</button>
        </div>
        <div v-if="loading && !songs.length" class="state"><div class="spinner" /></div>
        <SongList v-else :songs="songs" :origin="origin" empty="暂无歌曲" />
      </div>
    </div>
    <div v-else-if="loading" class="state"><div class="spinner" /></div>
    <NoSources v-else-if="!platformInfos.length" />
    <div v-else class="state">
      <strong>暂无榜单</strong>
      <span>换一个平台试试</span>
    </div>
  </div>
</template>

<style scoped>
.layout {
  display: grid;
  grid-template-columns: 220px minmax(0, 1fr);
  gap: 24px;
  align-items: start;
}
.side {
  display: flex;
  flex-direction: column;
  gap: 2px;
  max-height: calc(100vh - var(--player-zone) - 180px);
  overflow: auto;
  padding: 4px;
}
.side-item {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  min-width: 0;
  padding: 6px 8px;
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
.side-item img {
  width: 36px;
  height: 36px;
  flex-shrink: 0;
  border-radius: var(--r-s);
  object-fit: cover;
  background: var(--select);
}
.main-pane {
  min-width: 0;
}
@media (max-width: 640px) {
  .layout {
    grid-template-columns: 1fr;
  }
  .side {
    flex-direction: row;
    flex-wrap: wrap;
    max-height: none;
    overflow: visible;
  }
  .side-item {
    flex: 0 1 auto;
    width: auto;
    max-width: 100%;
    min-height: 44px;
  }
}
</style>
