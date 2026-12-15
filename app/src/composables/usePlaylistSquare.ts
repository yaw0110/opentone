import { computed, ref, watch } from "vue";
import {
  playlistsCategories,
  playlistsCategory,
  playlistsRecommend,
  type Playlist,
  type PlaylistCategory,
} from "../api";
import { platformLabel } from "../platforms";
import { useSettingsStore } from "../stores/settings";

/**
 * 歌单广场: the platform tabs (enabled platforms only, the sidecar decides which exist), the categories of one platform
 * and the playlists of the chosen category. With no enabled platform `platform` is "" and nothing is requested.
 */
export function usePlaylistSquare() {
  const settings = useSettingsStore();
  const tabs = computed(() => settings.enabledByPriority().map((id) => ({ id, label: platformLabel(id) })));
  const platform = ref<string>(tabs.value[0]?.id ?? "");
  const lists = ref<Playlist[]>([]);
  const cats = ref<PlaylistCategory[]>([]);
  const catId = ref("");
  const loading = ref(false);
  /** Only the latest request may write: switching platform quickly must not show the slower, older answer. */
  let seq = 0;

  async function load() {
    const mine = ++seq;
    lists.value = [];
    cats.value = [];
    catId.value = "";
    const p = platform.value;
    if (!p) {
      loading.value = false;
      return;
    }
    loading.value = true;
    let nextCats: PlaylistCategory[] = [];
    let nextLists: Playlist[] = [];
    let nextCat = "";
    try {
      try {
        nextCats = await playlistsCategories(p);
      } catch {
        nextCats = [];
      }
      try {
        nextLists = await playlistsRecommend(p);
      } catch {
        nextLists = [];
      }
      if (!nextLists.length && nextCats[0]) {
        nextCat = nextCats[0].id;
        nextLists = await playlistsCategory(p, nextCat, 1);
      }
    } catch {
      nextLists = [];
    }
    if (mine !== seq) return;
    cats.value = nextCats;
    catId.value = nextCat;
    lists.value = nextLists;
    loading.value = false;
  }

  async function onCatChange() {
    if (!catId.value) {
      await load();
      return;
    }
    const mine = ++seq;
    const p = platform.value;
    loading.value = true;
    try {
      const next = await playlistsCategory(p, catId.value, 1);
      if (mine === seq) lists.value = next;
    } catch {
      if (mine === seq) lists.value = [];
    } finally {
      if (mine === seq) loading.value = false;
    }
  }

  watch(platform, () => void load(), { immediate: true });
  // Settings may load after this mounts, and the user may switch a platform off in another window of the app:
  // keep the current platform among the enabled ones, or fall back to the first (or none).
  watch(tabs, (t) => {
    if (!t.some((x) => x.id === platform.value)) platform.value = t[0]?.id ?? "";
  });

  /** Settings not loaded yet: show a spinner, not the "no platform enabled" state. */
  const ready = computed(() => settings.loaded);

  return { tabs, platform, lists, cats, catId, loading, ready, onCatChange };
}
