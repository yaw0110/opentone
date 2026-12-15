<script setup lang="ts">
import { computed } from "vue";
import { coverSrc, fmtDuration, type Song } from "../../../api";
import { platformLabel } from "../../../platforms";
import { usePlayerStore } from "../../../stores/player";
import { useWorkspaceStore } from "../../../stores/workspace";
import Icon from "../../../ui/Icon.vue";
import SongList from "../../../ui/SongList.vue";

const player = usePlayerStore();
const ws = useWorkspaceStore();
const cur = computed(() => player.currentSong);
const pct = computed(() => (player.duration ? Math.min(100, (player.currentTime / player.duration) * 100) : 0));
const flash = computed(() => ws.queueFlash?.keys ?? []);
const key = (s: Song) => `${s.source}:${s.id}`;
function removeAt(song: Song) {
  const i = player.q.songs.findIndex((s) => key(s) === key(song));
  if (i >= 0) player.removeQueueAt(i);
}
const hideBroken = (e: Event) => ((e.target as HTMLImageElement).style.opacity = "0");
</script>

<template>
  <div class="now">
    <div v-if="cur" class="card">
      <div class="art">
        <img v-if="coverSrc(cur.cover)" :src="coverSrc(cur.cover)" alt="" referrerpolicy="no-referrer" @error="hideBroken" />
        <Icon v-else name="play" :size="26" />
      </div>
      <div class="meta">
        <div class="name ellipsis" :title="cur.name">{{ cur.name }}</div>
        <div class="sub ellipsis">{{ cur.artist || "未知歌手" }}<span class="tag">{{ platformLabel(cur.platform || cur.source) }}</span></div>
        <div class="ctl">
          <button type="button" class="icon-btn" aria-label="上一首" @click="player.skip(-1)"><Icon name="prev" /></button>
          <button type="button" class="play" :aria-label="player.playing ? '暂停' : '播放'" @click="player.togglePlay()">
            <Icon :name="player.playing ? 'pause' : 'play'" :size="18" :filled="!player.playing" />
          </button>
          <button type="button" class="icon-btn" aria-label="下一首" @click="player.skip(1)"><Icon name="next" /></button>
          <span class="time num faint">{{ fmtDuration(player.currentTime) }} / {{ fmtDuration(player.duration || cur.duration) }}</span>
        </div>
        <div class="progress"><i :style="{ width: `${pct}%` }" /></div>
      </div>
    </div>
    <div v-else class="state">
      <strong>还没有在播放</strong>
      <span>对助手说「放点轻松的歌」试试</span>
    </div>
    <div class="sec">
      <h4>播放队列 <span class="num faint">{{ player.q.songs.length }}</span></h4>
      <button v-if="player.q.songs.length" type="button" class="quiet small" @click="player.clearQueue()">清空</button>
    </div>
    <SongList :songs="player.q.songs" in-queue removable :flash="flash" empty="队列是空的" @remove="removeAt" />
  </div>
</template>

<style scoped>
.now {
  padding: 12px 10px 20px;
}
.card {
  display: grid;
  grid-template-columns: 88px minmax(0, 1fr);
  gap: 14px;
  align-items: center;
  padding: 14px;
  border-radius: var(--ag-r-card);
  background: var(--ag-card);
}
.art {
  display: grid;
  place-items: center;
  width: 88px;
  height: 88px;
  overflow: hidden;
  border-radius: var(--r-m);
  background: var(--hover);
  color: var(--text-3);
}
.art img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}
.meta {
  min-width: 0;
}
.name {
  font-size: var(--fs-m);
  font-weight: 600;
}
.sub {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 2px;
  color: var(--text-2);
  font-size: var(--fs-xs);
}
.ctl {
  display: flex;
  align-items: center;
  gap: 2px;
  margin-top: 8px;
}
.play {
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  border: 0;
  border-radius: 50%;
  background: var(--ag-btn-bg);
  color: var(--ag-btn-fg);
  cursor: pointer;
  transition: background var(--fast) var(--ease), transform var(--fast) var(--ease);
}
.play:hover {
  background: var(--ag-btn-hover);
}
.play:active {
  transform: scale(0.94);
}
.time {
  margin-left: auto;
  font-size: 11px;
}
.progress {
  margin-top: 8px;
}
.sec {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin: 16px 4px 4px;
}
h4 {
  margin: 0;
  font-size: var(--fs-s);
  font-weight: 500;
}
.small {
  font-size: var(--fs-xs);
}
.state {
  padding: 40px 16px;
}
</style>
