import { defineStore } from "pinia";
import { ref } from "vue";
import {
  inspectPlugin,
  installPlugin,
  listPlugins,
  pluginFailure,
  reloadPlugin,
  setPluginEnabled,
  uninstallPlugin,
  type BuiltinPlugin,
  type PluginInfo,
  type PluginPreview,
} from "../api";
import { askPluginInstall } from "../ui/pluginInstall";
import { useSettingsStore } from "./settings";

/** Installed 音源插件 (GET /api/plugins). Platforms and their switches live in the settings store. */
export const usePluginsStore = defineStore("plugins", () => {
  const list = ref<PluginInfo[]>([]);
  /** What this build carries (R10): the settings menu and the guide offer these by id + version. */
  const builtin = ref<BuiltinPlugin[]>([]);
  const loaded = ref(false);
  const busy = ref(false);

  async function load() {
    try {
      const r = await listPlugins();
      list.value = r.plugins;
      builtin.value = r.builtin ?? [];
    } finally {
      loaded.value = true;
    }
  }

  /** After anything that changes which platforms exist: the list, /api/platforms and the switches. */
  async function refresh() {
    await Promise.all([load(), useSettingsStore().init()]);
  }

  /**
   * Inspect, confirm in the install dialog, install. Returns the readable error, "" when installed,
   * or null when the user cancelled.
   */
  async function installFrom(input: { text: string; origin: "file" | "text" } | { url: string }): Promise<string | null> {
    busy.value = true;
    let pv: PluginPreview;
    try {
      pv = await inspectPlugin(input);
    } catch (err) {
      busy.value = false;
      return pluginFailure(err);
    }
    busy.value = false;
    if (!(await askPluginInstall(pv))) return null;
    try {
      await installPlugin(pv.stageId);
    } catch (err) {
      return pluginFailure(err);
    }
    await refresh();
    return "";
  }

  async function setEnabled(id: string, enabled: boolean): Promise<string> {
    try {
      await setPluginEnabled(id, enabled);
    } catch (err) {
      return pluginFailure(err);
    }
    await refresh();
    return "";
  }

  async function uninstall(id: string): Promise<string> {
    try {
      await uninstallPlugin(id);
    } catch (err) {
      return pluginFailure(err);
    }
    await refresh();
    return "";
  }

  async function reload(id: string): Promise<string> {
    try {
      await reloadPlugin(id);
    } catch (err) {
      return pluginFailure(err);
    }
    await refresh();
    return "";
  }

  return { list, builtin, loaded, busy, load, refresh, installFrom, setEnabled, uninstall, reload };
});
