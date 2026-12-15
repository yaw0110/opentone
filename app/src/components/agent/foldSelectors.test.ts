import { describe, expect, it } from "vitest";

/**
 * D-30: `.open .detail-wrap` in ToolStep matched through the step group's own `.open` class, so an
 * opened step could never fold while its group was open (both WebKit and Chromium). A state class
 * on a component's root must be used with `>` (or on the same element), never as a descendant
 * selector: the component's ancestors can carry the same class.
 */
const sources = import.meta.glob("../../**/*.vue", { query: "?raw", import: "default", eager: true }) as Record<string, string>;

function styles(src: string): string {
  return [...src.matchAll(/<style[^>]*>([\s\S]*?)<\/style>/g)].map((m) => m[1]).join("\n");
}

describe("fold selectors (D-30)", () => {
  it("reads the components", () => {
    expect(Object.keys(sources).some((p) => p.endsWith("/ToolStep.vue"))).toBe(true);
  });
  it("no state class (.open / .expanded) is used as a descendant selector", () => {
    const bad: string[] = [];
    for (const [path, src] of Object.entries(sources)) {
      const css = styles(src).replace(/\/\*[\s\S]*?\*\//g, "");
      for (const m of css.matchAll(/(?:^|[\s,{}])(\.(?:open|expanded)(?:[.:][\w-]+)*)\s+(?![>+~{,\s])[^{]*\{/gm)) bad.push(`${path}: ${m[0].trim()}`);
    }
    expect(bad).toEqual([]);
  });
  it("the rule would have caught the C7 selector", () => {
    const css = ".open .detail-wrap {\n  grid-template-rows: 1fr;\n}\n.open > .row { top: 0 }";
    const hits = [...css.matchAll(/(?:^|[\s,{}])(\.(?:open|expanded)(?:[.:][\w-]+)*)\s+(?![>+~{,\s])[^{]*\{/gm)].map((m) => m[0].trim());
    expect(hits).toEqual([".open .detail-wrap {"]);
  });
});
