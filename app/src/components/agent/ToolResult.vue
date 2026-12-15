<script setup lang="ts">
import { computed, nextTick, ref } from "vue";
import { coverSrc, type Song } from "../../api";
import { platformLabel } from "../../platforms";
import { useLibraryStore } from "../../stores/library";
import { usePlayerStore } from "../../stores/player";
import { useWorkspaceStore } from "../../stores/workspace";
import Collapse from "../../ui/Collapse.vue";
import Icon from "../../ui/Icon.vue";
import SongList from "../../ui/SongList.vue";
import type { ToolItem } from "../../utils/agentStream";
import { REF_TOOLS, collectionTarget, refCount, resultView, songPicks, type CollectionRow } from "../../utils/resultView";

/** A finished, successful step's result, readable. JSON lives only in the step's 「原始结果」. */
const props = defineProps<{ step: ToolItem; songs?: Song[] }>();
const lib = useLibraryStore();
const ws = useWorkspaceStore();
const player = usePlayerStore();
const SONGS_SHOWN = 5;
const ROWS_SHOWN = 6;
const more = ref(false);
const lyricsOpen = ref(false);
const lyricsBtn = ref<HTMLButtonElement | null>(null);

const view = computed(() =>
  resultView(props.step.name, props.step.arguments, props.step.result, {
    platform: platformLabel,
    playlist: (id) => {
      const p = lib.find(id);
      return p ? { name: p.name, cover: p.songs.find((s) => s.cover)?.cover } : undefined;
    },
  }),
);
const note = computed(() => {
  const r = props.step.result;
  const n = r && typeof r === "object" ? (r as { note?: unknown }).note : undefined;
  return typeof n === "string" ? n : "";
});
const shownSongs = computed(() => (props.songs && !more.value ? props.songs.slice(0, SONGS_SHOWN) : (props.songs ?? [])));
const rows = computed<CollectionRow[]>(() => {
  const v = view.value;
  if (v.kind !== "collections") return [];
  return more.value ? v.rows : v.rows.slice(0, ROWS_SHOWN);
});
const hiddenRows = computed(() => (view.value.kind === "collections" ? view.value.rows.length - ROWS_SHOWN : 0));
const picks = computed(() => (REF_TOOLS.has(props.step.name) ? songPicks(props.songs, 5) : { lines: [], more: 0 }));
const pickTotal = computed(() => refCount(props.step.arguments));
const kindIcon = computed(() => {
  const v = view.value;
  if (v.kind !== "collections") return "heart" as const;
  return v.what === "toplist" ? ("chart" as const) : v.what === "album" ? ("grid" as const) : ("heart" as const);
});

function subOf(row: CollectionRow): string {
  const v = view.value;
  if (v.kind !== "collections") return "";
  if (v.what === "mine") return "我的歌单";
  return [row.sub, platformLabel(row.platform)].filter(Boolean).join(" · ");
}
function openRow(row: CollectionRow) {
  const v = view.value;
  if (v.kind !== "collections") return;
  const t = collectionTarget(v.what, row);
  if (t.tab === "toplists") ws.openToplist(t.platform, t.id);
  else if (t.tab === "playlists") ws.openMine(t.id);
  else
    ws.openCollection({
      kind: t.kind,
      platform: t.platform,
      id: t.id,
      name: row.name,
      ...(row.cover ? { cover: row.cover } : {}),
      ...(row.sub ? { sub: row.sub } : {}),
      ...(row.count ? { count: row.count } : {}),
    });
}
function closeLyrics() {
  lyricsOpen.value = false;
  void nextTick(() => lyricsBtn.value?.scrollIntoView({ block: "nearest" }));
}
const hideBroken = (e: Event) => ((e.target as HTMLImageElement).style.opacity = "0");
const DL_ICON: Record<string, "check" | "alert" | "clock" | "download"> = { done: "check", error: "alert", queued: "clock", running: "download" };
</script>

<template>
  <div class="res" :class="view.kind">
    <!-- songs (search, charts, playlists, albums, recent) -->
    <template v-if="view.kind === 'songs' || view.kind === 'nowplaying'">
      <p v-if="view.kind === 'nowplaying'" class="np">
        <Icon name="play" :size="13" filled class="np-i" /><span class="np-t">{{ view.text }}</span><span v-if="view.detail" class="faint">{{ view.detail }}</span>
      </p>
      <div v-if="songs === undefined" class="skeleton"><i /><i /><i /></div>
      <p v-else-if="!songs.length && view.kind === 'songs'" class="muted">没有可播放的歌曲</p>
      <template v-else-if="songs.length">
        <SongList :songs="shownSongs" />
        <button v-if="songs.length > SONGS_SHOWN" type="button" class="quiet more-btn" @click="more = !more">
          <Icon :name="more ? 'up' : 'down'" :size="12" />{{ more ? `收起到前 ${SONGS_SHOWN} 首` : `展开其余 ${songs.length - SONGS_SHOWN} 首` }}
        </button>
      </template>
      <p v-if="note" class="muted small">{{ note }}</p>
    </template>

    <!-- playlists, albums, charts, my playlists -->
    <template v-else-if="view.kind === 'collections'">
      <p v-if="!view.rows.length" class="muted">{{ view.empty }}</p>
      <ul v-else class="cols">
        <li v-for="row in rows" :key="row.platform + ':' + row.id">
          <button type="button" class="col-row" :title="`在音乐区打开「${row.name}」`" @click="openRow(row)">
            <span class="cv">
              <img v-if="coverSrc(row.cover)" :src="coverSrc(row.cover)" alt="" loading="lazy" referrerpolicy="no-referrer" @error="hideBroken" />
              <Icon v-else :name="kindIcon" :size="16" />
            </span>
            <span class="tx">
              <span class="nm ellipsis">{{ row.name }}</span>
              <span class="sb ellipsis">{{ subOf(row) }}</span>
            </span>
            <span v-if="row.count" class="ct num">{{ row.count }} 首</span>
            <Icon name="chevron" :size="14" class="go" />
          </button>
        </li>
      </ul>
      <button v-if="hiddenRows > 0" type="button" class="quiet more-btn" @click="more = !more">
        <Icon :name="more ? 'up' : 'down'" :size="12" />{{ more ? `收起到前 ${ROWS_SHOWN} 个` : `展开其余 ${hiddenRows} 个` }}
      </button>
      <p v-if="view.note" class="muted small">{{ view.note }}</p>
    </template>

    <!-- platforms -->
    <div v-else-if="view.kind === 'platforms'" class="plats">
      <p v-if="!view.rows.length" class="muted">没有启用的平台</p>
      <span v-for="p in view.rows" :key="p.id" class="plat">
        <strong>{{ p.name }}</strong><span class="faint">{{ p.caps.join(" · ") || "—" }}</span>
      </span>
    </div>

    <!-- downloads -->
    <template v-else-if="view.kind === 'downloads'">
      <p v-if="!view.rows.length" class="muted">{{ view.empty }}</p>
      <ul v-else class="dls">
        <li v-for="(d, i) in view.rows" :key="d.id || i" class="dl" :class="d.status">
          <Icon :name="DL_ICON[d.status] ?? 'download'" :size="14" class="dl-i" />
          <span class="dl-t ellipsis">{{ d.title }}</span>
          <span class="dl-s">{{ d.label }}</span>
          <i v-if="d.progress !== undefined" class="dl-bar" :style="{ '--p': d.progress + '%' }" />
        </li>
      </ul>
    </template>

    <!-- lyrics -->
    <template v-else-if="view.kind === 'lyrics'">
      <p v-if="view.empty" class="muted">{{ view.empty }}</p>
      <template v-else>
        <blockquote v-if="!lyricsOpen" class="lyr-pre">
          <span v-for="(l, i) in view.preview" :key="i">{{ l }}</span>
        </blockquote>
        <button ref="lyricsBtn" type="button" class="quiet more-btn" :aria-expanded="lyricsOpen" @click="lyricsOpen = !lyricsOpen">
          <Icon :name="lyricsOpen ? 'up' : 'lyrics'" :size="12" />{{ lyricsOpen ? "收起歌词" : "展开全部歌词" }}
        </button>
        <Collapse :open="lyricsOpen">
          <pre class="lyrics">{{ view.text }}</pre>
          <button type="button" class="quiet more-btn" @click="closeLyrics"><Icon name="up" :size="12" />收起歌词</button>
        </Collapse>
      </template>
    </template>

    <!-- find_songs: what was asked for → what was found -->
    <template v-else-if="view.kind === 'finds'">
      <table class="finds">
        <thead>
          <tr>
            <th scope="col">要找的</th>
            <th scope="col">找到的</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(row, i) in view.rows" :key="i" :class="row.status">
            <td class="fq">{{ row.query }}</td>
            <td class="fs">
              <button v-if="row.song" type="button" class="quiet f-play" :title="`播放「${row.line}」`" @click="player.playNow(row.song)">
                <Icon name="play" :size="11" filled />
              </button>
              <span class="fl">{{ row.line }}</span>
              <span v-if="row.platform" class="faint fp">{{ row.platform }}</span>
              <span v-if="row.status === 'unsure'" class="ftag">待核对</span>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-if="view.missing" class="muted small">找到 {{ view.found }} / {{ view.rows.length }} 首，{{ view.missing }} 首没找到</p>
    </template>

    <!-- what a write did -->
    <div v-else-if="view.kind === 'receipt'" class="rcpt">
      <span class="ri"><Icon :name="view.icon" :size="15" /></span>
      <div class="rb">
        <p class="rt">{{ view.text }}</p>
        <p v-if="view.detail" class="rd">{{ view.detail }}</p>
        <ol v-if="picks.lines.length" class="rp">
          <li v-for="(l, i) in picks.lines" :key="i">{{ l }}</li>
          <li v-if="picks.more" class="faint">等 {{ pickTotal }} 首</li>
        </ol>
      </div>
    </div>

    <!-- show_songs is drawn as a card in the reply; this is only reached from an odd stored row -->
    <p v-else-if="view.kind === 'showcase'" class="muted">歌曲清单显示在对话里</p>

    <!-- a tool nobody wrote a view for: its fields, not JSON -->
    <dl v-else class="kv">
      <template v-for="[k, v] in view.rows" :key="k">
        <dt>{{ k }}</dt>
        <dd>{{ v }}</dd>
      </template>
      <dd v-if="!view.rows.length" class="muted">已完成</dd>
    </dl>
  </div>
</template>

<style scoped>
.res {
  min-width: 0;
}
.res p {
  margin: 0 0 6px;
  user-select: text;
}
.small {
  font-size: var(--fs-xs);
}
.more-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-height: 28px;
  margin-top: 2px;
  font-size: var(--fs-xs);
}
.skeleton {
  display: grid;
  gap: 8px;
}
.skeleton i {
  display: block;
  height: 40px;
  border-radius: var(--r-s);
  background: linear-gradient(90deg, var(--hover) 0%, var(--press) 50%, var(--hover) 100%) 0 0 / 200% 100%;
  animation: shimmer 1.4s linear infinite;
}
@keyframes shimmer {
  to {
    background-position: -200% 0;
  }
}
.np {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.np-i {
  color: var(--accent);
}
.np-t {
  font-weight: 500;
}
/* compact cards: cover, name, who / where, count */
.cols {
  display: grid;
  gap: 2px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.col-row {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  min-width: 0;
  padding: 6px 8px 6px 6px;
  border: 0;
  border-radius: calc(var(--ag-r-card) - 4px);
  background: none;
  color: var(--text);
  text-align: left;
  cursor: pointer;
  transition: background var(--fast) var(--ease);
}
.col-row:hover {
  background: var(--hover);
}
.cv {
  display: grid;
  place-items: center;
  flex: none;
  width: 40px;
  height: 40px;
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
.tx {
  display: grid;
  flex: 1;
  min-width: 0;
}
.nm {
  font-size: var(--fs-s);
  font-weight: 500;
}
.sb {
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.ct {
  flex: none;
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.go {
  flex: none;
  color: var(--text-3);
  opacity: 0.6;
}
.col-row:hover .go {
  opacity: 1;
}
.plats {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.plat {
  display: inline-flex;
  align-items: baseline;
  gap: 8px;
  padding: 6px 12px;
  border-radius: var(--r-full);
  background: var(--ag-card);
  font-size: var(--fs-s);
}
.plat strong {
  font-weight: 500;
}
.plat .faint {
  font-size: var(--fs-xs);
}
.dls {
  display: grid;
  gap: 2px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.dl {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  padding: 6px 8px;
  border-radius: var(--r-s);
  font-size: var(--fs-s);
}
.dl-i {
  flex: none;
  color: var(--text-3);
}
.dl.done .dl-i {
  color: var(--ok);
}
.dl.error .dl-i,
.dl.error .dl-s {
  color: var(--danger);
}
.dl-t {
  flex: 1;
  min-width: 0;
}
.dl-s {
  flex: none;
  max-width: 50%;
  color: var(--text-3);
  font-size: var(--fs-xs);
  text-align: right;
}
.dl-bar {
  position: absolute;
  left: 8px;
  right: 8px;
  bottom: 1px;
  height: 2px;
  border-radius: 2px;
  background: linear-gradient(90deg, var(--accent) var(--p), var(--hover) var(--p));
}
.lyr-pre {
  display: grid;
  gap: 2px;
  margin: 0 0 4px;
  padding: 2px 0 2px 12px;
  border-left: 2px solid var(--ag-line);
  color: var(--text-2);
  font-size: var(--fs-s);
  user-select: text;
}
.lyrics {
  max-height: 320px;
  margin: 6px 0 0;
  padding: 10px 12px;
  overflow: auto;
  border-radius: calc(var(--ag-r-card) - 4px);
  background: var(--ag-bg);
  color: var(--text-2);
  font: var(--fs-s) / 1.7 var(--font);
  white-space: pre-wrap;
  user-select: text;
}
.rcpt {
  display: flex;
  align-items: flex-start;
  gap: 10px;
}
.ri {
  display: grid;
  place-items: center;
  flex: none;
  width: 28px;
  height: 28px;
  border-radius: 50%;
  background: var(--ag-card);
  color: var(--text-2);
}
.rb {
  flex: 1;
  min-width: 0;
  padding-top: 4px;
}
.rt {
  font-weight: 500;
}
.rd {
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.rp {
  display: grid;
  gap: 1px;
  margin: 2px 0 0;
  padding: 0 0 0 18px;
  color: var(--text-2);
  font-size: var(--fs-s);
  user-select: text;
}
.rp .faint {
  list-style: none;
  margin-left: -18px;
}
.finds {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--fs-s);
  user-select: text;
}
.finds th {
  padding: 0 8px 4px 0;
  color: var(--text-3);
  font-size: var(--fs-xs);
  font-weight: 400;
  text-align: left;
}
.finds td {
  padding: 4px 8px 4px 0;
  border-top: 1px solid var(--ag-line);
  vertical-align: middle;
}
.fq {
  width: 38%;
  color: var(--text-2);
  overflow-wrap: anywhere;
}
.fs {
  overflow-wrap: anywhere;
}
.f-play {
  display: inline-grid;
  place-items: center;
  width: 22px;
  height: 22px;
  margin-right: 6px;
  padding: 0;
  border-radius: 50%;
  vertical-align: middle;
}
.fp {
  margin-left: 6px;
  font-size: var(--fs-xs);
}
.ftag {
  margin-left: 6px;
  color: var(--warn);
  font-size: var(--fs-xs);
}
.missing .fl,
.failed .fl {
  color: var(--danger);
}
.kv {
  display: grid;
  grid-template-columns: max-content minmax(0, 1fr);
  gap: 2px 12px;
  margin: 0;
  font-size: var(--fs-s);
  user-select: text;
}
.kv dt {
  color: var(--text-3);
}
.kv dd {
  margin: 0;
  overflow-wrap: anywhere;
}
@media (max-width: 640px) {
  .more-btn {
    min-height: 44px;
  }
  .col-row {
    min-height: 52px;
  }
  .f-play {
    width: 36px;
    height: 36px;
  }
}
</style>
