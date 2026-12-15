<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { albumsSongs, coverSrc, playlistsSongs, type Song } from "../../../api";
import { platformLabel } from "../../../platforms";
import { usePlayerStore } from "../../../stores/player";
import { useWorkspaceStore } from "../../../stores/workspace";
import Icon from "../../../ui/Icon.vue";
import SongList from "../../../ui/SongList.vue";
import { collectionOrigin } from "../../../utils/queueOrigin";

/** A platform playlist or album opened from the conversation: the same songs the assistant read. */
const ws = useWorkspaceStore();
const player = usePlayerStore();
const songs = ref<Song[]>([]);
const loading = ref(false);
const failed = ref(false);
const c = computed(() => ws.collection);
const origin = computed(() => (c.value ? collectionOrigin(c.value.kind, c.value.platform, c.value.id, c.value.name) : undefined));
const sub = computed(() => {
  const x = c.value;
  if (!x) return "";
  const n = songs.value.length || x.count || 0;
  return [x.kind === "album" ? "专辑" : "歌单", x.sub, platformLabel(x.platform), n ? `${n} 首` : ""].filter(Boolean).join(" · ");
});

async function load() {
  const x = ws.collection;
  if (!x) return;
  loading.value = true;
  failed.value = false;
  songs.value = [];
  try {
    const list = x.kind === "album" ? await albumsSongs(x.platform, x.id) : await playlistsSongs(x.platform, x.id);
    if (ws.collection?.seq === x.seq) songs.value = list ?? [];
  } catch {
    if (ws.collection?.seq === x.seq) failed.value = true;
  } finally {
    if (ws.collection?.seq === x.seq) loading.value = false;
  }
}
watch(() => ws.collection?.seq, load, { immediate: true });
const hideBroken = (e: Event) => ((e.target as HTMLImageElement).style.opacity = "0");
</script>

<template>
  <div v-if="c" class="cp">
    <div class="head">
      <button type="button" class="icon-btn" aria-label="返回" title="返回" @click="ws.closeCollection()"><Icon name="back" /></button>
      <span class="cv">
        <img v-if="coverSrc(c.cover)" :src="coverSrc(c.cover)" alt="" referrerpolicy="no-referrer" @error="hideBroken" />
        <Icon v-else :name="c.kind === 'album' ? 'grid' : 'heart'" :size="18" />
      </span>
      <div class="ht">
        <div class="name ellipsis" :title="c.name">{{ c.name }}</div>
        <div class="faint ellipsis">{{ sub }}</div>
      </div>
    </div>
    <div class="bar">
      <button type="button" class="cap sm primary" :disabled="!songs.length" @click="player.setQueue(songs, 0, true, origin)"><Icon name="play" :size="12" filled />播放全部</button>
      <button type="button" class="cap sm" :disabled="!songs.length || !origin" title="追加到播放队列" @click="origin && player.appendToQueue(songs, origin)"><Icon name="queue" :size="13" />追加到队列</button>
    </div>
    <div v-if="loading" class="state"><div class="spinner" /></div>
    <div v-else-if="failed" class="state">
      <strong>没有读到歌曲</strong><span>平台暂时无法访问</span>
      <button type="button" class="cap sm" @click="load"><Icon name="retry" :size="13" />重试</button>
    </div>
    <SongList v-else :songs="songs" :origin="origin" empty="这里没有可播放的歌曲" />
  </div>
</template>

<style scoped>
.cp {
  padding: 10px 8px 20px;
}
.head {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 2px;
}
.cv {
  display: grid;
  place-items: center;
  flex: none;
  width: 48px;
  height: 48px;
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
.bar {
  display: flex;
  gap: 8px;
  margin: 10px 2px 8px;
}
</style>
