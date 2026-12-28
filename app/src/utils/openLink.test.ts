import { describe, expect, it } from "vitest";
import { buildOpenLink, buildSetupLink, clipboardLink, feedIdOf, openLinkLabel, parseOpenLink } from "./openLink";

const FEED = "https://gist.githubusercontent.com/u/abc/raw/plugins.json";

describe("parseOpenLink", () => {
  it("reads subscribe and import", () => {
    expect(parseOpenLink(`opentone://subscribe?url=${encodeURIComponent(FEED)}`)).toEqual([{ action: "subscribe", url: FEED, host: "gist.githubusercontent.com" }]);
    expect(parseOpenLink("opentone://import?url=https%3A%2F%2Fexample.com%2Fa.env")).toMatchObject([{ action: "import", host: "example.com" }]);
  });

  it("reads setup: either part or both, sources first", () => {
    const both = parseOpenLink(buildSetupLink(FEED, "https://example.com/m.env"));
    expect(both).toMatchObject([{ action: "subscribe", url: FEED }, { action: "import", url: "https://example.com/m.env" }]);
    expect(openLinkLabel(both as never)).toBe("音源订阅和配置");
    expect(parseOpenLink(`opentone://setup?import=https://example.com/m.env&subscribe=${FEED}`)).toMatchObject([{ action: "subscribe" }, { action: "import" }]);
    expect(parseOpenLink("opentone://setup?import=https://example.com/m.env")).toMatchObject([{ action: "import" }]);
    expect(parseOpenLink("opentone://setup")).toBe("bad-address");
    expect(parseOpenLink(`opentone://setup?subscribe=${FEED}&import=nope`)).toBe("bad-address");
  });

  it("round-trips what buildOpenLink writes, query and all", () => {
    const url = "https://example.com/p/plugins.json?token=a b&x=1#frag";
    expect(parseOpenLink(buildOpenLink("subscribe", url))).toMatchObject([{ action: "subscribe", url }]);
  });

  it("tolerates the spellings systems hand over", () => {
    for (const l of [`OpenTone://Subscribe?url=${FEED}`, `opentone:subscribe?url=${FEED}`, `opentone://subscribe/?url=${FEED}`, `  opentone://subscribe?url=${FEED}\n`])
      expect(parseOpenLink(l)).toMatchObject([{ action: "subscribe", url: FEED }]);
  });

  it("keeps a loopback http address for the sidecar to judge", () => {
    expect(parseOpenLink("opentone://subscribe?url=http://127.0.0.1:9/plugins.json")).toMatchObject([{ host: "127.0.0.1:9" }]);
  });

  it("refuses what is not a link, an unknown action, a bad address", () => {
    expect(parseOpenLink("https://example.com")).toBe("not-a-link");
    expect(parseOpenLink("")).toBe("not-a-link");
    expect(parseOpenLink("opentone://play?id=1")).toBe("unknown-action");
    expect(parseOpenLink("opentone://subscribe")).toBe("bad-address");
    expect(parseOpenLink("opentone://subscribe?url=")).toBe("bad-address");
    expect(parseOpenLink("opentone://subscribe?url=file:///etc/passwd")).toBe("bad-address");
    expect(parseOpenLink("opentone://subscribe?url=javascript:alert(1)")).toBe("bad-address");
    expect(parseOpenLink("opentone://subscribe?url=https://user:pw@example.com/plugins.json")).toBe("bad-address");
    expect(parseOpenLink(`opentone://subscribe?url=https://example.com/${"a".repeat(5000)}`)).toBe("bad-address");
  });
});

describe("setup codes", () => {
  const CODE = "OTC1_abcDEF0123456789-_abcDEF0123456789";
  const one = [{ action: "code", url: "", host: "", code: CODE }];
  it("are read alone and in a setup link", () => {
    expect(parseOpenLink(CODE)).toEqual(one);
    expect(parseOpenLink(`opentone://setup?code=${CODE}`)).toEqual(one);
    expect(parseOpenLink("opentone://setup?code=nope")).toBe("bad-address");
    expect(parseOpenLink(`opentone://subscribe?code=${CODE}`)).toBe("bad-address");
    expect(parseOpenLink("OTC1_")).toBe("not-a-link");
  });
  it("are found inside a chat message", () => {
    for (const t of [CODE, `小明，复制这条打开 OpenTone：${CODE} 就行`, `复制${CODE}。打开应用`, `第一行\n${CODE}\n`, `点 opentone://setup?code=${CODE} 打开`])
      expect(clipboardLink(t)).toEqual(one);
    expect(clipboardLink("OTC1_short")).toBeNull();
  });
});

describe("clipboardLink", () => {
  it("offers an opentone link and a bare plugins.json address", () => {
    expect(clipboardLink(buildOpenLink("import", "https://example.com/m.env"))).toMatchObject([{ action: "import" }]);
    expect(clipboardLink(` ${FEED} `)).toEqual([{ action: "subscribe", url: FEED, host: "gist.githubusercontent.com" }]);
    expect(clipboardLink("https://example.com/x/Plugins.JSON?raw=1")).toMatchObject([{ action: "subscribe" }]);
  });

  it("says nothing about anything else", () => {
    for (const t of ["", "hello", "https://example.com/", "https://example.com/plugins.json.txt", "http://example.com/plugins.json", `看看这个 ${FEED}`, "opentone://play?x=1", "opentone://subscribe?url=nope"])
      expect(clipboardLink(t)).toBeNull();
  });
});

describe("feedIdOf", () => {
  it("is the first 6 bytes of the SHA-256, as plugin.FeedID", async () => {
    // printf %s abc | shasum -a 256 → ba7816bf8f01cfea…
    expect(await feedIdOf(" abc ")).toBe("ba7816bf8f01");
  });
});
