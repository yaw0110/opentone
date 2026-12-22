import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import type { Song } from "../api";

/** Per-source outcome of `play()`: resolve, reject, hang, or autoplay policy block. */
const behavior = new Map<string, "ok" | "fail" | "hang" | "blocked">();
let audio: FakeAudio;

class FakeAudio extends EventTarget {
  #src = "";
  currentTime = 0;
  /** Like a real media element, (re)assigning src reloads from the start. */
  get src() {
    return this.#src;
  }
  set src(v: string) {
    this.#src = v;
    this.currentTime = 0;
  }
  duration = NaN;
  volume = 1;
  paused = true;
  ended = false;
  constructor() {
    super();
    audio = this;
  }
  play() {
    const source = new URL(this.src).searchParams.get("src")!;
    const b = behavior.get(source) ?? "ok";
    if (b === "hang") return new Promise<void>(() => {});
    if (b === "fail") {
      queueMicrotask(() => this.dispatchEvent(new Event("error")));
      return Promise.reject(new Error("NotSupported"));
    }
    if (b === "blocked") {
      return Promise.reject(
        new DOMException("The request is not allowed by the user agent.", "NotAllowedError"),
      );
    }
    // A real element has metadata (and applied any pending seek) before play() resolves.
    this.dispatchEvent(new Event("loadedmetadata"));
    this.paused = false;
    return Promise.resolve();
  }
  pause() {
    this.paused = true;
  }
}

const mem = new Map<string, string>();
vi.stubGlobal("Audio", FakeAudio);
vi.stubGlobal("localStorage", {
  getItem: (k: string) => mem.get(k) ?? null,
  setItem: (k: string, v: string) => void mem.set(k, v),
  removeItem: (k: string) => void mem.delete(k),
});
vi.stubGlobal("document", { documentElement: { dataset: {} } });

const addPlay = vi.fn(async (_s: Song) => {});
const state = new Map<string, unknown>();
const mappedOf = vi.fn((_s: Song) => undefined as Song | undefined);
const recordUnplayable = vi.fn(async (_s?: Song) => {});
const suggest = vi.fn(async (_s: Song): Promise<{ kind: "mapped" | "trial" | "substitute" | "none"; song?: Song } | undefined> => undefined);
const confirmTrial = vi.fn(async (_s: Song) => {});
const decline = vi.fn(async (_s: Song, _alt: Song) => {});
vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  streamUrl: (s: Song) => `http://x/api/stream?src=${s.source}&id=${s.id}`,
  addPlay: (s: Song) => addPlay(s),
  getState: async (k: string) => state.get(k) ?? null,
  putState: async (k: string, v: unknown) => void state.set(k, JSON.parse(JSON.stringify(v))),
  getConfig: vi.fn(),
  putConfig: vi.fn(),
  listSourceMaps: async () => ({ maps: [], pending: [] }),
  enqueueSourceMapPending: async () => ({ added: 0 }),
}));
vi.mock("./sourceMap", () => ({
  useSourceMapStore: () => ({ mappedOf, recordUnplayable, suggest, confirmTrial, decline, mapsRoute: () => ({ path: "/source-maps" }) }),
  songKey: (s: Song) => `${s.source}:${s.id}`,
}));

const { mediaUpdate, mediaStop, mediaHandlers } = vi.hoisted(() => ({
  mediaUpdate: vi.fn(),
  mediaStop: vi.fn(),
  mediaHandlers: [] as Array<(a: { action: string; positionMs?: number }) => void>,
}));

vi.mock("../platform", () => ({
  mediaSessionUpdate: (state: unknown) => mediaUpdate(state),
  mediaSessionStop: () => mediaStop(),
  onMediaAction: (cb: (a: { action: string; positionMs?: number }) => void) => {
    mediaHandlers.push(cb);
    return Promise.resolve(() => {});
  },
}));

const { usePlayerStore } = await import("./player");
const { toasts } = await import("./toast");
const { versionTarget } = await import("../ui/versionPickerState");

const song = (id: string, source: string, extra: Partial<Song> = {}): Song => ({
  id,
  name: `歌${id}`,
  artist: "a",
  source,
  ...extra,
});
const flush = () => new Promise((r) => setTimeout(r, 0));
const playingSource = () => new URL(audio.src).searchParams.get("src");
const sub = (s: Song) => ({ kind: "substitute" as const, song: s });

describe("player failure handling (no cross-platform rematch)", () => {
  beforeEach(() => {
    mem.clear();
    state.clear();
    behavior.clear();
    addPlay.mockClear();
    mappedOf.mockReset();
    recordUnplayable.mockReset();
    mappedOf.mockReturnValue(undefined);
    suggest.mockReset();
    suggest.mockResolvedValue(undefined);
    confirmTrial.mockClear();
    decline.mockClear();
    versionTarget.value = null;
    toasts.value = [];
    setActivePinia(createPinia());
  });
  afterEach(() => vi.useRealTimers());

  it("skips to the next song when the current source cannot play", async () => {
    behavior.set("qq", "fail");
    const p = usePlayerStore();
    p.setQueue([song("1", "qq"), song("2", "netease")], 0);
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("2"));
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(playingSource()).toBe("netease");
    expect(toasts.value.map((t) => t.message).join()).toContain("无法播放");
  });

  it("a song whose stream fails plays another platform's version, even when not marked VIP (D-14)", async () => {
    behavior.set("qq", "fail");
    suggest.mockResolvedValue(sub(song("1k", "kuwo")));
    const p = usePlayerStore();
    p.setQueue([song("1", "qq"), song("2", "netease")], 0);
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(p.currentSong?.id).toBe("1"); // the queue keeps the original until the user confirms
    expect(playingSource()).toBe("kuwo");
    expect(suggest).toHaveBeenCalledWith(expect.objectContaining({ id: "1", source: "qq" }));
    expect(toasts.value.map((t) => t.message).join()).toContain("无法播放「歌1」，正在播放");
  });

  it("with no substitute to offer, an unplayable song is skipped", async () => {
    const p = usePlayerStore();
    p.setQueue([song("1", "qq", { playable: false }), song("2", "netease")], 0);
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("2"));
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(playingSource()).toBe("netease");
    expect(suggest).toHaveBeenCalledWith(expect.objectContaining({ id: "1", source: "qq" }));
    expect(toasts.value.map((t) => t.message).join()).toContain("无权播放");
  });

  it("plays another platform's version right away and asks whether to keep it", async () => {
    const alt = song("1k", "kuwo");
    suggest.mockResolvedValue(sub(alt));
    const p = usePlayerStore();
    const locked = song("1", "qq", { playable: false });
    p.setQueue([locked, song("2", "netease")], 0);
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(playingSource()).toBe("kuwo");
    expect(p.actualSource).toBe("kuwo");
    expect(p.currentSong).toMatchObject({ id: "1", source: "qq" }); // the queue keeps the original
    expect(addPlay).toHaveBeenCalledWith(expect.objectContaining({ id: "1k", source: "kuwo" }));
    const t = toasts.value.find((x) => x.message.includes("正在播放"))!;
    expect(t.actions!.map((a) => a.label)).toEqual(["以后都用这个", "不是这首", "换一个"]);

    // Pausing and resuming continues the substitute instead of looking for one again.
    p.togglePlay();
    p.togglePlay();
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(suggest).toHaveBeenCalledTimes(1);

    (t.actions![0] as { run: () => void }).run();
    expect(confirmTrial).toHaveBeenCalledWith(locked);
  });

  it("plays a trial version with a short toast whose 换一个 opens the version picker", async () => {
    const alt = song("1k", "kuwo");
    suggest.mockResolvedValue({ kind: "trial", song: alt });
    const p = usePlayerStore();
    const locked = song("1", "qq", { playable: false });
    p.setQueue([locked], 0);
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(playingSource()).toBe("kuwo");
    expect(p.currentSong).toMatchObject({ id: "1", source: "qq" });
    const t = toasts.value.find((x) => x.message.includes("试用版本"))!;
    expect(t.message).toBe("正在播放试用版本（kuwo）");
    expect(t.actions!.map((a) => a.label)).toEqual(["换一个"]);
    (t.actions![0] as { run: () => void }).run();
    expect(versionTarget.value).toMatchObject({ id: "1", source: "qq" });
  });

  it("declining a substitute blacklists it and tries the next version, then skips when none is left", async () => {
    suggest.mockResolvedValueOnce(sub(song("1k", "kuwo"))).mockResolvedValueOnce(sub(song("1g", "kugou")));
    const p = usePlayerStore();
    p.setQueue([song("1", "qq", { playable: false }), song("2", "netease")], 0);
    await vi.waitFor(() => expect(playingSource()).toBe("kuwo"));
    const pick = (alt: string) => toasts.value.find((x) => x.message.includes("正在播放") && x.message.includes(alt))!;
    await vi.waitFor(() => expect(pick("kuwo")).toBeTruthy());
    (pick("kuwo").actions![1] as { run: () => void }).run();
    expect(decline).toHaveBeenCalledWith(expect.objectContaining({ id: "1" }), expect.objectContaining({ id: "1k" }));
    await vi.waitFor(() => expect(playingSource()).toBe("kugou"));
    expect(p.currentSong?.id).toBe("1");

    await vi.waitFor(() => expect(pick("kugou")).toBeTruthy());
    (pick("kugou").actions![1] as { run: () => void }).run();
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("2"));
    await vi.waitFor(() => expect(playingSource()).toBe("netease"));
  });

  // D-24: an autoplay-policy rejection was treated like a dead stream, so trySubstitute
  // wrote a trial and a pending map before any audio was heard.
  it("an autoplay block does not rematch or record a pending map (D-24)", async () => {
    behavior.set("qq", "blocked");
    suggest.mockResolvedValue(sub(song("1k", "kuwo")));
    const p = usePlayerStore();
    p.setQueue([song("1", "qq"), song("2", "netease")], 0);
    await vi.waitFor(() =>
      expect(toasts.value.map((t) => t.message).join()).toContain("窗口阻止了自动播放"),
    );
    expect(p.currentSong?.id).toBe("1");
    expect(p.playing).toBe(false);
    expect(playingSource()).toBe("qq");
    expect(audio.paused).toBe(true);
    expect(suggest).not.toHaveBeenCalled();
    expect(recordUnplayable).not.toHaveBeenCalled();
    const t = toasts.value.find((x) => x.message.includes("窗口阻止了自动播放"))!;
    expect(t.actions?.map((a) => a.label)).toEqual(["播放"]);

    behavior.set("qq", "ok");
    (t.actions![0] as { run: () => void }).run();
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(playingSource()).toBe("qq");
    expect(suggest).not.toHaveBeenCalled();
    expect(recordUnplayable).not.toHaveBeenCalled();
  });

  it("a substitute that fails to play falls back to skipping", async () => {
    behavior.set("kuwo", "fail");
    suggest.mockResolvedValue(sub(song("1k", "kuwo")));
    const p = usePlayerStore();
    p.setQueue([song("1", "qq", { playable: false }), song("2", "netease")], 0);
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("2"));
    await vi.waitFor(() => expect(playingSource()).toBe("netease"));
  });

  it("plays a user-confirmed mapping instead of skipping", async () => {
    mappedOf.mockReturnValue(song("1b", "kuwo"));
    const p = usePlayerStore();
    p.setQueue([song("1", "qq", { playable: false }), song("2", "netease")], 0);
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(p.currentSong?.source).toBe("kuwo");
    expect(playingSource()).toBe("kuwo");
    expect(recordUnplayable).not.toHaveBeenCalled();
  });

  it("mid-song failure skips ahead instead of rematching", async () => {
    const p = usePlayerStore();
    p.setQueue([song("1", "netease"), song("2", "qq")], 0);
    await vi.waitFor(() => expect(p.playing).toBe(true));
    audio.currentTime = 95;
    audio.dispatchEvent(new Event("error"));
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("2"));
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(playingSource()).toBe("qq");
    expect(toasts.value.map((t) => t.message).join()).toContain("播放中断");
  });

  it("resume after pause continues instead of restarting", async () => {
    const p = usePlayerStore();
    p.setQueue([song("1", "netease")], 0);
    await vi.waitFor(() => expect(p.playing).toBe(true));
    const src = audio.src;
    audio.currentTime = 40;
    p.togglePlay();
    expect(p.playing).toBe(false);
    p.togglePlay();
    await flush();
    expect(p.playing).toBe(true);
    expect(audio.src).toBe(src);
    expect(audio.currentTime).toBe(40);
  });

  it("records one play per song start on the requested source", async () => {
    const p = usePlayerStore();
    p.setQueue([song("1", "qq"), song("2", "netease")], 0);
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(addPlay.mock.calls.map(([s]) => s.source)).toEqual(["qq"]);

    p.togglePlay();
    p.togglePlay(); // pause/resume: no new record
    await flush();
    expect(addPlay).toHaveBeenCalledTimes(1);

    p.skip(1);
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("2"));
    await vi.waitFor(() => expect(addPlay).toHaveBeenCalledTimes(2));
  });

  it("stops after too many consecutive failures", async () => {
    behavior.set("qq", "fail");
    behavior.set("netease", "fail");
    behavior.set("kuwo", "fail");
    behavior.set("kugou", "fail");
    behavior.set("migu", "fail");
    const p = usePlayerStore();
    p.setQueue(
      [
        song("1", "qq"),
        song("2", "netease"),
        song("3", "kuwo"),
        song("4", "kugou"),
        song("5", "migu"),
      ],
      0,
    );
    await vi.waitFor(() =>
      expect(toasts.value.map((t) => t.message).join()).toContain("连续多首无法播放"),
    );
    expect(p.playing).toBe(false);
  });
});

describe("player defects", () => {
  beforeEach(() => {
    state.clear();
    behavior.clear();
    mappedOf.mockReset();
    mappedOf.mockReturnValue(undefined);
    recordUnplayable.mockReset();
    toasts.value = [];
    setActivePinia(createPinia());
  });

  // D-09: after "连续多首无法播放，已停止" the count stayed at 5, so the very next failure
  // stopped playback again instead of skipping ahead.
  it("a user-started play begins a fresh failure count", async () => {
    for (const s of ["a", "b", "c", "d", "e"]) behavior.set(s, "fail");
    const p = usePlayerStore();
    p.setQueue(["a", "b", "c", "d", "e"].map((s, i) => song(String(i), s)), 0);
    await vi.waitFor(() => expect(toasts.value.map((t) => t.message).join()).toContain("连续多首无法播放"));
    toasts.value = [];
    p.setQueue([song("x", "a"), song("y", "ok")], 0);
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("y"));
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(toasts.value.map((t) => t.message).join()).not.toContain("连续多首无法播放");
  });

  // D-10: in single-repeat mode "next" is the same song, so an unplayable song was retried
  // five times before giving up.
  it("single-repeat mode moves on from a song that cannot play", async () => {
    behavior.set("bad", "fail");
    const p = usePlayerStore();
    p.cycleMode(); // loop -> one
    expect(p.mode).toBe("one");
    p.setQueue([song("1", "bad"), song("2", "ok")], 0);
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("2"));
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(toasts.value.filter((t) => t.message.includes("无法播放")).length).toBe(1);
  });

  // D-08: "下一首播放" in shuffle mode left the shuffle order stale, silently dropping back
  // to list order.
  it("enqueueNext in shuffle mode plays the inserted song next and stays shuffled", async () => {
    const p = usePlayerStore();
    p.cycleMode();
    p.cycleMode(); // loop -> one -> shuffle
    p.setQueue([song("1", "ok"), song("2", "ok"), song("3", "ok")], 0);
    await vi.waitFor(() => expect(p.playing).toBe(true));
    p.enqueueNext(song("new", "ok"));
    expect(p.q.shuffleOrder).toHaveLength(4);
    expect(new Set(p.q.shuffleOrder).size).toBe(4);
    p.skip(1);
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("new"));
  });
});

describe("player state persistence", () => {
  beforeEach(() => {
    mem.clear();
    state.clear();
    setActivePinia(createPinia());
  });

  it("restores queue, mode and volume; reads volume from the old combined key when prefs are absent", async () => {
    state.set("player", { volume: 0.3, mode: "one", songs: [song("1", "qq")], currentIndex: 0 });
    let p = usePlayerStore();
    await p.restore();
    expect(p.currentSong?.id).toBe("1");
    expect(p.volume).toBe(0.3);
    expect(p.mode).toBe("one");

    state.set("player-prefs", { volume: 0.6 });
    setActivePinia(createPinia());
    p = usePlayerStore();
    await p.restore();
    expect(p.volume).toBe(0.6);
  });

  it("changing the volume saves only the prefs, not the whole queue", async () => {
    state.set("player", { mode: "loop", songs: [song("1", "qq")], currentIndex: 0 });
    const p = usePlayerStore();
    await p.restore();
    await new Promise((r) => setTimeout(r, 500)); // restore() re-saves the queue once
    const before = state.get("player");
    p.volume = 0.2;
    await vi.waitFor(() => expect(state.get("player-prefs")).toEqual({ volume: 0.2 }), { timeout: 2000 });
    expect(state.get("player")).toBe(before);
  });

  it("saves queue changes only after restoring, so startup can't wipe the saved queue", async () => {
    const saved = { mode: "loop", songs: [song("1", "qq"), song("2", "qq")], currentIndex: 1 };
    state.set("player", saved);
    const p = usePlayerStore();
    p.volume = 0.2; // before restore: nothing may be written over the saved state
    p.cycleMode();
    await new Promise((r) => setTimeout(r, 500));
    expect(state.get("player")).toBe(saved);
    expect(state.has("player-prefs")).toBe(false);
    await p.restore();
    expect(p.currentSong?.id).toBe("2");
    p.cycleMode();
    await vi.waitFor(() => expect(state.get("player")).toMatchObject({ mode: "one", currentIndex: 1 }), {
      timeout: 2000,
    });
  });
});

describe("player native media session", () => {
  beforeEach(() => {
    state.clear();
    behavior.clear();
    mediaUpdate.mockClear();
    mediaStop.mockClear();
    mappedOf.mockReset();
    mappedOf.mockReturnValue(undefined);
    suggest.mockReset();
    suggest.mockResolvedValue(undefined);
    toasts.value = [];
    setActivePinia(createPinia());
  });

  function action() {
    const cb = mediaHandlers.at(-1);
    if (!cb) throw new Error("media action handler missing");
    return cb;
  }

  it("pushes metadata on play, pause, seek and stop", async () => {
    const p = usePlayerStore();
    p.setQueue([song("1", "netease", { name: "Yellow", artist: "Coldplay", album: "Parachutes", cover: "https://c/y.jpg", duration: 269 })], 0);
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(mediaUpdate).toHaveBeenCalledWith(
      expect.objectContaining({
        title: "Yellow",
        artist: "Coldplay",
        album: "Parachutes",
        artworkUrl: "https://c/y.jpg",
        playing: true,
        positionMs: 0,
        durationMs: 269_000,
      }),
    );

    p.togglePlay();
    expect(p.playing).toBe(false);
    expect(mediaUpdate).toHaveBeenLastCalledWith(expect.objectContaining({ playing: false, title: "Yellow" }));

    p.seek(12.4);
    expect(mediaUpdate).toHaveBeenLastCalledWith(expect.objectContaining({ positionMs: 12_400, playing: false }));

    p.togglePlay();
    await flush();
    expect(p.playing).toBe(true);
    expect(mediaUpdate).toHaveBeenLastCalledWith(expect.objectContaining({ playing: true, positionMs: 12_400 }));

    mediaStop.mockClear();
    p.clearQueue();
    expect(mediaStop).toHaveBeenCalled();
    expect(p.playing).toBe(false);
  });

  it("applies notification actions with the existing controls", async () => {
    const p = usePlayerStore();
    p.setQueue([song("1", "netease", { name: "Yellow" }), song("2", "qq", { name: "Sparks" })], 0);
    await vi.waitFor(() => expect(p.playing).toBe(true));
    action()({ action: "next" });
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("2"));
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(mediaUpdate).toHaveBeenCalledWith(expect.objectContaining({ title: "Sparks", playing: true }));

    action()({ action: "previous" });
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("1"));

    action()({ action: "pause" });
    expect(p.playing).toBe(false);
    action()({ action: "seek", positionMs: 8_000 });
    expect(p.currentTime).toBe(8);
    action()({ action: "play" });
    await flush();
    expect(p.playing).toBe(true);
  });

  it("a focus pause does not skip the song", async () => {
    const p = usePlayerStore();
    p.setQueue([song("1", "netease"), song("2", "qq")], 0);
    await vi.waitFor(() => expect(p.playing).toBe(true));

    audio.dispatchEvent(new Event("waiting"));
    action()({ action: "pause" });
    expect(p.playing).toBe(false);

    vi.useFakeTimers();
    await vi.advanceTimersByTimeAsync(20_000);
    vi.useRealTimers();

    audio.dispatchEvent(new Event("error"));
    await flush();
    expect(p.currentSong?.id).toBe("1");
    expect(p.playing).toBe(false);
    expect(toasts.value.map((t) => t.message).join()).not.toContain("\u64ad\u653e\u4e2d\u65ad");

    audio.dispatchEvent(new Event("play"));
    expect(p.playing).toBe(true);
    expect(mediaUpdate).toHaveBeenLastCalledWith(expect.objectContaining({ playing: true }));
  });

  it("a song playing to its end is a track change, never reported as paused (D-59)", async () => {
    const p = usePlayerStore();
    p.setQueue([song("1", "netease"), song("2", "netease")], 0);
    await vi.waitFor(() => expect(p.playing).toBe(true));
    mediaUpdate.mockClear();
    // HTML spec order at the end of a track: paused becomes true, "pause", then "ended".
    audio.paused = true;
    audio.ended = true;
    audio.dispatchEvent(new Event("pause"));
    expect(p.playing).toBe(true);
    expect(mediaUpdate).not.toHaveBeenCalled();
    audio.dispatchEvent(new Event("ended"));
    audio.ended = false;
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("2"));
    await vi.waitFor(() => expect(p.playing).toBe(true));
    expect(mediaUpdate.mock.calls.every(([s]) => s.playing)).toBe(true);
    expect(mediaUpdate).toHaveBeenLastCalledWith(expect.objectContaining({ playing: true }));
  });

  it("replays once when Android WebView drops focus on session start", async () => {
    const prev = navigator.userAgent;
    Object.defineProperty(navigator, "userAgent", { value: "Android", configurable: true });
    try {
      const p = usePlayerStore();
      p.setQueue([song("1", "netease", { name: "Yellow" })], 0);
      await vi.waitFor(() => expect(p.playing).toBe(true));
      const play = vi.spyOn(audio, "play");
      audio.dispatchEvent(new Event("pause"));
      expect(p.playing).toBe(true);
      expect(play).toHaveBeenCalledOnce();
      expect(mediaUpdate).toHaveBeenLastCalledWith(expect.objectContaining({ playing: true }));
      audio.dispatchEvent(new Event("pause"));
      expect(p.playing).toBe(false);
      expect(mediaUpdate).toHaveBeenLastCalledWith(expect.objectContaining({ playing: false }));
    } finally {
      Object.defineProperty(navigator, "userAgent", { value: prev, configurable: true });
    }
  });
});

describe("player queue groups (Q1)", () => {
  const night = { key: "session:s1", kind: "session" as const, title: "夜跑" };
  const chart = { key: "toplist:qq:1", kind: "toplist" as const, title: "飙升榜" };
  const groupsOf = (p: ReturnType<typeof usePlayerStore>) =>
    p.q.groups.map((g) => `${g.key}=${p.q.songs.filter((_, i) => p.q.groupOf[i] === g.key).map((s) => s.id).join("")}`);

  beforeEach(() => {
    mem.clear();
    state.clear();
    behavior.clear();
    toasts.value = [];
    setActivePinia(createPinia());
  });

  it("appending the same source twice keeps its songs together; another source is its own group", async () => {
    const p = usePlayerStore();
    p.setQueue([song("a", "ok"), song("b", "ok")], 0, false, night);
    await p.queueSongs([song("t1", "ok")], "append", chart);
    await p.queueSongs([song("c", "ok"), song("a", "ok")], "append", night);
    expect(groupsOf(p)).toEqual(["session:s1=abc", "toplist:qq:1=t1"]);
    expect(p.q.songs.map((s) => s.id)).toEqual(["a", "b", "c", "t1"]);
    expect(p.q.currentIndex).toBe(0);
  });

  it("append without an origin goes to the manual group", async () => {
    const p = usePlayerStore();
    await p.queueSongs([song("a", "ok")], "append");
    await p.queueSongs([song("b", "ok")], "append");
    expect(groupsOf(p)).toEqual(["manual=ab"]);
  });

  it("appendToQueue says where the songs went", async () => {
    const p = usePlayerStore();
    p.setQueue([song("a", "ok")], 0, false, night);
    await p.appendToQueue([song("b", "ok"), song("c", "ok")], night);
    expect(toasts.value.at(-1)?.message).toBe("已追加到「夜跑」组的末尾（2 首）");
    await p.appendToQueue([song("b", "ok")], night);
    expect(toasts.value.at(-1)?.message).toBe("「夜跑」的歌已经都在队列里了");
  });

  it("setQueue replaces everything and leaves one group; next joins the playing song's group", async () => {
    const p = usePlayerStore();
    p.setQueue([song("a", "ok")], 0, false, night);
    await p.queueSongs([song("t1", "ok")], "append", chart);
    p.setQueue([song("x", "ok"), song("y", "ok")], 0, false, chart);
    expect(groupsOf(p)).toEqual(["toplist:qq:1=xy"]);
    p.enqueueNext(song("n", "ok"), night);
    await p.queueSongs([song("m", "ok")], "next", night);
    expect(p.q.songs.map((s) => s.id)).toEqual(["x", "m", "n", "y"]);
    expect(groupsOf(p)).toEqual(["toplist:qq:1=xmny"]);
  });

  it("now queues the whole list and starts at the given row", async () => {
    const p = usePlayerStore();
    await p.queueSongs([song("a", "ok"), song("b", "ok"), song("c", "ok")], "now", night);
    expect(p.q.currentIndex).toBe(0);
    await p.queueSongs([song("x", "ok"), song("y", "ok"), song("z", "ok")], "now", chart, 2);
    expect(p.q.songs.map((s) => s.id)).toEqual(["x", "y", "z"]);
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("z"));
    expect(p.q.currentIndex).toBe(2);
    expect(groupsOf(p)).toEqual(["toplist:qq:1=xyz"]);
  });

  it("jumpTo, playGroup and removeGroup keep the groups", async () => {
    const p = usePlayerStore();
    p.setQueue([song("a", "ok"), song("b", "ok")], 0, false, night);
    await p.queueSongs([song("t1", "ok"), song("t2", "ok")], "append", chart);
    p.playGroup(chart.key);
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("t1"));
    p.jumpTo(1);
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("b"));
    expect(groupsOf(p)).toEqual(["session:s1=ab", "toplist:qq:1=t1t2"]);
    p.removeGroup(night.key);
    await vi.waitFor(() => expect(p.currentSong?.id).toBe("t1"));
    expect(groupsOf(p)).toEqual(["toplist:qq:1=t1t2"]);
  });

  it("saves the groups and restores them", async () => {
    let p = usePlayerStore();
    await p.restore();
    p.setQueue([song("a", "ok")], 0, false, night);
    await p.queueSongs([song("t1", "ok")], "append", chart);
    await vi.waitFor(() => expect(state.get("player")).toMatchObject({ groupOf: [night.key, chart.key], groups: [night, chart] }), { timeout: 2000 });

    setActivePinia(createPinia());
    p = usePlayerStore();
    await p.restore();
    expect(groupsOf(p)).toEqual(["session:s1=a", "toplist:qq:1=t1"]);
    expect(p.q.groups).toEqual([night, chart]);
  });

  it("restores a queue saved before groups existed as one 播放队列 group", async () => {
    state.set("player", { mode: "loop", songs: [song("1", "ok"), song("2", "ok")], currentIndex: 1 });
    const p = usePlayerStore();
    await p.restore();
    expect(p.currentSong?.id).toBe("2");
    expect(p.q.groups).toEqual([{ key: "manual", kind: "manual", title: "播放队列" }]);
    await p.queueSongs([song("3", "ok")], "append", night);
    expect(groupsOf(p)).toEqual(["manual=12", "session:s1=3"]);
  });
});
