import { beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import { ApiError, type Song } from "../api";
import { toasts } from "./toast";

const sm = vi.hoisted(() => ({
  mappedOf: vi.fn((): Song | undefined => undefined),
  recordUnplayable: vi.fn(async () => {}),
  mapsRoute: (song: Song) => ({ path: "/source-maps", query: { key: `${song.source}:${song.id}` } }),
}));

const downloadEnqueue = vi.hoisted(() => vi.fn());

vi.mock("./sourceMap", () => ({
  useSourceMapStore: () => sm,
}));

vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  downloadEnqueue: (...args: unknown[]) => downloadEnqueue(...args),
}));

const { useDownloadsStore } = await import("./downloads");

const song = (playable?: boolean): Song => ({
  id: "1",
  name: "VIP",
  artist: "A",
  source: "qq",
  ...(playable === undefined ? {} : { playable }),
});

beforeEach(() => {
  setActivePinia(createPinia());
  toasts.value = [];
  sm.mappedOf.mockReset();
  sm.mappedOf.mockReturnValue(undefined);
  sm.recordUnplayable.mockClear();
  downloadEnqueue.mockReset();
});

describe("download enqueue gate", () => {
  it("keeps the local refusal when the song is not playable", async () => {
    await useDownloadsStore().enqueue(song(false));
    expect(downloadEnqueue).not.toHaveBeenCalled();
    expect(sm.recordUnplayable).toHaveBeenCalled();
    expect(toasts.value.at(-1)?.message).toBe("当前平台无权下载：VIP");
    expect(toasts.value.at(-1)?.actions?.[0]).toMatchObject({
      label: "去映射",
      to: { path: "/source-maps", query: { key: "qq:1" } },
    });
  });

  it("downloads the confirmed mapping the store already has", async () => {
    const mapped = { id: "2", name: "OK", artist: "B", source: "kuwo", playable: true };
    sm.mappedOf.mockReturnValue(mapped);
    downloadEnqueue.mockResolvedValue({ id: "t1" });
    await useDownloadsStore().enqueue(song(false));
    expect(downloadEnqueue).toHaveBeenCalledWith(mapped);
    expect(toasts.value.at(-1)?.message).toBe("已加入下载：OK - B");
  });

  it("treats a 409 mapping_required like the local refusal", async () => {
    downloadEnqueue.mockRejectedValue(new ApiError(409, '{"error":"mapping_required"}\n'));
    await useDownloadsStore().enqueue(song(true));
    expect(sm.recordUnplayable).toHaveBeenCalled();
    expect(toasts.value.at(-1)?.message).toBe("当前平台无权下载：VIP");
    expect(toasts.value.at(-1)?.actions?.[0]).toMatchObject({ label: "去映射" });
  });

  it("shows other failures as the error message", async () => {
    downloadEnqueue.mockRejectedValue(new ApiError(500, "boom"));
    await useDownloadsStore().enqueue(song(true));
    expect(toasts.value.at(-1)?.message).toBe("boom");
    expect(sm.recordUnplayable).not.toHaveBeenCalled();
  });
});
