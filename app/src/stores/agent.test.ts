import { beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import type { Song } from "../api";
import { confirmRequest } from "../ui/confirmBar";
import { useChatStore } from "./chat";
import { usePresentStore } from "./present";
import { DEFAULT_ID, useLibraryStore } from "./library";
import { toasts } from "./toast";
import { runAgentOp } from "./agent";

const playerState = vi.hoisted(() => ({
  q: { songs: [] as Song[], currentIndex: -1, mode: "loop" as const },
  playing: false,
  currentTime: 0,
  currentSong: undefined as Song | undefined,
  heard: undefined as Song | undefined,
  autoplayBlocked: false,
  queueSongs: vi.fn(async (_songs: Song[], _mode: string) => {}),
  togglePlay: vi.fn(),
  skip: vi.fn(),
}));

vi.mock("./player", () => ({
  usePlayerStore: () => playerState,
}));

const server = vi.hoisted(() => ({ lib: undefined as undefined | ReturnType<typeof import("../test/fakeLibraryApi").createFakeLibrary> }));
const noteApi = vi.hoisted(() => ({ post: vi.fn(async (_id: string, _note: unknown) => ({ ok: true, note: {} })) }));
vi.mock("../api", async (orig) => {
  const { createFakeLibrary } = await import("../test/fakeLibraryApi");
  server.lib = createFakeLibrary();
  return { ...(await orig<typeof import("../api")>()), ...server.lib.api, postAgentNote: noteApi.post };
});
const fake = () => server.lib!;

const song = (id: string, source = "netease"): Song => ({ id, name: `s${id}`, artist: "a", source });

async function fresh() {
  setActivePinia(createPinia());
  const lib = useLibraryStore();
  await lib.init();
  return lib;
}

function undoLast() {
  const item = toasts.value.at(-1);
  const action = item?.actions?.find((a) => a.label === "撤销");
  if (!action || !("run" in action)) throw new Error("no undo");
  action.run();
}

beforeEach(() => {
  fake().reset();
  toasts.value = [];
  confirmRequest.value = null;
  playerState.q = { songs: [], currentIndex: -1, mode: "loop" };
  playerState.playing = false;
  playerState.currentTime = 0;
  playerState.currentSong = undefined;
  playerState.heard = undefined;
  playerState.autoplayBlocked = false;
  playerState.queueSongs.mockReset();
  playerState.togglePlay.mockReset();
  playerState.skip.mockReset();
  noteApi.post.mockClear();
});

describe("agent executor", () => {
  it("prefixes in-app agent toasts with 助手", async () => {
    const lib = await fresh();
    const res = await runAgentOp("playlist.create", { name: "深夜", songs: [song("1")] }, "app");
    expect(res.ok).toBe(true);
    expect(toasts.value[0]?.message).toBe("助手：已创建歌单『深夜』（1 首）");
    expect(lib.playlists.some((p) => p.name === "深夜")).toBe(true);
  });

  it("creates a playlist and undo deletes it", async () => {
    const lib = await fresh();
    const res = await runAgentOp("playlist.create", { name: "深夜", songs: [song("1"), song("2"), song("3")] });
    expect(res.ok).toBe(true);
    if (!res.ok) return;
    expect(res.result).toMatchObject({ name: "深夜", added: 3 });
    const created = lib.playlists.find((p) => p.name === "深夜");
    expect(created?.songs).toHaveLength(3);
    expect(toasts.value[0]?.message).toBe("外部 agent：已创建歌单『深夜』（3 首）");
    expect(toasts.value[0]?.actions?.some((a) => a.label === "查看" && "to" in a)).toBe(true);
    undoLast();
    expect(lib.playlists.map((p) => p.name)).toEqual(["我的歌单"]);
  });

  it("skips songs already in the playlist", async () => {
    const lib = await fresh();
    const p = lib.create("跑步")!;
    lib.addSong(p.id, song("1"), { quiet: true });
    toasts.value = [];
    const res = await runAgentOp("playlist.add", {
      playlist_id: p.id,
      songs: [song("1"), song("2"), song("2")],
    });
    expect(res).toEqual({ ok: true, result: { added: 1, skipped: 2 } });
    expect(lib.find(p.id)!.songs.map((s) => s.id)).toEqual(["1", "2"]);
    expect(toasts.value).toHaveLength(1);
    undoLast();
    expect(lib.find(p.id)!.songs.map((s) => s.id)).toEqual(["1"]);
  });

  it("removes songs", async () => {
    const lib = await fresh();
    const p = lib.create("跑步")!;
    lib.addSong(p.id, song("1"), { quiet: true });
    lib.addSong(p.id, song("2"), { quiet: true });
    const res = await runAgentOp("playlist.remove", { playlist_id: p.id, songs: [song("2"), song("9")] });
    expect(res).toEqual({ ok: true, result: { removed: 1 } });
    expect(lib.find(p.id)!.songs.map((s) => s.id)).toEqual(["1"]);
    undoLast();
    expect(lib.find(p.id)!.songs.map((s) => s.id)).toEqual(["1", "2"]);
  });

  it("reorder result notes when the playlist uses a non-default sort", async () => {
    const lib = await fresh();
    const p = lib.create("跑步")!;
    lib.addSong(p.id, song("1"), { quiet: true });
    lib.setSort(p.id, "name");
    const res = await runAgentOp("playlist.reorder", { playlist_id: p.id, songs: [song("1")] });
    expect(res).toEqual({ ok: true, result: { count: 1, note: "当前按歌名显示，切回默认顺序可见" } });
  });

  it("reorders given songs to the front and keeps the rest", async () => {
    const lib = await fresh();
    const p = lib.create("跑步")!;
    for (const id of ["a", "b", "c", "d"]) lib.addSong(p.id, song(id), { quiet: true });
    const res = await runAgentOp("playlist.reorder", {
      playlist_id: p.id,
      songs: [song("c"), song("c"), song("a"), song("z")],
    });
    expect(res).toEqual({ ok: true, result: { count: 4 } });
    expect(lib.find(p.id)!.songs.map((s) => s.id)).toEqual(["c", "a", "b", "d"]);
    undoLast();
    expect(lib.find(p.id)!.songs.map((s) => s.id)).toEqual(["a", "b", "c", "d"]);
  });

  it("renames and undo restores the old name", async () => {
    const lib = await fresh();
    const p = lib.create("跑步")!;
    const res = await runAgentOp("playlist.rename", { playlist_id: p.id, name: "夜跑" });
    expect(res).toEqual({ ok: true, result: { name: "夜跑" } });
    undoLast();
    expect(lib.find(p.id)!.name).toBe("跑步");
  });

  it("refuses to delete the default playlist without asking", async () => {
    await fresh();
    const res = await runAgentOp("playlist.delete", { playlist_id: DEFAULT_ID });
    expect(res).toEqual({ ok: false, error: "默认歌单不能删除" });
    expect(confirmRequest.value).toBeNull();
  });

  it("treats cancel as a refusal", async () => {
    const lib = await fresh();
    const p = lib.create("临时")!;
    const pending = runAgentOp("playlist.delete", { playlist_id: p.id });
    await vi.waitFor(() => expect(confirmRequest.value?.cancel).toBe("保留"));
    confirmRequest.value!.choose(false);
    await expect(pending).resolves.toEqual({ ok: false, error: "用户没有确认删除" });
    expect(lib.find(p.id)).toBeTruthy();
  });

  it("treats a 60s silence as a refusal", async () => {
    const lib = await fresh();
    const p = lib.create("临时")!;
    vi.useFakeTimers();
    try {
      const pending = runAgentOp("playlist.delete", { playlist_id: p.id });
      await vi.advanceTimersByTimeAsync(59_000);
      expect(lib.find(p.id)).toBeTruthy();
      await vi.advanceTimersByTimeAsync(1_000);
      await expect(pending).resolves.toEqual({ ok: false, error: "用户没有确认删除" });
      expect(lib.find(p.id)).toBeTruthy();
    } finally {
      vi.useRealTimers();
    }
  });

  it("deletes after confirmation and undo puts the playlist back", async () => {
    const lib = await fresh();
    const p = lib.create("临时")!;
    lib.addSong(p.id, song("1"), { quiet: true });
    const pending = runAgentOp("playlist.delete", { playlist_id: p.id });
    await vi.waitFor(() => expect(confirmRequest.value?.confirm).toBe("删除"));
    confirmRequest.value!.choose(true);
    await expect(pending).resolves.toEqual({ ok: true, result: { deleted: true } });
    expect(lib.find(p.id)).toBeUndefined();
    undoLast();
    // A deleted playlist is never revived: undo puts it back as a new one (new id, same name and songs).
    const back = lib.playlists.find((x) => x.name === "临时")!;
    expect(back.id).not.toBe(p.id);
    expect(back.songs.map((s) => s.id)).toEqual(["1"]);
  });

  it("skips the confirm bar when the deletion was approved in the conversation", async () => {
    const lib = await fresh();
    const p = lib.create("临时")!;
    const res = await runAgentOp("playlist.delete", { playlist_id: p.id, confirmed: true });
    expect(res).toEqual({ ok: true, result: { deleted: true } });
    expect(confirmRequest.value).toBeNull();
    expect(lib.find(p.id)).toBeUndefined();
    undoLast();
    expect(lib.playlists.some((x) => x.name === "临时")).toBe(true);
  });

  it("still asks when confirmed is anything but true", async () => {
    const lib = await fresh();
    const p = lib.create("临时")!;
    const pending = runAgentOp("playlist.delete", { playlist_id: p.id, confirmed: "true" });
    await vi.waitFor(() => expect(confirmRequest.value?.confirm).toBe("删除"));
    confirmRequest.value!.choose(false);
    await expect(pending).resolves.toEqual({ ok: false, error: "用户没有确认删除" });
    expect(lib.find(p.id)).toBeTruthy();
  });

  it("still refuses the default playlist even when confirmed", async () => {
    await fresh();
    const res = await runAgentOp("playlist.delete", { playlist_id: DEFAULT_ID, confirmed: true });
    expect(res).toEqual({ ok: false, error: "默认歌单不能删除" });
  });

  it("plays now and reports a trial version", async () => {
    await fresh();
    playerState.queueSongs.mockImplementation(async (songs: Song[]) => {
      playerState.currentSong = songs[0];
      playerState.heard = { ...songs[0]!, id: "alt", source: "qq", platform: "qq", name: "晴天试用" };
      playerState.playing = true;
    });
    const res = await runAgentOp("player.play", { songs: [song("1", "netease")], mode: "now" });
    expect(res.ok).toBe(true);
    if (!res.ok) return;
    expect(res.result).toMatchObject({
      mode: "now",
      count: 1,
      now_playing: { name: "晴天试用", platform: "qq", note: "播放的是 qq 平台的试用版本" },
    });
    expect(toasts.value[0]?.message).toContain("正在播放");
    expect(toasts.value[0]?.actions).toBeUndefined();
  });

  it("reports an autoplay block instead of a trial", async () => {
    await fresh();
    playerState.queueSongs.mockImplementation(async (songs: Song[]) => {
      playerState.currentSong = songs[0];
      playerState.heard = undefined;
      playerState.playing = false;
      playerState.autoplayBlocked = true;
    });
    const res = await runAgentOp("player.play", { songs: [song("1")], mode: "now" });
    expect(res.ok).toBe(true);
    if (!res.ok) return;
    expect(res.result).toMatchObject({
      mode: "now",
      count: 1,
      now_playing: { name: "s1", platform: "netease", note: "窗口阻止了自动播放，请在 OpenTone 里点播放" },
    });
    expect(toasts.value).toHaveLength(0);
  });

  it("starts at the row a card asked for, and treats a bad index as the first song", async () => {
    await fresh();
    playerState.queueSongs.mockImplementation(async (songs: Song[], _mode: string, _origin?: unknown, start = 0) => {
      playerState.currentSong = songs[start];
      playerState.playing = true;
    });
    const songs = [song("1"), song("2"), song("3")];
    const res = await runAgentOp("player.play", { songs, mode: "now", start: 2 });
    expect(playerState.queueSongs).toHaveBeenLastCalledWith(expect.anything(), "now", undefined, 2);
    expect(res).toMatchObject({ ok: true, result: { now_playing: { name: "s3" } } });
    expect(toasts.value.at(-1)?.message).toContain("『s3』");
    // Out of range, negative, fractional or not a number: the play still happens, from the first.
    for (const start of [3, -1, 1.5, "1", null]) {
      await runAgentOp("player.play", { songs, mode: "now", start });
      expect(playerState.queueSongs).toHaveBeenLastCalledWith(expect.anything(), "now", undefined, 0);
    }
  });

  it("appends without a toast", async () => {
    await fresh();
    const res = await runAgentOp("player.play", { songs: [song("1")], mode: "append" });
    expect(playerState.queueSongs).toHaveBeenCalledWith([expect.objectContaining({ id: "1" })], "append", undefined, 0);
    expect(res).toEqual({ ok: true, result: { mode: "append", count: 1 } });
    expect(toasts.value).toHaveLength(0);
  });

  // Q1: what an agent queues is filed under the conversation that asked for it.
  it("files a play command under its conversation, titled from the session list", async () => {
    await fresh();
    useChatStore().sessions = [{ id: "s1", title: "夜跑歌单", createdAt: 1, updatedAt: 1 }];
    await runAgentOp("player.play", { songs: [song("1")], mode: "append" }, "app", "s1");
    expect(playerState.queueSongs).toHaveBeenLastCalledWith(
      [expect.objectContaining({ id: "1" })],
      "append",
      { key: "session:s1", kind: "session", title: "夜跑歌单" },
      0,
    );
    // a second call of the same conversation is the same group; an unknown session still gets a name
    await runAgentOp("player.play", { songs: [song("2")], mode: "next" }, "app", "s9");
    expect(playerState.queueSongs).toHaveBeenLastCalledWith(
      [expect.objectContaining({ id: "2" })],
      "next",
      { key: "session:s9", kind: "session", title: "助手" },
      0,
    );
  });

  it("files MCP and command-line plays under their own groups", async () => {
    await fresh();
    await runAgentOp("player.play", { songs: [song("1")], mode: "append" }, "mcp");
    expect(playerState.queueSongs).toHaveBeenLastCalledWith(expect.anything(), "append", { key: "agent:mcp", kind: "session", title: "外部 agent" }, 0);
    await runAgentOp("player.play", { songs: [song("1")], mode: "append" }, "cli");
    expect(playerState.queueSongs).toHaveBeenLastCalledWith(expect.anything(), "append", { key: "agent:cli", kind: "session", title: "命令行" }, 0);
    // an MCP command never takes a session, even if one were sent
    await runAgentOp("player.play", { songs: [song("1")], mode: "append" }, "mcp", "s1");
    expect(playerState.queueSongs).toHaveBeenLastCalledWith(expect.anything(), "append", { key: "agent:mcp", kind: "session", title: "外部 agent" }, 0);
  });

  it("songs.present puts a card on the window without touching any conversation", async () => {
    await fresh();
    const chat = useChatStore();
    chat.sessions = [{ id: "sess1", title: "有对话", createdAt: 1, updatedAt: 1 }];
    chat.currentId = "sess1";
    const res = await runAgentOp(
      "songs.present",
      { songs: [song("1")], title: "通勤推荐", note: "外部挑的", actions: [{ kind: "download" }] },
      "mcp",
      "sess1",
      "mcp:WorkBuddy",
    );
    expect(res).toEqual({ ok: true, result: { presented: true, shown: 1 } });
    const present = usePresentStore();
    expect(present.card).toMatchObject({
      card: { title: "通勤推荐", note: "外部挑的", songs: [expect.objectContaining({ id: "1" })], actions: [{ kind: "download" }] },
      source: "mcp",
      by: "mcp:WorkBuddy",
    });
    // no note, no session, no chat items: presenting is not a conversation write
    expect(noteApi.post).not.toHaveBeenCalled();
    expect(chat.items).toEqual([]);
    expect(chat.notes).toEqual([]);
    // empty songs and a different source: the card is replaced, never a session
    await runAgentOp("songs.present", { songs: [song("2")] }, "cli", undefined, "cli");
    expect(present.card).toMatchObject({ card: { songs: [expect.objectContaining({ id: "2" })] }, source: "cli", by: "cli" });
    await expect(runAgentOp("songs.present", { songs: [] }, "mcp", undefined, "mcp")).resolves.toEqual({ ok: false, error: "请提供歌曲" });
  });

  it("controls playback", async () => {
    await fresh();
    playerState.playing = true;
    playerState.currentSong = song("1");
    expect(await runAgentOp("player.control", { action: "pause" })).toEqual({ ok: true, result: { state: "paused" } });
    expect(playerState.togglePlay).toHaveBeenCalledTimes(1);
    playerState.playing = false;
    expect(await runAgentOp("player.control", { action: "resume" })).toEqual({ ok: true, result: { state: "playing" } });
    expect(await runAgentOp("player.control", { action: "next" })).toEqual({ ok: true, result: { state: "playing" } });
    expect(playerState.skip).toHaveBeenCalledWith(1);
    expect(await runAgentOp("player.control", { action: "previous" })).toEqual({ ok: true, result: { state: "playing" } });
    expect(playerState.skip).toHaveBeenCalledWith(-1);
  });

  it("reports now playing with the first 10 queue songs", async () => {
    await fresh();
    playerState.currentSong = song("0");
    playerState.playing = true;
    playerState.currentTime = 3.9;
    playerState.q.songs = Array.from({ length: 12 }, (_, i) => song(String(i)));
    const res = await runAgentOp("player.state", {});
    expect(res.ok).toBe(true);
    if (!res.ok) return;
    const body = res.result as { song: Song; playing: boolean; position_sec: number; queue: Song[]; queue_total: number };
    expect(body.playing).toBe(true);
    expect(body.position_sec).toBe(3);
    expect(body.song.id).toBe("0");
    expect(body.queue).toHaveLength(10);
    expect(body.queue_total).toBe(12);
  });

  it("errors when the playlist is missing", async () => {
    await fresh();
    const res = await runAgentOp("playlist.add", { playlist_id: "missing", songs: [song("1")] });
    expect(res).toEqual({ ok: false, error: "没有这个歌单" });
  });

  it("asks before a batch download and treats cancel as a refusal", async () => {
    const pending = runAgentOp("download.confirm", { count: 12 });
    await vi.waitFor(() => expect(confirmRequest.value?.message).toBe("外部 agent 请求下载 12 首歌"));
    expect(confirmRequest.value?.confirm).toBe("下载");
    expect(confirmRequest.value?.cancel).toBe("取消");
    confirmRequest.value!.choose(false);
    await expect(pending).resolves.toEqual({ ok: false, error: "用户没有确认下载" });
  });

  it("confirms a batch download", async () => {
    const pending = runAgentOp("download.confirm", { count: 12 });
    await vi.waitFor(() => expect(confirmRequest.value?.confirm).toBe("下载"));
    confirmRequest.value!.choose(true);
    await expect(pending).resolves.toEqual({ ok: true, result: { confirmed: true } });
  });

  it("treats 60s of silence as refusing the download", async () => {
    vi.useFakeTimers();
    try {
      const pending = runAgentOp("download.confirm", { count: 11 });
      await vi.advanceTimersByTimeAsync(59_000);
      expect(confirmRequest.value).not.toBeNull();
      await vi.advanceTimersByTimeAsync(1_000);
      await expect(pending).resolves.toEqual({ ok: false, error: "用户没有确认下载" });
    } finally {
      vi.useRealTimers();
    }
  });

  it("D-37: undo add keeps a song the user added after the agent", async () => {
    const lib = await fresh();
    const p = lib.create("混合")!;
    await runAgentOp("playlist.add", { playlist_id: p.id, songs: [song("a")] });
    lib.addSong(p.id, song("b"), { quiet: true });
    undoLast();
    expect(lib.find(p.id)!.songs.map((s) => s.id)).toEqual(["b"]);
  });

  it("undo add skips songs the user already removed", async () => {
    const lib = await fresh();
    const p = lib.create("混合")!;
    await runAgentOp("playlist.add", { playlist_id: p.id, songs: [song("a"), song("b")] });
    lib.removeSong(p.id, song("b"));
    undoLast();
    expect(lib.find(p.id)!.songs.map((s) => s.id)).toEqual([]);
  });

  it("undo remove skips songs the user put back", async () => {
    const lib = await fresh();
    const p = lib.create("混合")!;
    lib.addSong(p.id, song("a"), { quiet: true });
    lib.addSong(p.id, song("b"), { quiet: true });
    await runAgentOp("playlist.remove", { playlist_id: p.id, songs: [song("b")] });
    lib.addSong(p.id, song("b"), { quiet: true });
    undoLast();
    expect(lib.find(p.id)!.songs.map((s) => s.id)).toEqual(["a", "b"]);
  });

  it("undo remove restores several songs at their places whatever order they were removed in", async () => {
    const lib = await fresh();
    const p = lib.create("混合")!;
    for (const id of ["0", "1", "2", "3", "4", "5", "6"]) lib.addSong(p.id, song(id), { quiet: true });
    await runAgentOp("playlist.remove", { playlist_id: p.id, songs: [song("5"), song("2")] });
    expect(lib.find(p.id)!.songs.map((s) => s.id)).toEqual(["0", "1", "3", "4", "6"]);
    undoLast();
    expect(lib.find(p.id)!.songs.map((s) => s.id)).toEqual(["0", "1", "2", "3", "4", "5", "6"]);
  });

  it("undo rename keeps names unique", async () => {
    const lib = await fresh();
    const p = lib.create("跑步")!;
    await runAgentOp("playlist.rename", { playlist_id: p.id, name: "夜跑" });
    lib.create("跑步");
    undoLast();
    expect(lib.find(p.id)!.name).toBe("跑步 2");
  });

  it("undo reorder keeps songs added after the agent", async () => {
    const lib = await fresh();
    const p = lib.create("混合")!;
    for (const id of ["a", "b", "c", "d"]) lib.addSong(p.id, song(id), { quiet: true });
    await runAgentOp("playlist.reorder", { playlist_id: p.id, songs: [song("c"), song("a")] });
    lib.addSong(p.id, song("e"), { quiet: true });
    undoLast();
    expect(lib.find(p.id)!.songs.map((s) => s.id)).toEqual(["a", "b", "c", "d", "e"]);
  });

  it("undo rename refuses when the playlist was renamed again", async () => {
    const lib = await fresh();
    const p = lib.create("跑步")!;
    await runAgentOp("playlist.rename", { playlist_id: p.id, name: "夜跑" });
    const undo = toasts.value.at(-1)?.actions?.find((a) => a.label === "撤销");
    if (!undo || !("run" in undo)) throw new Error("no undo");
    lib.rename(p.id, "晨跑");
    toasts.value = [];
    undo.run();
    expect(lib.find(p.id)!.name).toBe("晨跑");
    expect(toasts.value.at(-1)?.message).toBe("歌单已被修改，未撤销");
  });

  it("undo on a deleted playlist says it no longer exists", async () => {
    const lib = await fresh();
    const p = lib.create("临时")!;
    await runAgentOp("playlist.add", { playlist_id: p.id, songs: [song("1")] });
    const undo = toasts.value.at(-1)?.actions?.find((a) => a.label === "撤销");
    if (!undo || !("run" in undo)) throw new Error("no undo");
    lib.remove(p.id);
    toasts.value = [];
    undo.run();
    expect(toasts.value.at(-1)?.message).toBe("歌单已不存在");
  });

  it("files the library writes under who asked: the conversation, the outside client, or the user", async () => {
    const lib = await fresh();
    await runAgentOp("playlist.create", { name: "甲", songs: [song("1"), song("2")] }, "app", "sess1");
    const a = lib.playlists.find((p) => p.name === "甲")!;
    await runAgentOp("playlist.add", { playlist_id: a.id, songs: [song("3")] }, "mcp", undefined, "mcp:Cursor%20%E5%AE%A2");
    await runAgentOp("playlist.reorder", { playlist_id: a.id, songs: [song("3")] }, "cli", undefined, "cli");
    await runAgentOp("playlist.remove", { playlist_id: a.id, songs: [song("1")] }, "app", "sess2");
    await runAgentOp("playlist.rename", { playlist_id: a.id, name: "乙" }, "app", "sess2");
    await runAgentOp("playlist.delete", { playlist_id: a.id, confirmed: true }, "app", "sess3");
    await lib.flush();
    const mine = fake().calls.filter((c) => c.id === a.id);
    expect(mine.map((c) => [c.op, c.by])).toEqual([
      ["create", { session: "sess1" }],
      ["add", { actor: "mcp:Cursor%20%E5%AE%A2" }],
      ["order", { actor: "cli" }],
      ["remove", { session: "sess2" }],
      ["patch", { session: "sess2" }],
      ["delete", { session: "sess3" }],
    ]);
    // The songs of the create travelled with it, so they are the assistant's rows.
    expect(fake().calls.find((c) => c.op === "create" && c.id === a.id)!.body).toMatchObject({ songs: [expect.anything(), expect.anything()] });
    // An outside caller's name never turns into a session header, and a session never into an actor.
    expect(fake().calls.some((c) => c.by?.session === "mcp:Cursor")).toBe(false);
  });

  it("undo is the user's own action: it writes as the user, as new rows", async () => {
    const lib = await fresh();
    const p = lib.create("临时")!;
    lib.addSong(p.id, song("1"), { quiet: true });
    await runAgentOp("playlist.delete", { playlist_id: p.id, confirmed: true }, "app", "sess9");
    undoLast();
    await lib.flush();
    const restored = fake().calls.filter((c) => c.op === "create").at(-1)!;
    expect(restored.by).toBeUndefined();
    expect(restored.id).not.toBe(p.id);
    expect(fake().rows.find((r) => r.id === p.id)!.deletedBy).toBe("sess9");
  });

  it("reordering sends only the new order, and undo sends the old one", async () => {
    const lib = await fresh();
    const p = lib.create("甲")!;
    for (const id of ["a", "b", "c"]) lib.addSong(p.id, song(id), { quiet: true });
    await lib.flush();
    fake().calls.length = 0;
    await runAgentOp("playlist.reorder", { playlist_id: p.id, songs: [song("c")] }, "app", "sess1");
    await lib.flush();
    expect(fake().calls.map((c) => [c.op, c.by, c.body])).toEqual([["order", { session: "sess1" }, { keys: ["netease:c", "netease:a", "netease:b"] }]]);
    undoLast();
    await lib.flush();
    expect(fake().calls.at(-1)).toMatchObject({ op: "order", by: undefined, body: { keys: ["netease:a", "netease:b", "netease:c"] } });
    expect(fake().view().find((x) => x.id === p.id)!.songs.map((s) => s.id)).toEqual(["a", "b", "c"]);
  });

  it("create_playlist picks the next free name when taken", async () => {
    const lib = await fresh();
    await runAgentOp("playlist.create", { name: "深夜" });
    const second = await runAgentOp("playlist.create", { name: "深夜" });
    expect(second.ok).toBe(true);
    if (!second.ok) return;
    expect(second.result).toMatchObject({ name: "深夜 2" });
    expect(lib.playlists.filter((x) => x.name.startsWith("深夜")).map((x) => x.name).sort()).toEqual(["深夜", "深夜 2"]);
  });
});

// P10 (D-43): taking back what the assistant did must reach the conversation, or the model goes on
// believing the playlist is there.
describe("H1d: an undo is told to the conversation it came from", () => {
  it("undoing the assistant's new playlist writes an undo note to that session", async () => {
    const lib = await fresh();
    const res = await runAgentOp("playlist.create", { name: "夜跑", songs: [song("1"), song("2"), song("3")] }, "app", "s1");
    expect(res.ok).toBe(true);
    expect(noteApi.post).not.toHaveBeenCalled();
    undoLast();
    expect(lib.playlists.map((p) => p.name)).toEqual(["我的歌单"]);
    expect(noteApi.post).toHaveBeenCalledTimes(1);
    expect(noteApi.post).toHaveBeenCalledWith("s1", { kind: "undo", text: "用户撤销了：新建了歌单『夜跑』（3 首）" });
  });

  it("each kind of change says what was undone", async () => {
    const lib = await fresh();
    const p = lib.create("通勤")!;
    lib.addSong(p.id, song("9"), { quiet: true });
    await runAgentOp("playlist.add", { playlist_id: p.id, songs: [song("1"), song("2")] }, "app", "s1");
    undoLast();
    await runAgentOp("playlist.rename", { playlist_id: p.id, name: "上班路上" }, "app", "s1");
    undoLast();
    await runAgentOp("playlist.remove", { playlist_id: p.id, songs: [song("9")] }, "app", "s1");
    undoLast();
    const texts = noteApi.post.mock.calls.map((c) => (c[1] as { text: string }).text);
    expect(texts).toEqual(["用户撤销了：向『通勤』添加了 2 首", "用户撤销了：把『通勤』改名为『上班路上』", "用户撤销了：从『通勤』移除了 1 首"]);
  });

  it("an undo that could not happen is not reported", async () => {
    const lib = await fresh();
    const p = lib.create("通勤")!;
    await runAgentOp("playlist.add", { playlist_id: p.id, songs: [song("1")] }, "app", "s1");
    lib.remove(p.id); // the user deleted it meanwhile
    undoLast();
    expect(toasts.value.at(-1)?.message).toBe("歌单已不存在");
    expect(noteApi.post).not.toHaveBeenCalled();
  });

  it("an outside agent's change has no conversation: its undo writes nothing", async () => {
    await fresh();
    await runAgentOp("playlist.create", { name: "外部", songs: [song("1")] }, "mcp", undefined, "mcp:cursor");
    undoLast();
    await runAgentOp("playlist.create", { name: "命令行", songs: [song("1")] }, "cli", undefined, "cli");
    undoLast();
    // the in-app assistant without a session id (old sidecar) cannot be told either
    await runAgentOp("playlist.create", { name: "没会话", songs: [song("1")] }, "app");
    undoLast();
    expect(noteApi.post).not.toHaveBeenCalled();
  });
});
