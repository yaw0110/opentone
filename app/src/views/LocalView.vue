<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import { localTracks, type Song } from "../api";
import { useLocalStore } from "../stores/local";
import { usePlayerStore } from "../stores/player";
import { toast } from "../stores/toast";
import Icon from "../ui/Icon.vue";
import SongList from "../ui/SongList.vue";
import { LOCAL_ORIGIN } from "../utils/queueOrigin";

/* 我的 → 本地音乐: every track of the local library, filtered like search. */
const local = useLocalStore();
const player = usePlayerStore();
const songs = ref<Song[]>([]);
const total = ref(0);
const q = ref("");
const loading = ref(true);
let seq = 0;

async function load() {
  const my = ++seq;
  try {
    const r = await localTracks(q.value);
    if (my !== seq) return;
    songs.value = r.songs;
    total.value = r.total;
  } catch {
    if (my === seq) toast("读取本地音乐失败", { kind: "error" });
  } finally {
    if (my === seq) loading.value = false;
  }
}

let typing: ReturnType<typeof setTimeout> | undefined;
watch(q, () => {
  clearTimeout(typing);
  typing = setTimeout(load, 250);
});
// A finished scan: reload.
watch(() => local.generation, load);

onMounted(() => {
  void local.refresh().catch(() => {});
  void load();
});
onBeforeUnmount(() => clearTimeout(typing));

const hasFolders = computed(() => local.status.folders.length > 0);
function playAll() {
  if (songs.value.length) player.setQueue(songs.value, 0, true, LOCAL_ORIGIN);
}
function queueAll() {
  void player.appendToQueue(songs.value, LOCAL_ORIGIN);
}
async function rescan() {
  const e = await local.rescan();
  if (e) toast(e, { kind: "error" });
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

    <div v-if="local.loaded && !hasFolders && !songs.length" class="state">
      <strong>还没有本地音乐</strong>
      <span>在设置里添加电脑上的音乐文件夹，里面的歌就会出现在这里，并参与搜索和换源。</span>
      <RouterLink to="/settings" class="btn primary">去添加文件夹</RouterLink>
    </div>
    <template v-else>
      <div class="toolbar">
        <input v-model="q" class="input filter" type="search" placeholder="筛选歌名、歌手、专辑" aria-label="筛选本地音乐" />
        <span class="muted num">{{ total }} 首</span>
        <span v-if="local.status.scanning" class="faint scanning"><span class="spinner" />正在扫描</span>
        <span class="spacer" />
        <button type="button" class="btn primary" :disabled="!songs.length" @click="playAll">播放全部</button>
        <button type="button" class="btn" :disabled="!songs.length" @click="queueAll">追加到播放队列</button>
        <button type="button" class="btn" :disabled="local.status.scanning" title="重新扫描本地音乐文件夹" @click="rescan">
          <Icon name="retry" :size="14" />重新扫描
        </button>
      </div>
      <div v-if="loading" class="state"><div class="spinner" /></div>
      <SongList v-else :songs="songs" :origin="LOCAL_ORIGIN" :empty="q ? '没有符合的本地歌曲' : '文件夹里还没有找到音频文件'" />
    </template>
  </div>
</template>

<style scoped>
.filter {
  width: 220px;
  max-width: 100%;
}
.scanning {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.scanning .spinner {
  width: 12px;
  height: 12px;
}
@media (max-width: 640px) {
  .toolbar {
    flex-wrap: wrap;
  }
  .filter {
    flex: 1 1 100%;
    width: auto;
  }
}
</style>
