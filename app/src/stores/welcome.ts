import { defineStore } from "pinia";
import { ref } from "vue";
import { getAgentConfig, getState, listPlugins, localStatus, putState } from "../api";

/**
 * What decides whether the guide shows at all (R7): nothing of the user's own is configured, and it
 * was never seen. `plugins` leaves out the source OpenTone carries itself (origin "builtin": Jamendo,
 * installed by the first start) — having it is not a configuration the user made.
 */
export interface WelcomeWorld {
  welcomeDone: boolean;
  plugins: number;
  localFolders: number;
  services: number;
}

export function welcomeNeeded(w: WelcomeWorld): boolean {
  return !w.welcomeDone && w.plugins === 0 && w.localFolders === 0 && w.services === 0;
}

/** The plugins the user brought in: everything but the bundled source. */
export function ownPlugins(list: { origin?: string }[]): number {
  return list.filter((p) => p.origin !== "builtin").length;
}

const DONE_KEY = "welcome_done";

/**
 * The first-run guide (R7). Its appearance is decided once at startup from what is on this machine;
 * closing it — 跳过 or 进入 — writes kv welcome_done, and the settings page can open it again.
 */
export const useWelcomeStore = defineStore("welcome", () => {
  const open = ref(false);
  const checked = ref(false);
  const done = ref(false);

  async function check() {
    if (checked.value) return;
    checked.value = true;
    try {
      const [flag, plugins, local, cfg] = await Promise.all([getState<boolean>(DONE_KEY), listPlugins(), localStatus(), getAgentConfig()]);
      done.value = flag === true;
      open.value = welcomeNeeded({
        welcomeDone: done.value,
        plugins: ownPlugins(plugins.plugins ?? []),
        localFolders: local.folders?.length ?? 0,
        services: cfg.services?.length ?? 0,
      });
    } catch {
      open.value = false; // no sidecar answer: never cover a working window with a guess
    }
  }

  /** 设置 → 重新打开引导. */
  function reopen() {
    open.value = true;
  }

  function close() {
    open.value = false;
    if (done.value) return;
    done.value = true;
    void putState(DONE_KEY, true).catch(() => {});
  }

  return { open, checked, done, check, reopen, close };
});
