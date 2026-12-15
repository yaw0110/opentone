import { ref } from "vue";
import type { MatchCandidate, Song } from "../api";
import { songKey } from "../stores/sourceMap";

/** Song the version picker is choosing a replacement for. Null when closed. */
export const versionTarget = ref<Song | null>(null);

export function openVersionPicker(song: Song) {
  versionTarget.value = song;
}

export function closeVersionPicker() {
  versionTarget.value = null;
}

/** Close when the page changes. A query change on the same page leaves the picker open. */
export function closePickerOnPath(next: string, prev: string) {
  if (next !== prev) closeVersionPicker();
}

export interface PickerRow {
  song: Song;
  score: number | null;
}

/** Pin the formal map or trial target when the candidate list does not include it. */
export function pickerRows(candidates: MatchCandidate[], current: Song | null): PickerRow[] {
  const rows: PickerRow[] = candidates.map((c) => ({ song: c.song, score: c.score }));
  if (!current || rows.some((r) => songKey(r.song) === songKey(current))) return rows;
  return [{ song: current, score: null }, ...rows];
}
