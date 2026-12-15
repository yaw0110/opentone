<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import { clearPlays, recentPlays, type PlayRecord } from "../api";
import { usePlayerStore } from "../stores/player";
import { toast } from "../stores/toast";
import SongList from "../ui/SongList.vue";
import { RECENT_ORIGIN } from "../utils/queueOrigin";

const player = usePlayerStore();
const records = ref<PlayRecord[]>([]);
const loading = ref(true);
const confirming = ref(false);
let confirmTimer: ReturnType<typeof setTimeout> | undefined;

const songs = computed(() => records.value.map((r) => r.song));

async function load() {
  try {
    records.value = await recentPlays();
  } catch {
    toast("读取播放记录失败", { kind: "error" });
  } finally {
    loading.value = false;
  }
}

function playAll() {
  if (songs.value.length) player.setQueue(songs.value, 0, true, RECENT_ORIGIN);
}
function queueAll() {
  void player.appendToQueue(songs.value, RECENT_ORIGIN);
}

/** Two-step clear: the webview has no native confirm dialog. */
async function clear() {
  if (!confirming.value) {
    confirming.value = true;
    confirmTimer = setTimeout(() => (confirming.value = false), 3000);
    return;
  }
  clearTimeout(confirmTimer);
  confirming.value = false;
  try {
    await clearPlays();
    records.value = [];
  } catch {
    toast("清空失败", { kind: "error" });
  }
}

// A new song starting adds a record; refresh once it has been written.
watch(
  () => player.playing && player.currentSong && `${player.currentSong.source}:${player.currentSong.id}`,
  (k) => {
    if (k) setTimeout(load, 500);
  },
);

onMounted(load);
onBeforeUnmount(() => clearTimeout(confirmTimer));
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

    <div class="toolbar">
      <span class="muted">{{ records.length }} 首</span>
      <span class="spacer" />
      <button type="button" class="btn primary" :disabled="!songs.length" @click="playAll">播放全部</button>
      <button type="button" class="btn" :disabled="!songs.length" @click="queueAll">追加到播放队列</button>
      <button v-if="songs.length" type="button" class="btn danger" @click="clear">
        {{ confirming ? "再点一次确认清空" : "清空记录" }}
      </button>
    </div>

    <div v-if="loading" class="state"><div class="spinner" /></div>
    <SongList
      v-else
      :songs="songs"
      :origin="RECENT_ORIGIN"
      empty="还没有播放记录。播放过的歌会按最近播放的顺序出现在这里。"
    />
  </div>
</template>
