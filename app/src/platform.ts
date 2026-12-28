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
 * page. Off Android nothing happens.
 */
interface OpenToneWindow {
  paint(light: boolean, background: string): void;
  armBack(): void;
  systemDark(): boolean;
  clipboardStamp?(): string;
}

export function paintSystemBars(): void {
  const w = (globalThis as { OpenToneWindow?: OpenToneWindow }).OpenToneWindow;
  if (!w || typeof document === "undefined" || typeof getComputedStyle !== "function") return;
  const cs = getComputedStyle(document.documentElement);
  const light = !/dark/.test(cs.getPropertyValue("color-scheme"));
  const background = cs.getPropertyValue("--bg").trim();
  w.paint(light, background);
}

/**
 * The system back (Android): MainActivity.kt asks `__otBack()` first. It returns true when the page
 * closed something (a sheet, the drawer, the full-screen player) and false to let the WebView go
 * back a page, or the app step aside on the first page.
 */
export function onSystemBack(handler: () => boolean): void {
  (globalThis as { __otBack?: () => boolean }).__otBack = handler;
  (globalThis as { OpenToneWindow?: OpenToneWindow }).OpenToneWindow?.armBack();
}

/** Android: whether the system is in night mode, as the shell sees it; null elsewhere. */
export function shellSystemDark(): boolean | null {
  const w = (globalThis as { OpenToneWindow?: OpenToneWindow }).OpenToneWindow;
  return w ? !!w.systemDark() : null;
}

/** Android: MainActivity.kt calls `__otSystemDark(dark)` whenever the system's night mode changes. */
export function onSystemDarkChange(cb: (dark: boolean) => void): void {
  (globalThis as { __otSystemDark?: (dark: boolean) => void }).__otSystemDark = cb;
}

const inShell = () => !!(globalThis as { __TAURI_INTERNALS__?: unknown }).__TAURI_INTERNALS__;

/**
 * opentone:// links the system hands to the app: the one that started it, and every one that arrives
 * while it runs. `__otOpenUrl(link)` on the page is the same door (the browser tests use it; there is
 * no system to hand a link over there).
 */
export function onOpenUrl(cb: (url: string) => void): void {
  (globalThis as { __otOpenUrl?: (url: string) => void }).__otOpenUrl = (url) => cb(String(url ?? ""));
  if (!inShell()) return;
  void (async () => {
    try {
      const { getCurrent, onOpenUrl: listen } = await import("@tauri-apps/plugin-deep-link");
      await listen((urls) => urls.forEach((u) => cb(u)));
      for (const u of (await getCurrent()) ?? []) cb(u);
    } catch {
      /* no deep-link plugin in this shell */
    }
  })();
}

/**
 * The window came to the front (or was just opened): once per return, however many events say so.
 */
export function onForeground(cb: () => void): void {
  let last = 0;
  const fire = () => {
    const now = Date.now();
    if (now - last < 1000) return;
    last = now;
    cb();
  };
  if (typeof document !== "undefined") {
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "visible") fire();
    });
  }
  if (typeof window !== "undefined" && typeof window.addEventListener === "function") window.addEventListener("focus", fire);
  if (inShell() && !isAndroid()) {
    void (async () => {
      try {
        const { getCurrentWindow } = await import("@tauri-apps/api/window");
        await getCurrentWindow().onFocusChanged(({ payload }) => {
          if (payload) fire();
        });
      } catch {
        /* the page's own focus event is what there is */
      }
    })();
  }
  fire();
}

/** localStorage: the stamp of the Android clip that was last read. */
const CLIP_STAMP_KEY = "ot.clipboardStamp";

/**
 * The text on the clipboard, "" when there is none or it may not be read. In the app it goes through
 * the shell (WebKit's own clipboard reading puts a 「粘贴」 bubble under the pointer). On Android,
 * reading shows the system's 「已从剪贴板粘贴」, so MainActivity.kt is first asked when the text was
 * put there, without reading it, and a text is read once: the same clip on a later return is "".
 * A plain browser is only read where the permission was already given: asking for it on every return
 * would be the page nagging.
 */
export async function readClipboardText(): Promise<string> {
  try {
    if (inShell()) {
      const bridge = (globalThis as { OpenToneWindow?: OpenToneWindow }).OpenToneWindow;
      let stamp = "";
      if (bridge?.clipboardStamp) {
        stamp = bridge.clipboardStamp();
        if (!stamp) return "";
        try {
          if (localStorage.getItem(CLIP_STAMP_KEY) === stamp) return "";
        } catch {
          /* no storage: read it */
        }
      }
      const { readText } = await import("@tauri-apps/plugin-clipboard-manager");
      const text = (await readText()) ?? "";
      if (stamp && text) {
        try {
          localStorage.setItem(CLIP_STAMP_KEY, stamp);
        } catch {
          /* no storage */
        }
      }
      return text;
    }
    const state = await navigator.permissions.query({ name: "clipboard-read" as PermissionName });
    if (state.state !== "granted") return "";
    return await navigator.clipboard.readText();
  } catch {
    return "";
  }
}
