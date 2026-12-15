import { describe, expect, it } from "vitest";
import { groupSessions } from "./sessionGroups";

describe("session groups", () => {
  const now = new Date(2026, 11, 11, 15, 0).getTime();
  const day = 86_400_000;
  const list = [
    { id: "a", title: "晴天歌单", updatedAt: now - 3600_000 },
    { id: "b", title: "跑步", updatedAt: now - 3 * day },
    { id: "c", title: "", updatedAt: now - 30 * day },
    { id: "d", title: "晴天下载", updatedAt: now - 60_000 },
  ];

  it("groups by last update, newest first", () => {
    const g = groupSessions(list, now);
    expect(g.map((x) => x.label)).toEqual(["今天", "近 7 天", "更早"]);
    expect(g[0]!.items.map((s) => s.id)).toEqual(["d", "a"]);
    expect(g[2]!.items.map((s) => s.id)).toEqual(["c"]);
  });

  it("filters by title, untitled ones as 新对话", () => {
    expect(groupSessions(list, now, "晴天").flatMap((g) => g.items.map((s) => s.id))).toEqual(["d", "a"]);
    expect(groupSessions(list, now, "新对话").flatMap((g) => g.items.map((s) => s.id))).toEqual(["c"]);
    expect(groupSessions(list, now, "没有")).toEqual([]);
  });
});
