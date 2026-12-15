<script setup lang="ts">
import { computed, nextTick, ref, watch } from "vue";
import { useAnchored } from "../../../composables/useAnchored";
import { useToplists } from "../../../composables/useToplists";
import { usePlayerStore } from "../../../stores/player";
import { useWorkspaceStore } from "../../../stores/workspace";
import Icon from "../../../ui/Icon.vue";
import ScrollRow from "../../../ui/ScrollRow.vue";
import SongList from "../../../ui/SongList.vue";
import { toplistOrigin } from "../../../utils/queueOrigin";

const ws = useWorkspaceStore();
const player = usePlayerStore();
const { tabs, platform, lists, listId, songs, loading, focus } = useToplists();
watch(
  () => ws.toplist?.seq,
  () => {
    if (ws.toplist) focus(ws.toplist.platform, ws.toplist.id);
  },
  { immediate: true },
);
const current = computed(() => lists.value.find((l) => l.id === listId.value));
const origin = computed(() => toplistOrigin(platform.value, listId.value, current.value?.name));

/* 「全部」: every chart of the platform in a searchable list, pinned to the button. */
const ALL_AFTER = 6;
const allBtn = ref<HTMLElement>();
const pickBox = ref<HTMLElement>();
const pickInput = ref<HTMLInputElement>();
const picking = ref<HTMLElement | null>(null);
const query = ref("");
const shown = computed(() => {
  const q = query.value.trim().toLowerCase();
  return q ? lists.value.filter((l) => l.name.toLowerCase().includes(q)) : lists.value;
});
const { style: pickStyle } = useAnchored(picking, pickBox, () => (picking.value = null));
async function togglePicker() {
  if (picking.value) {
    picking.value = null;
    return;
  }
  query.value = "";
  picking.value = allBtn.value ?? null;
  await nextTick();
  pickInput.value?.focus({ preventScroll: true });
  pickBox.value?.querySelector<HTMLElement>(".on")?.scrollIntoView({ block: "nearest" });
}
function choose(id: string) {
  listId.value = id;
  picking.value = null;
  allBtn.value?.focus({ preventScroll: true });
}
function onPickKey(e: KeyboardEvent) {
  const items = [...(pickBox.value?.querySelectorAll<HTMLElement>(".menu-item") ?? [])];
  const i = items.indexOf(document.activeElement as HTMLElement);
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    const next = e.key === "ArrowDown" ? Math.min(items.length - 1, i + 1) : i - 1;
    if (next < 0) pickInput.value?.focus();
    else items[next]?.focus();
  } else if (e.key === "Enter" && document.activeElement === pickInput.value && shown.value.length) {
    e.preventDefault();
    choose(shown.value[0].id);
  }
}
watch(platform, () => (picking.value = null));
</script>

<template>
  <div class="tl">
    <ScrollRow label="平台" :active="platform" select-on-arrow class="row">
      <button v-for="p in tabs" :key="p.id" type="button" class="chip" :class="{ active: platform === p.id }" :aria-pressed="platform === p.id" @click="platform = p.id">
        {{ p.label }}
      </button>
    </ScrollRow>
    <ScrollRow v-if="lists.length" label="榜单" :active="listId" select-on-arrow class="row">
      <button v-for="l in lists" :key="l.id" type="button" class="chip" :class="{ active: listId === l.id }" :aria-pressed="listId === l.id" @click="listId = l.id">
        {{ l.name }}
      </button>
      <template v-if="lists.length > ALL_AFTER" #end>
        <button
          ref="allBtn"
          type="button"
          class="chip all"
          :class="{ active: !!picking }"
          aria-haspopup="dialog"
          :aria-expanded="!!picking"
          :title="`全部 ${lists.length} 个榜单`"
          @click="togglePicker"
        >
          全部<span class="count num">{{ lists.length }}</span>
        </button>
      </template>
    </ScrollRow>
    <div v-if="lists.length" class="bar">
      <span class="cur ellipsis" :title="current?.name">{{ current?.name }}</span>
      <span v-if="songs.length" class="n faint num">{{ songs.length }} 首</span>
      <span class="grow" />
      <button type="button" class="cap sm primary" :disabled="!songs.length" @click="player.setQueue(songs, 0, true, origin)"><Icon name="play" :size="12" filled />播放全部</button>
      <button type="button" class="cap sm" :disabled="!songs.length" title="追加到播放队列" @click="player.appendToQueue(songs, origin)"><Icon name="queue" :size="13" />追加到队列</button>
    </div>
    <div v-if="loading && !songs.length" class="state"><div class="spinner" /></div>
    <div v-else-if="!lists.length" class="state"><strong>暂无榜单</strong><span>换一个平台试试</span></div>
    <SongList v-else :songs="songs" :origin="origin" empty="暂无歌曲" />
  </div>
  <Teleport to="body">
    <div v-if="picking" ref="pickBox" class="menu picker agent-scope" role="dialog" aria-label="全部榜单" :style="pickStyle" @keydown="onPickKey">
      <div class="find">
        <Icon name="search" :size="14" class="fi" />
        <input ref="pickInput" v-model="query" class="input" type="search" placeholder="搜索榜单" aria-label="搜索榜单" spellcheck="false" />
      </div>
      <div class="plist" role="listbox" aria-label="榜单">
        <button
          v-for="l in shown"
          :key="l.id"
          type="button"
          class="menu-item"
          role="option"
          :class="{ on: l.id === listId }"
          :aria-selected="l.id === listId"
          @click="choose(l.id)"
        >
          <span class="ellipsis">{{ l.name }}</span>
          <Icon v-if="l.id === listId" name="check" :size="14" />
        </button>
        <p v-if="!shown.length" class="empty faint">没有匹配的榜单</p>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.tl {
  padding: 10px 8px 20px;
}
.row {
  margin: 0 0 6px;
}
.all {
  gap: 5px;
}
.bar {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 4px 4px 8px 6px;
}
.cur {
  min-width: 0;
  font-weight: 500;
}
.n {
  flex: none;
  font-size: var(--fs-xs);
}
.grow {
  flex: 1;
}
.bar .cap {
  flex: none;
  height: 30px;
}
.picker {
  display: flex;
  flex-direction: column;
  width: 260px;
  max-height: min(420px, 70vh);
  padding: 6px;
  overflow: hidden;
}
.find {
  position: relative;
  flex: none;
  margin-bottom: 4px;
}
.find .fi {
  position: absolute;
  top: 50%;
  left: 10px;
  color: var(--text-3);
  transform: translateY(-50%);
  pointer-events: none;
}
.find .input {
  width: 100%;
  height: 32px;
  padding-left: 30px;
}
.plist {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
}
.plist .menu-item {
  justify-content: space-between;
}
.plist .menu-item.on {
  background: var(--select);
  font-weight: 500;
}
.empty {
  padding: 10px;
  font-size: var(--fs-s);
  text-align: center;
}
</style>
