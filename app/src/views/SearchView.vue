<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef } from "vue";
import { useRouter } from "vue-router";
import { albumsSearch, coverSrc, playlistsSearch, searchStream, type MergedSong, type Playlist, type SearchResult, type Song } from "../api";
import NoSources from "../components/NoSources.vue";
import { platformInfos, platformLabel } from "../platforms";
import { useBlacklistStore } from "../stores/blacklist";
import { useSettingsStore } from "../stores/settings";
import Icon from "../ui/Icon.vue";
import ScrollRow from "../ui/ScrollRow.vue";
import SongList from "../ui/SongList.vue";

type Kind = "song" | "playlist" | "album";
const kinds: { id: Kind; label: string }[] = [
  { id: "song", label: "单曲" },
  { id: "playlist", label: "歌单" },
  { id: "album", label: "专辑" },
];
/** Platforms get this long to answer before the combined list is first shown. */
const FIRST_PAINT_MS = 400;

const settings = useSettingsStore();
const blacklist = useBlacklistStore();
const router = useRouter();
const query = ref("");
/** Query the current results came from (ranking must not follow live typing). */
const searched = ref("");
const kind = ref<Kind>("song");
const tab = ref("all");
const mergeDupes = ref(true);
const results = shallowRef<SearchResult[]>([]);
const lists = shallowRef<Playlist[]>([]);
/** Platforms asked in the running search that have not answered yet. */
const waiting = ref<string[]>([]);
/** False for the first moments of a search, so the combined list doesn't reshuffle as the fastest platforms trickle in. */
const settled = ref(false);
const loadingMore = ref(false);
const pages: Record<string, number> = {};
let abort: AbortController | undefined;
let settleTimer: ReturnType<typeof setTimeout> | undefined;
const loading = computed(() => waiting.value.length > 0);

function cancel() {
  abort?.abort();
  clearTimeout(settleTimer);
}
onBeforeUnmount(cancel);

async function run() {
  const q = query.value.trim();
  if (!q) return;
  cancel();
  const my = (abort = new AbortController());
  searched.value = q;
  results.value = [];
  lists.value = [];
  tab.value = "all";
  settled.value = false;
  const asked = settings.enabledByPriority();
  waiting.value = [...asked];
  const answered = (id: string) => (waiting.value = waiting.value.filter((x) => x !== id));
  try {
    if (kind.value === "song") {
      for (const k of Object.keys(pages)) delete pages[k];
      settleTimer = setTimeout(() => (settled.value = true), FIRST_PAINT_MS);
      await searchStream(
        q,
        asked.join(","),
        (r) => {
          if (abort !== my) return;
          pages[r.platform] = 1;
          results.value = [...results.value, r];
          answered(r.platform);
        },
        { signal: my.signal },
      );
    } else {
      const fetch = kind.value === "playlist" ? playlistsSearch : albumsSearch;
      const order = settings.platformOrder;
      await Promise.all(
        asked.map(async (id) => {
          // A platform without this capability answers with an empty list; errors count as empty too.
          const found = await fetch(id, q).catch(() => [] as Playlist[]);
          if (my.signal.aborted) return;
          const pri = (id: string) => {
            const i = order.indexOf(id);
            return i < 0 ? order.length : i;
          };
          lists.value = [...lists.value, ...found].sort((a, b) => pri(a.platform) - pri(b.platform));
          answered(id);
        }),
      );
    }
  } catch (e) {
    if (!my.signal.aborted) throw e;
  } finally {
    if (abort === my) {
      waiting.value = [];
      settled.value = true;
    }
  }
}

function setKind(k: Kind) {
  if (kind.value === k) return;
  kind.value = k;
  if (searched.value) void run();
}

function pagesParam(map: Record<string, number>) {
  return Object.entries(map)
    .map(([id, n]) => `${id}:${n}`)
    .join(",");
}

async function loadMore(platform: string) {
  if (!searched.value || loadingMore.value) return;
  const nextPages = { ...pages, [platform]: (pages[platform] ?? 1) + 1 };
  loadingMore.value = true;
  // Drop the in-flight search so its lines can't land after this replacement.
  const prev = abort;
  const my = (abort = new AbortController());
  prev?.abort();
  waiting.value = [];
  const collected: SearchResult[] = [];
  try {
    await searchStream(
      searched.value,
      settings.enabledByPriority().join(","),
      (r) => {
        if (abort !== my) return;
        collected.push(r);
      },
      { signal: my.signal, pages: pagesParam(nextPages) },
    );
    if (abort !== my) return;
    for (const k of Object.keys(pages)) delete pages[k];
    Object.assign(pages, nextPages);
    results.value = collected;
  } catch (e) {
    if (!my.signal.aborted) throw e;
  } finally {
    loadingMore.value = false;
  }
}

/** Result tabs in the user's platform priority order. */
const tabs = computed(() => {
  const order = settings.platformOrder;
  return [...results.value].sort((a, b) => order.indexOf(a.platform) - order.indexOf(b.platform));
});
const current = computed(() => results.value.find((r) => r.platform === tab.value));
/** The sidecar already filtered by the blacklist; this drops songs blacklisted since then. */
const allowed = (list: Song[]) => (blacklist.songKeys.size ? list.filter((s) => !blacklist.has(s)) : list);
/** Song at a rank ref, hidden once the user has blacklisted it. */
function rankedSong(ref: [string, number] | undefined): Song | undefined {
  if (!ref) return;
  const s = results.value.find((r) => r.platform === ref[0])?.songs[ref[1]];
  if (!s || (blacklist.songKeys.size > 0 && blacklist.has(s))) return;
  return s;
}

const songs = computed((): Song[] | MergedSong[] => {
  if (tab.value !== "all") return allowed(current.value?.songs ?? []);
  if (!settled.value) return [];
  const rank = results.value.at(-1)?.rank;
  if (!rank) return [];
  if (!mergeDupes.value) {
    return rank.order.flatMap((ref) => {
      const s = rankedSong(ref);
      return s ? [s] : [];
    });
  }
  const out: MergedSong[] = [];
  for (const group of rank.groups) {
    const primary = group.map((i) => rankedSong(rank.order[i])).find((s): s is Song => !!s);
    if (!primary) continue;
    const sources: Song[] = [];
    const platforms: string[] = [];
    // Indexes increase with rank order, which is the order duplicates were first seen.
    for (const i of [...group].sort((a, b) => a - b)) {
      const s = rankedSong(rank.order[i]);
      if (!s) continue;
      sources.push(s);
      const plat = s.platform || s.source;
      if (!platforms.includes(plat)) platforms.push(plat);
    }
    out.push({ ...primary, sources, platforms });
  }
  return out;
});

function open(p: Playlist) {
  void router.push({ name: "playlist-detail", query: { platform: p.platform, id: p.id, kind: kind.value === "album" ? "album" : "playlist", name: p.name } });
}
</script>

<template>
  <div class="page">
    <header class="page-head phone-only"><h1>搜索</h1></header>
    <form class="search" @submit.prevent="run">
      <Icon name="search" class="search-icon" />
      <input v-model="query" class="search-input" placeholder="搜索歌名、歌手、歌单…" autofocus spellcheck="false" />
      <div class="seg">
        <button v-for="k in kinds" :key="k.id" type="button" :class="{ active: kind === k.id }" @click="setKind(k.id)">{{ k.label }}</button>
      </div>
    </form>

    <ScrollRow class="sources" label="搜索这些平台">
      <button
        v-for="id in settings.platformOrder"
        :key="id"
        type="button"
        class="chip"
        :class="{ active: settings.selectedPlatforms.includes(id) }"
        :aria-pressed="settings.selectedPlatforms.includes(id)"
        @click="settings.togglePlatform(id)"
      >
        {{ platformLabel(id) }}
      </button>
    </ScrollRow>

    <NoSources v-if="settings.loaded && !platformInfos.length" />
    <div v-else-if="!searched" class="state">
      <strong>一次搜遍所有勾选的平台</strong>
      <span>结果按匹配度和你在设置里排的平台优先级排序</span>
    </div>

    <template v-else-if="kind === 'song'">
      <div class="toolbar results">
        <div class="tab-row tabs">
          <button type="button" :class="{ active: tab === 'all' }" @click="tab = 'all'">全部</button>
          <button v-for="r in tabs" :key="r.platform" type="button" :class="{ active: tab === r.platform, err: !!r.error }" :title="r.error || undefined" @click="tab = r.platform">
            {{ platformLabel(r.platform) }}
            <Icon v-if="r.error" name="alert" :size="12" />
            <span v-else class="count num">{{ r.songs.length }}</span>
          </button>
        </div>
        <span v-if="loading" class="waiting faint"><span class="spinner" />还在等 {{ waiting.map(platformLabel).join("、") }}</span>
        <span class="spacer" />
        <label v-if="tab === 'all'" class="check muted"><input v-model="mergeDupes" type="checkbox" />合并重复</label>
      </div>

      <div v-if="current?.error" class="state">
        <strong>{{ platformLabel(tab) }} 没有返回结果</strong>
        <span>{{ current.error }}</span>
      </div>
      <div v-else-if="!songs.length && (loading || !settled)" class="state"><div class="spinner" /></div>
      <SongList
        v-else
        :songs="songs"
        :show-sources="tab === 'all' && mergeDupes"
        bannable
        empty="勾选的音源都没有返回结果。可以换个关键词，或在上方多勾选几个音源；播放时无权曲目会跳过，可在「待映射」确认换源。"
      />
      <div v-if="current?.hasMore" class="more">
        <button type="button" class="btn" :disabled="loadingMore" @click="loadMore(tab)">{{ loadingMore ? "加载中…" : "加载更多" }}</button>
      </div>
    </template>

    <template v-else>
      <div v-if="lists.length" class="cover-grid">
        <button v-for="p in lists" :key="`${p.platform}:${p.id}`" type="button" class="cover-card" @click="open(p)">
          <img v-if="coverSrc(p.cover)" :src="coverSrc(p.cover)" alt="" class="art" loading="lazy" />
          <div v-else class="art" />
          <strong>{{ p.name }}</strong>
          <span>{{ platformLabel(p.platform) }}{{ p.creator ? ` · ${p.creator}` : "" }}</span>
        </button>
      </div>
      <div v-if="loading" class="state"><div class="spinner" /></div>
      <div v-else-if="!lists.length" class="state">无公开可搜结果。可换关键词或调整上方平台勾选。</div>
    </template>
  </div>
</template>

<style scoped>
.search {
  position: relative;
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 12px;
}
.search-icon {
  position: absolute;
  left: 14px;
  color: var(--text-3);
  pointer-events: none;
}
.search-input {
  flex: 1;
  min-width: 0;
  height: 44px;
  padding: 0 14px 0 42px;
  border: var(--field-line-w) solid var(--line);
  border-radius: calc(var(--r-s) + 6px);
  background: var(--search-bg);
  font-size: var(--fs-m);
  transition: border-color var(--fast) var(--ease), background var(--fast) var(--ease);
}
.search-input::placeholder {
  color: var(--text-3);
}
.search-input:hover {
  border-color: var(--line-2);
}
.search-input:focus {
  border-color: var(--text-3);
}
.search-input:focus-visible {
  outline: none;
}
.sources {
  margin-bottom: 24px;
}
/* Platform result tabs share the toolbar's hairline. */
.toolbar.results {
  align-items: center;
  gap: 8px 16px;
  margin-bottom: 10px;
  border-bottom: var(--border-w) solid var(--line);
}
.tabs {
  flex: 0 1 auto;
  min-width: 0;
  border-bottom: 0;
}
.tabs .count {
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.tabs .err {
  color: var(--danger);
}
.waiting {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  font-size: var(--fs-xs);
}
.waiting .spinner {
  width: 12px;
  height: 12px;
}
.more {
  display: grid;
  place-items: center;
  padding: 16px;
}
@media (max-width: 640px) {
  .search {
    flex-wrap: wrap;
  }
  .search-icon {
    top: 13px;
  }
  .search-input {
    flex: 1 0 100%;
  }
  .search .seg {
    display: flex;
    flex: 1 0 100%;
  }
  .search .seg > button {
    flex: 1;
  }
  /* The toolbar wraps here, so the tabs carry their own hairline. */
  .toolbar.results {
    border-bottom: 0;
  }
  .tabs {
    flex: 1 0 100%;
    border-bottom: var(--border-w) solid var(--line);
  }
}
</style>
