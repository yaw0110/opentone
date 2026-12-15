<script setup lang="ts">
import { computed } from "vue";
import { coverSrc, fmtDuration } from "../api";
import { openExternal } from "../platform";
import { platformLabel } from "../platforms";
import { useLibraryStore } from "../stores/library";
import { usePlayerStore } from "../stores/player";
import Icon from "../ui/Icon.vue";
import { openVersionPicker } from "../ui/versionPickerState";

const player = usePlayerStore();
const lib = useLibraryStore();
const song = computed(() => player.currentSong);

const modes = {
  loop: { icon: "repeat", label: "列表循环" },
  one: { icon: "repeat-one", label: "单曲循环" },
  shuffle: { icon: "shuffle", label: "随机播放" },
} as const;
const mode = computed(() => modes[player.mode]);
const progress = computed(() => (player.duration ? (player.currentTime / player.duration) * 100 : 0));

/** Phone layout only; the width matches the note in styles/base.css. */
function openPlaying(e: MouseEvent) {
  if ((e.target as HTMLElement).closest("button")) return;
  if (!song.value || !window.matchMedia("(max-width: 640px)").matches) return;
  player.lyricsOpen = true;
}
</script>

<template>
  <footer class="player">
    <!-- The progress bar runs along the top edge of the whole bar. -->
    <input
      class="seek"
      type="range"
      min="0"
      :max="player.duration || 0"
      step="0.1"
      :value="player.currentTime"
      :disabled="!song"
      :style="{ '--fill': progress + '%' }"
      aria-label="播放进度"
      @input="player.seek(Number(($event.target as HTMLInputElement).value))"
    />
    <div class="meta" @click="openPlaying">
      <template v-if="song">
        <button type="button" class="art" title="展开播放页" @click="player.lyricsOpen = true">
          <img v-if="coverSrc(song.cover)" :src="coverSrc(song.cover)" alt="" />
          <span class="art-hint"><Icon name="expand" :size="16" /></span>
        </button>
        <div class="text">
          <div class="name ellipsis">{{ song.name }}</div>
          <div class="sub ellipsis">
            {{ song.artist }}
            <span class="tag" :class="{ busy: player.substituting || player.recovering }">{{ player.substituting ? "找其它来源…" : player.recovering ? "跳过中…" : platformLabel(player.actualSource || song.source) }}</span>
          </div>
        </div>
        <button type="button" class="icon-btn wide-only" title="换版本" @click="openVersionPicker(song)"><Icon name="swap" /></button>
        <button
          type="button"
          class="icon-btn fav wide-only"
          :class="{ on: lib.isSaved(song) }"
          :title="lib.isSaved(song) ? '已收藏 · 添加到其他歌单' : '添加到歌单'"
          @click="lib.openMenu(song, $event)"
        >
          <Icon name="heart" :filled="lib.isSaved(song)" />
        </button>
        <button v-if="song.link" type="button" class="icon-btn wide-only" title="在浏览器打开原页面" @click="openExternal(song.link)"><Icon name="link" /></button>
      </template>
      <span v-else class="faint">未在播放</span>
    </div>

    <div class="transport">
      <button type="button" class="icon-btn wide-only" :class="{ on: player.mode !== 'loop' }" :title="mode.label" @click="player.cycleMode()"><Icon :name="mode.icon" /></button>
      <button type="button" class="icon-btn wide-only" title="上一首" :disabled="!song" @click="player.skip(-1)"><Icon name="prev" filled /></button>
      <button type="button" class="play" :title="player.playing ? '暂停' : '播放'" :disabled="!song" @click="player.togglePlay()">
        <Icon :name="player.playing ? 'pause' : 'play'" :size="20" :filled="!player.playing" />
      </button>
      <button type="button" class="icon-btn" title="下一首" :disabled="!song" @click="player.skip(1)"><Icon name="next" filled /></button>
      <span class="time num faint wide-only">{{ fmtDuration(player.currentTime) }} / {{ fmtDuration(player.duration) }}</span>
    </div>

    <div class="side wide-only">
      <label class="volume" title="音量">
        <Icon name="volume" />
        <input v-model.number="player.volume" type="range" min="0" max="1" step="0.01" :style="{ '--fill': player.volume * 100 + '%' }" aria-label="音量" />
      </label>
      <button type="button" class="icon-btn" :class="{ on: player.lyricsOpen }" title="歌词" @click="player.lyricsOpen = !player.lyricsOpen"><Icon name="lyrics" /></button>
      <button type="button" class="icon-btn" :class="{ on: player.queueOpen }" title="播放队列" @click="player.queueOpen = !player.queueOpen"><Icon name="queue" /></button>
    </div>
  </footer>
</template>

<style scoped>
.player {
  position: relative;
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);
  align-items: center;
  gap: 16px;
  padding: 0 16px;
  background: var(--bg);
}
.seek {
  position: absolute;
  top: -7px;
  /* Agent mode has no sidebar and sets this to 0. */
  left: var(--seek-left, var(--sidebar-w));
  right: 8px;
  z-index: 2;
}
.meta {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}
.art {
  position: relative;
  flex: none;
  width: 44px;
  height: 44px;
  padding: 0;
  border: 0;
  border-radius: var(--r-s);
  background: var(--press);
  overflow: hidden;
  cursor: pointer;
}
.art img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}
.art-hint {
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
  background: rgba(0, 0, 0, 0.45);
  color: #fff;
  opacity: 0;
  transition: opacity var(--fast);
}
.art:hover .art-hint {
  opacity: 1;
}
.text {
  min-width: 0;
}
.name {
  font-weight: 500;
}
.sub {
  color: var(--text-2);
  font-size: var(--fs-xs);
}
.transport {
  display: flex;
  align-items: center;
  gap: 6px;
}
.play {
  display: grid;
  place-items: center;
  width: 38px;
  height: 38px;
  margin: 0 4px;
  border: 0;
  border-radius: 50%;
  background: var(--btn-bg);
  color: var(--btn-fg);
  cursor: pointer;
  transition: transform var(--fast) var(--ease), opacity var(--fast);
}
.play:hover {
  transform: scale(1.06);
}
.play:active {
  transform: scale(0.96);
}
.play:disabled {
  opacity: 0.3;
  pointer-events: none;
}
.time {
  margin-left: 8px;
  font-size: var(--fs-xs);
  white-space: nowrap;
}
.side {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 4px;
}
.volume {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-right: 8px;
  color: var(--text-2);
}
.volume input {
  width: 84px;
}
/* Only playback progress is brand blue; the volume level is neutral. */
.volume input::-webkit-slider-runnable-track {
  background: linear-gradient(to right, var(--text-2) var(--fill, 0%), var(--select) var(--fill, 0%));
}
.volume input::-webkit-slider-thumb {
  background: var(--text);
}
/* Phone: a card floating over the page above the gesture bar, like Fastctx's composer: a solid
   raised fill with 16px corners and the one soft shadow; progress is a hairline along its foot. */
@media (max-width: 640px) {
  .player {
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 4px;
    height: var(--player-h);
    margin: 8px calc(10px + var(--safe-right)) calc(10px + var(--safe-bottom)) calc(10px + var(--safe-left));
    padding: 0 6px 0 8px;
    border-radius: var(--r-l);
    background: var(--raised);
    box-shadow: var(--shadow-card);
  }
  .wide-only,
  .sub .tag:not(.busy) {
    display: none;
  }
  .seek {
    top: auto;
    bottom: -5px;
    left: 18px;
    right: 18px;
    height: 12px;
    pointer-events: none;
  }
  .seek::-webkit-slider-thumb {
    opacity: 0;
  }
  .art {
    width: 42px;
    height: 42px;
    border-radius: var(--r-m);
  }
  .play {
    width: 44px;
    height: 44px;
    margin: 0;
  }
  .meta {
    cursor: pointer;
  }
}
</style>
