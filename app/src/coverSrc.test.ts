import { beforeEach, describe, expect, it } from "vitest";
import { effect, nextTick } from "vue";
import { coverSrc, setSidecar } from "./api";

describe("coverSrc", () => {
  beforeEach(() => setSidecar("http://127.0.0.1:18765", "dev"));

  it("sends http covers through the sidecar proxy", () => {
    const src = "http://p1.music.126.net/abc.jpg";
    const out = new URL(coverSrc(src));
    expect(out.origin + out.pathname).toBe("http://127.0.0.1:18765/api/cover");
    expect(out.searchParams.get("u")).toBe(src);
    expect(out.searchParams.get("token")).toBe("dev");
    const upper = "HTTP://imge.kugou.com/a.jpg";
    expect(new URL(coverSrc(upper)).searchParams.get("u")).toBe(upper);
  });

  it("leaves https covers unchanged", () => {
    const src = "https://y.gtimg.cn/music/photo_new/T002.jpg";
    expect(coverSrc(src)).toBe(src);
  });

  it("serves local library covers from the sidecar", () => {
    const out = new URL(coverSrc("otlocal:cover/ab12cd34ef56ab78"));
    expect(out.origin + out.pathname).toBe("http://127.0.0.1:18765/api/local/cover/ab12cd34ef56ab78");
    expect(out.searchParams.get("token")).toBe("dev");
  });

  it("leaves data urls unchanged", () => {
    const src = "data:image/png;base64,abc";
    expect(coverSrc(src)).toBe(src);
  });

  it("returns empty for a missing cover", () => {
    expect(coverSrc("")).toBe("");
    expect(coverSrc(undefined)).toBe("");
    expect(coverSrc(null)).toBe("");
  });

  it("does not emit a relative proxy before the sidecar address exists, then updates", async () => {
    setSidecar("", "");
    const src = "http://p1.music.126.net/abc.jpg";
    const seen: string[] = [];
    const stop = effect(() => {
      seen.push(coverSrc(src));
    });
    try {
      // Cold start used to bind `/api/cover?...` and never re-read sidecarUrl.
      expect(seen.at(-1)).toBe("");
      expect(String(seen.at(-1)).startsWith("/")).toBe(false);
      expect(coverSrc("https://y.gtimg.cn/a.jpg")).toBe("https://y.gtimg.cn/a.jpg");
      setSidecar("http://127.0.0.1:18765", "dev");
      await nextTick();
      const out = new URL(seen.at(-1) ?? "");
      expect(out.origin + out.pathname).toBe("http://127.0.0.1:18765/api/cover");
      expect(out.searchParams.get("u")).toBe(src);
      expect(out.searchParams.get("token")).toBe("dev");
    } finally {
      stop();
    }
  });
});
