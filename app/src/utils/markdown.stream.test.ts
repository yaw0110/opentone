import { describe, expect, it } from "vitest";
import { closeOpenMarkers, renderMarkdown, type MdBlock, type MdInline } from "./markdown";

function inl(b: MdBlock | undefined): MdInline[] {
  if (!b) return [];
  if (b.type === "p" || b.type === "h") return b.inlines;
  if (b.type === "pre") return [{ type: "text", text: b.text }];
  return b.items.flat();
}

describe("markdown while streaming", () => {
  it("closes a bold that has opened but not closed, so the line does not jump", () => {
    expect(closeOpenMarkers("推荐 **晴")).toBe("推荐 **晴**");
    expect(closeOpenMarkers("推荐 **")).toBe("推荐 ");
    expect(closeOpenMarkers("用 `sea")).toBe("用 `sea`");
    expect(inl(renderMarkdown("推荐 **晴", { streaming: true })[0])).toContainEqual({ type: "strong", text: "晴" });
    // finished text is left alone
    expect(inl(renderMarkdown("推荐 **晴")[0])).toEqual([{ type: "text", text: "推荐 **晴" }]);
  });

  it("closes an open code fence", () => {
    const b = renderMarkdown("看：\n```\nline1", { streaming: true });
    expect(b.map((x) => x.type)).toEqual(["p", "pre"]);
  });

  it("renders headings and numbered lists", () => {
    const b = renderMarkdown("## 推荐\n1. 晴天\n2. 七里香\n- 稻香");
    expect(b.map((x) => x.type)).toEqual(["h", "ol", "ul"]);
    const ol = b[1];
    if (ol?.type !== "ol") throw new Error("ol");
    expect(ol.items).toHaveLength(2);
  });

  it("stays text-only: no html, no javascript: links, even mid-stream", () => {
    for (const src of ["# <img src=x onerror=alert(1)>", "1. <script>x</script>", "[a](javascript:alert(1)", "**<b>粗"]) {
      const all = renderMarkdown(src, { streaming: true }).flatMap(inl);
      expect(all.every((n) => n.type !== "link" || /^https?:/i.test(n.href))).toBe(true);
      const text = all.map((n) => n.text).join("");
      if (src.includes("<")) expect(text).toContain("<");
    }
  });
});
