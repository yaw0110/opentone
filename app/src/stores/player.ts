import { defineStore } from "pinia";
import { computed, ref, shallowRef, watch } from "vue";
import { addPlay, getState, putState, streamUrl, type Song } from "../api";
import { platformLabel } from "../platforms";
import { debouncedSaver, withRetry } from "../utils/saver";
import { plainSong } from "./library";
import {
  appendMessage,
  appendToGroup,
  createQueue,
  groupStart,
  insertAt,
  insertNext,
  MANUAL_ORIGIN,
  nextIndex,
  nextIndexAfterFailure,
  prevIndex,
  removeAt,
  removeGroup,
  restoreQueue,
  setMode,
  type AppendResult,
  type PlayMode,
  type QueueOrigin,
  type QueueSnapshot,
} from "../utils/queue";
import { useSourceMapStore } from "./sourceMap";
import { toast } from "./toast";
import { openVersionPicker } from "../ui/versionPickerState";
import { mediaSessionStop, mediaSessionUpdate, onMediaAction } from "../platform";

/** Queue and mode; `volume` is only read from here as a fallback for data saved before it moved. */
const STATE_KEY = "player";
/** Volume lives apart so that dragging the slider doesn't rewrite the whole queue. */
const PREFS_KEY = "player-prefs";
/** A source that hasn't started playing by then counts as failed (sidecar may be transcoding). */
const START_TIMEOUT_MS = 12_000;
/** Mid-song buffering longer than this is treated as a failure and we skip ahead. */
const STALL_MS = 15_000;

interface Saved {
  volume?: number;
  mode: PlayMode;
  songs: Song[];
  currentIndex: number;
  /** Group key of each song, and the groups (Q1). Missing in data saved before: one 「播放队列」group. */
  groupOf?: string[];
  groups?: QueueOrigin[];
}

const keyOf = (s: Song) => `${s.source}:${s.id}`;

/** Autoplay policy, not a dead stream. name is set on DOMException and on some test doubles. */
function notAllowed(err: unknown): boolean {
  return !!err && typeof err === "object" && (err as { name?: string }).name === "NotAllowedError";
}

type AudioStart = "ok" | "blocked" | "no";

export const usePlayerStore = defineStore("player", () => {
  /** Replaced as a whole on every change (never mutated), so it needn't be deeply reactive. */
  const q = shallowRef<QueueSnapshot>(createQueue([], -1, "loop"));
  const playing = ref(false);
  const volume = ref(0.85);
  /** Set once the saved state is restored from the sidecar; until then nothing is saved over it. */
  let restored = false;
  const saver = debouncedSaver(() =>
    putState(STATE_KEY, {
      mode: q.value.mode,
      songs: q.value.songs,
      currentIndex: q.value.currentIndex,
      groupOf: q.value.groupOf,
      groups: q.value.groups,
    } satisfies Saved),
  );
  const prefsSaver = debouncedSaver(() => putState(PREFS_KEY, { volume: volume.value }));
  const currentTime = ref(0);
  const duration = ref(0);
  const queueOpen = ref(false);
  const lyricsOpen = ref(false);
  const failStreak = ref(0);
  const actualSource = ref("");
  /** The song the audio element is actually playing. May be a trial substitute. */
  const heard = ref<Song | undefined>();
  /** play() was rejected by the autoplay policy. The song stays loaded and paused (D-24). */
  const autoplayBlocked = ref(false);
  /** True while a failed start is winding down. */
  const recovering = ref(false);
  /** True while looking for another platform's version of a song this platform won't play. */
  const substituting = ref(false);

  const audio =
    typeof Audio !== "undefined" ? new Audio() : (null as unknown as HTMLAudioElement);
  /**
   * Bumped by every new play request (play, skip, recovery). Async work captures it and
   * drops its result once it's stale.
   */
  let seq = 0;
  /** Song whose stream is in `audio.src`; lets resume continue instead of restarting. */
  let loadedKey = "";
  let starting = 0;
  let stallTimer: ReturnType<typeof setTimeout> | undefined;
  /** Android WebView also takes audio focus; the pause right after we publish playing is that handoff. */
  let webViewFocusUntil = 0;

  function armWebViewFocusHandoff() {
    if (typeof navigator === "undefined" || !/Android/i.test(navigator.userAgent ?? "")) return;
    webViewFocusUntil = Date.now() + 1_500;
  }

  const currentSong = computed(() => {
    const i = q.value.currentIndex;
    return i >= 0 ? q.value.songs[i] : undefined;
  });

  function saveQueue() {
    if (restored) saver.schedule();
  }

  /** Load the saved queue and volume from the sidecar DB. */
  async function restore() {
    if (restored) return;
    const [saved, prefs] = await withRetry(() =>
      Promise.all([getState<Saved>(STATE_KEY), getState<{ volume?: number }>(PREFS_KEY)]),
    );
    // Something already started playing while we waited: keep that, it gets saved below.
    if (saved && !q.value.songs.length) {
      q.value = restoreQueue(saved);
    }
    volume.value = prefs?.volume ?? saved?.volume ?? volume.value;
    restored = true;
    saveQueue();
  }

  /** One play record per song start (not for resumes). */
  function recordPlay(song: Song, at: number) {
    if (at === 0) void addPlay(plainSong(song)).catch(() => {});
  }

  function replaceCurrent(song: Song) {
    const list = [...q.value.songs];
    const i = q.value.currentIndex;
    if (i < 0 || i >= list.length) return;
    list[i] = song;
    q.value = { ...q.value, songs: list };
    saveQueue();
  }

  /** Replace the whole queue with `songs` (one group, from `origin`) and play from `start`. */
  function setQueue(songs: Song[], start = 0, autoplay = true, origin?: QueueOrigin) {
    failStreak.value = 0;
    q.value = createQueue(songs, start, q.value.mode, origin);
    saveQueue();
    if (autoplay && songs.length) void playCurrent();
    else stopInternal(false);
  }

  function playNow(song: Song, songs?: Song[], origin?: QueueOrigin) {
    if (songs?.length) {
      const idx = songs.findIndex((s) => s.id === song.id && s.source === song.source);
      setQueue(songs, idx >= 0 ? idx : 0, true, origin);
    } else {
      failStreak.value = 0;
      const idx = q.value.songs.findIndex((s) => s.id === song.id && s.source === song.source);
      if (idx >= 0) q.value = { ...q.value, currentIndex: idx };
      else {
        const at = q.value.currentIndex + 1;
        q.value = { ...insertAt(q.value, at, song), currentIndex: at };
      }
      saveQueue();
      void playCurrent();
    }
  }

  /** Play `song` after the current one, in the current song's group (`origin` only starts the queue when it is empty). */
  function enqueueNext(song: Song, origin?: QueueOrigin) {
    q.value = insertNext(q.value, [song], origin);
    saveQueue();
  }

  /** Jump to a song already in the queue; the queue and its groups stay as they are. */
  function jumpTo(index: number) {
    if (index < 0 || index >= q.value.songs.length) return;
    failStreak.value = 0;
    goTo(index);
  }

  /** Play a group from its first song. */
  function playGroup(key: string) {
    jumpTo(groupStart(q.value, key));
  }

  function removeGroupFromQueue(key: string) {
    const r = removeGroup(q.value, key);
    if (r.q === q.value) return;
    q.value = r.q;
    saveQueue();
    if (r.removedCurrent) void playCurrent();
  }

  function removeQueueAt(index: number) {
    const wasCurrent = index === q.value.currentIndex;
    q.value = removeAt(q.value, index);
    saveQueue();
    if (wasCurrent) void playCurrent();
  }

  function clearQueue() {
    q.value = createQueue([], -1, q.value.mode);
    stopInternal(false);
    saveQueue();
  }

  function cycleMode() {
    const order: PlayMode[] = ["loop", "one", "shuffle"];
    const next = order[(order.indexOf(q.value.mode) + 1) % order.length]!;
    q.value = setMode(q.value, next);
    saveQueue();
  }

  function clearStall() {
    clearTimeout(stallTimer);
    stallTimer = undefined;
  }

  function stopInternal(resetTime = true) {
    if (!audio) return;
    seq++;
    playing.value = false;
    recovering.value = false;
    substituting.value = false;
    clearStall();
    audio.pause();
    if (resetTime) {
      currentTime.value = 0;
      duration.value = 0;
    }
    void mediaSessionStop();
  }

  /**
   * Load `song` into the audio element (optionally resuming at `at` seconds).
   * "ok" once it plays. "blocked" is NotAllowedError (autoplay policy). "no" is any
   * other miss, including a newer request taking over.
   */
  async function startAudio(song: Song, my: number, at = 0, queued: Song = song): Promise<AudioStart> {
    starting++;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let onErr: (() => void) | undefined;
    const resume = () => (audio.currentTime = at);
    try {
      loadedKey = keyOf(queued); // the queue entry this audio stands for (may be a substitute's)
      audio.src = streamUrl(song);
      if (at > 0) audio.addEventListener("loadedmetadata", resume, { once: true });
      const outcome = await Promise.race([
        audio.play().then(
          () => "ok" as const,
          (err: unknown) => (notAllowed(err) ? "blocked" as const : "no" as const),
        ),
        new Promise<"no">((r) => {
          onErr = () => r("no");
          audio.addEventListener("error", onErr, { once: true });
        }),
        new Promise<"no">((r) => (timer = setTimeout(() => r("no"), START_TIMEOUT_MS))),
      ]);
      if (my !== seq) return "no";
      return outcome;
    } finally {
      clearTimeout(timer);
      if (onErr) audio.removeEventListener("error", onErr);
      audio.removeEventListener("loadedmetadata", resume);
      starting--;
    }
  }

  function markPlaying(song: Song) {
    playing.value = true;
    autoplayBlocked.value = false;
    recovering.value = false;
    failStreak.value = 0;
    actualSource.value = song.platform || song.source;
    heard.value = song;
    updateMediaSession(song);
    armWebViewFocusHandoff();
    pushNativeSession();
  }

  async function playCurrent(at = 0) {
    if (!audio) return;
    const my = ++seq;
    const song = currentSong.value;
    heard.value = undefined;
    autoplayBlocked.value = false;
    clearStall();
    recovering.value = false;
    substituting.value = false;
    if (!song) {
      stopInternal();
      return;
    }
    actualSource.value = song.platform || song.source;
    playing.value = false;
    currentTime.value = at;
    duration.value = song.duration ?? 0;
    audio.volume = volume.value;

    const maps = useSourceMapStore();
    if (song.playable === false) {
      // User-confirmed mapping only — never silent rematch.
      const mapped = maps.mappedOf(song);
      if (mapped && mapped.playable !== false) {
        replaceCurrent(mapped);
        if (my === seq) void playCurrent(at);
        return;
      }
      // No mapping yet: play another platform's version now and let the user decide.
      if (await trySubstitute(song, my, at, "无权播放")) return;
      if (my === seq) await failCurrent(song, my, "当前平台无权播放");
      return;
    }
    const started = await startAudio(song, my, at);
    if (started === "ok") {
      markPlaying(song);
      recordPlay(song, at);
      return;
    }
    // Policy block: the element is loaded and paused. Substituting would write a trial
    // and a pending map without anyone hearing the song (D-24).
    if (started === "blocked") {
      noteAutoplayBlocked();
      return;
    }
    // The stream failed. Anonymous sources often refuse a track without flagging it VIP, so
    // any failure gets the same treatment as a locked song: another platform's version,
    // played openly with the keep / reject toast (D-14).
    if (my === seq && (await trySubstitute(song, my, at, "无法播放"))) return;
    if (my === seq) await failCurrent(song, my, "无法播放");
  }

  /**
   * `song` can't be played on its platform. A confirmed mapping replaces the queue entry.
   * A trial plays that version with a short toast. A new substitute plays it and asks
   * whether to keep it. The queue keeps the original until the user confirms.
   * Resolves true when this took care of the song (or a newer request took over).
   */
  async function trySubstitute(song: Song, my: number, at: number, why: string): Promise<boolean> {
    const maps = useSourceMapStore();
    substituting.value = true;
    const hit = await maps.suggest(song);
    if (my !== seq) return true;
    substituting.value = false;
    if (!hit?.song) return false;
    const alt = hit.song;
    // Suggest refreshes maps. A confirmed mapping the local index missed uses the fast path:
    // replace the queue entry, no "which version" toast.
    const mapped = maps.mappedOf(song);
    if (mapped && mapped.playable !== false) {
      replaceCurrent(mapped);
      if (my === seq) void playCurrent(at);
      return true;
    }
    const altStarted = await startAudio(alt, my, at, song);
    if (altStarted === "blocked") {
      noteAutoplayBlocked();
      return true;
    }
    if (altStarted !== "ok") return my !== seq;
    markPlaying(alt);
    recordPlay(alt, at);
    const still = () => currentSong.value && keyOf(currentSong.value) === keyOf(song);
    if (hit.kind === "trial") {
      toast(`正在播放试用版本（${platformLabel(alt.platform || alt.source)}）`, {
        kind: "info",
        ms: 6_000,
        actions: [{ label: "换一个", run: () => openVersionPicker(song) }],
      });
      return true;
    }
    toast(`${platformLabel(song.platform || song.source)} ${why}「${song.name}」，正在播放 ${platformLabel(alt.platform || alt.source)} 的版本`, {
      kind: "info",
      ms: 15_000,
      actions: [
        { label: "以后都用这个", run: () => void maps.confirmTrial(song) },
        {
          label: "不是这首",
          // Blacklist this version and drop the trial, then try again: the next version
          // plays, or, with none left, the song is skipped.
          run: () =>
            void maps.decline(song, alt).then(() => {
              if (still()) void playCurrent();
            }),
        },
        { label: "换一个", to: maps.mapsRoute(song) },
      ],
    });
    return true;
  }

  /**
   * Nothing could play `song`: not its own source, not a confirmed mapping, not another
   * platform's version. Skip ahead. (A song that stops mid-play also lands here directly:
   * swapping versions halfway through would be jarring.)
   */
  async function failCurrent(song: Song, my: number, reason: string) {
    playing.value = false;
    audio.pause();
    recovering.value = true;
    const from = platformLabel(song.platform || song.source);
    try {
      if (my !== seq) return;
      recovering.value = false;
      failStreak.value++;
      if (failStreak.value >= 5) {
        stopInternal();
        toast("连续多首无法播放，已停止", { kind: "warn" });
        return;
      }
      // In single-repeat mode "next" is the same song; a song that cannot play must not be
      // retried five times in a row (D-10).
      const idx = nextIndexAfterFailure(q.value);
      if (idx < 0) {
        stopInternal();
        toast(`${from} ${reason}：${song.name}`, { kind: "warn" });
        return;
      }
      toast(`${from} ${reason}：${song.name}，播放下一首`, { kind: "warn" });
      goTo(idx);
    } finally {
      if (my === seq) recovering.value = false;
    }
  }

  function recoverCurrent() {
    const song = currentSong.value;
    if (!song || starting || recovering.value) return;
    void failCurrent(song, ++seq, "播放中断");
  }

  function noteAutoplayBlocked() {
    autoplayBlocked.value = true;
    playing.value = false;
    toast("窗口阻止了自动播放，点播放继续", {
      kind: "info",
      actions: [{ label: "播放", run: () => togglePlay() }],
    });
  }

  function togglePlay() {
    if (!audio || !currentSong.value || recovering.value) return;
    failStreak.value = 0;
    if (playing.value) {
      playing.value = false;
      clearStall();
      audio.pause();
      pushNativeSession();
      return;
    }
    if (loadedKey !== keyOf(currentSong.value) || !audio.src) {
      void playCurrent(currentTime.value);
      return;
    }
    const my = seq;
    audio.play().then(
      () => {
        if (my !== seq) return;
        playing.value = true;
        autoplayBlocked.value = false;
        armWebViewFocusHandoff();
        pushNativeSession();
      },
      // The proxied stream URL may have expired while paused: reload at the same spot.
      () => {
        if (my === seq) void playCurrent(currentTime.value);
      },
    );
  }

  function goTo(idx: number) {
    if (idx < 0) {
      stopInternal();
      return;
    }
    q.value = { ...q.value, currentIndex: idx };
    saveQueue();
    void playCurrent();
  }

  /** The user (or the media keys) asked for the next/previous song: a fresh start for the failure count (D-09). */
  function skip(dir: 1 | -1) {
    failStreak.value = 0;
    goTo(dir > 0 ? nextIndex(q.value) : prevIndex(q.value));
  }

  function seek(sec: number) {
    if (!audio) return;
    audio.currentTime = sec;
    currentTime.value = sec;
    pushNativeSession();
  }

  /**
   * now replaces the queue and plays, from `start` (an agent/card may name a row). next inserts after
   * the current song (in its group).
   * append adds to the end of `origin`'s group, or starts that group at the end of the queue; it returns what happened.
   */
  async function queueSongs(songs: Song[], mode: "now" | "next" | "append", origin?: QueueOrigin, start = 0): Promise<AppendResult | undefined> {
    const list = songs.map(plainSong);
    if (mode === "now") {
      failStreak.value = 0;
      q.value = createQueue(list, start, q.value.mode, origin);
      saveQueue();
      if (list.length) await playCurrent();
      else stopInternal(false);
      return;
    }
    if (mode === "next") {
      q.value = insertNext(q.value, list, origin);
      saveQueue();
      return;
    }
    const res = appendToGroup(q.value, list, origin ?? MANUAL_ORIGIN);
    if (res.q !== q.value) {
      q.value = res.q;
      saveQueue();
    }
    return res;
  }

  /** The 「追加到播放队列」buttons: append, then say where it went. */
  async function appendToQueue(songs: Song[], origin: QueueOrigin) {
    if (!songs.length) return;
    const res = await queueSongs(songs, "append", origin);
    if (res) toast(appendMessage(res), { kind: res.added ? "success" : "info", ms: 3500 });
    return res;
  }

  function updateMediaSession(song: Song) {
    if (!("mediaSession" in navigator)) return;
    navigator.mediaSession.metadata = new MediaMetadata({
      title: song.name,
      artist: song.artist,
      album: song.album ?? "",
      artwork: song.cover ? [{ src: song.cover }] : [],
    });
    navigator.mediaSession.setActionHandler("play", () => togglePlay());
    navigator.mediaSession.setActionHandler("pause", () => togglePlay());
    navigator.mediaSession.setActionHandler("previoustrack", () => skip(-1));
    navigator.mediaSession.setActionHandler("nexttrack", () => skip(1));
  }

  function pushNativeSession() {
    const song = currentSong.value;
    if (!audio || !song) {
      void mediaSessionStop();
      return;
    }
    const durSec =
      audio.duration && !Number.isNaN(audio.duration)
        ? audio.duration
        : duration.value || song.duration || 0;
    void mediaSessionUpdate({
      title: song.name,
      artist: song.artist,
      album: song.album,
      artworkUrl: song.cover,
      playing: playing.value,
      positionMs: Math.max(0, Math.round(audio.currentTime * 1000)),
      durationMs: Math.max(0, Math.round(durSec * 1000)),
    });
  }

  if (audio) {
    audio.addEventListener("timeupdate", () => {
      currentTime.value = audio.currentTime;
      if (audio.duration && !Number.isNaN(audio.duration)) duration.value = audio.duration;
      clearStall();
    });
    audio.addEventListener("ended", () => {
      if (q.value.mode === "one") {
        audio.currentTime = 0;
        void audio.play();
        pushNativeSession();
        return;
      }
      goTo(nextIndex(q.value));
    });
    // Start-up errors are handled by startAudio; these are mid-song failures.
    audio.addEventListener("error", () => {
      if (playing.value) recoverCurrent();
    });
    audio.addEventListener("waiting", () => {
      if (!playing.value || starting) return;
      clearStall();
      stallTimer = setTimeout(() => {
        if (playing.value) recoverCurrent();
      }, STALL_MS);
    });
    audio.addEventListener("playing", clearStall);
    // A pause that did not come from togglePlay (audio focus, headset unplug) still has to
    // clear the stall timer, or the waiting timeout skips the song as if the stream died.
    audio.addEventListener("pause", () => {
      clearStall();
      if (!playing.value) return;
      // A song that plays to its end fires "pause" right before "ended" (HTML spec). That is a
      // track change, not the user pausing: reporting "paused" here takes the Android service out
      // of the foreground, and the next song then starts from the background, which Android 17
      // mutes (D-59). "ended" moves on and reports the next song.
      if (audio.ended) return;
      if (Date.now() < webViewFocusUntil) {
        webViewFocusUntil = 0;
        void audio.play();
        return;
      }
      playing.value = false;
      pushNativeSession();
    });
    audio.addEventListener("play", () => {
      if (starting || recovering.value || !currentSong.value || playing.value) return;
      playing.value = true;
      armWebViewFocusHandoff();
      pushNativeSession();
    });
    watch(volume, (v) => {
      audio.volume = v;
      if (restored) prefsSaver.schedule();
    });
    void onMediaAction((a) => {
      switch (a.action) {
        case "play":
          if (!playing.value) togglePlay();
          break;
        case "pause":
          if (playing.value) togglePlay();
          break;
        case "next":
          skip(1);
          break;
        case "previous":
          skip(-1);
          break;
        case "seek":
          if (typeof a.positionMs === "number") seek(a.positionMs / 1000);
          break;
      }
    });
  }

  return {
    restore,
    q,
    currentSong,
    playing,
    recovering,
    substituting,
    volume,
    mode: computed(() => q.value.mode),
    currentTime,
    duration,
    queueOpen,
    lyricsOpen,
    actualSource,
    heard,
    autoplayBlocked,
    setQueue,
    replaceCurrent,
    playNow,
    queueSongs,
    appendToQueue,
    enqueueNext,
    jumpTo,
    playGroup,
    removeGroup: removeGroupFromQueue,
    removeQueueAt,
    clearQueue,
    cycleMode,
    togglePlay,
    skip,
    seek,
    playCurrent,
  };
});
