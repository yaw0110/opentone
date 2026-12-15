import { describe, expect, it, vi } from "vitest";
import type { Song } from "../api";
import {
  appendMessage,
  appendToGroup,
  createQueue,
  groupRanges,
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
  type QueueOrigin,
  type QueueSnapshot,
} from "./queue";

const song = (id: string): Song => ({
  id,
  name: id,
  artist: "a",
  source: "qq",
});

describe("queue", () => {
  it("next/prev loop", () => {
    const q = createQueue([song("1"), song("2"), song("3")], 1);
    expect(nextIndex(q)).toBe(2);
    expect(prevIndex(q)).toBe(0);
    const end = { ...q, currentIndex: 2 };
    expect(nextIndex(end)).toBe(0);
    expect(prevIndex({ ...q, currentIndex: 0 })).toBe(2);
  });

  it("one mode stays", () => {
    const q = setMode(createQueue([song("1"), song("2")], 0), "one");
    expect(nextIndex(q)).toBe(0);
    expect(prevIndex(q)).toBe(0);
  });

  it("shuffle uses order", () => {
    vi.spyOn(Math, "random").mockReturnValue(0.1);
    const q = createQueue([song("1"), song("2"), song("3")], 0, "shuffle");
    const n = nextIndex(q);
    expect(n).toBeGreaterThanOrEqual(0);
    vi.restoreAllMocks();
  });

  it("remove current adjusts index", () => {
    let q = createQueue([song("1"), song("2"), song("3")], 1);
    q = removeAt(q, 1);
    expect(q.songs).toHaveLength(2);
    expect(q.currentIndex).toBe(1);
    q = removeAt(q, q.currentIndex) as QueueSnapshot;
    expect(q.currentIndex).toBe(0);
  });

  // D-07: at the end of a shuffle round "next" returned list index 0 instead of the first
  // song of the round, so one song got skipped and another repeated.
  it("shuffle wraps to the start of its own order and visits every song", () => {
    const q: QueueSnapshot = { ...createQueue([song("1"), song("2"), song("3")], 1), mode: "shuffle", shuffleOrder: [2, 0, 1] };
    expect(nextIndex(q)).toBe(2);
    const seen = new Set<number>();
    let cur = q;
    for (let i = 0; i < 3; i++) {
      cur = { ...cur, currentIndex: nextIndex(cur) };
      seen.add(cur.currentIndex);
    }
    expect([...seen].sort()).toEqual([0, 1, 2]);
    expect(prevIndex({ ...q, currentIndex: 2 })).toBe(1);
  });

  it("insertAt keeps the current song and makes the new one next in shuffle", () => {
    const q: QueueSnapshot = { ...createQueue([song("1"), song("2"), song("3")], 1), mode: "shuffle", shuffleOrder: [2, 1, 0] };
    const r = insertAt(q, 0, song("new"));
    expect(r.songs.map((s) => s.id)).toEqual(["new", "1", "2", "3"]);
    expect(r.songs[r.currentIndex]!.id).toBe("2");
    expect(r.shuffleOrder).toEqual([3, 2, 0, 1]);
    expect(r.songs[nextIndex(r)]!.id).toBe("new");

    const empty = insertAt(createQueue([], -1, "loop"), 0, song("a"));
    expect(empty.currentIndex).toBe(0);
    const seq = insertAt(createQueue([song("1"), song("2")], 1), 2, song("3"));
    expect(seq.currentIndex).toBe(1);
    expect(seq.shuffleOrder).toEqual([]);
  });

  it("nextIndexAfterFailure never returns the failing song", () => {
    const one = setMode(createQueue([song("1"), song("2")], 0), "one");
    expect(nextIndexAfterFailure(one)).toBe(1);
    expect(nextIndexAfterFailure(setMode(createQueue([song("1")], 0), "one"))).toBe(-1);
    expect(nextIndexAfterFailure(createQueue([song("1")], 0))).toBe(-1);
    expect(nextIndexAfterFailure(createQueue([song("1"), song("2")], 1))).toBe(0);
  });
});

// Q1: the queue is a run of groups, one per source; songs of a source stay together.
const origin = (key: string, title = key, kind: QueueOrigin["kind"] = "playlist"): QueueOrigin => ({ key, kind, title });
const ids = (q: QueueSnapshot) => q.songs.map((s) => s.id);
const groupIds = (q: QueueSnapshot) =>
  groupRanges(q).map((g) => `${g.key}:${q.songs.slice(g.start, g.end).map((s) => s.id).join("")}`);
const A = origin("playlist:a", "夜跑");
const B = origin("toplist:qq:1", "飙升榜", "toplist");
const song2 = (id: string, source = "qq"): Song => ({ id, name: id, artist: "a", source });

function isPermutation(q: QueueSnapshot) {
  expect([...q.shuffleOrder].sort((x, y) => x - y)).toEqual(q.songs.map((_, i) => i));
}

describe("queue groups (Q1)", () => {
  it("createQueue puts everything in one group, the manual one unless told", () => {
    const q = createQueue([song("1"), song("2")], 0);
    expect(groupRanges(q)).toEqual([{ ...MANUAL_ORIGIN, start: 0, end: 2 }]);
    const r = createQueue([song("1")], 0, "loop", A);
    expect(r.groups).toEqual([A]);
    expect(createQueue([], -1).groups).toEqual([]);
  });

  it("append starts a new group at the end, then a second append of that source joins its end", () => {
    let q = createQueue([song("1"), song("2")], 0, "loop", A);
    const r1 = appendToGroup(q, [song("t1"), song("t2")], B);
    expect(r1).toMatchObject({ added: 2, skipped: 0, created: true, beforeCurrent: false, size: 2 });
    q = r1.q;
    expect(groupIds(q)).toEqual(["playlist:a:12", "toplist:qq:1:t1t2"]);
    // more of the first source goes behind ITS group, not behind the queue
    const r2 = appendToGroup(q, [song("3")], A);
    expect(r2).toMatchObject({ added: 1, created: false, size: 3 });
    expect(groupIds(r2.q)).toEqual(["playlist:a:123", "toplist:qq:1:t1t2"]);
    expect(r2.q.songs[r2.q.currentIndex]!.id).toBe("1");
  });

  it("append skips songs the same group already has, but not songs another group has", () => {
    let q = createQueue([song("1"), song("2")], 0, "loop", A);
    q = appendToGroup(q, [song("1")], B).q; // same song, other source: allowed
    expect(groupIds(q)).toEqual(["playlist:a:12", "toplist:qq:1:1"]);
    const r = appendToGroup(q, [song("2"), song("9"), song("9")], A);
    expect(r).toMatchObject({ added: 1, skipped: 2 });
    expect(groupIds(r.q)).toEqual(["playlist:a:129", "toplist:qq:1:1"]);
    const none = appendToGroup(r.q, [song("1")], A);
    expect(none.added).toBe(0);
    expect(none.q).toBe(r.q);
  });

  it("a different platform's song with the same id is a different song", () => {
    const q = createQueue([song2("1", "qq")], 0, "loop", A);
    expect(appendToGroup(q, [song2("1", "netease")], A).added).toBe(1);
  });

  it("appending to a group before the current song moves the current index and says so", () => {
    let q = createQueue([song("1"), song("2")], 0, "loop", A);
    q = appendToGroup(q, [song("t1"), song("t2")], B).q;
    q = { ...q, currentIndex: 3 }; // playing t2
    const r = appendToGroup(q, [song("3"), song("4")], A);
    expect(r.beforeCurrent).toBe(true);
    expect(ids(r.q)).toEqual(["1", "2", "3", "4", "t1", "t2"]);
    expect(r.q.songs[r.q.currentIndex]!.id).toBe("t2");
    // behind the playing group: not before
    const after = appendToGroup(q, [song("t3")], B);
    expect(after.beforeCurrent).toBe(false);
    expect(after.q.currentIndex).toBe(3);
  });

  it("append to an empty queue makes the first song current", () => {
    const r = appendToGroup(createQueue([], -1), [song("1"), song("2")], A);
    expect(r.q.currentIndex).toBe(0);
    expect(r.created).toBe(true);
    expect(r.beforeCurrent).toBe(false);
  });

  it("append refreshes the group's title (a renamed conversation)", () => {
    const q = createQueue([song("1")], 0, "loop", A);
    const r = appendToGroup(q, [song("2")], { ...A, title: "夜跑二号" });
    expect(r.q.groups).toEqual([{ ...A, title: "夜跑二号" }]);
  });

  it("next goes right after the current song, in the current song's group", () => {
    let q = createQueue([song("1"), song("2")], 0, "loop", A);
    q = appendToGroup(q, [song("t1")], B).q;
    q = { ...q, currentIndex: 1 };
    const r = insertNext(q, [song("n1"), song("n2")], B);
    expect(ids(r)).toEqual(["1", "2", "n1", "n2", "t1"]);
    expect(groupIds(r)).toEqual(["playlist:a:12n1n2", "toplist:qq:1:t1"]);
    expect(r.currentIndex).toBe(1);
    // a song inserted into the middle of a group keeps that group whole
    const mid = insertNext({ ...q, currentIndex: 0 }, [song("m")], B);
    expect(groupIds(mid)).toEqual(["playlist:a:1m2", "toplist:qq:1:t1"]);
  });

  it("next into an empty queue starts the origin's group", () => {
    const r = insertNext(createQueue([], -1), [song("1")], A);
    expect(groupIds(r)).toEqual(["playlist:a:1"]);
    expect(r.currentIndex).toBe(0);
    expect(insertNext(createQueue([], -1), [song("1")]).groups).toEqual([MANUAL_ORIGIN]);
  });

  it("removing the last song of a group drops the group", () => {
    let q = createQueue([song("1")], 0, "loop", A);
    q = appendToGroup(q, [song("t1"), song("t2")], B).q;
    q = removeAt(q, 0);
    expect(groupIds(q)).toEqual(["toplist:qq:1:t1t2"]);
    expect(q.groups).toEqual([B]);
    q = removeAt(removeAt(q, 0), 0);
    expect(q.songs).toEqual([]);
    expect(q.groups).toEqual([]);
    expect(q.currentIndex).toBe(-1);
  });

  it("removeGroup drops a whole group and keeps the current song when it survives", () => {
    let q = createQueue([song("1"), song("2")], 0, "loop", A);
    q = appendToGroup(q, [song("t1"), song("t2")], B).q;
    q = { ...q, currentIndex: 3 }; // t2
    const r = removeGroup(q, A.key);
    expect(r.removedCurrent).toBe(false);
    expect(ids(r.q)).toEqual(["t1", "t2"]);
    expect(r.q.currentIndex).toBe(1);
    expect(r.q.groups).toEqual([B]);
  });

  it("removeGroup of the playing group moves to the song that took its place", () => {
    let q = createQueue([song("1"), song("2")], 1, "loop", A);
    q = appendToGroup(q, [song("t1"), song("t2")], B).q;
    const r = removeGroup(q, A.key);
    expect(r.removedCurrent).toBe(true);
    expect(r.q.currentIndex).toBe(0);
    expect(r.q.songs[0]!.id).toBe("t1");
    // the last group: the index falls back to the new last song
    let tail = createQueue([song("1")], 0, "loop", A);
    tail = appendToGroup(tail, [song("t1"), song("t2")], B).q;
    tail = { ...tail, currentIndex: 2 };
    const r2 = removeGroup(tail, B.key);
    expect(r2.removedCurrent).toBe(true);
    expect(r2.q.currentIndex).toBe(0);
    // everything gone
    const gone = removeGroup(createQueue([song("1")], 0, "loop", A), A.key);
    expect(gone.q.songs).toEqual([]);
    expect(gone.q.currentIndex).toBe(-1);
    expect(removeGroup(q, "nope")).toEqual({ q, removedCurrent: false });
  });

  it("shuffle: appended songs join the round, the current song stays, every song is visited", () => {
    let q = createQueue([song("1"), song("2"), song("3")], 1, "shuffle", A);
    isPermutation(q);
    q = appendToGroup(q, [song("t1"), song("t2")], B).q;
    isPermutation(q);
    expect(q.songs[q.currentIndex]!.id).toBe("2");
    q = appendToGroup(q, [song("4")], A).q; // lands in the middle of the index range
    isPermutation(q);
    expect(q.songs[q.currentIndex]!.id).toBe("2");
    const seen = new Set<number>([q.currentIndex]);
    let cur = q;
    for (let i = 0; i < q.songs.length - 1; i++) {
      cur = { ...cur, currentIndex: nextIndex(cur) };
      seen.add(cur.currentIndex);
    }
    expect(seen.size).toBe(q.songs.length);
  });

  it("shuffle: next is played next; removing a group keeps the order legal", () => {
    let q = createQueue([song("1"), song("2"), song("3")], 0, "shuffle", A);
    q = appendToGroup(q, [song("t1"), song("t2")], B).q;
    q = insertNext(q, [song("n1"), song("n2")], B); // joins the playing group A
    isPermutation(q);
    expect(q.songs[nextIndex(q)]!.id).toBe("n1");
    const r = removeGroup(q, B.key);
    isPermutation(r.q);
    expect(ids(r.q).sort()).toEqual(["1", "2", "3", "n1", "n2"]);
    expect(r.q.songs[r.q.currentIndex]!.id).toBe("1");
  });

  it("shuffle: appending to an empty queue builds a legal round", () => {
    const q = appendToGroup(setMode(createQueue([], -1), "shuffle"), [song("1"), song("2"), song("3")], A).q;
    isPermutation(q);
    expect(q.shuffleOrder[0]).toBe(q.currentIndex);
  });

  it("insertAt keeps groups whole: the song joins its neighbour's group", () => {
    let q = createQueue([song("1"), song("2")], 0, "loop", A);
    q = appendToGroup(q, [song("t1")], B).q;
    expect(groupIds(insertAt(q, 1, song("x")))).toEqual(["playlist:a:1x2", "toplist:qq:1:t1"]);
    expect(groupIds(insertAt(q, 2, song("x")))).toEqual(["playlist:a:12x", "toplist:qq:1:t1"]);
    expect(groupIds(insertAt(q, 3, song("x")))).toEqual(["playlist:a:12", "toplist:qq:1:t1x"]);
  });

  it("groupRanges lists groups in queue order with their slices", () => {
    let q = createQueue([song("1"), song("2")], 0, "loop", A);
    q = appendToGroup(q, [song("t1")], B).q;
    expect(groupRanges(q)).toEqual([
      { ...A, start: 0, end: 2 },
      { ...B, start: 2, end: 3 },
    ]);
  });

  it("restoreQueue: old saved data becomes one 播放队列 group and keeps the position", () => {
    const q = restoreQueue({ songs: [song("1"), song("2"), song("3")], currentIndex: 2, mode: "one" });
    expect(q.currentIndex).toBe(2);
    expect(q.mode).toBe("one");
    expect(groupRanges(q)).toEqual([{ ...MANUAL_ORIGIN, start: 0, end: 3 }]);
    expect(restoreQueue({}).songs).toEqual([]);
  });

  it("restoreQueue: saved groups come back; groups that don't add up fall back to one group", () => {
    let q = createQueue([song("1"), song("2")], 1, "loop", A);
    q = appendToGroup(q, [song("t1")], B).q;
    const saved = { songs: q.songs, currentIndex: q.currentIndex, mode: q.mode, groupOf: q.groupOf, groups: q.groups };
    const back = restoreQueue(JSON.parse(JSON.stringify(saved)));
    expect(groupIds(back)).toEqual(groupIds(q));
    expect(back.currentIndex).toBe(1);
    for (const bad of [
      { ...saved, groupOf: ["x"] }, // wrong length
      { ...saved, groupOf: [A.key, B.key, A.key] }, // a group split in two
      { ...saved, groups: [A] }, // no entry for B
      { ...saved, groups: [A, { key: B.key, kind: "bogus", title: "x" }] },
      { ...saved, groupOf: "nope" },
    ]) {
      const r = restoreQueue(bad as never);
      expect(r.songs).toHaveLength(3);
      expect(groupRanges(r)).toEqual([{ ...MANUAL_ORIGIN, start: 0, end: 3 }]);
    }
  });

  it("appendMessage says where the songs went", () => {
    const base = { q: createQueue([], -1), origin: A, skipped: 0, beforeCurrent: false, created: false, size: 12, added: 12 };
    expect(appendMessage({ ...base, created: true })).toBe("已把「夜跑」（12 首）加到队列末尾");
    expect(appendMessage(base)).toBe("已追加到「夜跑」组的末尾（12 首）");
    expect(appendMessage({ ...base, skipped: 2 })).toContain("2 首已在组里");
    expect(appendMessage({ ...base, beforeCurrent: true })).toContain("下一轮才会播到");
    expect(appendMessage({ ...base, added: 0 })).toBe("「夜跑」的歌已经都在队列里了");
  });
});
