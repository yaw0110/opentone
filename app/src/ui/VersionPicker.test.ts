import { beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import type { Song } from "../api";

const putSourceMap = vi.fn(async (_from: Song, _to: Song) => {});
const matchSong = vi.fn(async (song: Song, _exclude?: string[], refresh?: boolean) => {
  void refresh;
  return { candidates: [{ song, score: 1 }], matchedAt: 1 };
});

vi.stubGlobal("localStorage", { getItem: () => null, setItem: () => {}, removeItem: () => {} });
vi.stubGlobal("document", { documentElement: { dataset: {} } });
vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  putSourceMap: (from: Song, to: Song) => putSourceMap(from, to),
  matchSong: (song: Song, exclude?: string[], refresh?: boolean) => matchSong(song, exclude, refresh),
  listSourceMaps: async () => ({ maps: [], pending: [] }),
  listTrials: async () => ({ trials: [] }),
  getState: async () => null,
  putState: async () => {},
  addPlay: async () => {},
  streamUrl: (s: Song) => `http://x/api/stream?src=${s.source}&id=${s.id}`,
}));

const { confirmVersion, loadVersions } = await import("./confirmVersion");
const { usePlayerStore } = await import("../stores/player");
const { pickerRows, openVersionPicker, closePickerOnPath, versionTarget } = await import("./versionPickerState");

const song = (id: string, source: string): Song => ({ id, name: id, artist: "a", source });

describe("VersionPicker", () => {
  beforeEach(() => {
    putSourceMap.mockClear();
    matchSong.mockClear();
    setActivePinia(createPinia());
  });

  it("re-match asks the sidecar to refresh, a plain load does not", async () => {
    const from = song("1", "netease");
    await loadVersions(from, false);
    await loadVersions(from, true);
    expect(matchSong).toHaveBeenNthCalledWith(1, from, ["netease"], false);
    expect(matchSong).toHaveBeenNthCalledWith(2, from, ["netease"], true);
  });

  it("confirm calls putSourceMap and replays when that song is current", async () => {
    const from = song("1", "netease");
    const to = song("2", "kugou");
    const player = usePlayerStore();
    player.setQueue([from], 0);
    await confirmVersion(from, to);
    expect(putSourceMap).toHaveBeenCalledWith(from, to);
    expect(player.currentSong).toMatchObject({ id: "2", source: "kugou" });
  });

  it("pins the mapped version when it is not among the candidates", () => {
    const current = { ...song("m", "kugou"), name: "偏爱" };
    const rows = pickerRows([{ song: song("other", "qq"), score: 120 }], current);
    expect(rows.map((r) => r.song.id)).toEqual(["m", "other"]);
    expect(rows[0]?.score).toBeNull();
    expect(pickerRows([{ song: current, score: 90 }], current)).toEqual([{ song: current, score: 90 }]);
  });

  it("closes when the page changes and stays open on the same page", () => {
    openVersionPicker(song("1", "qq"));
    closePickerOnPath("/search", "/search");
    expect(versionTarget.value?.id).toBe("1");
    closePickerOnPath("/settings", "/search");
    expect(versionTarget.value).toBeNull();
  });

  it("confirm leaves the queue alone when a different song is playing", async () => {
    const from = song("1", "netease");
    const to = song("2", "kugou");
    const player = usePlayerStore();
    player.setQueue([song("9", "qq")], 0);
    await confirmVersion(from, to);
    expect(putSourceMap).toHaveBeenCalledWith(from, to);
    expect(player.currentSong?.id).toBe("9");
  });
});
