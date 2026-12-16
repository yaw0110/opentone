/** A song-list card an outside agent (MCP / command line) put on the window with present_songs. */
import type { Song } from "../api";
import type { Showcase } from "./showcase";

export interface PresentInput {
  songs: Song[];
  title?: string;
  note?: string;
  actions?: unknown;
}

/** What the window keeps while the card is on screen: no conversation, no step, no session. */
export interface PresentedCard {
  id: number;
  card: Showcase;
  source?: string;
  by?: string;
  at: number;
}

/** 「来自 外部 agent · WorkBuddy」/「来自 命令行」: who put the card there. */
export function presentOriginLabel(source?: string, by?: string): string {
  if (by === "cli" || source === "cli") return "命令行";
  if (by && by.startsWith("mcp:")) {
    const raw = by.slice(4);
    let name = raw;
    try {
      name = decodeURIComponent(raw);
    } catch {
      /* keep the raw name */
    }
    if (name.trim()) return `外部 agent · ${name.trim()}`;
  }
  return "外部 agent";
}
