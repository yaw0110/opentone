import { defineStore } from "pinia";
import { computed, ref } from "vue";
import {
  confirmTrial as confirmTrialApi,
  deleteSourceMap,
  dismissSourceMapPending,
  enqueueSourceMapPending,
  listSourceMaps,
  listTrials,
  matchSong,
  postRematch,
  putSourceMap,
  rejectTrial as rejectTrialApi,
  rematchStatus,
  searchSourceMaps,
  substitute,
  type MatchCandidate,
  type Song,
  type SourceMapPendingRow,
  type SourceMapRow,
  type SourceMapSearchItem,
  type SubstituteResult,
  type TrialRow,
} from "../api";
import { platformLabel } from "../platforms";
import { useBlacklistStore } from "./blacklist";
import { toast } from "./toast";

export function songKey(s: Song) {
  return `${s.source}:${s.id}`;
}

export type TargetStatus = "idle" | "loading" | "ready" | "empty" | "error";

export interface TargetEntry {
  status: TargetStatus;
  candidates: MatchCandidate[];
  selectedKey: string;
}

export interface SuggestHit {
  kind: SubstituteResult["kind"];
  song?: Song;
}

export const useSourceMapStore = defineStore("sourceMap", () => {
  const maps = ref<SourceMapRow[]>([]);
  const pending = ref<SourceMapPendingRow[]>([]);
  const trials = ref<TrialRow[]>([]);
  const focusKey = ref("");
  const targets = ref<Record<string, TargetEntry>>({});
  const searchQuery = ref("");
  const searchRecent = ref(false);
  const searchItems = ref<SourceMapSearchItem[]>([]);
  const searchLoading = ref(false);
  const rematchLeft = ref(0);
  let rematchTimer: ReturnType<typeof setInterval> | undefined;
  const toastedKeys = new Set<string>();
  let mapByKey = new Map<string, Song>();
  let searchSeq = 0;

  const showingSearch = computed(() => searchQuery.value.trim() !== "" || searchRecent.value);
  const current = computed(
    () => pending.value.find((p) => p.fromKey === focusKey.value) ?? pending.value[0] ?? null,
  );
  const remaining = computed(() => pending.value.length);
  /**
   * Key of the row the form is about. Always derived from `current`, so the form can never
   * show one song while reading another song's (or no song's) candidates (D-11).
   */
  const curKey = computed(() => current.value?.fromKey ?? "");
  const loading = computed(() => targets.value[curKey.value]?.status === "loading");
  const candidates = computed(() => targets.value[curKey.value]?.candidates ?? []);
  const selectedKey = computed({
    get: () => targets.value[curKey.value]?.selectedKey ?? "",
    set: (v: string) => setTargetPick(curKey.value, v),
  });

  /** Keys that already have a loaded playable target source. */
  const selectableKeys = computed(() =>
    pending.value.map((p) => p.fromKey).filter((k) => hasTarget(k)),
  );

  function rebuildIndex() {
    mapByKey = new Map(maps.value.map((m) => [m.fromKey, m.toSong]));
  }

  function pruneTargets() {
    const keep = new Set([
      ...pending.value.map((p) => p.fromKey),
      ...maps.value.map((m) => m.fromKey),
      ...trials.value.map((t) => t.fromKey),
    ]);
    const next: Record<string, TargetEntry> = {};
    for (const [k, v] of Object.entries(targets.value)) {
      if (keep.has(k)) next[k] = v;
    }
    targets.value = next;
  }

  async function refresh() {
    const [data, trialData] = await Promise.all([listSourceMaps(), listTrials()]);
    maps.value = data.maps ?? [];
    pending.value = data.pending ?? [];
    trials.value = trialData.trials ?? [];
    rebuildIndex();
    pruneTargets();
    if (focusKey.value && !pending.value.some((p) => p.fromKey === focusKey.value)) {
      focusKey.value = pending.value[0]?.fromKey ?? "";
    }
  }

  function mappedOf(song: Song): Song | undefined {
    return mapByKey.get(songKey(song));
  }

  function mapsRoute(song?: Song) {
    return { path: "/source-maps", query: song ? { key: songKey(song) } : {} };
  }

  function notifyPending() {
    if (!pending.value.length) return;
    const fresh = pending.value.filter((p) => !toastedKeys.has(p.fromKey));
    if (!fresh.length) return;
    for (const p of fresh) toastedKeys.add(p.fromKey);
    toast(`播放到无权曲，已加入待映射（${pending.value.length}）`, {
      kind: "info",
      sticky: true,
      actions: [{ label: "去选择", to: mapsRoute() }],
    });
  }

  async function recordUnplayable(song: Song) {
    if (mapByKey.has(songKey(song))) return;
    const row = song.playable === false ? song : { ...song, playable: false as const };
    try {
      await enqueueSourceMapPending([row]);
      await refresh();
      notifyPending();
    } catch {
      /* */
    }
  }

  function rememberTargets(key: string, candidates: MatchCandidate[], prefer = "") {
    const selectedKey = candidates.some((c) => songKey(c.song) === prefer)
      ? prefer
      : candidates[0]
        ? songKey(candidates[0].song)
        : "";
    targets.value = {
      ...targets.value,
      [key]: {
        status: candidates.length ? "ready" : "empty",
        candidates,
        selectedKey,
      },
    };
  }

  /**
   * What to play instead of `song`. The sidecar decides: a confirmed mapping, the trial
   * already in progress, or a new substitute (which it records as a trial). Undefined song
   * when nothing fits.
   */
  async function suggest(song: Song): Promise<SuggestHit> {
    const key = songKey(song);
    try {
      const res = await substitute(song);
      await refresh();
      if (pending.value.some((p) => p.fromKey === key)) {
        rememberTargets(key, res.candidates ?? []);
      }
      if (res.song && (res.kind === "mapped" || res.kind === "trial" || res.kind === "substitute")) {
        return { kind: res.kind, song: res.song };
      }
    } catch {
      return { kind: "none" };
    }
    notifyPending();
    return { kind: "none" };
  }

  /**
   * The user says `alt` is not the song: blacklist it, drop the trial, and reload candidates
   * so the next substitute can start a new trial.
   */
  async function decline(from: Song, alt: Song) {
    await useBlacklistStore().addSong(alt, true);
    await rejectTrialApi(songKey(from)).catch(() => {});
    await refresh();
    if (fromSongOf(songKey(from))) await loadTargetsFor(songKey(from), true);
  }

  function bestOf(key: string) {
    return pending.value.find((p) => p.fromKey === key)?.best;
  }

  /** A row the form has already loaded. Beats the list's best, so a manual pick is what gets confirmed. */
  function loadedPick(key: string): MatchCandidate | undefined {
    const t = targets.value[key];
    if (t?.status !== "ready" || !t.selectedKey) return undefined;
    return t.candidates.find((c) => songKey(c.song) === t.selectedKey);
  }

  function hasTarget(key: string) {
    return !!targetSong(key);
  }

  function targetSong(key: string): Song | undefined {
    return loadedPick(key)?.song ?? bestOf(key)?.song;
  }

  function targetLabel(key: string): string {
    const row = pending.value.find((p) => p.fromKey === key);
    const shown = row?.best ?? loadedPick(key);
    if (shown) return `最佳：${platformLabel(shown.song.source)} · ${shown.song.name}（${shown.score}）`;
    const t = targets.value[key];
    if (t?.status === "loading") return "加载中…";
    if (t?.status === "empty" || t?.status === "error" || row?.candidateCount === 0) return "无可用目标源";
    return "未加载";
  }

  function setTargetPick(key: string, pick: string) {
    const t = targets.value[key];
    if (!t) return;
    if (!t.candidates.some((c) => songKey(c.song) === pick)) return;
    targets.value = { ...targets.value, [key]: { ...t, selectedKey: pick } };
  }

  function fromSongOf(key: string): Song | undefined {
    return pending.value.find((p) => p.fromKey === key)?.fromSong
      ?? maps.value.find((m) => m.fromKey === key)?.fromSong
      ?? trials.value.find((t) => t.fromKey === key)?.fromSong;
  }

  /** One row. The sidecar reads its candidate table; pass nothing extra to re-match. */
  async function loadTargetsFor(key: string, force = false) {
    const from = fromSongOf(key);
    if (!from) return;
    const cur = targets.value[key];
    if (!force && (cur?.status === "loading" || cur?.status === "ready" || cur?.status === "empty")) return;

    targets.value = {
      ...targets.value,
      [key]: { status: "loading", candidates: [], selectedKey: "" },
    };
    try {
      const { candidates: raw } = await matchSong(from, [from.source]);
      const mapped = maps.value.find((m) => m.fromKey === key);
      const trial = trials.value.find((t) => t.fromKey === key);
      const prefer = mapped ? songKey(mapped.toSong) : trial ? songKey(trial.toSong) : "";
      rememberTargets(key, raw ?? [], prefer);
    } catch {
      targets.value = {
        ...targets.value,
        [key]: { status: "error", candidates: [], selectedKey: "" },
      };
    }
  }

  async function selectPending(key: string) {
    focusKey.value = key;
    if (!pending.value.some((p) => p.fromKey === key)) {
      await refresh();
    }
    await loadTargetsFor(key);
  }

  async function loadCandidates() {
    if (!curKey.value) return;
    await loadTargetsFor(curKey.value, true);
  }

  function select(song: Song) {
    if (!curKey.value) return;
    setTargetPick(curKey.value, songKey(song));
  }

  async function afterPendingChange() {
    await refresh();
    if (!pending.value.length) {
      focusKey.value = "";
      return;
    }
    if (!pending.value.some((p) => p.fromKey === focusKey.value)) {
      focusKey.value = pending.value[0]!.fromKey;
    }
    void loadTargetsFor(focusKey.value);
  }

  async function confirm() {
    const cur = current.value;
    const to = targetSong(curKey.value);
    if (!cur || !to || !hasTarget(curKey.value)) return;
    await putSourceMap(cur.fromSong, to);
    await afterPendingChange();
    toast(`已映射：${cur.fromSong.name} → ${to.source}`, { kind: "success" });
    return to;
  }

  async function skip() {
    const cur = current.value;
    if (!cur) return;
    await dismissSourceMapPending(cur.fromKey);
    await afterPendingChange();
  }

  async function confirmKeys(keys: string[]) {
    const usable = keys.filter((k) => hasTarget(k));
    let ok = 0;
    for (const key of usable) {
      const row = pending.value.find((p) => p.fromKey === key);
      const to = targetSong(key);
      if (!row || !to) continue;
      await putSourceMap(row.fromSong, to);
      ok++;
    }
    const skipped = keys.length - usable.length;
    await afterPendingChange();
    if (ok) toast(`已批量映射 ${ok} 首`, { kind: "success" });
    if (skipped) toast(`${skipped} 首无目标源，未选中确认`, { kind: "warn" });
    return ok;
  }

  async function skipKeys(keys: string[]) {
    for (const key of keys) {
      await dismissSourceMapPending(key);
    }
    await afterPendingChange();
  }

  /** Point an already confirmed mapping at a different version. */
  async function remap(fromKey: string, to: Song) {
    const row = maps.value.find((m) => m.fromKey === fromKey);
    if (!row) return;
    await putSourceMap(row.fromSong, to);
    await refresh();
    toast(`已改为：${row.fromSong.name} → ${platformLabel(to.platform || to.source)}`, { kind: "success" });
  }

  async function confirmTrial(keyOrSong: string | Song) {
    const key = typeof keyOrSong === "string" ? keyOrSong : songKey(keyOrSong);
    const name = typeof keyOrSong === "string"
      ? trials.value.find((t) => t.fromKey === key)?.fromSong.name
      : keyOrSong.name;
    await confirmTrialApi(key);
    await refresh();
    if (name) toast(`已映射：${name}`, { kind: "success" });
  }

  async function rejectTrial(key: string) {
    await rejectTrialApi(key);
    await refresh();
  }

  async function search(q: string, recent: boolean) {
    searchQuery.value = q;
    searchRecent.value = recent;
    const my = ++searchSeq;
    if (!q.trim() && !recent) {
      searchItems.value = [];
      searchLoading.value = false;
      return;
    }
    searchLoading.value = true;
    try {
      const res = await searchSourceMaps(q.trim(), recent);
      if (my !== searchSeq) return;
      searchItems.value = res.items ?? [];
    } catch {
      if (my !== searchSeq) return;
      searchItems.value = [];
      toast("搜索失败", { kind: "error" });
    } finally {
      if (my === searchSeq) searchLoading.value = false;
    }
  }

  function clearSearch() {
    searchSeq++;
    searchQuery.value = "";
    searchRecent.value = false;
    searchItems.value = [];
    searchLoading.value = false;
  }


  function stopRematchPoll() {
    if (rematchTimer) {
      clearInterval(rematchTimer);
      rematchTimer = undefined;
    }
  }

  async function finishRematch() {
    stopRematchPoll();
    rematchLeft.value = 0;
    await refresh();
    if (curKey.value) await loadTargetsFor(curKey.value, true);
  }

  async function pollRematchOnce() {
    const st = await rematchStatus();
    const n = st.pending + (st.running ? 1 : 0);
    if (n === 0) {
      await finishRematch();
      return;
    }
    rematchLeft.value = n;
  }

  /** Queue a refresh. Poll until the sidecar reports nothing left, then reload the list and the open row. */
  async function rematch(keys: string[]) {
    await postRematch(keys);
    await pollRematchOnce();
    if (rematchLeft.value === 0 || rematchTimer) return;
    rematchTimer = setInterval(() => {
      void pollRematchOnce();
    }, 2000);
  }

  async function removeMap(key: string) {
    await deleteSourceMap(key);
    await refresh();
  }

  async function removeMaps(keys: string[]) {
    for (const key of keys) {
      await deleteSourceMap(key);
    }
    await refresh();
  }

  return {
    maps,
    pending,
    trials,
    focusKey,
    targets,
    loading,
    candidates,
    selectedKey,
    current,
    remaining,
    selectableKeys,
    searchItems,
    searchLoading,
    showingSearch,
    refresh,
    mappedOf,
    recordUnplayable,
    suggest,
    decline,
    selectPending,
    loadCandidates,
    loadTargetsFor,
    hasTarget,
    targetSong,
    targetLabel,
    select,
    confirm,
    skip,
    confirmKeys,
    skipKeys,
    remap,
    confirmTrial,
    rejectTrial,
    search,
    clearSearch,
    rematchLeft,
    rematch,
    removeMap,
    removeMaps,
    mapsRoute,
    songKey,
  };
});
