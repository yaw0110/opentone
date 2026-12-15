<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { albumsSongs, playlistsSongs, type Song } from "../api";
import { platformLabel } from "../platforms";
import { usePlayerStore } from "../stores/player";
import Icon from "../ui/Icon.vue";
import SongList from "../ui/SongList.vue";
import { collectionOrigin } from "../utils/queueOrigin";

const route = useRoute();
const router = useRouter();
const player = usePlayerStore();
const songs = ref<Song[]>([]);
const loading = ref(false);
const error = ref("");

const platform = computed(() => String(route.query.platform || ""));
const id = computed(() => String(route.query.id || ""));
const kind = computed(() => String(route.query.kind || "playlist"));
const title = computed(() => String(route.query.name || (kind.value === "album" ? "专辑" : "歌单")));

async function load() {
  if (!platform.value || !id.value) return;
  loading.value = true;
  error.value = "";
  try {
    songs.value =
      kind.value === "album"
        ? await albumsSongs(platform.value, id.value)
        : await playlistsSongs(platform.value, id.value);
  } catch (e) {
    songs.value = [];
    error.value = e instanceof Error ? e.message : "加载失败";
  } finally {
    loading.value = false;
  }
}

watch(() => [route.query.platform, route.query.id, route.query.kind], () => void load(), {
  immediate: true,
});

const origin = computed(() => collectionOrigin(kind.value, platform.value, id.value, String(route.query.name || "")));

function playAll() {
  if (songs.value.length) player.setQueue(songs.value, 0, true, origin.value);
}
function queueAll() {
  void player.appendToQueue(songs.value, origin.value);
}
</script>

<template>
  <div class="page">
    <header class="page-head">
      <button type="button" class="icon-btn head-back" title="返回" aria-label="返回" @click="router.back()">
        <Icon name="back" />
      </button>
      <h1 class="ellipsis" :title="title">{{ title }}</h1>
      <span class="muted">{{ songs.length }} 首</span>
      <span class="faint">{{ platformLabel(platform) }}</span>
      <button type="button" class="btn primary" :disabled="!songs.length" @click="playAll">播放全部</button>
      <button type="button" class="btn" :disabled="!songs.length" @click="queueAll">追加到播放队列</button>
    </header>

    <div v-if="error" class="state">
      <strong>加载失败</strong>
      <span>{{ error }}</span>
    </div>
    <div v-else-if="loading" class="state"><div class="spinner" /></div>
    <SongList v-else :songs="songs" :origin="origin" />
  </div>
</template>

<style scoped>
.page-head h1 {
  min-width: 0;
  flex: 1 1 auto;
  margin-right: 0;
}
</style>
