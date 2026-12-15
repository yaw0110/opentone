<script setup lang="ts">
import { computed, nextTick, ref, watch } from "vue";
import { useAnchored } from "../composables/useAnchored";
import { useLibraryStore } from "../stores/library";
import { toast } from "../stores/toast";
import Icon from "../ui/Icon.vue";

const lib = useLibraryStore();
const box = ref<HTMLElement>();
const nameInput = ref<HTMLInputElement>();
const naming = ref(false);
const newName = ref("");
const song = computed(() => lib.menu?.song);

function close() {
  lib.menu = null;
}
/* Pinned to the button that opened it, kept inside the window and the panel it is in. */
const anchor = computed(() => lib.menu?.anchor ?? null);
const { style, place } = useAnchored(anchor, box, close);

watch(
  () => lib.menu,
  () => {
    naming.value = false;
    newName.value = "";
  },
);

function add(id: string) {
  if (song.value) lib.addSong(id, song.value);
  close();
}

/** A checked row toggles off: take the song out of that playlist, with an undo that puts it back in place. */
function removeFrom(id: string) {
  const s = song.value;
  const p = lib.find(id);
  close();
  if (!s || !p) return;
  const at = p.songs.findIndex((x) => `${x.source}:${x.id}` === `${s.source}:${s.id}`);
  if (at < 0) return;
  const row = p.songs[at]!;
  lib.removeSong(id, s);
  toast(`已从「${p.name}」移出`, {
    kind: "success",
    actions: [{ label: "撤销", run: () => void lib.insertSongAt(id, row, at) }],
  });
}

function pickRow(id: string) {
  if (song.value && lib.contains(id, song.value)) removeFrom(id);
  else add(id);
}

async function startNaming() {
  naming.value = true;
  await nextTick();
  nameInput.value?.focus();
  void place();
}

function createAndAdd() {
  const p = lib.create(newName.value);
  if (p) add(p.id);
}

</script>

<template>
  <Teleport to="body">
    <div
      v-if="lib.menu"
      ref="box"
      class="menu"
      role="menu"
      aria-label="添加到歌单"
      :style="style"
      @contextmenu.prevent="close"
    >
      <div class="title faint">添加到歌单</div>
      <button
        v-for="p in lib.playlists"
        :key="p.id"
        type="button"
        class="menu-item"
        :class="{ in: !!song && lib.contains(p.id, song) }"
        role="menuitemcheckbox"
        :aria-checked="!!song && lib.contains(p.id, song)"
        :title="song && lib.contains(p.id, song) ? '从这个歌单移出' : undefined"
        @click="pickRow(p.id)"
      >
        <span class="ellipsis">{{ p.name }}</span>
        <span class="end">
          <template v-if="song && lib.contains(p.id, song)">
            <Icon name="check" :size="14" class="ok" />
            <span class="out">移出</span>
          </template>
          <span v-else class="muted num">{{ p.songs.length }}</span>
        </span>
      </button>
      <form v-if="naming" class="new" @submit.prevent="createAndAdd">
        <input
          ref="nameInput"
          v-model="newName"
          class="input"
          type="text"
          placeholder="新歌单名称"
          maxlength="64"
        />
        <button type="submit" class="btn primary sm" :disabled="!newName.trim()">创建</button>
      </form>
      <button v-else type="button" class="menu-item create" @click="startNaming">
        <Icon name="plus" :size="14" />
        新建歌单
      </button>
    </div>
  </Teleport>
</template>

<style scoped>
.menu {
  /* position/size from base .menu; ensure fixed anchoring */
  position: fixed;
  min-width: 220px;
  max-width: min(280px, calc(100vw - 16px));
}
.title {
  padding: 6px 10px 4px;
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.menu-item {
  justify-content: space-between;
}
/* Already in this playlist: quieter, and on hover/focus the check turns into 「移出」 (click takes it out). */
.menu-item.in {
  color: var(--text-2);
}
.out {
  display: none;
  color: var(--danger);
  font-size: var(--fs-xs);
}
.menu-item.in:hover .ok,
.menu-item.in:focus-visible .ok {
  display: none;
}
.menu-item.in:hover .out,
.menu-item.in:focus-visible .out {
  display: inline;
}
.menu-item .ellipsis {
  flex: 1;
  min-width: 0;
}
.end {
  display: inline-flex;
  align-items: center;
  flex: none;
  margin-left: 12px;
}
.ok {
  color: var(--text);
}
.create {
  margin-top: 2px;
  border-top: var(--border-w) solid var(--line);
  border-radius: 0 0 var(--r-s) var(--r-s);
  color: var(--text-2);
  justify-content: flex-start;
}
.create:hover {
  color: var(--text);
}
.new {
  display: flex;
  gap: 8px;
  padding: 8px 6px 6px;
  border-top: var(--border-w) solid var(--line);
}
.new .input {
  flex: 1;
  min-width: 0;
}
</style>
