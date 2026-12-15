/** The 「会话」 tab: filter by title, then today / last 7 days / earlier. Pure. */
export interface SessionLike {
  id: string;
  title: string;
  updatedAt: number;
}

export function groupSessions<T extends SessionLike>(list: T[], now: number, query = ""): { label: string; items: T[] }[] {
  const q = query.trim().toLowerCase();
  const hit = q ? list.filter((s) => (s.title || "新对话").toLowerCase().includes(q)) : list;
  const sorted = [...hit].sort((a, b) => b.updatedAt - a.updatedAt);
  const day = new Date(now);
  day.setHours(0, 0, 0, 0);
  const today = day.getTime();
  const week = today - 6 * 86_400_000;
  const groups = [
    { label: "今天", items: [] as T[] },
    { label: "近 7 天", items: [] as T[] },
    { label: "更早", items: [] as T[] },
  ];
  for (const s of sorted) groups[s.updatedAt >= today ? 0 : s.updatedAt >= week ? 1 : 2]!.items.push(s);
  return groups.filter((g) => g.items.length);
}
