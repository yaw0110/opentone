import { beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import { nextTick } from "vue";
import type { Playlist, PlaylistCategory } from "../api";

const api = vi.hoisted(() => ({
  playlistsCategories: vi.fn(async (_p: string): Promise<PlaylistCategory[]> => []),
  playlistsRecommend: vi.fn(async (_p: string): Promise<Playlist[]> => []),
  playlistsCategory: vi.fn(async (_p: string, _c: string, _page: number): Promise<Playlist[]> => []),
}));

vi.stubGlobal("localStorage", { getItem: () => null, setItem: () => {}, removeItem: () => {} });
vi.stubGlobal("document", { documentElement: { dataset: {} } });
vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  playlistsCategories: (p: string) => api.playlistsCategories(p),
  playlistsRecommend: (p: string) => api.playlistsRecommend(p),
  playlistsCategory: (p: string, c: string, page: number) => api.playlistsCategory(p, c, page),
}));

const { usePlaylistSquare } = await import("./usePlaylistSquare");
const { useSettingsStore } = await import("../stores/settings");
const { setPlatformInfos } = await import("../platforms");

const pl = (id: string): Playlist => ({ id, name: id, cover: "" }) as Playlist;
const settle = async () => {
  for (let i = 0; i < 6; i++) await nextTick();
  await new Promise((r) => setTimeout(r, 0));
};

function enable(ids: string[]) {
  const s = useSettingsStore();
  s.selectedPlatforms = ids;
  s.platformOrder = ids;
}

beforeEach(() => {
  setActivePinia(createPinia());
  for (const f of Object.values(api)) f.mockClear();
  setPlatformInfos([]);
});

describe("歌单广场 platform choice", () => {
  it("is not ready until settings have loaded (no flash of the empty state)", async () => {
    const sq = usePlaylistSquare();
    expect(sq.ready.value).toBe(false);
    useSettingsStore().loaded = true;
    await settle();
    expect(sq.ready.value).toBe(true);
  });

  it("with no enabled platform requests nothing (never falls back to a hard-coded platform)", async () => {
    const sq = usePlaylistSquare();
    await settle();
    expect(sq.platform.value).toBe("");
    expect(sq.tabs.value).toEqual([]);
    expect(sq.loading.value).toBe(false);
    expect(api.playlistsCategories).not.toHaveBeenCalled();
    expect(api.playlistsRecommend).not.toHaveBeenCalled();
    expect(api.playlistsCategory).not.toHaveBeenCalled();
  });

  it("picks the first enabled platform once settings arrive after mount", async () => {
    const sq = usePlaylistSquare();
    await settle();
    enable(["qq", "kuwo"]);
    await settle();
    expect(sq.platform.value).toBe("qq");
    expect(api.playlistsRecommend).toHaveBeenCalledTimes(1);
    expect(api.playlistsRecommend).toHaveBeenCalledWith("qq");
    expect(api.playlistsRecommend).not.toHaveBeenCalledWith("netease");
  });

  it("moves off a platform that is switched off, and to nothing when none are left", async () => {
    enable(["qq", "kuwo"]);
    const sq = usePlaylistSquare();
    await settle();
    expect(sq.platform.value).toBe("qq");
    enable(["kuwo"]);
    await settle();
    expect(sq.platform.value).toBe("kuwo");
    enable([]);
    await settle();
    expect(sq.platform.value).toBe("");
    expect(sq.lists.value).toEqual([]);
    expect(api.playlistsRecommend).toHaveBeenLastCalledWith("kuwo");
  });

  it("falls back to the first category when there is no recommendation, and keeps the categories if that fails", async () => {
    enable(["qq"]);
    api.playlistsCategories.mockResolvedValueOnce([{ id: "c1", name: "C1" } as PlaylistCategory]);
    api.playlistsCategory.mockResolvedValueOnce([pl("a")]);
    const sq = usePlaylistSquare();
    await settle();
    expect(api.playlistsCategory).toHaveBeenCalledWith("qq", "c1", 1);
    expect(sq.catId.value).toBe("c1");
    expect(sq.lists.value.map((l) => l.id)).toEqual(["a"]);

    api.playlistsCategories.mockResolvedValueOnce([{ id: "c2", name: "C2" } as PlaylistCategory]);
    api.playlistsCategory.mockRejectedValueOnce(new Error("upstream"));
    enable(["kuwo"]);
    await settle();
    expect(sq.lists.value).toEqual([]);
    expect(sq.cats.value.map((c) => c.id)).toEqual(["c2"]);
  });

  it("ignores a slow answer for a platform the user already left", async () => {
    enable(["qq", "kuwo"]);
    let release: (v: Playlist[]) => void = () => {};
    api.playlistsRecommend.mockImplementationOnce(() => new Promise((r) => (release = r)));
    const sq = usePlaylistSquare();
    await settle();
    api.playlistsRecommend.mockResolvedValueOnce([pl("fast")]);
    sq.platform.value = "kuwo";
    await settle();
    release([pl("slow")]);
    await settle();
    expect(sq.lists.value.map((l) => l.id)).toEqual(["fast"]);
  });
});
