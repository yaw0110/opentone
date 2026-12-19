import { describe, expect, it } from "vitest";
import { capLabels, feedHostRows, feedPluginStatus, feedStateLine, feedTitle, hostRows, installTitle, installVerb, isFeedPlugin, originLabel, requester, settingsLine, shortSha, versionOlder } from "./pluginView";

describe("plugin view words", () => {
  it("names capabilities in a fixed order", () => {
    expect(capLabels({ url: true, search: true, download: true, lyrics: false, album: true })).toEqual(["搜索", "播放与下载", "专辑"]);
    expect(capLabels(undefined)).toEqual([]);
  });

  it("titles each kind of install", () => {
    expect(installTitle({ kind: "install", name: "示例", version: "1.0.0" })).toBe("安装音源「示例」");
    expect(installTitle({ kind: "upgrade", name: "示例", version: "1.1.0", oldVersion: "1.0.0" })).toBe("升级「示例」 1.0.0 → 1.1.0");
    expect(installTitle({ kind: "downgrade", name: "示例", version: "0.9.0", oldVersion: "1.0.0" })).toBe("降级「示例」 1.0.0 → 0.9.0");
    expect(installTitle({ kind: "reinstall", name: "示例", version: "1.0.0", oldVersion: "1.0.0" })).toBe("重新安装「示例」 1.0.0");
    expect(installVerb("upgrade")).toBe("升级");
  });

  it("says who asked and where the code came from", () => {
    expect(requester()).toBe("");
    expect(requester("app")).toContain("助手");
    expect(requester("mcp")).toContain("外部 agent");
    expect(originLabel("url", "https://x.example/a.js")).toBe("链接 https://x.example/a.js");
    expect(originLabel("file")).toBe("本机文件");
    expect(originLabel("text")).toBe("AI 提交的代码");
    expect(originLabel("builtin")).toBe("随 OpenTone 附带");
  });

  it("tells an older bundled version from the installed one (R10)", () => {
    expect(versionOlder("1.0.0", "1.1.0")).toBe(true);
    expect(versionOlder("1.1.0", "1.1.0")).toBe(false);
    expect(versionOlder("1.2.0", "1.1.9")).toBe(false);
    expect(versionOlder("1.1", "1.1.0")).toBe(false);
    expect(versionOlder("1.1.0-beta", "1.1.0")).toBe(false);
  });

  it("marks new hosts only on upgrades", () => {
    expect(hostRows(["a.example", "b.example"], ["b.example"], "upgrade")).toEqual([
      { host: "a.example", isNew: false },
      { host: "b.example", isNew: true },
    ]);
    expect(hostRows(["a.example"], ["a.example"], "install")).toEqual([{ host: "a.example", isNew: false }]);
  });

  it("lists settings and shortens the hash", () => {
    expect(settingsLine([{ key: "c", label: "Cookie", type: "password" }, { key: "r", label: "地区", type: "select", options: ["cn"] }])).toBe("Cookie（凭证）、地区");
    expect(shortSha("0123456789abcdef")).toBe("0123456789ab");
  });
});

describe("subscription words", () => {
  it("titles the confirmation by host, and a re-confirmation says so", () => {
    expect(feedTitle("feeds.example", false)).toBe("订阅 feeds.example");
    expect(feedTitle("feeds.example", true)).toBe("重新确认订阅 feeds.example");
  });

  it("marks the new sites of a subscription's plugin", () => {
    expect(feedHostRows(["a.example", "b.example"], ["b.example"])).toEqual([
      { host: "a.example", isNew: false },
      { host: "b.example", isNew: true },
    ]);
  });

  it("says what state a subscription is in", () => {
    const p = (status: "loaded" | "error") => ({ status, hosts: [] });
    expect(feedStateLine({ state: "loading", plugins: [] })).toBe("正在获取…");
    expect(feedStateLine({ state: "ok", plugins: [p("loaded"), p("loaded"), p("error")] })).toBe("已载入 2 个音源");
    const e = feedStateLine({ state: "error", error: "连不上", attempt: 3, plugins: [] });
    expect(e).toContain("连不上");
    expect(e).toContain("第 3 次");
    expect(e).toContain("会自动重试");
    expect(e).toContain("刷新");
    expect(feedStateLine({ state: "error", plugins: [] })).toContain("获取失败");
  });

  it("names each plugin's status and which plugins have no switch", () => {
    expect(feedPluginStatus({ status: "loaded" })).toBe("已载入");
    expect(feedPluginStatus({ status: "needs_approval" })).toBe("待确认");
    expect(feedPluginStatus({ status: "conflict" })).toContain("同名冲突");
    expect(feedPluginStatus({ status: "error" })).toBe("出错");
    expect(isFeedPlugin({ origin: "feed", feed: "f1" })).toBe(true);
    expect(isFeedPlugin({ origin: "url" })).toBe(false);
    expect(originLabel("feed")).toContain("订阅");
  });
});
