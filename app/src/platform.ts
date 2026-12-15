/** Thin shell adapters so Vue never imports Tauri plugins directly. */

export async function openExternal(url: string): Promise<void> {
  if (!url) return;
  try {
    const { openUrl } = await import("@tauri-apps/plugin-opener");
    await openUrl(url);
  } catch {
    window.open(url, "_blank", "noopener,noreferrer");
  }
}

export async function revealInFolder(path: string): Promise<void> {
  if (!path) return;
  try {
    const { revealItemInDir } = await import("@tauri-apps/plugin-opener");
    await revealItemInDir(path);
  } catch {
    /* web / mobile: no folder reveal */
  }
}

/** The desktop app has a system folder picker; the phone and a plain browser do not (type a path there). */
export function hasFolderPicker(): boolean {
  return !!(globalThis as { __TAURI_INTERNALS__?: unknown }).__TAURI_INTERNALS__ && !isAndroid();
}

export async function pickDirectory(): Promise<string | null> {
  try {
    const { open } = await import("@tauri-apps/plugin-dialog");
    const dir = await open({ directory: true, multiple: false });
    return typeof dir === "string" && dir ? dir : null;
  } catch {
    return null;
  }
}

/**
 * Where to save a file. A path from the system save dialog (desktop app), `null` when the user cancelled,
 * `undefined` when there is no such dialog (plain browser, phone): the caller then downloads it instead.
 */
export async function pickSavePath(defaultName: string, extension: string): Promise<string | null | undefined> {
  if (!(globalThis as { __TAURI_INTERNALS__?: unknown }).__TAURI_INTERNALS__) return undefined;
  try {
    const { save } = await import("@tauri-apps/plugin-dialog");
    const path = await save({ defaultPath: defaultName, filters: [{ name: extension.toUpperCase(), extensions: [extension] }] });
    return typeof path === "string" && path ? path : null;
  } catch {
    return undefined;
  }
}

/** Browser download of a text file (no Tauri dialog available). */
export function downloadTextFile(name: string, text: string, type = "application/json") {
  const url = URL.createObjectURL(new Blob([text], { type }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10_000);
}

export async function pickFiles(extensions: string[]): Promise<string[]> {
  try {
    const { open } = await import("@tauri-apps/plugin-dialog");
    const files = await open({
      multiple: true,
      filters: extensions.length ? [{ name: "Audio", extensions }] : undefined,
    });
    if (Array.isArray(files)) return files.filter(Boolean);
    return files ? [files] : [];
  } catch {
    return [];
  }
}

export async function setFullscreen(on: boolean): Promise<void> {
  try {
    const { getCurrentWindow } = await import("@tauri-apps/api/window");
    await getCurrentWindow().setFullscreen(on);
  } catch {
    /* web / mobile */
  }
}

export async function notifyIfBackground(title: string, body: string): Promise<void> {
  try {
    const { getCurrentWindow } = await import("@tauri-apps/api/window");
    if (await getCurrentWindow().isFocused()) return;
  } catch {
    /* assume background-capable */
  }
  try {
    const notification = await import("@tauri-apps/plugin-notification");
    let ok = await notification.isPermissionGranted();
    if (!ok) {
      const p = await notification.requestPermission();
      ok = p === "granted";
    }
    if (!ok) return;
    notification.sendNotification({ title, body });
  } catch {
    /* denied / unavailable */
  }
}

export interface MediaSessionState {
  title: string;
  artist: string;
  album?: string;
  artworkUrl?: string;
  playing: boolean;
  positionMs: number;
  durationMs: number;
}

export interface MediaAction {
  action: "play" | "pause" | "next" | "previous" | "seek";
  positionMs?: number;
}

const MEDIA_PLUGIN = "ot-media";

function isAndroid(): boolean {
  const ua = globalThis.navigator?.userAgent ?? "";
  return /Android/i.test(ua);
}

/** Foreground-service metadata. No-op off Android; a plugin failure must not stop playback. */
export async function mediaSessionUpdate(state: MediaSessionState): Promise<void> {
  if (!isAndroid()) return;
  try {
    const { invoke } = await import("@tauri-apps/api/core");
    await invoke(`plugin:${MEDIA_PLUGIN}|update`, {
      title: state.title,
      artist: state.artist,
      album: state.album ?? null,
      artworkUrl: state.artworkUrl ?? null,
      playing: state.playing,
      positionMs: state.positionMs,
      durationMs: state.durationMs,
    });
  } catch {
    /* plugin missing or permission denied */
  }
}

export async function mediaSessionStop(): Promise<void> {
  if (!isAndroid()) return;
  try {
    const { invoke } = await import("@tauri-apps/api/core");
    await invoke(`plugin:${MEDIA_PLUGIN}|stop`);
  } catch {
    /* plugin missing */
  }
}

/** Notification, lock screen, and headset buttons. Returns an unregister function. */
export async function onMediaAction(cb: (action: MediaAction) => void): Promise<() => void> {
  if (!isAndroid()) return () => {};
  try {
    const { addPluginListener } = await import("@tauri-apps/api/core");
    const listener = await addPluginListener<MediaAction>(MEDIA_PLUGIN, "action", cb);
    return () => {
      void listener.unregister();
    };
  } catch {
    return () => {};
  }
}

/** Desktop folder picker, Finder reveal, and ffmpeg transcode/export.
 * userAgent, not @tauri-apps/plugin-os: the check is synchronous, the media
 * session already uses the same test, and vitest can set navigator without Tauri. */
export function desktopDownloadTools(): boolean {
  return !isAndroid();
}

/**
 * macOS desktop app: the title bar is an overlay (`tauri.macos.conf.json`), so the page leaves room for the
 * window buttons (`html.mac-titlebar`, see base.css) and marks drag areas with `data-tauri-drag-region`.
 * Fullscreen hides the buttons, so the room goes away too (`html.fullscreen`).
 */
export async function setupMacTitlebar(): Promise<void> {
  const g = globalThis as { __TAURI_INTERNALS__?: unknown; navigator?: Navigator };
  if (!g.__TAURI_INTERNALS__ || !/Macintosh|Mac OS X/i.test(g.navigator?.userAgent ?? "")) return;
  const root = document.documentElement;
  root.classList.add("mac-titlebar");
  try {
    const { getCurrentWindow } = await import("@tauri-apps/api/window");
    const win = getCurrentWindow();
    const sync = async () => {
      root.classList.toggle("fullscreen", await win.isFullscreen());
    };
    await sync();
    await win.onResized(() => void sync());
  } catch {
    /* keep the room for the buttons */
  }
}

/** What the Tauri shell knows about the local sidecar process. */
export interface SidecarInfo {
  url: string;
  token: string;
  alive: boolean;
}

/** Address, token and liveness of the sidecar. Rejects outside the Tauri shell (the caller falls back for dev). */
export async function sidecarInfo(): Promise<SidecarInfo> {
  const { invoke } = await import("@tauri-apps/api/core");
  return invoke<SidecarInfo>("sidecar_info");
}

export interface SidecarEventHandlers {
  /** `sidecar://restarted` or `sidecar://error`: a payload with a `url` is a live sidecar, anything else means it is gone. */
  changed: (info?: SidecarInfo) => void;
  /** `sidecar://exited`. */
  exited: () => void;
}

/** Listen to the shell's sidecar lifecycle events. Returns an unlisten function; resolves to a no-op outside Tauri. */
export async function onSidecarEvents(handlers: SidecarEventHandlers): Promise<() => void> {
  const unsubs: (() => void)[] = [];
  const stop = () => {
    for (const u of unsubs.splice(0)) u();
  };
  try {
    const { listen } = await import("@tauri-apps/api/event");
    for (const ev of ["sidecar://restarted", "sidecar://error"] as const) {
      unsubs.push(await listen<SidecarInfo>(ev, (e) => handlers.changed(e.payload)));
    }
    unsubs.push(await listen<string>("sidecar://exited", () => handlers.exited()));
  } catch {
    stop();
  }
  return stop;
}

/** Android: ask the media scanner to index a freshly downloaded file. Silent when unavailable. */
export async function scanMediaFile(path: string): Promise<void> {
  if (!path) return;
  try {
    const { invoke } = await import("@tauri-apps/api/core");
    await invoke("scan_media_file", { path });
  } catch {
    /* command missing or not in Tauri */
  }
}

/** Android 7–9: request the storage permission. `undefined` when the command is missing. */
export async function requestLegacyStorage(): Promise<string | undefined> {
  try {
    const { invoke } = await import("@tauri-apps/api/core");
    return await invoke<string>("request_legacy_storage");
  } catch {
    return undefined;
  }
}

/**
 * Android window, after Fastctx's `WorldWindow`: MainActivity.kt adds an `OpenToneWindow` object to
 * the page. The page tells it whether the theme is light (the status and navigation bars' icons
 * go dark on light) and the page colour, which the window and WebView paint before and around the
 * page. Off Android, or with an older shell, nothing happens.
 */
interface OpenToneWindow {
  paint(light: boolean, background: string): void;
  armBack?(): void;
  systemDark?(): boolean;
}

export function paintSystemBars(): void {
  const w = (globalThis as { OpenToneWindow?: OpenToneWindow }).OpenToneWindow;
  if (!w || typeof document === "undefined" || typeof getComputedStyle !== "function") return;
  const cs = getComputedStyle(document.documentElement);
  const light = !/dark/.test(cs.getPropertyValue("color-scheme"));
  const background = cs.getPropertyValue("--bg").trim();
  try {
    w.paint(light, background);
  } catch {
    /* an older shell */
  }
}

/**
 * The system back (Android): MainActivity.kt asks `__otBack()` first. It returns true when the page
 * closed something (a sheet, the drawer, the full-screen player) and false to let the WebView go
 * back a page, or the app step aside on the first page.
 */
export function onSystemBack(handler: () => boolean): void {
  (globalThis as { __otBack?: () => boolean }).__otBack = handler;
  try {
    (globalThis as { OpenToneWindow?: OpenToneWindow }).OpenToneWindow?.armBack?.();
  } catch {
    /* an older shell */
  }
}

/** Android: whether the system is in night mode, as the shell sees it; null elsewhere or on an older shell. */
export function shellSystemDark(): boolean | null {
  const w = (globalThis as { OpenToneWindow?: OpenToneWindow }).OpenToneWindow;
  try {
    return typeof w?.systemDark === "function" ? !!w.systemDark() : null;
  } catch {
    return null;
  }
}

/** Android: MainActivity.kt calls `__otSystemDark(dark)` whenever the system's night mode changes. */
export function onSystemDarkChange(cb: (dark: boolean) => void): void {
  (globalThis as { __otSystemDark?: (dark: boolean) => void }).__otSystemDark = cb;
}
