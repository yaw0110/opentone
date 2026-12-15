import type { DownloadTask } from "../api";
import { desktopDownloadTools } from "../platform";

export type DlFilter = "all" | "active" | "done" | "error";

export function isActiveTask(t: DownloadTask): boolean {
  return t.status === "queued" || t.status === "running";
}

export function stageLabel(stage?: string, status?: string): string {
  switch (stage) {
    case "resolving":
      return "解析中";
    case "downloading":
      return "下载中";
    case "converting":
      return "转码中";
    case "verifying":
      return "校验中";
    case "done":
      return "完成";
    case "error":
      return "失败";
    case "queued":
      return "排队";
    default:
      if (status === "queued") return "排队";
      if (status === "running") return "下载中";
      if (status === "done") return "完成";
      if (status === "error") return "失败";
      return stage || status || "";
  }
}

export function filterTasks(tasks: DownloadTask[], filter: DlFilter): DownloadTask[] {
  switch (filter) {
    case "active":
      return tasks.filter(isActiveTask);
    case "done":
      return tasks.filter((t) => t.status === "done");
    case "error":
      return tasks.filter((t) => t.status === "error");
    default:
      return tasks;
  }
}

export function fmtBytes(n?: number): string {
  if (n == null || n <= 0) return "—";
  if (n < 1024) return `${n}B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)}KB`;
  return `${(n / 1024 / 1024).toFixed(1)}MB`;
}

export function fmtSpeed(bps?: number): string {
  if (bps == null || bps <= 0) return "";
  return `${fmtBytes(bps)}/s`;
}

export function fmtEta(sec?: number): string {
  if (sec == null || sec <= 0 || !Number.isFinite(sec)) return "";
  if (sec < 60) return `${Math.ceil(sec)}s`;
  const m = Math.floor(sec / 60);
  const s = Math.ceil(sec % 60);
  return `${m}:${s.toString().padStart(2, "0")}`;
}

export function verifySummary(t: DownloadTask): string {
  const v = t.verify;
  if (!v) return "";
  const parts: string[] = [];
  if (v.format) parts.push(v.format.toUpperCase());
  if (v.durationSec) {
    const m = Math.floor(v.durationSec / 60);
    const s = Math.floor(v.durationSec % 60);
    parts.push(`${m}:${s.toString().padStart(2, "0")}`);
  }
  if (v.sizeBytes) parts.push(fmtBytes(v.sizeBytes));
  if (v.bitrate) parts.push(`${v.bitrate}kbps`);
  return parts.join(" · ");
}

export function rowDownloadState(
  tasks: DownloadTask[],
  songId: string,
  source: string,
): "idle" | "active" | "done" | "error" {
  const match = tasks.filter((t) => t.kind !== "export" && t.song?.id === songId && t.song?.source === source);
  if (!match.length) return "idle";
  const latest = match[match.length - 1]!;
  if (isActiveTask(latest)) return "active";
  if (latest.status === "done") return "done";
  if (latest.status === "error") return "error";
  return "idle";
}

export function activeCount(tasks: DownloadTask[]): number {
  return tasks.filter((t) => t.kind !== "export" && isActiveTask(t)).length;
}

const errorText: Record<string, string> = {
  vip_required: "该平台需要会员，无法下载。可以在『换版本』里选其它平台的版本",
  not_found: "歌曲已下架或不存在",
  network: "网络连接失败，稍后重试",
  rate_limited: "平台限制访问频率，稍后重试",
  transcode: "转码失败",
  ffmpeg_missing: "未找到 ffmpeg，无法转码，请先安装 ffmpeg",
  disk: "无法写入下载目录，检查目录权限或磁盘空间",
  interrupted: "上次退出时有下载被中断",
};

/** Chinese for a failed task. Unknown codes keep the original message. */
export function downloadErrorText(t: DownloadTask): string {
  if (t.errorCode === "ffmpeg_missing" && !desktopDownloadTools()) {
    return "手机版保存原始格式";
  }
  const known = t.errorCode ? errorText[t.errorCode] : "";
  if (known) return known;
  return `下载失败：${t.error?.trim() || "未知错误"}`;
}

/** Downloads cut off when the app last quit (marked by the sidecar on start). */
export const isInterrupted = (t: DownloadTask) =>
  t.status === "error" && (t.errorCode === "interrupted" || (!t.errorCode && t.error === "interrupted"));

/**
 * Finished/failed downloads the user hasn't been told about yet. `claimed` holds results already
 * announced this session (their DB ack may still be in flight) and is updated. A result is keyed
 * by its finish time too, so a retry that fails again in the same session is announced again.
 */
export function unannounced(tasks: DownloadTask[], claimed: Set<string>) {
  const results: DownloadTask[] = [];
  const interrupted: DownloadTask[] = [];
  for (const t of tasks) {
    if (t.kind === "export" || (t.status !== "done" && t.status !== "error")) continue;
    const key = `${t.id}:${t.status}:${t.finishedAt ?? ""}`;
    if (t.notified === t.status || claimed.has(key)) continue;
    claimed.add(key);
    (isInterrupted(t) ? interrupted : results).push(t);
  }
  return { results, interrupted };
}
