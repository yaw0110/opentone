import { describe, expect, it } from "vitest";
import { blurbOf, catalog, type ToolInfo } from "./toolCatalog";

const tools: ToolInfo[] = [
  { name: "search_songs", risk: "read", description: "按关键词搜索歌曲。返回分组。" },
  { name: "create_playlist", risk: "write", description: "新建歌单，可同时加入歌曲。\n参数…" },
  { name: "delete_playlist", risk: "destructive", description: "删除一个歌单" },
  { name: "download_songs", risk: "download", description: "下载歌曲到本机。" },
];

describe("tool catalog", () => {
  it("groups by risk in a fixed order with Chinese names", () => {
    const g = catalog(tools, "ask");
    expect(g.map((x) => x.label)).toEqual(["只读", "改动", "删除", "下载"]);
    expect(g[0]!.items[0]).toMatchObject({ name: "search_songs", action: "搜索歌曲", blurb: "按关键词搜索歌曲。", disabled: false });
  });

  it("greys out what the approval mode does not allow, with the reason", () => {
    const ro = catalog(tools, "readonly").flatMap((g) => g.items);
    expect(ro.find((t) => t.name === "search_songs")?.disabled).toBe(false);
    for (const n of ["create_playlist", "delete_playlist", "download_songs"]) {
      expect(ro.find((t) => t.name === n)).toMatchObject({ disabled: true, reason: "只读模式下不可用" });
    }
  });

  it("notes when a usable tool asks first", () => {
    const ask = catalog(tools, "ask").flatMap((g) => g.items);
    expect(ask.find((t) => t.name === "create_playlist")?.note).toBe("执行前询问");
    const auto = catalog(tools, "auto").flatMap((g) => g.items);
    expect(auto.find((t) => t.name === "create_playlist")?.note).toBe("直接执行");
    expect(auto.find((t) => t.name === "delete_playlist")?.note).toBe("执行前询问");
    expect(auto.find((t) => t.name === "download_songs")?.note).toBe("超过 10 首时询问");
  });

  it("takes the first sentence as the blurb", () => {
    expect(blurbOf("新建歌单。然后…")).toBe("新建歌单。");
    expect(blurbOf("没有句号\n第二行")).toBe("没有句号");
  });
});
