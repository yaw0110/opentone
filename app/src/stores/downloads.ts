import { defineStore } from "pinia";
import { computed, shallowRef } from "vue";
import {
  ApiError,
  downloadEnqueue,
  downloadMarkNotified,
  downloadRemove,
  downloadRetry,
  exportEnqueue,
  type DownloadTask,
  type ExportRequest,
  type Song,
} from "../api";
import {
  desktopDownloadTools,
  notifyIfBackground,
  requestLegacyStorage,
  revealInFolder,
  scanMediaFile,
} from "../platform";
import {
  activeCount,
  downloadErrorText,
  fmtBytes,
  isActiveTask,
  unannounced,
  verifySummary,
} from "../utils/downloadStatus";
import { connectEvents } from "../utils/events";
import { useSourceMapStore } from "./sourceMap";
import { toast } from "./toast";

let legacyStorageAsked = false;

/** Android 7–9 asks for storage once per session. Newer releases return immediately. */
async function ensureLegacyStorage(): Promise<void> {
  if (desktopDownloadTools() || legacyStorageAsked) return;
  legacyStorageAsked = true;
  if ((await requestLegacyStorage()) === "denied") {
    toast("未授予存储权限，歌曲将保存到应用私有目录", { kind: "warn" });
  }
}

function scanDownloaded(path: string) {
  if (desktopDownloadTools() || !path) return;
  void scanMediaFile(path);
}

async function maybeNotify(title: string, body: string) {
  await notifyIfBackground(title, body);
}

export const useDownloadsStore = defineStore("downloads", () => {
  /** Both lists are replaced, never mutated: the sidecar's events are the only writer. */
  const tasks = shallowRef<DownloadTask[]>([]);
  const exports = shallowRef<DownloadTask[]>([]);
  let stopEvents: (() => void) | undefined;
  /** Results announced this session; the sidecar's `notified` column covers earlier sessions. */
  const claimed = new Set<string>();

  const active = computed(() => activeCount(tasks.value));

  /** A task event carries the whole task: replace it in place, or append a new one. */
  function upsert(list: DownloadTask[], task: DownloadTask): DownloadTask[] {
    const i = list.findIndex((t) => t.id === task.id);
    if (i < 0) return [...list, task];
    const next = list.slice();
    next[i] = task;
    return next;
  }

  /** Record in the sidecar DB that this result was announced, so later launches stay quiet. */
  function ack(t: DownloadTask) {
    if (t.status === "done" || t.status === "error") {
      void downloadMarkNotified(t.id, t.status).catch(() => {});
    }
  }

  function announce(t: DownloadTask) {
    if (t.status === "done") {
      const sum = verifySummary(t) || t.format?.toUpperCase() || "";
      const warn = t.verify?.warnings?.length || t.verify?.preview;
      if (t.path) scanDownloaded(t.path);
      toast(`下载完成：${t.song.name}${sum ? `（${sum}）` : ""}`, {
        kind: warn ? "warn" : "success",
        actions:
          desktopDownloadTools() && t.path
            ? [{ label: "在 Finder 中显示", run: () => void reveal(t.path!) }]
            : undefined,
      });
      if (warn && t.verify?.warnings?.length) {
        toast(t.verify.warnings.join("；"), { kind: "warn" });
      }
      void maybeNotify("下载完成", t.song.name);
    } else {
      const text = downloadErrorText(t);
      const detail = text.replace(/^下载失败：/, "");
      toast(`下载失败：${t.song.name} — ${detail}`, {
        kind: "error",
        sticky: true,
        actions: [{ label: "重试", run: () => void retry(t.id) }],
      });
      void maybeNotify("下载失败", `${t.song.name} — ${detail}`);
    }
    ack(t);
  }

  /** Tell the user about results (and interrupted downloads) that haven't been announced yet. */
  function announceNew() {
    const { results, interrupted } = unannounced(tasks.value, claimed);
    for (const t of results) announce(t);
    if (interrupted.length) {
      const ids = interrupted.map((t) => t.id);
      const names = interrupted.slice(0, 2).map((t) => `《${t.song.name}》`).join("、");
      const more = interrupted.length > 2 ? ` 等 ${interrupted.length} 首` : "";
      toast(`上次退出时有下载被中断：${names}${more}`, {
        kind: "warn",
        sticky: true,
        actions: [{ label: interrupted.length > 1 ? "全部重试" : "重试", run: () => void retryAll(ids) }],
      });
      interrupted.forEach(ack);
    }
  }

  /** Connect to the sidecar's event stream; it delivers the full lists, then every change. */
  function start() {
    stopEvents ??= connectEvents({
      snapshot(d, e) {
        tasks.value = d;
        exports.value = e;
        announceNew();
      },
      task(t) {
        if (t.kind === "export") exports.value = upsert(exports.value, t);
        else {
          tasks.value = upsert(tasks.value, t);
          announceNew();
        }
      },
      removed(id) {
        tasks.value = tasks.value.filter((t) => t.id !== id);
        exports.value = exports.value.filter((t) => t.id !== id);
      },
    });
  }

  function stop() {
    stopEvents?.();
    stopEvents = undefined;
  }

  function denyDownload(song: Song) {
    const sm = useSourceMapStore();
    void sm.recordUnplayable(song);
    toast(`当前平台无权下载：${song.name}`, {
      kind: "error",
      actions: [{ label: "去映射", to: sm.mapsRoute(song) }],
    });
  }

  async function enqueue(song: Song) {
    if (song.playable === false) {
      const mapped = useSourceMapStore().mappedOf(song);
      if (mapped && mapped.playable !== false) {
        song = mapped;
      } else {
        denyDownload(song);
        return;
      }
    }
    try {
      await ensureLegacyStorage();
      const res = await downloadEnqueue(song);
      if (res.exists) {
        toast(`已下载过：${song.name}`, {
          kind: "info",
          actions: desktopDownloadTools()
            ? [
                {
                  label: "在 Finder 中显示",
                  run: () => {
                    const t = tasks.value.find((x) => x.id === res.id);
                    if (t?.path) void reveal(t.path);
                  },
                },
              ]
            : undefined,
        });
      } else {
        toast(`已加入下载：${song.name} - ${song.artist}`, { kind: "info" });
      }
    } catch (e) {
      if (e instanceof ApiError && e.status === 409 && e.body.includes("mapping_required")) {
        denyDownload(song);
        return;
      }
      toast(e instanceof Error ? e.message : "下载失败", { kind: "error" });
    }
  }

  async function remove(id: string, deleteFile = false) {
    await downloadRemove(id, deleteFile);
  }

  async function retry(id: string) {
    await downloadRetry(id);
  }

  async function retryAll(ids: string[]) {
    await Promise.allSettled(ids.map((id) => downloadRetry(id)));
  }

  async function reveal(path: string) {
    if (!path) return;
    await revealInFolder(path);
  }

  async function startExport(req: ExportRequest) {
    try {
      await exportEnqueue(req);
      toast("已加入导出任务", { kind: "info" });
    } catch (e) {
      toast(e instanceof Error ? e.message : "导出失败", { kind: "error", sticky: true });
    }
  }

  function taskForSong(song: Song): DownloadTask | undefined {
    const list = tasks.value.filter(
      (t) => t.song?.id === song.id && (t.song?.source === song.source || t.source === song.source),
    );
    return list[list.length - 1];
  }

  return {
    tasks,
    exports,
    active,
    start,
    stop,
    enqueue,
    remove,
    retry,
    reveal,
    startExport,
    taskForSong,
    isActiveTask,
    fmtBytes,
  };
});
