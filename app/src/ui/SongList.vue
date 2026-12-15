<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { coverSrc, fmtDuration, type MergedSong, type Song } from "../api";
import { desktopDownloadTools, openExternal } from "../platform";
import { platformInfos, platformLabel } from "../platforms";
import { useBlacklistStore } from "../stores/blacklist";
import { useDownloadsStore } from "../stores/downloads";
import { useLibraryStore } from "../stores/library";
import { usePlayerStore } from "../stores/player";
import { useAnchored } from "../composables/useAnchored";
import type { QueueOrigin } from "../utils/queue";
import Icon from "./Icon.vue";
import { rowClickPlays } from "./songRow";
import { openVersionPicker } from "./versionPickerState";

const props = defineProps<{
  songs: Song[] | MergedSong[];
  /** Merged search rows: list every platform the song was found on. */
  showSources?: boolean;
  /** Offer "移除" (user playlists). */
  removable?: boolean;
  /** Offer "加入黑名单" (search results). */
  bannable?: boolean;
  /** Shown instead of the list when it is empty. */
  empty?: string;
  /** `source:id` of rows to highlight briefly (an agent just added or moved them). */
  flash?: string[];
  /** `source:id` of rows drawn struck through while they fade out (an agent just removed them). */
  struck?: string[];
  /** Scroll this row into view when it changes (use focusTick to refocus the same key). */
  focusKey?: string;
  focusTick?: number;
  /** Where this list comes from (a chart, a playlist, a conversation). Playing a row files the queue under it. */
  origin?: QueueOrigin;
  /** This list is the play queue itself: a click jumps to the song and leaves the queue's groups alone. */
  inQueue?: boolean;
}>();
const rowKey = (s: Song) => `${s.source}:${s.id}`;
const flashSet = computed(() => new Set(props.flash ?? []));
const struckSet = computed(() => new Set(props.struck ?? []));
const emit = defineEmits<{ remove: [song: Song] }>();

const player = usePlayerStore();
const lib = useLibraryStore();
const downloads = useDownloadsStore();
const blacklist = useBlacklistStore();

/* Only the rows near the viewport are rendered; the page's scroller (.main) drives the window. */
const ROW = 52;
const OVERSCAN = 12;
const root = ref<HTMLElement>();
const range = ref({ start: 0, end: 60 });
let scroller: HTMLElement | null = null;
function measure() {
  if (!root.value || !scroller) return;
  const top = scroller.getBoundingClientRect().top - root.value.getBoundingClientRect().top; // px of the list scrolled past
  const start = Math.max(0, Math.floor(top / ROW) - OVERSCAN);
  const end = start + Math.ceil(scroller.clientHeight / ROW) + OVERSCAN * 2;
  if (start !== range.value.start || end !== range.value.end) range.value = { start, end };
}
onMounted(() => {
  scroller = root.value?.closest<HTMLElement>("[data-song-scroll]") ?? root.value?.closest<HTMLElement>(".main") ?? null;
  scroller?.addEventListener("scroll", measure, { passive: true });
  window.addEventListener("resize", measure);
  window.addEventListener("keydown", onMenuKey);
  measure();
});
// A different list in the same place (another tab, another chart) changes what is in view.
watch(() => props.songs.length, measure, { flush: "post" });

function scrollToKey(key: string) {
  if (!key || !root.value || !scroller) return;
  const idx = props.songs.findIndex((s) => rowKey(s) === key);
  if (idx < 0) return;
  // Row top in the scroller's content coordinates (the list may sit below a header in the same scroller).
  const past = scroller.getBoundingClientRect().top - root.value.getBoundingClientRect().top; // px of the list above the viewport
  const rowTop = scroller.scrollTop - past + idx * ROW;
  const view = scroller.scrollTop;
  if (rowTop >= view && rowTop + ROW <= view + scroller.clientHeight) return; // already in view
  const center = rowTop - scroller.clientHeight / 2 + ROW / 2;
  const behavior = window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth";
  scroller.scrollTo({ top: Math.max(0, center), behavior });
  measure();
}

watch(
  () => [props.focusKey, props.focusTick, props.songs.length] as const,
  ([key]) => {
    if (!key) return;
    requestAnimationFrame(() => scrollToKey(key));
  },
  { flush: "post" },
);

onBeforeUnmount(() => {
  scroller?.removeEventListener("scroll", measure);
  window.removeEventListener("resize", measure);
  window.removeEventListener("keydown", onMenuKey);
});
const rows = computed(() => {
  const start = Math.min(range.value.start, Math.max(0, props.songs.length - 1));
  return props.songs.slice(start, range.value.end).map((song, i) => ({ song, index: start + i }));
});
const padTop = computed(() => (rows.value[0]?.index ?? 0) * ROW);
const padBottom = computed(() => Math.max(0, props.songs.length - (rows.value.at(-1)?.index ?? -1) - 1) * ROW);

/** A merged row plays/downloads its first playable version. */
function pick(row: Song): Song {
  const m = row as MergedSong;
  if (!Array.isArray(m.sources)) return row;
  return m.sources.find((x) => x.playable !== false) ?? m.sources[0] ?? row;
}
const playList = () => props.songs.map(pick);
const play = (index: number) => {
  if (props.inQueue) {
    player.jumpTo(index);
    return;
  }
  player.setQueue(playList(), index, true, props.origin);
};
const isCurrent = (row: Song) => {
  const cur = player.currentSong;
  const s = pick(row);
  return !!cur && cur.id === s.id && cur.source === s.source;
};
const isLocked = (row: Song) => row.playable === false;

function platforms(row: Song): string[] {
  const m = row as MergedSong;
  if (props.showSources && m.platforms?.length) return m.platforms;
  return [row.platform || row.source];
}
function linkOf(row: Song) {
  const m = row as MergedSong;
  return (Array.isArray(m.sources) && m.sources.find((s) => s.link)?.link) || row.link;
}

function dl(row: Song) {
  const t = downloads.taskForSong(pick(row));
  const state = !t ? "idle" : t.status === "done" ? "done" : t.status === "error" ? "error" : "active";
  return { task: t, state, pct: Math.round((t?.progress || 0) * 100) } as const;
}
/** Some platforms refuse hot-linked covers; show the placeholder tile instead of a broken image. */
const hideBroken = (e: Event) => ((e.target as HTMLImageElement).style.opacity = "0");
const dlTitle = {
  idle: "下载",
  active: "下载中",
  done: desktopDownloadTools() ? "已下载 · 在 Finder 中显示" : "已下载",
  error: "下载失败 · 点击重试",
} as const;
/** Songs of a source without downloads (本地音乐: the file is already here) get no download button. */
function canDownload(row: Song) {
  const song = pick(row);
  const id = song.platform || song.source;
  if (id === "local") return false; // also before /api/platforms has loaded
  return platformInfos.find((p) => p.id === id)?.caps.download !== false;
}
function onDownload(row: Song) {
  const { task, state } = dl(row);
  if (state === "done" && task?.path && desktopDownloadTools()) void downloads.reveal(task.path);
  else if (state === "error" && task) void downloads.retry(task.id);
  else if (state === "idle") void downloads.enqueue(pick(row));
}

/** Same width as the phone layout in styles/base.css. Gesture follows that chrome, not pointer: coarse. */
const NARROW_MQ = "(max-width: 640px)";
/**
 * 「更多」: on a phone a bottom sheet; anywhere else (a narrow list such as the Agent
 * workspace) a menu pinned to the button that opened it (see useAnchored).
 */
const menu = ref<{ song: Song; index: number; anchor: HTMLElement; sheet: boolean } | null>(null);
const menuBox = ref<HTMLElement>();
const menuAnchor = computed(() => (menu.value && !menu.value.sheet ? menu.value.anchor : null));
const { style: menuStyle } = useAnchored(menuAnchor, menuBox, () => (menu.value = null));
const menuLink = computed(() => (menu.value ? linkOf(menu.value.song) || "" : ""));
const menuDl = computed(() => (menu.value ? dlTitle[dl(menu.value.song).state] : ""));
function openRowMenu(song: Song, index: number, e: MouseEvent) {
  const anchor = e.currentTarget as HTMLElement;
  // The same button again closes it.
  if (menu.value?.anchor === anchor) {
    menu.value = null;
    return;
  }
  menu.value = { song, index, anchor, sheet: window.matchMedia(NARROW_MQ).matches };
}
function closeRowMenu() {
  menu.value = null;
}
function act(fn: (song: Song, index: number, anchor: HTMLElement) => void) {
  const m = menu.value;
  if (!m) return;
  menu.value = null;
  fn(m.song, m.index, m.anchor);
}
function onRowClick(index: number, e: MouseEvent) {
  if (rowClickPlays(window.matchMedia(NARROW_MQ).matches, e.target)) play(index);
}
function onMenuKey(e: KeyboardEvent) {
  if (e.key === "Escape") menu.value = null;
}
</script>

<template>
  <div ref="root" class="songs" role="list">
    <div :style="{ height: padTop + 'px' }" />
    <div
      v-for="{ song, index } in rows"
      :key="`${song.source}:${song.id}:${index}`"
      class="row"
      :class="{ current: isCurrent(song), locked: isLocked(song), flash: flashSet.has(rowKey(song)), struck: struckSet.has(rowKey(song)) }"
      role="listitem"
      tabindex="0"
      @click="onRowClick(index, $event)"
      @dblclick="play(index)"
      @keydown.enter.self="play(index)"
    >
      <button type="button" class="lead" :aria-label="`播放 ${song.name}`" tabindex="-1" @click="play(index)">
        <span class="idx num">{{ index + 1 }}</span>
        <Icon :name="isCurrent(song) && player.playing ? 'volume' : 'play'" :size="16" :filled="!isCurrent(song)" class="go" />
      </button>
      <img v-if="coverSrc(song.cover)" :src="coverSrc(song.cover)" alt="" class="cover" loading="lazy" decoding="async" referrerpolicy="no-referrer" @error="hideBroken" />
      <div v-else class="cover" />
      <div class="main-col">
        <div class="name ellipsis" :title="song.name">
          {{ song.name }}
          <span v-if="isLocked(song)" class="tag warn" title="当前平台无权播放，播放时会跳过并记入待映射">{{ song.vip || song.is_vip ? "VIP" : "无权" }}</span>
        </div>
        <div class="artist ellipsis" :title="song.artist">{{ song.artist || "未知歌手" }}</div>
      </div>
      <div class="album ellipsis muted" :title="song.album">{{ song.album }}</div>
      <div class="plats">
        <span v-for="p in platforms(song)" :key="p" class="tag">{{ platformLabel(p) }}</span>
      </div>
      <div class="actions">
        <button type="button" class="icon-btn" title="换版本" @click="openVersionPicker(pick(song))"><Icon name="swap" /></button>
        <button type="button" class="icon-btn" title="下一首播放" @click="player.enqueueNext(pick(song), origin)"><Icon name="play-next" /></button>
        <button
          type="button"
          class="icon-btn fav"
          :class="{ on: lib.isSaved(song) }"
          :title="lib.isSaved(song) ? '已收藏 · 添加到其他歌单' : '添加到歌单'"
          @click="lib.openMenu(pick(song), $event)"
        >
          <Icon name="heart" :filled="lib.isSaved(song)" />
        </button>
        <span v-if="canDownload(song)">
          <button
            type="button"
            class="icon-btn dl"
            :class="dl(song).state"
            :title="dlTitle[dl(song).state]"
            @click="onDownload(song)"
          >
          <span v-if="dl(song).state === 'active'" class="pct num">{{ dl(song).pct }}</span>
          <Icon v-else :name="dl(song).state === 'done' ? 'check' : dl(song).state === 'error' ? 'retry' : 'download'" />
          </button>
        </span>
        <span v-else class="icon-btn slot" aria-hidden="true" />
        <button v-if="linkOf(song)" type="button" class="icon-btn" title="在浏览器打开原页面" @click="openExternal(linkOf(song)!)"><Icon name="link" /></button>
        <!-- Keep the slot so every row's buttons line up. -->
        <span v-else class="icon-btn slot" aria-hidden="true" />
        <button v-if="bannable" type="button" class="icon-btn danger" title="加入黑名单：不再出现在搜索结果和替代来源里" @click="blacklist.addSong(pick(song))"><Icon name="ban" /></button>
        <button v-if="removable" type="button" class="icon-btn danger" title="从歌单移除" @click="emit('remove', song)"><Icon name="trash" /></button>
      </div>
      <div class="dur num faint">{{ song.duration ? fmtDuration(song.duration) : "" }}</div>
      <button
        type="button"
        class="icon-btn more"
        :class="{ open: menu?.index === index }"
        aria-label="更多操作"
        aria-haspopup="menu"
        :aria-expanded="menu?.index === index"
        @click.stop="openRowMenu(song, index, $event)"
      >
        <Icon name="more" />
      </button>
    </div>
    <div :style="{ height: padBottom + 'px' }" />
    <div v-if="!songs.length" class="state">{{ empty ?? "没有歌曲" }}</div>
  </div>
  <Teleport to="body">
    <div v-if="menu" :class="menu.sheet ? 'scrim' : 'layer'" @click.self="closeRowMenu">
      <div
        ref="menuBox"
        :class="menu.sheet ? 'dialog' : 'menu row-menu'"
        :role="menu.sheet ? 'dialog' : 'menu'"
        :aria-modal="menu.sheet || undefined"
        :aria-label="`${menu.song.name} 的操作`"
        :style="menu.sheet ? undefined : menuStyle"
        @click.stop
      >
        <template v-if="menu.sheet">
          <h2 class="ellipsis">{{ menu.song.name }}</h2>
          <p class="muted ellipsis">{{ menu.song.artist || "未知歌手" }}</p>
        </template>
        <div v-else class="menu-title ellipsis">{{ menu.song.name }}<span class="faint"> · {{ menu.song.artist || "未知歌手" }}</span></div>
        <div class="sheet-actions">
          <button type="button" class="menu-item" role="menuitem" @click="act((_song, index) => play(index))"><Icon name="play" class="mi-icon" />播放</button>
          <button type="button" class="menu-item" role="menuitem" @click="act((song) => player.enqueueNext(pick(song), origin))"><Icon name="play-next" class="mi-icon" />下一首播放</button>
          <button type="button" class="menu-item" role="menuitem" @click="act((song) => openVersionPicker(pick(song)))"><Icon name="swap" class="mi-icon" />换版本</button>
          <button type="button" class="menu-item" role="menuitem" @click="act((song, _index, anchor) => lib.openMenu(pick(song), anchor))">
            <Icon name="heart" class="mi-icon" />{{ lib.isSaved(menu.song) ? "已收藏 · 添加到其他歌单" : "添加到歌单" }}
          </button>
          <button v-if="canDownload(menu.song)" type="button" class="menu-item" role="menuitem" @click="act((song) => onDownload(song))">
            <Icon name="download" class="mi-icon" />{{ menuDl }}
          </button>
          <hr class="mi-sep" />
          <button v-if="menuLink" type="button" class="menu-item" role="menuitem" @click="act((song) => { const link = linkOf(song); if (link) openExternal(link); })">
            <Icon name="link" class="mi-icon" />在浏览器打开原页面
          </button>
          <button v-if="bannable" type="button" class="menu-item danger" role="menuitem" @click="act((song) => blacklist.addSong(pick(song)))"><Icon name="ban" class="mi-icon" />加入黑名单</button>
          <button v-if="removable" type="button" class="menu-item danger" role="menuitem" @click="act((song) => emit('remove', song))"><Icon name="trash" class="mi-icon" />从歌单移除</button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
/* Narrow containers (the Agent workspace) get the phone row, whatever the window width. */
.songs {
  container-type: inline-size;
}
/*
 * Every row is its own grid, so no column may size to its content: platform tags and the
 * action buttons get the same width in every row, or the columns drift row by row.
 */
.row {
  display: grid;
  grid-template-columns: 32px 36px minmax(0, 5fr) minmax(0, 3fr) minmax(0, 2fr) auto 44px;
  align-items: center;
  gap: 12px;
  height: 52px;
  padding: 0 10px;
  border-radius: calc(var(--r-s) + 4px);
  transition: background var(--fast) var(--ease);
}
.row:hover,
.row:focus-within {
  background: var(--hover);
}
.row:focus-visible {
  outline-offset: -2px;
}
.lead {
  display: grid;
  place-items: center;
  height: 32px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--text-3);
  cursor: pointer;
}
.lead .go {
  display: none;
  color: var(--text);
}
.row:hover .idx,
.row:focus-within .idx,
.row.current .idx {
  display: none;
}
.row:hover .go,
.row:focus-within .go,
.row.current .go {
  display: block;
}
.row.current .go,
.row.current .name {
  color: var(--accent);
}
.cover {
  width: 36px;
  height: 36px;
  border-radius: var(--r-s);
  background: var(--select);
  object-fit: cover;
}
.name {
  font-weight: 500;
}
.artist {
  color: var(--text-3);
  font-size: var(--fs-s);
}
.locked .name,
.locked .artist {
  color: var(--text-3);
}
.plats {
  display: flex;
  gap: 4px;
  min-width: 0;
  overflow: hidden;
  /* Too many tags for the column fade out instead of being cut mid-word. */
  mask-image: linear-gradient(to right, #000 calc(100% - 24px), transparent);
}
.plats .tag {
  flex: none;
}
.slot {
  visibility: hidden;
  pointer-events: none;
}
.actions {
  display: flex;
  gap: 2px;
  opacity: 0;
  transition: opacity var(--fast) var(--ease);
}
.row:hover .actions,
.row:focus-within .actions {
  opacity: 1;
}
/* A saved heart and a download in progress or finished stay visible without hovering. */
.actions:has(.on, .active, .done, .error) {
  opacity: 1;
}
.row:not(:hover):not(:focus-within) .actions .icon-btn:not(.on, .active, .done, .error) {
  visibility: hidden;
}
.dl.done {
  color: var(--ok);
}
.dl.error {
  color: var(--danger);
}
.pct {
  color: var(--accent);
  font-size: 11px;
  font-weight: 600;
}
.dur {
  text-align: right;
}
.row.flash {
  animation: row-flash var(--flash-ms) var(--ease) both;
}
.row.struck {
  pointer-events: none;
  animation: row-out var(--flash-ms) var(--ease) both;
}
.row.struck .name,
.row.struck .artist {
  text-decoration: line-through;
  text-decoration-color: var(--danger);
}
@keyframes row-flash {
  0% {
    opacity: 0;
    transform: translateY(-4px);
    background: var(--flash);
  }
  12% {
    opacity: 1;
    transform: none;
    background: var(--flash);
  }
  70% {
    background: var(--flash);
  }
  100% {
    background: transparent;
  }
}
@keyframes row-out {
  0%,
  55% {
    opacity: 1;
    background: var(--danger-soft);
  }
  100% {
    opacity: 0;
    background: transparent;
  }
}
.more {
  display: none;
}
.dialog .sheet-actions {
  display: grid;
  margin-top: 8px;
}
/* The phone's sheet reads like Fastctx's: an icon before each action, groups apart by a rule.
   The desktop menu by the button stays words only. */
.mi-icon,
.mi-sep {
  display: none;
}
.dialog .mi-icon {
  display: block;
  flex: none;
  margin-right: 8px;
  color: var(--text-2);
}
.dialog .menu-item.danger .mi-icon {
  color: inherit;
}
.dialog .mi-sep {
  display: block;
  margin: 6px 10px;
  border: 0;
  border-top: var(--border-w) solid var(--line);
}
/* Desktop: no scrim, just the menu by the button. */
.layer {
  display: contents;
}
.row-menu {
  width: 220px;
  min-width: 0;
}
.menu-title {
  padding: 6px 10px 4px;
  color: var(--text);
  font-size: var(--fs-xs);
  font-weight: 500;
}
.more.open {
  background: var(--select);
  color: var(--text);
}
.menu-item.danger {
  color: var(--danger);
}
@container (max-width: 520px) {
  .row {
    grid-template-columns: 36px 36px minmax(0, 1fr) auto 30px;
    gap: 8px;
    padding: 0 4px;
  }
  .album,
  .plats,
  .actions,
  .idx {
    display: none;
  }
  .more {
    display: inline-grid;
  }
  .lead .go {
    display: block;
  }
}
@media (max-width: 640px) {
  .row {
    grid-template-columns: 44px 36px minmax(0, 1fr) 44px;
    gap: 8px;
    padding: 0 4px;
  }
  .album,
  .plats,
  .dur,
  .actions {
    display: none;
  }
  .more {
    display: inline-grid;
  }
  .lead {
    height: 44px;
  }
  .idx {
    display: none;
  }
  .lead .go {
    display: block;
  }
}
</style>
