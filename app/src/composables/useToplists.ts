import { computed, ref, watch } from "vue";
import { toplistSongs, toplists, type Song, type TopList } from "../api";
import { platformInfos, platformLabel } from "../platforms";
import { useSettingsStore } from "../stores/settings";

/** Platform charts: the tabs, the lists of one platform, the songs of one list. Shared by the 榜单 page and the workspace. */
export function useToplists() {
  const settings = useSettingsStore();
  const tabs = computed(() =>
    settings
      .enabledByPriority()
      .filter((id) => platformInfos.find((p) => p.id === id)?.caps.toplist)
      .map((id) => ({ id, label: platformLabel(id) })),
  );
  const platform = ref<string>(tabs.value[0]?.id ?? "");
  const lists = ref<TopList[]>([]);
  const listId = ref("");
  const songs = ref<Song[]>([]);
  const loading = ref(false);
  /** A list to select once the platform's lists arrive (an agent asked for it). */
  let want = "";

  async function loadLists() {
    loading.value = true;
    songs.value = [];
    try {
      lists.value = platform.value ? await toplists(platform.value) : [];
      const hit = want && lists.value.find((l) => l.id === want);
      listId.value = hit ? want : (lists.value[0]?.id ?? "");
    } catch {
      lists.value = [];
      listId.value = "";
    } finally {
      want = "";
      loading.value = false;
    }
  }

  async function loadSongs() {
    if (!listId.value) {
      songs.value = [];
      return;
    }
    loading.value = true;
    try {
      songs.value = await toplistSongs(platform.value, listId.value);
    } catch {
      songs.value = [];
    } finally {
      loading.value = false;
    }
  }

  watch(platform, () => void loadLists(), { immediate: true });
  watch(listId, () => void loadSongs());
  // Settings may load after this mounts.
  watch(tabs, (t) => {
    if (!platform.value && t[0]) platform.value = t[0].id;
  });

  /** Show this platform (and chart, when given). */
  function focus(p: string, id?: string) {
    if (platform.value !== p) {
      want = id ?? "";
      platform.value = p;
      return;
    }
    if (id && lists.value.some((l) => l.id === id)) listId.value = id;
  }

  return { tabs, platform, lists, listId, songs, loading, focus };
}
