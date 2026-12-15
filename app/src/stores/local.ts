import { defineStore } from "pinia";
import { ref } from "vue";
import { localScan, localStatus, pluginFailure, putConfig, type LocalStatus } from "../api";
import { useSettingsStore } from "./settings";

/** The 本地音乐 library: its folders (config.toml localFolders) and the last scan. */
export const useLocalStore = defineStore("local", () => {
  const status = ref<LocalStatus>({ folders: [], count: 0, scanning: false, added: 0, updated: 0, removed: 0 });
  const loaded = ref(false);
  /** Bumped after each finished scan, so lists of local songs reload. */
  const generation = ref(0);
  let poll: ReturnType<typeof setTimeout> | undefined;

  async function refresh() {
    try {
      const prev = status.value;
      const next = await localStatus();
      status.value = next;
      if ((prev.scanning && !next.scanning) || (!!next.scannedAt && next.scannedAt !== prev.scannedAt)) generation.value++;
    } finally {
      loaded.value = true;
      clearTimeout(poll);
      // The "local" event says when a scan ends; polling covers a missed event (and a failed read).
      if (status.value.scanning) poll = setTimeout(() => void refresh().catch(() => {}), 1500);
    }
  }

  /** A finished scan (the "local" event on the agent channel). */
  function scanned(st: LocalStatus) {
    status.value = { ...st, folders: status.value.folders };
    generation.value++;
    void refresh().catch(() => {});
  }

  /** Saves the folder list. Returns the readable error, or "" when saved. */
  async function setFolders(folders: string[]): Promise<string> {
    try {
      await putConfig({ localFolders: folders });
    } catch (e) {
      return pluginFailure(e);
    }
    // The local source may have appeared or gone, and been put first: reload the platforms.
    await Promise.all([useSettingsStore().init(), refresh()]).catch(() => {});
    return "";
  }

  async function addFolder(path: string) {
    const p = path.trim();
    if (!p) return "";
    if (status.value.folders.includes(p)) return "这个文件夹已经在本地音乐里了";
    return setFolders([...status.value.folders, p]);
  }

  function removeFolder(path: string) {
    return setFolders(status.value.folders.filter((f) => f !== path));
  }

  async function rescan(): Promise<string> {
    try {
      status.value = await localScan();
    } catch (e) {
      return pluginFailure(e);
    }
    void refresh().catch(() => {});
    return "";
  }

  return { status, loaded, generation, refresh, scanned, addFolder, removeFolder, rescan };
});
