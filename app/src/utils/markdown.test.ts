import { describe, expect, it } from "vitest";
import { renderMarkdown, type MdInline } from "./markdown";

function walk(inlines: MdInline[]) {
  return inlines;
}

describe("markdown", () => {
  it("renders bold, code, lists and http links as text nodes", () => {
    const blocks = renderMarkdown("你好\n\n**粗** 和 `code`\n\n- 一\n- 二\n\n看 [OpenTone](https://example.com/a)");
    expect(blocks.map((b) => b.type)).toEqual(["p", "p", "ul", "p"]);
    const para = blocks[1];
    if (para?.type !== "p") throw new Error("para");
    expect(para.inlines).toContainEqual({ type: "strong", text: "粗" });
    expect(para.inlines).toContainEqual({ type: "code", text: "code" });
    const list = blocks[2];
    if (list?.type !== "ul") throw new Error("list");
    expect(list.items).toHaveLength(2);
    const link = blocks[3];
    if (link?.type !== "p") throw new Error("link");
    expect(link.inlines).toContainEqual({ type: "link", text: "OpenTone", href: "https://example.com/a" });
  });

  it("leaves script tags as text and refuses javascript: links", () => {
    const blocks = renderMarkdown('hi <script>alert(1)</script>\n\n[点我](javascript:alert(1))\n\n[ok](https://example.com)');
    const all = blocks.flatMap((b) => (b.type === "p" || b.type === "h" ? b.inlines : b.type === "pre" ? [] : b.items.flat()));
    const text = all.filter((n) => n.type === "text").map((n) => n.text).join("");
    expect(text).toContain("<script>alert(1)</script>");
    expect(text).toContain("javascript:alert(1)");
    const hrefs = all.filter((n) => n.type === "link").map((n) => (n.type === "link" ? n.href : ""));
    expect(hrefs).toEqual(["https://example.com"]);
    expect(hrefs.some((h) => h.toLowerCase().startsWith("javascript:"))).toBe(false);
    expect(walk(all).some((n) => n.type === "text" && n.text.includes("<script>"))).toBe(true);
  });
});
