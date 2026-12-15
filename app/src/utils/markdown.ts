/** A small markdown subset: paragraphs, headings, bold, inline code, lists, code blocks, links.
 *  Render the blocks with Vue text nodes. Do not pass model text to v-html. */

export type MdInline =
  | { type: "text"; text: string }
  | { type: "strong"; text: string }
  | { type: "code"; text: string }
  | { type: "link"; text: string; href: string };

export type MdBlock =
  | { type: "p"; inlines: MdInline[] }
  | { type: "h"; level: 1 | 2 | 3; inlines: MdInline[] }
  | { type: "ul"; items: MdInline[][] }
  | { type: "ol"; start: number; items: MdInline[][] }
  | { type: "pre"; text: string };

const TOKEN = /(`[^`]+`)|(\*\*[^*]+\*\*)|(\[[^\]]+\]\([^)]+\))/g;

function inlines(line: string): MdInline[] {
  const out: MdInline[] = [];
  let i = 0;
  for (const m of line.matchAll(TOKEN)) {
    const start = m.index ?? 0;
    if (start > i) out.push({ type: "text", text: line.slice(i, start) });
    const tok = m[0];
    if (tok.startsWith("`")) out.push({ type: "code", text: tok.slice(1, -1) });
    else if (tok.startsWith("**")) out.push({ type: "strong", text: tok.slice(2, -2) });
    else {
      const mm = /^\[([^\]]+)\]\(([^)]+)\)$/.exec(tok);
      const href = mm?.[2]?.trim() ?? "";
      if (mm && /^https?:\/\//i.test(href)) out.push({ type: "link", text: mm[1] ?? "", href });
      else out.push({ type: "text", text: tok });
    }
    i = start + tok.length;
  }
  if (i < line.length) out.push({ type: "text", text: line.slice(i) });
  return out.length ? out : [{ type: "text", text: "" }];
}

/**
 * While text is still streaming, a marker that has opened but not closed yet (`**粗`, `` `co ``,
 * a code fence) is closed for display, so the line does not flash raw asterisks and then jump.
 */
export function closeOpenMarkers(src: string): string {
  let s = src;
  const fences = (s.match(/^```/gm) ?? []).length;
  if (fences % 2 === 1) return `${s}\n\`\`\``;
  const last = s.slice(s.lastIndexOf("\n") + 1);
  const ticks = (last.match(/`/g) ?? []).length;
  if (ticks % 2 === 1) s += "`";
  const stars = (last.replace(/`[^`]*`/g, "").match(/\*\*/g) ?? []).length;
  if (stars % 2 === 1) s = s.endsWith("**") ? s.slice(0, -2) : `${s}**`;
  return s;
}

export function renderMarkdown(src: string, opts: { streaming?: boolean } = {}): MdBlock[] {
  const text = opts.streaming ? closeOpenMarkers(src) : src;
  const lines = text.replace(/\r\n/g, "\n").split("\n");
  const blocks: MdBlock[] = [];
  let para: string[] = [];
  let list: { type: "ul" | "ol"; start: number; items: MdInline[][] } | null = null;
  let code: string[] | null = null;

  function flushPara() {
    if (!para.length) return;
    blocks.push({ type: "p", inlines: inlines(para.join(" ")) });
    para = [];
  }
  function flushList() {
    if (!list) return;
    blocks.push(list.type === "ul" ? { type: "ul", items: list.items } : { type: "ol", start: list.start, items: list.items });
    list = null;
  }

  for (const raw of lines) {
    if (code) {
      if (/^\s*```/.test(raw)) {
        blocks.push({ type: "pre", text: code.join("\n") });
        code = null;
      } else code.push(raw);
      continue;
    }
    const line = raw.trim();
    if (line.startsWith("```")) {
      flushPara();
      flushList();
      code = [];
      continue;
    }
    if (!line) {
      flushPara();
      flushList();
      continue;
    }
    const head = /^(#{1,3})\s+(.*)$/.exec(line);
    if (head) {
      flushPara();
      flushList();
      blocks.push({ type: "h", level: head[1]!.length as 1 | 2 | 3, inlines: inlines(head[2] ?? "") });
      continue;
    }
    const ul = /^[-*•]\s+(.*)$/.exec(line);
    const ol = /^(\d{1,3})[.)、]\s*(.*)$/.exec(line);
    if (ul || ol) {
      flushPara();
      const type = ul ? "ul" : "ol";
      if (list && list.type !== type) flushList();
      list ??= { type, start: ol ? Number(ol[1]) : 1, items: [] };
      list.items.push(inlines((ul ? ul[1] : ol![2]) ?? ""));
      continue;
    }
    flushList();
    para.push(line);
  }
  if (code) blocks.push({ type: "pre", text: code.join("\n") });
  flushPara();
  flushList();
  return blocks;
}
