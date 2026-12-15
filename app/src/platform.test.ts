import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const windowOpen = vi.fn();
vi.stubGlobal("window", { open: windowOpen });

const openUrl = vi.fn();
const revealItemInDir = vi.fn();
const dialogOpen = vi.fn();
const setFullscreenMock = vi.fn();
const isFocused = vi.fn();
const isPermissionGranted = vi.fn();
const requestPermission = vi.fn();
const sendNotification = vi.fn();
const { coreInvoke, coreListen, coreUnreg } = vi.hoisted(() => {
  const coreUnreg = vi.fn(async () => {});
  return {
    coreInvoke: vi.fn(async (_cmd?: string, _args?: unknown) => {}),
    coreUnreg,
    coreListen: vi.fn(async (_plugin?: string, _event?: string, _cb?: (payload: unknown) => void) => ({
      unregister: coreUnreg,
    })),
  };
});

vi.mock("@tauri-apps/api/core", () => ({
  invoke: (cmd: string, args?: unknown) => (args === undefined ? coreInvoke(cmd) : coreInvoke(cmd, args)),
  addPluginListener: (plugin: string, event: string, cb: (payload: unknown) => void) =>
    coreListen(plugin, event, cb),
}));

vi.mock("@tauri-apps/plugin-opener", () => ({
  openUrl: (...args: unknown[]) => openUrl(...args),
  revealItemInDir: (...args: unknown[]) => revealItemInDir(...args),
}));

vi.mock("@tauri-apps/plugin-dialog", () => ({
  open: (...args: unknown[]) => dialogOpen(...args),
}));

vi.mock("@tauri-apps/api/window", () => ({
  getCurrentWindow: () => ({
    setFullscreen: setFullscreenMock,
    isFocused,
  }),
}));

vi.mock("@tauri-apps/plugin-notification", () => ({
  isPermissionGranted: () => isPermissionGranted(),
  requestPermission: () => requestPermission(),
  sendNotification: (...args: unknown[]) => sendNotification(...args),
}));

const {
  openExternal,
  revealInFolder,
  pickDirectory,
  pickFiles,
  setFullscreen,
  notifyIfBackground,
  mediaSessionUpdate,
  mediaSessionStop,
  onMediaAction,
} = await import("./platform");

function mockBroken(module: string) {
  vi.doMock(module, () => {
    throw new Error("no tauri");
  });
}

async function reloadPlatform(mocks: () => void) {
  vi.resetModules();
  mocks();
  windowOpen.mockClear();
  return import("./platform");
}

describe("platform (tauri success)", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    windowOpen.mockClear();
    isFocused.mockResolvedValue(false);
    isPermissionGranted.mockResolvedValue(true);
    requestPermission.mockResolvedValue("granted");
  });

  it.each([
    ["openExternal uses opener", () => openExternal("https://music.test/track"), () => expect(openUrl).toHaveBeenCalledWith("https://music.test/track")],
    ["openExternal ignores empty", () => openExternal(""), () => expect(openUrl).not.toHaveBeenCalled()],
    ["revealInFolder", () => revealInFolder("/tmp/song.flac"), () => expect(revealItemInDir).toHaveBeenCalledWith("/tmp/song.flac")],
    ["setFullscreen", () => setFullscreen(true), () => expect(setFullscreenMock).toHaveBeenCalledWith(true)],
    [
      "notify when unfocused",
      () => notifyIfBackground("Done", "saved"),
      () => expect(sendNotification).toHaveBeenCalledWith({ title: "Done", body: "saved" }),
    ],
  ] as const)("%s", async (_name, run, assert) => {
    await run();
    assert();
  });

  it("pickDirectory", async () => {
    dialogOpen.mockResolvedValueOnce("/music");
    await expect(pickDirectory()).resolves.toBe("/music");
    expect(dialogOpen).toHaveBeenCalledWith({ directory: true, multiple: false });

    dialogOpen.mockResolvedValueOnce(null);
    await expect(pickDirectory()).resolves.toBeNull();
  });

  it("pickFiles", async () => {
    dialogOpen.mockResolvedValueOnce(["a.mp3", "b.flac"]);
    await expect(pickFiles(["mp3", "flac"])).resolves.toEqual(["a.mp3", "b.flac"]);
    expect(dialogOpen).toHaveBeenCalledWith({
      multiple: true,
      filters: [{ name: "Audio", extensions: ["mp3", "flac"] }],
    });

    dialogOpen.mockResolvedValueOnce("/one.wav");
    await expect(pickFiles([])).resolves.toEqual(["/one.wav"]);
    expect(dialogOpen).toHaveBeenLastCalledWith({ multiple: true, filters: undefined });
  });

  it("notifyIfBackground permission flow", async () => {
    isFocused.mockResolvedValueOnce(true);
    await notifyIfBackground("t", "b");
    expect(sendNotification).not.toHaveBeenCalled();

    isPermissionGranted.mockResolvedValueOnce(false);
    requestPermission.mockResolvedValueOnce("granted");
    await notifyIfBackground("t", "b");
    expect(requestPermission).toHaveBeenCalled();
    expect(sendNotification).toHaveBeenCalled();
  });
});

describe("platform (fallback when dynamic import fails)", () => {
  afterEach(() => {
    vi.doUnmock("@tauri-apps/plugin-opener");
    vi.doUnmock("@tauri-apps/plugin-dialog");
    vi.doUnmock("@tauri-apps/api/window");
    vi.doUnmock("@tauri-apps/plugin-notification");
    vi.resetModules();
  });

  it.each([
    [
      "openExternal",
      () => mockBroken("@tauri-apps/plugin-opener"),
      async (m: typeof import("./platform")) => {
        await m.openExternal("https://fallback.test");
        expect(windowOpen).toHaveBeenCalledWith(
          "https://fallback.test",
          "_blank",
          "noopener,noreferrer",
        );
      },
    ],
    [
      "revealInFolder",
      () => mockBroken("@tauri-apps/plugin-opener"),
      async (m: typeof import("./platform")) => {
        await expect(m.revealInFolder("/tmp/x")).resolves.toBeUndefined();
      },
    ],
    [
      "pickDirectory",
      () => mockBroken("@tauri-apps/plugin-dialog"),
      async (m: typeof import("./platform")) => {
        await expect(m.pickDirectory()).resolves.toBeNull();
      },
    ],
    [
      "pickFiles",
      () => mockBroken("@tauri-apps/plugin-dialog"),
      async (m: typeof import("./platform")) => {
        await expect(m.pickFiles(["mp3"])).resolves.toEqual([]);
      },
    ],
    [
      "setFullscreen",
      () => mockBroken("@tauri-apps/api/window"),
      async (m: typeof import("./platform")) => {
        await expect(m.setFullscreen(true)).resolves.toBeUndefined();
      },
    ],
    [
      "notifyIfBackground",
      () => {
        mockBroken("@tauri-apps/api/window");
        mockBroken("@tauri-apps/plugin-notification");
      },
      async (m: typeof import("./platform")) => {
        await expect(m.notifyIfBackground("t", "b")).resolves.toBeUndefined();
      },
    ],
  ] as const)("%s", async (_name, mocks, run) => {
    const mod = await reloadPlatform(mocks);
    await run(mod);
  });
});

describe("platform (plugin present but call fails)", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    windowOpen.mockClear();
  });

  it("openExternal falls back when openUrl throws", async () => {
    openUrl.mockRejectedValueOnce(new Error("denied"));
    await openExternal("https://err.test");
    expect(windowOpen).toHaveBeenCalledWith("https://err.test", "_blank", "noopener,noreferrer");
  });
});

const session = {
  title: "Yellow",
  artist: "Coldplay",
  album: "Parachutes",
  artworkUrl: "https://img.example/yellow.jpg",
  playing: true,
  positionMs: 12_000,
  durationMs: 269_000,
};

describe("media session", () => {
  beforeEach(() => {
    coreInvoke.mockClear();
    coreListen.mockClear();
    coreUnreg.mockClear();
  });

  it("is a no-op off Android", async () => {
    vi.stubGlobal("navigator", { userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X)" });
    await mediaSessionUpdate(session);
    await mediaSessionStop();
    const stop = await onMediaAction(() => {});
    stop();
    expect(coreInvoke).not.toHaveBeenCalled();
    expect(coreListen).not.toHaveBeenCalled();
  });

  it("maps state onto plugin commands and listens for actions", async () => {
    vi.stubGlobal("navigator", { userAgent: "Mozilla/5.0 (Linux; Android 14; Pixel)" });
    await mediaSessionUpdate(session);
    expect(coreInvoke).toHaveBeenCalledWith("plugin:ot-media|update", {
      title: "Yellow",
      artist: "Coldplay",
      album: "Parachutes",
      artworkUrl: "https://img.example/yellow.jpg",
      playing: true,
      positionMs: 12_000,
      durationMs: 269_000,
    });

    await mediaSessionUpdate({ title: "X", artist: "Y", playing: false, positionMs: 0, durationMs: 0 });
    expect(coreInvoke).toHaveBeenLastCalledWith("plugin:ot-media|update", {
      title: "X",
      artist: "Y",
      album: null,
      artworkUrl: null,
      playing: false,
      positionMs: 0,
      durationMs: 0,
    });

    await mediaSessionStop();
    expect(coreInvoke).toHaveBeenCalledWith("plugin:ot-media|stop");

    const cb = vi.fn();
    const stop = await onMediaAction(cb);
    expect(coreListen).toHaveBeenCalledWith("ot-media", "action", cb);
    stop();
    expect(coreUnreg).toHaveBeenCalled();
  });

  it("keeps going when the plugin invoke fails", async () => {
    vi.stubGlobal("navigator", { userAgent: "Android" });
    coreInvoke.mockRejectedValueOnce(new Error("unavailable"));
    await expect(mediaSessionUpdate(session)).resolves.toBeUndefined();
    coreInvoke.mockRejectedValueOnce(new Error("unavailable"));
    await expect(mediaSessionStop()).resolves.toBeUndefined();
  });
});