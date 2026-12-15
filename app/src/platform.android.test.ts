import { afterEach, describe, expect, it, vi } from "vitest";
import { desktopDownloadTools } from "./platform";

describe("desktopDownloadTools", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("hides folder picker, reveal, and transcode on Android", () => {
    vi.stubGlobal("navigator", { userAgent: "Mozilla/5.0 (Linux; Android 15; Pixel)" });
    expect(desktopDownloadTools()).toBe(false);
    vi.stubGlobal("navigator", { userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X)" });
    expect(desktopDownloadTools()).toBe(true);
    vi.stubGlobal("navigator", { userAgent: "" });
    expect(desktopDownloadTools()).toBe(true);
  });
});
