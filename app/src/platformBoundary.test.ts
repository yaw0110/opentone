import { describe, expect, it } from "vitest";

/** Every non-test source file, as text. `import.meta.glob` keeps this free of node typings. */
const sources = import.meta.glob(["/src/**/*.{ts,vue,js,mjs,tsx}", "!/src/**/*.{test,spec}.ts"], {
  query: "?raw",
  import: "default",
  eager: true,
}) as Record<string, string>;

describe("Tauri boundary", () => {
  it("only platform.ts imports @tauri-apps/*, statically or dynamically", () => {
    const offenders = Object.entries(sources)
      .filter(([path]) => path !== "/src/platform.ts")
      .filter(([, text]) => /@tauri-apps\//.test(text))
      .map(([path]) => path);
    expect(offenders).toEqual([]);
  });

  it("the walk itself finds the sources (platform.ts is among them)", () => {
    expect(Object.keys(sources)).toContain("/src/platform.ts");
    expect(Object.keys(sources).length).toBeGreaterThan(50);
    expect(Object.keys(sources).some((p) => /\.test\.ts$/.test(p))).toBe(false);
  });
});
