import { describe, expect, it } from "vitest";
import { parseLrc } from "./lrc";

describe("parseLrc", () => {
  it("parses multi tags, offset, sorts", () => {
    const lrc = `[offset:-500]
[00:01.00][00:02.00]hello
[00:03.50]world
译：skip`;
    const lines = parseLrc(lrc);
    expect(lines.map((l) => l.timeMs)).toEqual([500, 1500, 3000]);
    expect(lines.filter((l) => l.text === "hello")).toHaveLength(2);
  });

  it("treats inline word timings as one line (kugou)", () => {
    const lines = parseLrc("[02:57.53]你[02:57.71]给[02:58.40]我[02:59.19] [02:59.19]这[02:59.49]一\n[03:04.03]你[03:04.42]的");
    expect(lines).toEqual([
      { timeMs: 177_530, text: "你给我 这一" },
      { timeMs: 184_030, text: "你的" },
    ]);
  });

  it("ignores line-end tags and drops exact duplicates (netease)", () => {
    const lines = parseLrc(`[00:00.00] 词 Lyricist : 饶雪漫[00:00.00]
[00:00.00] 词 Lyricist : 饶雪漫[00:00.00]
[00:00.00] 词 Lyricist : 饶雪漫[00:02.67]
[00:02.67]曲 Composer：周兴哲[00:03.60]`);
    expect(lines).toEqual([
      { timeMs: 0, text: "词 Lyricist : 饶雪漫" },
      { timeMs: 2670, text: "曲 Composer：周兴哲" },
    ]);
  });
});