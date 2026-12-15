import { describe, expect, it } from "vitest";
// The sidecar's snapshot of what the app may call: a tool added there without a view here fails below.
import golden from "../../../sidecar/internal/api/testdata/contract/tools_list_app.golden?raw";
import { TOOL_ACTIONS } from "./agentStream";
import { REF_TOOLS, RESULT_VIEWS, collectionTarget, kvRows, resultView, songLine, songPicks, type ResultView } from "./resultView";

/** One plausible result per tool, in the shape the sidecar sends the interface. */
const SAMPLES: Record<string, { args?: unknown; result: unknown }> = {
  search_songs: { args: { query: "晴天" }, result: { songs: [] } },
  find_songs: {
    args: { queries: ["晴天 周杰伦", "不存在 某人"] },
    result: { prefer: "studio", found: 1, not_found: 1, results: [{ query: "晴天 周杰伦", song_ref: "s_1", song: { name: "晴天", artist: "周杰伦", platform: "qq" } }, { query: "不存在 某人", not_found: true }] },
  },
  get_toplist_songs: { result: { songs: [] } },
  get_playlist_songs: { result: { songs: [] } },
  get_album_songs: { result: { songs: [] } },
  get_my_playlist: { result: { songs: [] } },
  get_recent_plays: { result: { plays: [] } },
  get_now_playing: { result: { song: { name: "晴天", artist: "周杰伦", duration: 269 }, playing: true, position_sec: 65, queue: [], queue_total: 3 } },
  list_toplists: { result: { platform: "netease", toplists: [{ id: "3778678", name: "热歌榜", trackCount: 200, updateFrequency: "每天更新", cover: "https://p.example/1.jpg" }] } },
  search_playlists: { result: { platform: "netease", playlists: [{ id: "p1", name: "写代码", creator: "小明", count: 42, platform: "netease", cover: "https://p.example/2.jpg" }] } },
  search_albums: { result: { platform: "qq", albums: [{ id: "a1", name: "叶惠美", creator: "周杰伦", count: 11, platform: "qq" }] } },
  list_my_playlists: { result: { playlists: [{ id: "u1", name: "跑步", count: 8, createdAt: 1 }] } },
  list_platforms: { result: { platforms: [{ id: "qq", name: "QQ 音乐", caps: { search: true, toplist: true, lyrics: true } }] } },
  list_downloads: { result: { downloads: [{ id: "d1", status: "running", progress: 0.42, song: { name: "晴天", artist: "周杰伦" } }, { id: "d2", status: "error", error: "平台拒绝了下载", song: { name: "七里香" } }] } },
  get_lyrics: { result: { song_ref: "s_x", text: "故事的小黄花\n从出生那年就飘着\n童年的荡秋千" } },
  create_playlist: { args: { name: "晴天精选", song_refs: ["s_1", "s_2"] }, result: { id: "u9", name: "晴天精选", added: 2 } },
  add_to_playlist: { args: { playlist_id: "u1", song_refs: ["s_1"] }, result: { added: 1, skipped: 0 } },
  remove_from_playlist: { args: { playlist_id: "u1", song_refs: ["s_1"] }, result: { removed: 1 } },
  reorder_playlist: { args: { playlist_id: "u1", song_refs: ["s_1"] }, result: { count: 8 } },
  rename_playlist: { args: { playlist_id: "u1", name: "夜跑" }, result: { name: "夜跑" } },
  delete_playlist: { args: { playlist_id: "u1" }, result: { deleted: true } },
  play: { args: { song_refs: ["s_1"], mode: "now" }, result: { mode: "now", count: 1, now_playing: { name: "晴天", artist: "周杰伦", platform: "qq" } } },
  playback_control: { args: { action: "pause" }, result: { state: "paused" } },
  download_songs: { args: { song_refs: ["s_1", "s_2", "s_3"] }, result: { results: [{ status: "queued" }, { status: "exists" }, { status: "mapping_required" }] } },
  retry_download: { args: { task_id: "d2" }, result: { id: "d2" } },
  show_songs: { args: { song_refs: ["s_1"] }, result: { title: "写代码", songs: [] } },
  list_sessions: { args: { query: "夜跑" }, result: { sessions: [{ id: "sess_a", title: "夜跑歌单", created: "2026-12-10 21:00", updated: "2026-12-10 21:30" }] } },
  read_session: { args: { session_id: "sess_a" }, result: { session_id: "sess_a", title: "夜跑歌单", total: 12, count: 12, first: 1, last: 12 } },
  list_plugins: { result: { plugins: [{ id: "demo", name: "示例音源", version: "1.0.0", enabled: true }, { id: "b", name: "乙", enabled: false }] } },
  inspect_plugin: { args: { code: "…" }, result: { id: "demo", name: "示例音源", version: "1.1.0", kind: "upgrade", hosts: ["api.example.com"] } },
  install_plugin: { args: { url: "https://example.com/demo.js" }, result: { installed: { id: "demo", name: "示例音源", version: "1.1.0", kind: "upgrade" } } },
  set_plugin_enabled: { args: { plugin_id: "demo", enabled: false }, result: { plugin: { id: "demo", name: "示例音源", enabled: false } } },
  uninstall_plugin: { args: { plugin_id: "demo" }, result: { uninstalled: "demo", message: "已卸载 示例音源" } },
};

const look = {
  platform: (id: string) => ({ qq: "QQ 音乐", netease: "网易云" })[id] ?? id,
  playlist: (id: string) => (id === "u1" ? { name: "跑步", cover: "https://c.example/u1.jpg" } : undefined),
};

/** Every visible string a view carries, flattened. */
function texts(v: ResultView): string[] {
  return JSON.stringify(v)
    .match(/"(?:[^"\\]|\\.)*"/g)!
    .map((s) => JSON.parse(s) as string);
}

describe("every tool has a readable result", () => {
  it("covers exactly the tools the app offers (add a view when you add a tool)", () => {
    // Only tool entries carry "name": "<string>" (schema properties are objects).
    const tools = [...new Set([...golden.matchAll(/"name": "([a-z_]+)"/g)].map((m) => m[1]!))].sort();
    expect(tools.length).toBe(33);
    expect(Object.keys(RESULT_VIEWS).sort()).toEqual(tools);
    expect(Object.keys(TOOL_ACTIONS).sort()).toEqual(tools);
    expect(Object.keys(SAMPLES).sort()).toEqual(tools);
  });

  for (const name of Object.keys(RESULT_VIEWS)) {
    it(`${name} → ${RESULT_VIEWS[name]}, not JSON`, () => {
      const s = SAMPLES[name]!;
      const v = resultView(name, s.args, s.result, look);
      expect(v.kind).toBe(RESULT_VIEWS[name]);
      expect(v.kind).not.toBe("kv");
      for (const t of texts(v)) expect(t).not.toMatch(/^[[{]/);
    });
  }

  it("falls back to a key–value summary for a tool nobody wrote a view for", () => {
    const v = resultView("brand_new_tool", {}, { count: 3, ok: true, items: [1, 2], song: { name: "晴天" }, long: "x".repeat(100) });
    expect(v).toEqual({
      kind: "kv",
      rows: [
        ["count", "3"],
        ["ok", "是"],
        ["items", "2 项"],
        ["song", "晴天"],
        ["long", `${"x".repeat(79)}…`],
      ],
    });
    expect(kvRows("done")).toEqual([["结果", "done"]]);
    expect(kvRows(null)).toEqual([]);
  });
});

describe("P2: plugin tools read as sentences", () => {
  it("says what happened to which plugin", () => {
    expect(resultView("list_plugins", {}, SAMPLES.list_plugins!.result)).toEqual({ kind: "receipt", icon: "search", text: "已安装 2 个音源插件", detail: "1 个已停用" });
    expect(resultView("list_plugins", {}, { plugins: [] })).toMatchObject({ text: "还没有安装音源插件" });
    expect(resultView("inspect_plugin", {}, SAMPLES.inspect_plugin!.result)).toEqual({ kind: "receipt", icon: "search", text: "检查了音源插件「示例音源」 1.1.0", detail: "可以升级" });
    expect(resultView("install_plugin", {}, SAMPLES.install_plugin!.result)).toMatchObject({ icon: "plus", text: "已升级音源插件「示例音源」 1.1.0" });
    expect(resultView("set_plugin_enabled", { plugin_id: "demo" }, SAMPLES.set_plugin_enabled!.result)).toMatchObject({ text: "已停用音源插件「示例音源」" });
    expect(resultView("uninstall_plugin", {}, SAMPLES.uninstall_plugin!.result)).toMatchObject({ icon: "trash", text: "已卸载 示例音源" });
  });
});

describe("H1f: reading earlier conversations", () => {
  it("list_sessions is a one-line receipt with the keyword", () => {
    const v = resultView("list_sessions", { query: "夜跑" }, { sessions: [{ id: "a" }, { id: "b" }, { id: "c" }] });
    expect(v).toEqual({ kind: "receipt", icon: "search", text: "查了往期会话：3 个", detail: "关键词「夜跑」" });
    expect(resultView("list_sessions", {}, { sessions: [] })).toEqual({ kind: "receipt", icon: "search", text: "没有找到往期会话" });
  });

  it("read_session says which conversation and which messages", () => {
    expect(resultView("read_session", {}, { title: "夜跑歌单", first: 3, last: 42, count: 40, total: 80, next_from: 43 })).toEqual({
      kind: "receipt",
      icon: "clock",
      text: "读了《夜跑歌单》第 3–42 条",
      detail: "共 80 条，后面还有",
    });
    expect(resultView("read_session", {}, { title: "夜跑歌单", first: 1, last: 5, count: 5, total: 5 })).toMatchObject({ detail: "共 5 条" });
    expect(resultView("read_session", {}, { count: 0, total: 0 })).toMatchObject({ text: "读了往期会话" });
  });
});

describe("views", () => {
  it("find_songs is a table: what was asked → what was found, misses marked", () => {
    const v = resultView(
      "find_songs",
      {},
      {
        found: 2,
        not_found: 2,
        results: [
          { query: "晴天 周杰伦", song_ref: "s_1", song: { name: "晴天", artist: "周杰伦", platform: "netease" }, alternatives: [{ song_ref: "s_2", song: {} }] },
          { query: "七里香", song_ref: "s_3", song: { name: "七里香", artist: "周杰伦", platform: "qq" }, unsure: true },
          { query: "不存在", not_found: true },
          { query: "坏的", not_found: true, failed: true },
        ],
      },
      look,
    );
    expect(v.kind).toBe("finds");
    if (v.kind !== "finds") return;
    expect(v.rows.map((r) => [r.query, r.status, r.line, r.platform])).toEqual([
      ["晴天 周杰伦", "found", "晴天 — 周杰伦", "网易云"],
      ["七里香", "unsure", "七里香 — 周杰伦", "QQ 音乐"],
      ["不存在", "missing", "没找到", ""],
      ["坏的", "failed", "平台暂时无法访问", ""],
    ]);
    expect(v.rows[0]!.alternatives).toBe(1);
    expect(v.rows[0]!.song?.name).toBe("晴天");
    expect([v.found, v.missing]).toEqual([2, 2]);
  });

  it("lists playlists, albums and charts as cards with covers", () => {
    const pl = resultView("search_playlists", {}, SAMPLES.search_playlists!.result, look);
    expect(pl).toMatchObject({ kind: "collections", what: "playlist", rows: [{ id: "p1", name: "写代码", sub: "小明", count: 42, cover: "https://p.example/2.jpg", platform: "netease" }] });
    const tl = resultView("list_toplists", {}, SAMPLES.list_toplists!.result, look);
    expect(tl).toMatchObject({ what: "toplist", rows: [{ sub: "每天更新", count: 200, platform: "netease" }] });
    const mine = resultView("list_my_playlists", {}, SAMPLES.list_my_playlists!.result, look);
    expect(mine).toMatchObject({ what: "mine", rows: [{ id: "u1", cover: "https://c.example/u1.jpg", count: 8 }] });
    expect(resultView("search_albums", {}, { albums: [] }, look)).toMatchObject({ rows: [], empty: "没有找到专辑" });
  });

  it("opens each kind of row in the right place", () => {
    const row = { id: "x", name: "n", platform: "qq" };
    expect(collectionTarget("toplist", row)).toEqual({ tab: "toplists", platform: "qq", id: "x" });
    expect(collectionTarget("mine", row)).toEqual({ tab: "playlists", id: "x" });
    expect(collectionTarget("album", row)).toEqual({ tab: "collection", kind: "album", platform: "qq", id: "x" });
    expect(collectionTarget("playlist", row)).toEqual({ tab: "collection", kind: "playlist", platform: "qq", id: "x" });
  });

  it("writes say what happened, with the object's name", () => {
    const r = (n: string) => resultView(n, SAMPLES[n]!.args, SAMPLES[n]!.result, look);
    expect(r("create_playlist")).toEqual({ kind: "receipt", icon: "heart", text: "已创建歌单「晴天精选」", detail: "加入了 2 首" });
    expect(r("add_to_playlist")).toMatchObject({ text: "已向「跑步」添加 1 首" });
    expect(resultView("add_to_playlist", { playlist_id: "u1" }, { added: 0, skipped: 2 }, look)).toMatchObject({ text: "「跑步」里已经有这些歌了" });
    expect(r("remove_from_playlist")).toMatchObject({ icon: "trash", text: "已从「跑步」移除 1 首" });
    expect(r("rename_playlist")).toMatchObject({ text: "歌单已改名为「夜跑」" });
    expect(r("delete_playlist")).toMatchObject({ text: "已删除歌单「跑步」" });
    expect(resultView("delete_playlist", { playlist_id: "gone" }, {}, look)).toMatchObject({ text: "已删除歌单" });
    expect(r("play")).toMatchObject({ icon: "play", text: "正在播放「晴天 — 周杰伦」", detail: "QQ 音乐" });
    expect(resultView("play", { song_refs: ["a", "b"], mode: "next" }, { mode: "next", count: 2 }, look)).toMatchObject({ icon: "next", text: "已把 2 首插到下一首" });
    expect(r("playback_control")).toMatchObject({ icon: "pause", text: "已暂停" });
    expect(r("download_songs")).toEqual({ kind: "receipt", icon: "download", text: "1 首已加入下载", detail: "1 首已下载过 · 1 首要先在「待映射」确认版本" });
    expect(r("retry_download")).toMatchObject({ text: "已重新加入下载" });
  });

  it("downloads, lyrics, platforms and now playing read as sentences", () => {
    const dl = resultView("list_downloads", {}, SAMPLES.list_downloads!.result, look);
    expect(dl).toMatchObject({ rows: [{ title: "晴天 — 周杰伦", label: "42%", progress: 42 }, { title: "七里香", status: "error", label: "平台拒绝了下载" }] });
    expect(resultView("list_downloads", { status: "error" }, { downloads: [] })).toMatchObject({ empty: "没有失败的下载" });
    expect(resultView("get_lyrics", {}, SAMPLES.get_lyrics!.result)).toMatchObject({ preview: ["故事的小黄花", "从出生那年就飘着", "童年的荡秋千"] });
    expect(resultView("get_lyrics", {}, { text: "", note: "没有歌词" })).toMatchObject({ preview: [], empty: "没有歌词" });
    expect(resultView("list_platforms", {}, SAMPLES.list_platforms!.result, look)).toEqual({ kind: "platforms", rows: [{ id: "qq", name: "QQ 音乐", caps: ["搜索", "榜单", "歌词"] }] });
    expect(resultView("get_now_playing", {}, SAMPLES.get_now_playing!.result)).toEqual({ kind: "nowplaying", text: "「晴天 — 周杰伦」", detail: "播放中 · 1:05 / 4:29 · 队列 3 首" });
    expect(resultView("get_now_playing", {}, { playing: false, queue_total: 0 })).toMatchObject({ text: "现在没有在放歌" });
  });

  it("names the songs a write was given: five, then 「等 N 首」", () => {
    const songs = Array.from({ length: 7 }, (_, i) => ({ id: `${i}`, name: `歌${i}`, artist: i % 2 ? "甲" : "", source: "qq" }));
    expect(songPicks(songs)).toEqual({ lines: ["歌0", "歌1 — 甲", "歌2", "歌3 — 甲", "歌4"], more: 2 });
    expect(songPicks([null, songs[1]!])).toEqual({ lines: ["歌1 — 甲"], more: 0 });
    expect(songPicks(undefined)).toEqual({ lines: [], more: 0 });
    expect(songLine({ name: " 晴天 ", artist: "周杰伦" })).toBe("晴天 — 周杰伦");
    expect([...REF_TOOLS].sort()).toEqual(["add_to_playlist", "create_playlist", "download_songs", "play", "remove_from_playlist", "reorder_playlist"]);
  });
});
