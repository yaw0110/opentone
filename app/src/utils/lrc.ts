export interface LrcLine {
  timeMs: number;
  text: string;
}

const TAG = /\[(\d{1,2}):(\d{2})(?:\.(\d{1,3}))?\]/g;
// Only leading tags are line times; inline tags are word timings / line-end markers (netease, kugou).
const LEADING_TAGS = /^(?:\s*\[\d{1,2}:\d{2}(?:\.\d{1,3})?\])+/;
const OFFSET = /\[offset:\s*([+-]?\d+)\s*\]/i;

export function parseLrc(raw: string): LrcLine[] {
  let offsetMs = 0;
  const lines: LrcLine[] = [];
  for (const line of raw.split(/\r?\n/)) {
    const off = line.match(OFFSET);
    if (off) {
      offsetMs = Number(off[1]);
      continue;
    }
    if (/^\[(ti|ar|al|by|offset|length):/i.test(line)) continue;
    const lead = line.match(LEADING_TAGS)?.[0];
    if (!lead) continue;
    const times: number[] = [];
    for (const m of lead.matchAll(TAG)) {
      const min = Number(m[1]);
      const sec = Number(m[2]);
      const frac = m[3] ? Number(m[3].padEnd(3, "0")) : 0;
      times.push(min * 60_000 + sec * 1000 + frac + offsetMs);
    }
    const text = line.replace(TAG, "").trim();
    if (!text) continue;
    if (/^(译|translation)/i.test(text)) continue;
    for (const timeMs of times) lines.push({ timeMs, text });
  }
  lines.sort((a, b) => a.timeMs - b.timeMs || a.text.localeCompare(b.text));
  return lines.filter(
    (l, i) => i === 0 || l.timeMs !== lines[i - 1]!.timeMs || l.text !== lines[i - 1]!.text,
  );
}
