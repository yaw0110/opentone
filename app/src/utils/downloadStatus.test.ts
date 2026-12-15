import { describe, expect, it, vi } from "vitest";
import type { DownloadTask } from "../api";
import {
  activeCount,
  downloadErrorText,
  filterTasks,
  isInterrupted,
  rowDownloadState,
  stageLabel,
  unannounced,
} from "./downloadStatus";

const base = (over: Partial<DownloadTask>): DownloadTask => ({
  id: "1",
  song: { id: "s", name: "n", artist: "a", source: "qq" },
  status: "queued",
  progress: 0,
  ...over,
});

describe("downloadStatus", () => {
  it("maps stages", () => {
    expect(stageLabel("converting")).toBe("转码中");
    expect(stageLabel(undefined, "done")).toBe("完成");
  });

  it("filters tasks", () => {
    const tasks = [
      base({ id: "a", status: "running" }),
      base({ id: "b", status: "done" }),
      base({ id: "c", status: "error" }),
    ];
    expect(filterTasks(tasks, "active")).toHaveLength(1);
    expect(filterTasks(tasks, "done")).toHaveLength(1);
    expect(filterTasks(tasks, "error")).toHaveLength(1);
  });

  it("row state + active count", () => {
    const tasks = [
      base({ id: "1", status: "running", song: { id: "s", name: "n", artist: "a", source: "qq" } }),
      base({ id: "2", status: "done", song: { id: "x", name: "n", artist: "a", source: "kuwo" } }),
    ];
    expect(rowDownloadState(tasks, "s", "qq")).toBe("active");
    expect(rowDownloadState(tasks, "x", "kuwo")).toBe("done");
    expect(activeCount(tasks)).toBe(1);
  });
});

describe("unannounced", () => {
  it("only returns final results not yet announced, splitting out interrupted ones", () => {
    const claimed = new Set<string>();
    const tasks = [
      base({ id: "a", status: "done", notified: "done" }),
      base({ id: "b", status: "done" }),
      base({ id: "c", status: "error", error: "interrupted" }),
      base({ id: "d", status: "error", error: "403", notified: "done" }),
      base({ id: "e", status: "running" }),
      base({ id: "f", status: "done", kind: "export" }),
    ];
    const first = unannounced(tasks, claimed);
    expect(first.results.map((t) => t.id)).toEqual(["b", "d"]);
    expect(first.interrupted.map((t) => t.id)).toEqual(["c"]);
    // Same list again before the DB acks arrive (e.g. the next SSE snapshot): nothing repeats.
    const again = unannounced(tasks, claimed);
    expect(again.results).toEqual([]);
    expect(again.interrupted).toEqual([]);
    // A retry that ends in the same status again (new finish time) is news.
    const retried = base({ id: "d", status: "error", error: "403", finishedAt: "2026-12-08T10:00:00Z" });
    expect(unannounced([retried], claimed).results.map((t) => t.id)).toEqual(["d"]);
    expect(unannounced([retried], claimed).results).toEqual([]);
  });

  it("splits errorCode interrupted the same way as the old error string", () => {
    const claimed = new Set<string>();
    const tasks = [
      base({ id: "c", status: "error", errorCode: "interrupted", error: "interrupted" }),
      base({
        id: "v",
        status: "error",
        errorCode: "vip_required",
        error: "no valid download url found or vip required",
      }),
    ];
    const first = unannounced(tasks, claimed);
    expect(first.interrupted.map((t) => t.id)).toEqual(["c"]);
    expect(first.results.map((t) => t.id)).toEqual(["v"]);
  });
});

describe("downloadErrorText", () => {
  it("maps each error code to Chinese and keeps unknown text (D-23)", () => {
    const raw = "no valid download url found or vip required";
    const text: Record<string, string> = {
      vip_required: "该平台需要会员，无法下载。可以在『换版本』里选其它平台的版本",
      not_found: "歌曲已下架或不存在",
      network: "网络连接失败，稍后重试",
      rate_limited: "平台限制访问频率，稍后重试",
      transcode: "转码失败",
      ffmpeg_missing: "未找到 ffmpeg，无法转码，请先安装 ffmpeg",
      disk: "无法写入下载目录，检查目录权限或磁盘空间",
      interrupted: "上次退出时有下载被中断",
    };
    for (const [code, want] of Object.entries(text)) {
      expect(downloadErrorText(base({ status: "error", errorCode: code, error: raw }))).toBe(want);
    }
    expect(downloadErrorText(base({ status: "error", error: raw }))).toBe(`下载失败：${raw}`);
    expect(downloadErrorText(base({ status: "error", errorCode: "unknown", error: "verify failed" }))).toBe(
      "下载失败：verify failed",
    );
    expect(downloadErrorText(base({ status: "error" }))).toBe("下载失败：未知错误");
    expect(downloadErrorText(base({ status: "error", errorCode: "nope", error: "boom" }))).toBe("下载失败：boom");
  });

  it("on Android ffmpeg_missing says the phone keeps the original file", () => {
    vi.stubGlobal("navigator", { userAgent: "Mozilla/5.0 (Linux; Android 15; sdk_gphone64)" });
    try {
      expect(
        downloadErrorText(base({ status: "error", errorCode: "ffmpeg_missing", error: "ffmpeg not found" })),
      ).toBe("手机版保存原始格式");
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("treats errorCode interrupted as interrupted, and old rows that only say so", () => {
    expect(isInterrupted(base({ status: "error", errorCode: "interrupted", error: "x" }))).toBe(true);
    expect(isInterrupted(base({ status: "error", error: "interrupted" }))).toBe(true);
    expect(isInterrupted(base({ status: "error", errorCode: "network", error: "interrupted" }))).toBe(false);
    expect(isInterrupted(base({ status: "done", errorCode: "interrupted" }))).toBe(false);
  });
});
