import { matchSong, putSourceMap, type Song } from "../api";
import { platformLabel } from "../platforms";
import { usePlayerStore } from "../stores/player";
import { songKey, useSourceMapStore } from "../stores/sourceMap";
import { toast } from "../stores/toast";

/** Candidates for `song`, already filtered and ordered by the sidecar. */
export function loadVersions(song: Song, refresh = false) {
  return matchSong(song, [song.source], refresh);
}

/**
 * A hand-picked version is a formal map. When `from` is the queue's current
 * song, replay it through the mapped fast path.
 */
export async function confirmVersion(from: Song, to: Song) {
  await putSourceMap(from, to);
  const maps = useSourceMapStore();
  await maps.refresh();
  const player = usePlayerStore();
  if (player.currentSong && songKey(player.currentSong) === songKey(from)) {
    player.replaceCurrent(to);
    void player.playCurrent();
  }
  const next = maps.current?.fromKey;
  if (next) void maps.loadTargetsFor(next);
  toast(`已映射：${from.name} → ${platformLabel(to.platform || to.source)}`, { kind: "success" });
}
