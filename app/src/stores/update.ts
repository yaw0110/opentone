import { defineStore } from "pinia";
import { ref } from "vue";
import { checkUpdate, getUpdate, putConfig, skipUpdate, type UpdateRelease, type UpdateState } from "../api";
import { openExternal } from "../platform";
import { toast } from "./toast";

/**
 * Update check (docs/wiki/platform/update-check.md). The sidecar decides when GitHub is asked and
 * whether its answer is news (`notify`); this store only asks it on a timer, offers a newer version
 * once per run and lets the user choose: download, read what changed, skip that version, or close
 * the toast (offered again on the next start). Nothing is downloaded or installed by the app.
 */

/** First timer call after start-up: the window has settled and the sidecar is surely up. */
export const UPDATE_FIRST_MS = 8_000;
/** Later timer calls. The sidecar still asks GitHub only once a week (update.Interval). */
export const UPDATE_EVERY_MS = 6 * 60 * 60 * 1000;

export type UpdateKind = "dmg" | "zip" | "apk" | "page";

/** What the download button gets: the package for this platform, else the release page. */
export function updateKind(rel: UpdateRelease): UpdateKind {
  const n = rel.asset?.name.toLowerCase() ?? "";
  if (n.endsWith(".dmg")) return "dmg";
  if (n.endsWith(".zip")) return "zip";
  if (n.endsWith(".apk")) return "apk";
  return "page";
}

export function downloadLabel(rel: UpdateRelease): string {
  const kind = updateKind(rel);
  if (kind === "apk") return "下载 APK";
  if (kind === "page") return "打开发布页";
  return "下载安装包";
}

/** How to put the new version in place. The user does it; settings and playlists are kept. */
export function installHint(rel: UpdateRelease): string {
  switch (updateKind(rel)) {
    case "dmg":
      return "下载后打开 dmg，把 OpenTone 拖到「应用程序」里替换旧版，歌单和设置都会保留。新版首次打开如果被系统拦下，到「系统设置 → 隐私与安全性」点「仍要打开」。用 Homebrew 装的，也可以运行 brew upgrade --cask opentone。";
    case "zip":
      return "下载后解压，用新的 OpenTone 替换「应用程序」里的旧版，歌单和设置都会保留。用 Homebrew 装的，也可以运行 brew upgrade --cask opentone。";
    case "apk":
      return "下载后点开 APK 安装，覆盖旧版即可，歌单和设置都会保留。";
    default:
      return "这个平台还没有现成的安装包，请到发布页查看。";
  }
}

export const useUpdateStore = defineStore("update", () => {
  const state = ref<UpdateState | null>(null);
  const checking = ref(false);
  /** The last manual check failed to reach the sidecar at all. */
  const failed = ref("");
  /** Versions already offered this run (closing the toast = 以后再说, until the next start). */
  const offered = new Set<string>();
  let firstTimer: ReturnType<typeof setTimeout> | undefined;
  let everyTimer: ReturnType<typeof setInterval> | undefined;

  function offer(s: UpdateState) {
    const rel = s.latest;
    if (!s.notify || !rel || offered.has(rel.version)) return;
    offered.add(rel.version);
    toast(`OpenTone ${rel.version} 已发布（你现在用的是 ${s.current}）`, {
      kind: "info",
      sticky: true,
      actions: [
        { label: downloadLabel(rel), run: () => void download() },
        { label: "更新内容", to: { path: "/settings", hash: "#update" } },
        { label: "跳过这个版本", run: () => void skip(rel.version) },
      ],
    });
  }

  function apply(s: UpdateState, quiet = false) {
    state.value = s;
    if (quiet && s.latest) offered.add(s.latest.version);
    offer(s);
  }

  async function load() {
    try {
      apply(await getUpdate());
    } catch {
      /* the settings page shows nothing until a check */
    }
  }

  /** force: the 检查更新 button. Its answer shows on the settings page, so no toast for it. */
  async function check(force = false) {
    if (force) {
      checking.value = true;
      failed.value = "";
    }
    try {
      apply(await checkUpdate(force), force);
    } catch {
      if (force) failed.value = "没能连上后台服务，稍后再试";
    } finally {
      if (force) checking.value = false;
    }
  }

  async function skip(version: string) {
    try {
      apply(await skipUpdate(version));
    } catch {
      toast("没能记下要跳过的版本", { kind: "error" });
    }
  }

  async function setAuto(on: boolean) {
    try {
      await putConfig({ checkUpdates: on });
      if (state.value) state.value = { ...state.value, auto: on };
      if (on) await check(false);
    } catch {
      toast("没能保存自动检查更新的设置", { kind: "error" });
      await load();
    }
  }

  async function download() {
    const rel = state.value?.latest;
    if (!rel) return;
    await openExternal(rel.asset?.url || rel.url);
  }

  /** From the app's start-up: one call soon, then every few hours. Safe to call twice. */
  function start() {
    if (firstTimer || everyTimer) return;
    firstTimer = setTimeout(() => void check(false), UPDATE_FIRST_MS);
    everyTimer = setInterval(() => void check(false), UPDATE_EVERY_MS);
  }

  function stop() {
    clearTimeout(firstTimer);
    clearInterval(everyTimer);
    firstTimer = everyTimer = undefined;
  }

  return { state, checking, failed, load, check, skip, setAuto, download, start, stop };
});
