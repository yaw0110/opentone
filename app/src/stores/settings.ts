import { defineStore } from "pinia";
import { computed, ref, watch } from "vue";
import { getConfig, platforms, putConfig, type HubConfig } from "../api";
import { desktopDownloadTools, onSystemDarkChange, paintSystemBars, shellSystemDark } from "../platform";
import { platformInfos, setPlatformInfos } from "../platforms";

/**
 * The settings page previews every theme, not just the active one, so the swatch
 * cannot read CSS variables at run time. Each is [--bg, --raised, --accent] of
 * that theme in styles/tokens.css; settings.test.ts keeps them equal.
 * Fastctx's two looks are the only themes, on the desktop and on Android alike (2026-12-14).
 */
export const THEMES = [
  { id: "warm-white", label: "暖白", swatch: ["#f1efe9", "#ffffff", "#bf5d3a"] },
  { id: "ink-black", label: "墨黑", swatch: ["#141516", "#212121", "#c2c4c7"] },
] as const;
export type ThemeId = (typeof THEMES)[number]["id"];
/** warm-white or ink-black after the system's light or dark; the default. */
export const AUTO_THEME = { id: "auto", label: "跟随系统", swatch: ["#f8f8f6", "#0a0b0b", "#bf5d3a"] } as const;
export type ThemeChoice = ThemeId | typeof AUTO_THEME.id;

const THEME_KEY = "mh:theme";

/** What the theme picker lists, in order. */
export function themeChoices(): { id: ThemeChoice; label: string; swatch: readonly string[] }[] {
  return [AUTO_THEME, ...THEMES];
}

/** A stored choice if it is one of today's; anything else (older themes included) follows the system. */
export function validChoice(stored: string | null): ThemeChoice {
  if (stored === AUTO_THEME.id || THEMES.some((t) => t.id === stored)) return stored as ThemeChoice;
  return "auto";
}

/** The theme actually painted for a choice. */
export function resolveTheme(choice: ThemeChoice, systemDark: boolean): ThemeId {
  if (choice === "auto") return systemDark ? "ink-black" : "warm-white";
  return choice;
}

function readStored(): string | null {
  try {
    return localStorage.getItem(THEME_KEY);
  } catch {
    return null;
  }
}

export const useSettingsStore = defineStore("settings", () => {
  const android = !desktopDownloadTools();
  const dark = typeof matchMedia === "function" ? matchMedia("(prefers-color-scheme: dark)") : null;
  const systemDark = ref(shellSystemDark() ?? !!dark?.matches);
  dark?.addEventListener?.("change", (e) => (systemDark.value = shellSystemDark() ?? e.matches));
  // The WebView does not always pass a night-mode change on to the media query (dark back to
  // light was missed on Android 16), so the Android shell also says it directly.
  onSystemDarkChange((d) => (systemDark.value = d));
  /** The picker's value. */
  const theme = ref<ThemeChoice>(validChoice(readStored()));
  const appliedTheme = computed(() => resolveTheme(theme.value, systemDark.value));
  watch(
    appliedTheme,
    (t) => {
      document.documentElement.dataset.theme = t;
      paintSystemBars();
    },
    { immediate: true },
  );
  watch(theme, (t) => {
    try {
      localStorage.setItem(THEME_KEY, t);
    } catch {
      /* private mode: the choice lasts this session */
    }
  });
  const loaded = ref(false);
  const selectedPlatforms = ref<string[]>([]);
  /** All platforms, highest priority first. Drives search ranking and platform list order. */
  const platformOrder = ref<string[]>([]);
  const config = ref<HubConfig>({
    downloadDir: "",
    downloadFormat: "mp3",
    mp3Bitrate: 320,
    writeLrc: true,
    embedLyrics: true,
    autoConfirm: false,
    autoConfirmHours: 24,
  });
  const saving = ref(false);

  function applyPlatformPrefs(enabled: string[], order: string[]) {
    const ids = platformInfos.map((p) => p.id);
    const sel = enabled.filter((id) => ids.includes(id));
    selectedPlatforms.value = sel.length
      ? sel
      : platformInfos.filter((p) => p.defaultEnabled).map((p) => p.id);
    const known = order.filter((id) => ids.includes(id));
    platformOrder.value = [...known, ...ids.filter((id) => !known.includes(id))];
  }

  /** Only the platform fields are sent, so unsaved download-form edits are not written. */
  async function savePlatformPrefs() {
    await putConfig({ platforms: selectedPlatforms.value, platformOrder: platformOrder.value });
  }

  /** Drag-reordering calls movePlatform on every pointer move. */
  let saveTimer: ReturnType<typeof setTimeout> | undefined;
  function schedulePlatformSave() {
    clearTimeout(saveTimer);
    saveTimer = setTimeout(() => void savePlatformPrefs().catch(() => {}), 300);
  }

  async function init() {
    try {
      const [infos, c] = await Promise.all([platforms(), getConfig()]);
      setPlatformInfos(infos);
      applyPlatformPrefs(c.platforms ?? [], c.platformOrder ?? []);
    } finally {
      loaded.value = true;
    }
  }

  function togglePlatform(id: string) {
    const set = new Set(selectedPlatforms.value);
    if (set.has(id)) {
      if (set.size > 1) set.delete(id);
    } else set.add(id);
    selectedPlatforms.value = [...set];
    schedulePlatformSave();
  }

  function movePlatform(id: string, to: number) {
    const list = platformOrder.value.filter((x) => x !== id);
    list.splice(Math.max(0, Math.min(to, list.length)), 0, id);
    platformOrder.value = list;
    schedulePlatformSave();
  }

  /** Enabled platforms in priority order. */
  function enabledByPriority() {
    return platformOrder.value.filter((id) => selectedPlatforms.value.includes(id));
  }

  function platformsCsv() {
    return enabledByPriority().join(",");
  }

  function clampHours(n: unknown) {
    const v = typeof n === "number" ? n : Number(n);
    if (!Number.isFinite(v)) return 24;
    return Math.min(720, Math.max(1, Math.round(v)));
  }

  async function fetchConfig() {
    const c = await getConfig();
    config.value = {
      downloadDir: c.downloadDir || "",
      downloadFormat: c.downloadFormat === "original" ? "original" : "mp3",
      mp3Bitrate: c.mp3Bitrate || 320,
      writeLrc: c.writeLrc !== false,
      embedLyrics: c.embedLyrics !== false,
      autoConfirm: c.autoConfirm === true,
      autoConfirmHours: clampHours(c.autoConfirmHours ?? 24),
    };
  }

  async function saveConfig() {
    saving.value = true;
    try {
      config.value.autoConfirm = config.value.autoConfirm === true;
      config.value.autoConfirmHours = clampHours(config.value.autoConfirmHours);
      config.value = await putConfig({
        ...config.value,
        platforms: selectedPlatforms.value,
        platformOrder: platformOrder.value,
      });
    } finally {
      saving.value = false;
    }
  }

  return {
    theme,
    appliedTheme,
    android,
    loaded,
    init,
    selectedPlatforms,
    platformOrder,
    config,
    saving,
    togglePlatform,
    movePlatform,
    enabledByPriority,
    platformsCsv,
    fetchConfig,
    saveConfig,
  };
});