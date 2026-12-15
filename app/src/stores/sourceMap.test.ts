import { beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import type { MatchCandidate, Song, SourceMapPendingRow, SourceMapSearchItem, TrialRow } from "../api";
import { toasts } from "./toast";

const song = (id: string, source: string, extra: Partial<Song> = {}): Song => ({ id, name: id, artist: "a", source, ...extra });
const pendingRows: SourceMapPendingRow[] = [
  { fromKey: "netease:1", fromSong: song("1", "netease", { playable: false }), createdAt: 1 },
  { fromKey: "netease:2", fromSong: song("2", "netease", { playable: false }), createdAt: 2 },
];
const savedMaps: { fromKey: string; fromSong: Song; toSong: Song; updatedAt: number }[] = [];
const putSourceMap = vi.fn(async (from: Song, to: Song) => {
  const key = `${from.source}:${from.id}`;
  const row = { fromKey: key, fromSong: from, toSong: to, updatedAt: 1 };
  const i = savedMaps.findIndex((m) => m.fromKey === key);
  if (i >= 0) savedMaps[i] = row;
  else savedMaps.push(row);
});
const blocked: string[] = [];

// Sidecar already drops unplayable and blacklisted rows and orders the rest.
function offered(s: Song): MatchCandidate[] {
  return [
    { song: song(`alt-${s.id}`, "kugou"), score: 150 },
    { song: song(`locked-${s.id}`, "kuwo", { playable: false }), score: 190 },
  ].filter((c) => c.song.playable !== false && !blocked.includes(`${c.song.source}:${c.song.id}`));
}

const matchSong = vi.fn(async (s: Song, exclude?: string[], _refresh?: boolean) => {
  void exclude;
  return { candidates: offered(s), matchedAt: 1 };
});
const listTrials = vi.fn(async () => ({ trials: [] as TrialRow[] }));
const confirmTrial = vi.fn(async (_key: string) => ({ ok: true }));
const rejectTrial = vi.fn(async (_key: string) => ({ ok: true }));
const searchSourceMaps = vi.fn(async (_q: string, _recent?: boolean) => ({ items: [] as SourceMapSearchItem[] }));
const listSourceMaps = vi.fn(async () => ({ maps: savedMaps.map((m) => ({ ...m })), pending: pendingRows }));
const postRematch = vi.fn(async (_keys: string[]) => ({ queued: _keys.length }));
const rematchStatus = vi.fn(async (): Promise<{ pending: number; running?: string }> => ({ pending: 0 }));
const substitute = vi.fn(async (s: Song) => {
  const candidates = offered(s);
  const hit = candidates.find((c) => c.score >= 150);
  return hit ? { kind: "substitute" as const, song: hit.song, candidates } : { kind: "none" as const, candidates };
});

vi.stubGlobal("localStorage", { getItem: () => null, setItem: () => {}, removeItem: () => {} });
vi.stubGlobal("document", { documentElement: { dataset: {} } });
vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  listSourceMaps: () => listSourceMaps(),
  postRematch: (keys: string[]) => postRematch(keys),
  rematchStatus: () => rematchStatus(),
  enqueueSourceMapPending: async () => ({ added: 1 }),
  matchSong: (s: Song, exclude?: string[], refresh?: boolean) => matchSong(s, exclude, refresh),
  substitute: (s: Song) => substitute(s),
  putSourceMap: (from: Song, to: Song) => putSourceMap(from, to),
  listTrials: () => listTrials(),
  confirmTrial: (key: string) => confirmTrial(key),
  rejectTrial: (key: string) => rejectTrial(key),
  searchSourceMaps: (q: string, recent?: boolean) => searchSourceMaps(q, recent),
}));
vi.mock("./blacklist", () => ({
  useBlacklistStore: () => ({ addSong: async (s: Song) => void blocked.push(`${s.source}:${s.id}`) }),
}));

const { useSourceMapStore } = await import("./sourceMap");

describe("source map form", () => {
  beforeEach(() => {
    blocked.length = 0;
    savedMaps.length = 0;
    putSourceMap.mockClear();
    matchSong.mockClear();
    substitute.mockClear();
    listTrials.mockClear();
    confirmTrial.mockClear();
    rejectTrial.mockClear();
    searchSourceMaps.mockReset();
    searchSourceMaps.mockResolvedValue({ items: [] });
    listSourceMaps.mockClear();
    postRematch.mockClear();
    rematchStatus.mockReset();
    rematchStatus.mockResolvedValue({ pending: 0 });
    setActivePinia(createPinia());
  });

  // D-11: with no row clicked yet the form showed the first pending song but read the
  // candidates of "no song", so it said 暂无候选 and 确认 did nothing.
  it("shows and confirms the candidates of the row it displays, before any row is clicked", async () => {
    const maps = useSourceMapStore();
    await maps.refresh();
    expect(matchSong).not.toHaveBeenCalled();
    await maps.loadTargetsFor(maps.current!.fromKey);
    expect(maps.current?.fromKey).toBe("netease:1");
    expect(maps.candidates.map((c) => c.song.id)).toEqual(["alt-1"]);
    expect(maps.selectedKey).toBe("kugou:alt-1");
    await maps.confirm();
    expect(putSourceMap).toHaveBeenCalledTimes(1);
    expect(putSourceMap.mock.calls[0]![0].id).toBe("1");
    expect(putSourceMap.mock.calls[0]![1].id).toBe("alt-1");
  });

  it("suggests the best confident playable match; a declined one is blacklisted and not offered again", async () => {
    const maps = useSourceMapStore();
    const locked = song("1", "netease", { playable: false });
    const first = await maps.suggest(locked);
    expect(first.kind).toBe("substitute");
    expect(first.song?.id).toBe("alt-1");
    expect(substitute).toHaveBeenCalledTimes(1);
    expect(matchSong).not.toHaveBeenCalled();
    expect(maps.targets["netease:1"]?.candidates.map((c) => c.song.id)).toEqual(["alt-1"]);
    await maps.decline(locked, first.song!);
    expect(blocked).toEqual(["kugou:alt-1"]);
    expect(rejectTrial).toHaveBeenCalledWith("netease:1");
    expect(matchSong).toHaveBeenCalledTimes(1);
    expect((await maps.suggest(locked)).song).toBeUndefined();
    // Decline reloads only that song. Nothing walks the rest of the pending list.
    expect(matchSong.mock.calls.map((c) => c[0].id)).toEqual(["1"]);
  });

  it("follows the clicked row", async () => {
    const maps = useSourceMapStore();
    await maps.refresh();
    await maps.selectPending("netease:2");
    expect(maps.current?.fromKey).toBe("netease:2");
    expect(maps.candidates.map((c) => c.song.id)).toEqual(["alt-2"]);
  });

  // D-15: mapped rows had no way to pick another version, and loadTargetsFor ignored them.
  it("loads candidates for an already mapped song and remap points mappedOf at the new target", async () => {
    const from = song("9", "netease", { name: "江南" });
    const current = song("live", "bilibili", { name: "江南 Live" });
    savedMaps.push({ fromKey: "netease:9", fromSong: from, toSong: current, updatedAt: 1 });
    matchSong.mockImplementationOnce(async () => ({
      candidates: [
        { song: current, score: 80 },
        { song: song("alt-9", "kugou", { name: "江南" }), score: 140 },
      ],
      matchedAt: 1,
    }));
    const maps = useSourceMapStore();
    await maps.refresh();
    await maps.loadTargetsFor("netease:9");
    expect(matchSong).toHaveBeenCalledTimes(1);
    expect(matchSong.mock.calls[0]![0]).toMatchObject({ id: "9", source: "netease" });
    expect(matchSong.mock.calls[0]![1]).toEqual(["netease"]);
    expect(maps.targets["netease:9"]?.candidates.map((c) => c.song.id)).toEqual(["live", "alt-9"]);
    expect(maps.targets["netease:9"]?.selectedKey).toBe("bilibili:live");

    await maps.remap("netease:9", song("alt-9", "kugou", { name: "江南" }));
    expect(maps.mappedOf(from)).toMatchObject({ id: "alt-9", source: "kugou" });
    expect(toasts.value.at(-1)?.message).toBe("已改为：江南 → kugou");
  });

  it("loads only the selected row, and confirm does not match the rest", async () => {
    const maps = useSourceMapStore();
    await maps.refresh();
    expect(matchSong).not.toHaveBeenCalled();
    await maps.selectPending("netease:1");
    expect(matchSong.mock.calls.map((c) => c[0].id)).toEqual(["1"]);
    await maps.confirm();
    expect(matchSong.mock.calls.map((c) => c[0].id)).toEqual(["1"]);
    expect("preloadTargets" in maps).toBe(false);
  });

  it("search shows results while a query or the recent filter is set, then clears", async () => {
    const hit: SourceMapSearchItem = {
      fromKey: "netease:1",
      fromSong: song("1", "netease", { name: "晴天" }),
      state: "trial",
      toSong: song("t", "kugou"),
    };
    searchSourceMaps.mockResolvedValue({ items: [hit] });
    const maps = useSourceMapStore();
    expect(maps.showingSearch).toBe(false);
    await maps.search("晴", false);
    expect(maps.showingSearch).toBe(true);
    expect(searchSourceMaps).toHaveBeenCalledWith("晴", false);
    expect(maps.searchItems.map((i) => i.state)).toEqual(["trial"]);
    await maps.search("", false);
    expect(maps.showingSearch).toBe(false);
    expect(maps.searchItems).toEqual([]);
    await maps.search("", true);
    expect(maps.showingSearch).toBe(true);
    expect(searchSourceMaps).toHaveBeenLastCalledWith("", true);
  });

  it("confirms the listed best without loading each row", async () => {
    const alt = song("alt-1", "kugou", { name: "十年" });
    listSourceMaps.mockResolvedValueOnce({
      maps: [],
      pending: [
        {
          fromKey: "netease:1",
          fromSong: song("1", "netease", { name: "十年", playable: false }),
          createdAt: 1,
          best: { song: alt, score: 170 },
          candidateCount: 2,
        },
        {
          fromKey: "netease:2",
          fromSong: song("2", "netease", { playable: false }),
          createdAt: 2,
          candidateCount: 0,
        },
      ],
    });
    const maps = useSourceMapStore();
    await maps.refresh();
    expect(matchSong).not.toHaveBeenCalled();
    expect(maps.selectableKeys).toEqual(["netease:1"]);
    expect(maps.targetLabel("netease:1")).toBe("最佳：kugou · 十年（170）");
    expect(maps.targetLabel("netease:2")).toBe("无可用目标源");
    expect(maps.targetLabel("missing")).toBe("未加载");
    await maps.confirmKeys(["netease:1", "netease:2"]);
    expect(putSourceMap).toHaveBeenCalledTimes(1);
    expect(putSourceMap.mock.calls[0]![1]).toMatchObject({ id: "alt-1", source: "kugou" });
    // Confirm itself did not search. The one call is the open row reloading afterwards.
    expect(matchSong.mock.calls.map((c) => c[0].id)).toEqual(["1"]);
  });

  it("refreshes the list and the open row after rematch polling hits zero", async () => {
    vi.useFakeTimers();
    try {
      const maps = useSourceMapStore();
      await maps.refresh();
      await maps.selectPending("netease:1");
      listSourceMaps.mockClear();
      matchSong.mockClear();
      rematchStatus.mockReset();
      rematchStatus
        .mockResolvedValueOnce({ pending: 1, running: "netease:1" })
        .mockResolvedValue({ pending: 0 });
      await maps.rematch(["netease:1"]);
      expect(postRematch).toHaveBeenCalledWith(["netease:1"]);
      expect(maps.rematchLeft).toBe(2);
      expect(listSourceMaps).not.toHaveBeenCalled();
      expect(matchSong).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(2000);
      expect(listSourceMaps).toHaveBeenCalled();
      expect(matchSong).toHaveBeenCalled();
      expect(maps.rematchLeft).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });

});
