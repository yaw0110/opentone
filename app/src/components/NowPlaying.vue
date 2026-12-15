<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { coverSrc, fmtDuration, lyrics as fetchLyrics } from "../api";
import { desktopDownloadTools } from "../platform";
import { platformLabel } from "../platforms";
import { usePlayerStore } from "../stores/player";
import { useLibraryStore } from "../stores/library";
import { parseLrc, type LrcLine } from "../utils/lrc";
import Icon from "../ui/Icon.vue";

type LyricsLayout = "lyrics" | "cover";
const LAYOUT_KEY = "mh:lyricsLayout";

function loadLayout(): LyricsLayout {
  return localStorage.getItem(LAYOUT_KEY) === "cover" ? "cover" : "lyrics";
}

const player = usePlayerStore();
const lib = useLibraryStore();
const desktopTools = desktopDownloadTools();
const lines = ref<LrcLine[]>([]);
const loading = ref(false);
const borrowed = ref("");
const listEl = ref<HTMLElement | null>(null);
const closeBtn = ref<HTMLButtonElement | null>(null);
const layout = ref<LyricsLayout>(loadLayout());
let loadedKey = "";
let manualScrollUntil = 0;

const song = computed(() => player.currentSong);

const modes = {
  loop: { icon: "repeat" as const, label: "列表循环" },
  one: { icon: "repeat-one" as const, label: "单曲循环" },
  shuffle: { icon: "shuffle" as const, label: "随机播放" },
};
const mode = computed(() => modes[player.mode]);
const progress = computed(() => (player.duration ? (player.currentTime / player.duration) * 100 : 0));
const layoutLabel = computed(() => (layout.value === "cover" ? "歌词" : "封面"));

const active = computed(() => {
  const t = player.currentTime * 1000;
  let i = -1;
  for (let j = 0; j < lines.value.length; j++) {
    if (lines.value[j]!.timeMs <= t) i = j;
    else break;
  }
  return i;
});

function toggleLayout() {
  layout.value = layout.value === "cover" ? "lyrics" : "cover";
  localStorage.setItem(LAYOUT_KEY, layout.value);
  nextTick(() => centerActive(false));
}

async function loadLyrics() {
  const s = song.value;
  if (!player.lyricsOpen || !s) return;
  const key = `${s.source}:${s.id}`;
  if (key === loadedKey) return;
  loadedKey = key;
  lines.value = [];
  borrowed.value = "";
  loading.value = true;
  try {
    const { lrc, from, fromSong } = await fetchLyrics(s);
    if (loadedKey !== key) return;
    lines.value = lrc ? parseLrc(lrc) : [];
    if (from) borrowed.value = `歌词来自 ${platformLabel(from)}：${fromSong ?? ""}`;
  } catch {
    if (loadedKey === key) lines.value = [];
  } finally {
    if (loadedKey === key) loading.value = false;
  }
}

function centerActive(smooth = true) {
  if (Date.now() < manualScrollUntil) return;
  const el = listEl.value?.children[Math.max(active.value, 0)] as HTMLElement | undefined;
  el?.scrollIntoView({ block: "center", behavior: smooth ? "smooth" : "auto" });
}

function onManualScroll() {
  manualScrollUntil = Date.now() + 3000;
}

function seekTo(ln: LrcLine) {
  manualScrollUntil = 0;
  player.seek(ln.timeMs / 1000);
}

function onSeek(e: Event) {
  player.seek(Number((e.target as HTMLInputElement).value));
}

async function setFullscreen(on: boolean) {
  const { setFullscreen: setFs } = await import("../platform");
  await setFs(on);
}

function close() {
  player.lyricsOpen = false;
}

function onDblClick(e: MouseEvent) {
  if ((e.target as HTMLElement).closest("button, input, .np-dock")) return;
  close();
}

function onKey(e: KeyboardEvent) {
  if (!player.lyricsOpen || lib.menu) return;
  if (e.key === "Escape") {
    if (player.queueOpen) return;
    close();
  } else if (e.key === " ") {
    e.preventDefault();
    player.togglePlay();
  }
}

function hideBroken(e: Event) {
  (e.target as HTMLImageElement).style.display = "none";
}

watch([() => player.lyricsOpen, song], loadLyrics, { immediate: true });
watch(
  () => player.lyricsOpen,
  (open) => {
    void setFullscreen(open);
    if (open) nextTick(() => closeBtn.value?.focus());
  },
);
watch(active, () => centerActive());
watch([lines, () => player.lyricsOpen, layout], () => nextTick(() => centerActive(false)));

/**
 * How much larger than the reference window (1200×780) this one is. The stage scales through
 * CSS (--u); the dock is fixed-size controls, so it is zoomed by the same factor instead.
 * Never below 1: small windows keep the normal control size.
 */
const dockScale = ref(1);
function measure() {
  dockScale.value = Math.max(1, Math.min(window.innerWidth / 1200, window.innerHeight / 780));
}
onMounted(() => {
  window.addEventListener("keydown", onKey);
  window.addEventListener("resize", measure);
  measure();
});
onBeforeUnmount(() => {
  window.removeEventListener("keydown", onKey);
  window.removeEventListener("resize", measure);
});
</script>

<template>
  <Transition name="np">
    <section
      v-if="player.lyricsOpen"
      class="now-playing"
      :class="layout === 'cover' ? 'layout-cover' : 'layout-lyrics'"
      role="dialog"
      aria-modal="true"
      aria-label="正在播放"
      title="双击返回"
      @dblclick="onDblClick"
    >
      <button
        ref="closeBtn"
        type="button"
        class="icon-btn close"
        title="关闭"
        aria-label="关闭"
        @click="close"
      >
        <Icon name="x" />
      </button>

      <div class="np-stage">
        <aside v-if="layout === 'cover'" class="np-left">
          <img
            v-if="coverSrc(song?.cover)"
            :src="coverSrc(song?.cover)"
            alt=""
            class="np-cover"
            loading="lazy"
            @error="hideBroken"
          />
          <div v-else class="np-cover placeholder" aria-hidden="true" />
          <h1 class="np-cover-title">{{ song?.name || "未在播放" }}</h1>
          <p v-if="song" class="np-cover-artist">
            {{ song.artist }}
            <span class="np-plat">
              · {{ player.substituting ? "找其它来源…" : player.recovering ? "跳过中…" : platformLabel(player.actualSource || song.source) }}
            </span>
          </p>
        </aside>

        <div class="np-lyrics">
          <p v-if="borrowed && !loading" class="np-source">{{ borrowed }}</p>
          <div v-if="loading" class="state compact"><div class="spinner" /></div>
          <p v-else-if="!lines.length" class="np-hint muted">{{ song ? "暂无歌词" : "" }}</p>
          <ul v-else ref="listEl" @wheel.passive="onManualScroll" @touchmove.passive="onManualScroll">
            <li
              v-for="(ln, i) in lines"
              :key="i"
              :class="{ active: i === active, past: i < active }"
              @click="seekTo(ln)"
            >
              {{ ln.text }}
            </li>
          </ul>
        </div>
      </div>

      <footer class="np-dock" :style="{ zoom: dockScale }">
        <div class="np-meta">
          <template v-if="layout === 'lyrics'">
            <img
              v-if="coverSrc(song?.cover)"
              :src="coverSrc(song?.cover)"
              alt=""
              class="np-thumb"
              loading="lazy"
              @error="hideBroken"
            />
            <div v-else class="np-thumb placeholder" aria-hidden="true" />
            <div class="np-meta-text">
              <div class="np-title ellipsis">{{ song?.name || "未在播放" }}</div>
              <div class="np-artist ellipsis">
                {{ song?.artist || "" }}
                <span v-if="song" class="np-plat">
                  · {{ player.substituting ? "找其它来源…" : player.recovering ? "跳过中…" : platformLabel(player.actualSource || song.source) }}
                </span>
              </div>
            </div>
          </template>
        </div>

        <div class="np-transport">
          <div class="np-progress">
            <span class="time num faint">{{ fmtDuration(player.currentTime) }}</span>
            <input
              type="range"
              min="0"
              :max="player.duration || 0"
              step="0.1"
              :value="player.currentTime"
              :style="{ '--fill': progress + '%' }"
              aria-label="播放进度"
              @input="onSeek"
            />
            <span class="time num faint">{{ fmtDuration(player.duration) }}</span>
          </div>
          <div class="np-controls">
            <button type="button" class="icon-btn" :class="{ on: player.mode !== 'loop' }" :title="mode.label" @click="player.cycleMode()">
              <Icon :name="mode.icon" />
            </button>
            <button type="button" class="icon-btn" title="上一首" aria-label="上一首" @click="player.skip(-1)">
              <Icon name="prev" filled />
            </button>
            <button type="button" class="play" :title="player.playing ? '暂停' : '播放'" aria-label="播放暂停" @click="player.togglePlay()">
              <Icon :name="player.playing ? 'pause' : 'play'" :size="20" :filled="!player.playing" />
            </button>
            <button type="button" class="icon-btn" title="下一首" aria-label="下一首" @click="player.skip(1)">
              <Icon name="next" filled />
            </button>
            <button
              type="button"
              class="icon-btn"
              :class="{ on: player.queueOpen }"
              title="播放队列"
              aria-label="播放队列"
              @click="player.queueOpen = !player.queueOpen"
            >
              <Icon name="queue" />
            </button>
            <button
              type="button"
              class="icon-btn fav"
              :class="{ on: song && lib.isSaved(song) }"
              :title="song && lib.isSaved(song) ? '已收藏 · 添加到其他歌单' : '添加到歌单'"
              aria-label="收藏"
              @click="song && lib.openMenu(song, $event)"
            >
              <Icon name="heart" :filled="!!(song && lib.isSaved(song))" />
            </button>
          </div>
          <label v-if="desktopTools" class="np-volume" title="音量">
            <Icon name="volume" />
            <input v-model.number="player.volume" type="range" min="0" max="1" step="0.01" :style="{ '--fill': player.volume * 100 + '%' }" aria-label="音量" />
          </label>
        </div>

        <div class="np-dock-end">
          <button
            type="button"
            class="btn ghost sm"
            :title="layout === 'cover' ? '切换为纯歌词' : '切换为封面+歌词'"
            @click="toggleLayout"
          >
            {{ layoutLabel }}
          </button>
        </div>
      </footer>
    </section>
  </Transition>
</template>

<style scoped>
.now-playing {
  /*
   * One unit that grows with the window, so a full-screen view keeps the proportions of the
   * reference window (1200×780: --u = 12px, cover 360px, lyrics 20px). 1.54 = 1200 / 780.
   */
  --u: min(1vw, 1.54vh);
  position: fixed;
  inset: 0;
  z-index: 25;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: var(--bg);
  color: var(--text);
}
.close {
  position: absolute;
  top: calc(16px + var(--safe-top));
  right: calc(16px + var(--safe-right));
  z-index: 2;
}
.np-stage {
  position: relative;
  flex: 1;
  min-height: 0;
  display: flex;
  padding: 48px 24px 0;
}
.now-playing.layout-cover .np-stage {
  display: grid;
  grid-template-columns: minmax(260px, 40%) 1fr;
  gap: calc(3.4 * var(--u));
  padding: 48px calc(4 * var(--u)) 0;
  align-items: stretch;
}
.np-left {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  min-width: 0;
}
.np-cover {
  width: calc(30 * var(--u));
  aspect-ratio: 1;
  border-radius: var(--r-card);
  object-fit: cover;
  background: var(--press);
}
.np-cover.placeholder {
  display: block;
}
.np-cover-title {
  margin: calc(1.7 * var(--u)) 0 4px;
  max-width: 100%;
  font-size: max(var(--fs-xl), calc(1.85 * var(--u)));
  font-weight: 500;
  text-align: center;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.np-cover-artist {
  margin: 0;
  color: var(--text-2);
  text-align: center;
  font-size: max(var(--fs-s), calc(1.1 * var(--u)));
}
.np-plat {
  color: var(--text-3);
}
.np-lyrics {
  position: relative;
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
}
.now-playing.layout-cover .np-lyrics {
  align-items: stretch;
}
.np-lyrics ul {
  list-style: none;
  margin: 0;
  padding: 42vh 0 36vh;
  width: min(720px, 100%);
  height: 100%;
  overflow-y: auto;
  text-align: center;
  scrollbar-width: none;
  mask-image: linear-gradient(to bottom, transparent, #000 16%, #000 78%, transparent);
}
.now-playing.layout-cover .np-lyrics ul {
  width: 100%;
  text-align: left;
  padding-left: 8px;
}
.np-lyrics ul::-webkit-scrollbar {
  display: none;
}
.np-lyrics li {
  padding: 0.5em 16px;
  font-size: max(20px, calc(2 * var(--u)));
  line-height: 1.45;
  font-weight: 500;
  color: var(--text-3);
  cursor: pointer;
  transition: color var(--slow) var(--ease), transform var(--slow) var(--ease);
}
.now-playing.layout-cover .np-lyrics li {
  font-size: max(18px, calc(1.67 * var(--u)));
  transform-origin: left center; /* left-aligned: grow rightwards, don't jut out to the left */
}
.np-lyrics li:hover {
  color: var(--text-2);
}
.np-lyrics li.past {
  color: var(--text-3);
  opacity: 0.7;
}
.np-lyrics li.active {
  color: var(--lyric-now);
  font-weight: 600;
  transform: scale(1.03);
}
.np-source {
  position: absolute;
  top: 0;
  left: 50%;
  z-index: 1;
  transform: translateX(-50%);
  margin: 0;
  padding: 4px 12px;
  border-radius: var(--r-full);
  background: var(--raised);
  border: var(--border-w) solid var(--line);
  font-size: var(--fs-xs);
  color: var(--text-2);
  white-space: nowrap;
  max-width: min(640px, 90vw);
  overflow: hidden;
  text-overflow: ellipsis;
}
.now-playing.layout-cover .np-source {
  left: 8px;
  transform: none;
}
.np-hint {
  font-size: var(--fs-m);
}
.state.compact {
  padding: 24px;
}
.np-dock {
  display: grid;
  grid-template-columns: minmax(140px, 1fr) minmax(260px, 420px) minmax(140px, 1fr);
  align-items: center;
  gap: 16px;
  padding: 16px calc(28px + var(--safe-right)) calc(22px + var(--safe-bottom)) calc(28px + var(--safe-left));
  border-top: var(--border-w) solid var(--line);
  position: relative;
  z-index: 2;
  background: var(--bg);
}
.np-dock-end {
  display: flex;
  justify-content: flex-end;
}
.np-meta {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
}
.np-thumb {
  width: 48px;
  height: 48px;
  border-radius: var(--r-s);
  object-fit: cover;
  background: var(--press);
  flex-shrink: 0;
}
.np-thumb.placeholder {
  display: block;
}
.np-meta-text {
  min-width: 0;
}
.np-title {
  font-size: var(--fs-s);
  font-weight: 500;
}
.np-artist {
  margin-top: 2px;
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.np-transport {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
}
.np-progress {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
}
.np-progress input[type="range"] {
  flex: 1;
}
.np-progress .time {
  font-size: var(--fs-xs);
  min-width: 2.4em;
}
.np-controls {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
}
.np-volume {
  display: none;
  align-items: center;
  gap: 8px;
  width: 100%;
  color: var(--text-2);
}
.np-volume input {
  flex: 1;
  min-width: 0;
}
.play {
  display: grid;
  place-items: center;
  width: 44px;
  height: 44px;
  margin: 0 4px;
  border: 0;
  border-radius: 50%;
  background: var(--text);
  color: var(--surface);
  cursor: pointer;
  transition: transform var(--fast) var(--ease);
}
.play:hover {
  transform: scale(1.06);
}
.play:active {
  transform: scale(0.96);
}
.np-enter-active,
.np-leave-active {
  transition: opacity var(--slow) var(--ease), transform var(--slow) var(--ease);
}
.np-enter-from,
.np-leave-to {
  opacity: 0;
  transform: translateY(24px);
}
@media (max-width: 640px) {
  .np-stage {
    padding-top: calc(56px + var(--safe-top));
    overflow: hidden;
  }
  .np-lyrics ul {
    padding-bottom: 12px;
    mask-image: linear-gradient(to bottom, transparent, #000 12%, #000 100%);
  }
  .now-playing.layout-cover .np-stage {
    grid-template-columns: 1fr;
    padding: calc(56px + var(--safe-top)) 16px 0;
    gap: 12px;
  }
  .np-left {
    display: none;
  }
  .np-dock {
    grid-template-columns: 1fr;
    padding: 8px calc(12px + var(--safe-right)) calc(12px + var(--safe-bottom)) calc(12px + var(--safe-left));
  }
  .np-dock-end {
    justify-content: center;
  }
  .np-controls {
    flex-wrap: wrap;
  }
  .np-volume {
    display: flex;
  }
  .np-lyrics li {
    font-size: 18px;
    padding-left: 8px;
    padding-right: 8px;
  }
}
</style>
