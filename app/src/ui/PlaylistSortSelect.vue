<script setup lang="ts">
import { computed, nextTick, ref } from "vue";
import { useAnchored } from "../composables/useAnchored";
import { PLAYLIST_SORTS, playlistSortLabel, type PlaylistSort } from "../utils/playlistSort";
import Icon from "./Icon.vue";

/* Same pattern as the app's other pickers (approval mode, 「添加到歌单」): a quiet button and an anchored menu. */
const model = defineModel<PlaylistSort>({ required: true });
const btn = ref<HTMLButtonElement | null>(null);
const box = ref<HTMLElement | null>(null);
const open = ref(false);
const label = computed(() => playlistSortLabel(model.value));
const anchor = computed(() => (open.value ? btn.value : null));

function close() {
  open.value = false;
}
const { style } = useAnchored(anchor, box, close);

function items(): HTMLElement[] {
  return [...(box.value?.querySelectorAll<HTMLElement>('[role="menuitemradio"]') ?? [])];
}
function focusAt(i: number) {
  const list = items();
  if (list.length) list[(i + list.length) % list.length]!.focus({ preventScroll: true });
}

async function toggle() {
  open.value = !open.value;
  if (!open.value) return;
  await nextTick();
  focusAt(Math.max(0, PLAYLIST_SORTS.findIndex((o) => o.value === model.value)));
}

function pick(v: PlaylistSort) {
  model.value = v;
  close();
  btn.value?.focus({ preventScroll: true });
}

function onKey(e: KeyboardEvent) {
  const list = items();
  const at = list.indexOf(document.activeElement as HTMLElement);
  if (e.key === "ArrowDown") focusAt(at + 1);
  else if (e.key === "ArrowUp") focusAt(at - 1);
  else if (e.key === "Home") focusAt(0);
  else if (e.key === "End") focusAt(list.length - 1);
  else if (e.key === "Tab") close();
  else return;
  if (e.key !== "Tab") e.preventDefault();
}
</script>

<template>
  <button
    ref="btn"
    type="button"
    class="sort-btn"
    :class="{ on: open }"
    aria-haspopup="menu"
    :aria-expanded="open"
    :aria-label="`歌单排序方式：${label}`"
    title="排序方式"
    @click="toggle"
  >
    <span class="ellipsis">{{ label }}</span>
    <Icon name="down" :size="12" />
  </button>
  <Teleport to="body">
    <div v-if="open" ref="box" class="menu sort-menu" role="menu" aria-label="歌单排序方式" :style="style" @keydown="onKey">
      <div class="title faint">排序方式</div>
      <button
        v-for="o in PLAYLIST_SORTS"
        :key="o.value"
        type="button"
        class="menu-item"
        role="menuitemradio"
        :aria-checked="o.value === model"
        @click="pick(o.value)"
      >
        <span class="ellipsis">{{ o.label }}</span>
        <Icon v-if="o.value === model" name="check" :size="14" class="ok" />
      </button>
    </div>
  </Teleport>
</template>

<style scoped>
/* Like the composer's mode chip: quiet text in a pill that lights up on hover or while open. */
.sort-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  max-width: 10rem;
  height: 28px;
  padding: 0 9px 0 10px;
  border: 0;
  border-radius: var(--r-full);
  background: none;
  color: var(--text-2);
  font-size: var(--fs-xs);
  font-weight: 500;
  cursor: pointer;
  transition: background var(--fast) var(--ease), color var(--fast) var(--ease);
}
.sort-btn:hover,
.sort-btn.on {
  background: var(--select);
  color: var(--text);
}
.sort-menu {
  position: fixed;
  min-width: 168px;
}
.title {
  padding: 6px 10px 4px;
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.menu-item {
  justify-content: space-between;
}
.menu-item:focus-visible {
  outline: none;
  background: var(--hover);
}
.menu-item[aria-checked="true"] {
  color: var(--text);
}
.ok {
  flex: none;
  color: var(--text);
}
@media (max-width: 640px) {
  .sort-btn {
    height: 44px;
    padding: 0 12px;
  }
  .menu-item {
    height: 44px;
  }
}
</style>
