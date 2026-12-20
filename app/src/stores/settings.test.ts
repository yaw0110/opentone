import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import type { HubConfig, PlatformInfo } from "../api";

const getConfig = vi.fn<() => Promise<HubConfig>>();
const putConfig = vi.fn(async (c: Partial<HubConfig>) => c as HubConfig);
const listPlatforms = vi.fn<() => Promise<PlatformInfo[]>>(async () => []);

vi.stubGlobal("localStorage", { getItem: () => null, setItem: () => {}, removeItem: () => {} });
vi.stubGlobal("document", { documentElement: { dataset: {} } });
vi.mock("../api", async (orig) => ({
  ...(await orig<typeof import("../api")>()),
  getConfig: () => getConfig(),
  putConfig: (c: Partial<HubConfig>) => putConfig(c),
  platforms: () => listPlatforms(),
}));

const { useSettingsStore, THEMES } = await import("./settings");

describe("substitute auto-confirm settings", () => {
  beforeEach(() => {
    getConfig.mockReset();
    putConfig.mockClear();
    setActivePinia(createPinia());
  });

  it("reads autoConfirm and clamps hours, defaulting when the fields are absent", async () => {
    getConfig.mockResolvedValueOnce({
      downloadDir: "/m",
      autoConfirm: true,
      autoConfirmHours: 48,
    });
    const s = useSettingsStore();
    await s.fetchConfig();
    expect(s.config.autoConfirm).toBe(true);
    expect(s.config.autoConfirmHours).toBe(48);

    getConfig.mockResolvedValueOnce({ downloadDir: "" });
    await s.fetchConfig();
    expect(s.config.autoConfirm).toBe(false);
    expect(s.config.autoConfirmHours).toBe(24);

    getConfig.mockResolvedValueOnce({ downloadDir: "", autoConfirmHours: 0 });
    await s.fetchConfig();
    expect(s.config.autoConfirmHours).toBe(1);

    getConfig.mockResolvedValueOnce({ downloadDir: "", autoConfirmHours: 9000 });
    await s.fetchConfig();
    expect(s.config.autoConfirmHours).toBe(720);
  });

  it("saves the clamped hours with the rest of the config", async () => {
    getConfig.mockResolvedValue({ downloadDir: "/m", autoConfirm: true, autoConfirmHours: 24 });
    const s = useSettingsStore();
    await s.fetchConfig();
    s.config.autoConfirm = false;
    s.config.autoConfirmHours = 900;
    await s.saveConfig();
    expect(putConfig).toHaveBeenCalledWith(
      expect.objectContaining({ autoConfirm: false, autoConfirmHours: 720, downloadDir: "/m" }),
    );
  });
});

describe("theme swatches (F12)", () => {
  // vitest does not process CSS, so `?raw` comes back empty: read the file itself
  // (the module name is built so the app's type check needs no Node types).
  let css = "";
  beforeAll(async () => {
    const fs = (await import(/* @vite-ignore */ "node:" + "fs")) as { readFileSync(p: URL, enc: string): string };
    css = fs.readFileSync(new URL("../styles/tokens.css", import.meta.url), "utf8");
  });
  /** The body of a theme's block: bare :root is the default (warm-white). */
  function block(id: string): string {
    const sel = id === "warm-white" ? /(^|\n):root\s*\{/ : new RegExp(`:root\\[data-theme="${id}"\\]\\s*\\{`);
    const m = sel.exec(css);
    if (!m) throw new Error(`no block for ${id}`);
    const start = m.index + m[0].length;
    return css.slice(start, css.indexOf("}", start));
  }
  function token(id: string, name: string): string {
    const re = new RegExp(`${name}:\\s*([^;]+);`);
    // A theme block that leaves a token out inherits the default one.
    const v = re.exec(block(id)) ?? re.exec(block("warm-white"));
    return (v?.[1] ?? "").trim().toLowerCase();
  }

  it("match --bg, --raised and --accent of each theme in tokens.css", () => {
    for (const t of THEMES) {
      expect([token(t.id, "--bg"), token(t.id, "--raised"), token(t.id, "--accent")], t.id).toEqual(t.swatch.map((c) => c.toLowerCase()));
    }
  });
});

describe("themes (Fastctx's looks everywhere)", () => {
  it("lists 跟随系统, 暖白 and 墨黑", async () => {
    const { themeChoices } = await import("./settings");
    expect(themeChoices().map((t) => t.id)).toEqual(["auto", "warm-white", "ink-black"]);
  });

  it("follows the system by default: light is 暖白, dark is 墨黑", async () => {
    const { validChoice, resolveTheme } = await import("./settings");
    expect(validChoice(null)).toBe("auto");
    expect(validChoice("nope")).toBe("auto");
    expect(resolveTheme("auto", false)).toBe("warm-white");
    expect(resolveTheme("auto", true)).toBe("ink-black");
    expect(resolveTheme("warm-white", true)).toBe("warm-white");
  });

  it("does not carry older themes over: anything not offered today follows the system", async () => {
    const { validChoice } = await import("./settings");
    for (const old of ["feishu", "feishu-dark", "line", "warm-black"]) expect(validChoice(old)).toBe("auto");
    expect(validChoice("ink-black")).toBe("ink-black");
    expect(validChoice("warm-white")).toBe("warm-white");
    expect(validChoice("auto")).toBe("auto");
  });

});

describe("platform list order", () => {
  const caps = { search: true, toplist: true, lyrics: true, url: true, download: true };

  beforeEach(() => {
    getConfig.mockReset();
    listPlatforms.mockReset();
    setActivePinia(createPinia());
  });

  it("keeps the /api/platforms order for ids no saved order names", async () => {
    listPlatforms.mockResolvedValueOnce([
      { id: "local", name: "本地音乐", caps: { ...caps, search: false }, defaultEnabled: true },
      { id: "alpha", name: "甲", caps, defaultEnabled: true, plugin: true, origin: "file" },
      { id: "jamendo-cc", name: "Jamendo", caps, defaultEnabled: true, plugin: true, origin: "builtin" },
    ]);
    getConfig.mockResolvedValueOnce({ downloadDir: "" });
    const s = useSettingsStore();
    await s.init();
    expect(s.platformOrder).toEqual(["local", "alpha", "jamendo-cc"]);
    expect(s.enabledByPriority()).toEqual(["local", "alpha", "jamendo-cc"]);
  });

  it("puts a saved order first, then the rest in /api/platforms order", async () => {
    listPlatforms.mockResolvedValueOnce([
      { id: "local", name: "本地音乐", caps, defaultEnabled: true },
      { id: "alpha", name: "甲", caps, defaultEnabled: true, plugin: true, origin: "file" },
      { id: "jamendo-cc", name: "Jamendo", caps, defaultEnabled: true, plugin: true, origin: "builtin" },
    ]);
    getConfig.mockResolvedValueOnce({ downloadDir: "", platformOrder: ["jamendo-cc"] });
    const s = useSettingsStore();
    await s.init();
    expect(s.platformOrder).toEqual(["jamendo-cc", "local", "alpha"]);
  });
});
