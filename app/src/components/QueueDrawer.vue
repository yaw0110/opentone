<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted } from "vue";
import { platformLabel } from "../platforms";
import { usePlayerStore } from "../stores/player";
import Icon, { type IconName } from "../ui/Icon.vue";
import { groupRanges, type GroupKind } from "../utils/queue";

const player = usePlayerStore();

/** The queue in groups. A queue that is only the unnamed 「播放队列」 group needs no heading. */
const groups = computed(() =>
  groupRanges(player.q).map((g) => ({
    ...g,
    rows: player.q.songs.slice(g.start, g.end).map((song, k) => ({ song, index: g.start + k })),
  })),
);
const headed = computed(() => !(groups.value.length === 1 && groups.value[0]!.kind === "manual"));
const currentGroup = computed(() => player.q.groupOf[player.q.currentIndex]);
const ICONS: Record<GroupKind, IconName> = {
  session: "sparkle",
  toplist: "chart",
  playlist: "queue",
  album: "grid",
  library: "heart",
  recent: "clock",
  manual: "queue",
};

function playAt(i: number) {
  player.jumpTo(i);
}

function close() {
  player.queueOpen = false;
}

function onKey(e: KeyboardEvent) {
  if (!player.queueOpen) return;
  if (e.key === "Escape") close();
}

onMounted(() => window.addEventListener("keydown", onKey));
onBeforeUnmount(() => window.removeEventListener("keydown", onKey));
</script>

<template>
  <Teleport to="body">
    <Transition name="qd">
      <div v-if="player.queueOpen" class="scrim" @click="close">
        <aside class="drawer" role="dialog" aria-modal="true" aria-label="播放队列" @click.stop>
          <header>
            <h2>播放队列 <span class="num muted">{{ player.q.songs.length }}</span></h2>
            <button type="button" class="btn ghost sm" :disabled="!player.q.songs.length" @click="player.clearQueue()">
              清空
            </button>
            <button type="button" class="icon-btn" title="关闭" aria-label="关闭" @click="close">
              <Icon name="x" />
            </button>
          </header>

          <div v-if="!player.q.songs.length" class="state">
            <strong>队列是空的</strong>
            <span>播放歌曲或歌单后会出现在这里</span>
          </div>

          <ul v-else class="groups">
            <li v-for="g in groups" :key="g.key" class="group" :class="{ here: g.key === currentGroup }">
              <div v-if="headed" class="gh">
                <Icon :name="ICONS[g.kind]" :size="14" class="gi" />
                <span class="gt ellipsis" :title="g.title">{{ g.title }}</span>
                <span class="num faint gn">{{ g.rows.length }} 首</span>
                <button
                  type="button"
                  class="icon-btn gb"
                  title="播放这组"
                  :aria-label="`播放这组：${g.title}`"
                  @click.stop="player.playGroup(g.key)"
                >
                  <Icon name="play" :size="14" />
                </button>
                <button
                  type="button"
                  class="icon-btn danger gb"
                  title="移除这组"
                  :aria-label="`移除这组：${g.title}`"
                  @click.stop="player.removeGroup(g.key)"
                >
                  <Icon name="x" :size="14" />
                </button>
              </div>
              <ul class="songs">
                <li
                  v-for="r in g.rows"
                  :key="`${r.song.source}-${r.song.id}-${r.index}`"
                  :class="{ active: r.index === player.q.currentIndex }"
                >
                  <button type="button" class="row" @click="playAt(r.index)">
                    <span class="text">
                      <span class="name ellipsis">{{ r.song.name }}</span>
                      <span class="sub ellipsis muted">{{ r.song.artist }} · {{ platformLabel(r.song.source) }}</span>
                    </span>
                  </button>
                  <button
                    type="button"
                    class="icon-btn danger remove"
                    title="从队列移除"
                    aria-label="删除"
                    @click.stop="player.removeQueueAt(r.index)"
                  >
                    <Icon name="x" :size="14" />
                  </button>
                </li>
              </ul>
            </li>
          </ul>
        </aside>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.scrim {
  position: fixed;
  inset: 0;
  z-index: 30;
  display: block;
  background: var(--scrim);
  animation: none;
}
/* A floating side panel with a gap to the window edge, like Agent mode's workspace. */
.drawer {
  position: absolute;
  top: 8px;
  right: 8px;
  bottom: 8px;
  width: min(380px, calc(100vw - 16px));
  display: flex;
  flex-direction: column;
  border-radius: var(--r-panel);
  background: var(--raised);
  box-shadow: var(--shadow);
  overflow: hidden;
}
header {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 14px 10px 12px 18px;
  border-bottom: var(--border-w) solid var(--line);
}
h2 {
  flex: 1;
  min-width: 0;
  font-size: var(--fs-m);
  font-weight: 500;
}
ul {
  list-style: none;
  margin: 0;
  padding: 0;
}
.groups {
  padding: 8px;
  overflow: auto;
  flex: 1;
}
.group + .group {
  margin-top: 6px;
}
.gh {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 4px 4px 10px;
  color: var(--text-2);
  font-size: var(--fs-xs);
}
.group.here .gh {
  color: var(--accent);
}
.gi {
  flex: none;
}
.gt {
  flex: 1;
  min-width: 0;
  font-weight: 600;
}
.gn {
  flex: none;
}
.gb {
  flex: none;
  width: 28px;
  height: 28px;
}
.songs li {
  display: flex;
  align-items: center;
  gap: 4px;
  border-radius: calc(var(--r-s) + 3px);
}
.songs li:hover {
  background: var(--hover);
}
.songs li.active {
  background: var(--select);
}
.songs li.active .name {
  color: var(--accent);
}
.row {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  padding: 8px 4px 8px 10px;
  border: 0;
  background: none;
  text-align: left;
  cursor: pointer;
}
.text {
  min-width: 0;
  display: grid;
  gap: 2px;
}
.name {
  font-size: var(--fs-body);
  font-weight: 500;
}
.sub {
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.remove {
  flex: none;
  opacity: 0;
  transition: opacity var(--fast);
}
.songs li:hover .remove,
.songs li:focus-within .remove {
  opacity: 1;
}
.qd-enter-active .drawer,
.qd-leave-active .drawer {
  transition: transform var(--slow) var(--ease);
}
.qd-enter-active,
.qd-leave-active {
  transition: opacity var(--slow) var(--ease);
}
.qd-enter-from,
.qd-leave-to {
  opacity: 0;
}
.qd-enter-from .drawer,
.qd-leave-to .drawer {
  transform: translateX(100%);
}
@media (max-width: 640px) {
  .drawer {
    top: max(12px, var(--safe-top));
    right: 0;
    bottom: 0;
    left: 0;
    width: auto;
    border-radius: var(--r-card) var(--r-card) 0 0;
    padding-bottom: var(--safe-bottom);
  }
  .qd-enter-from .drawer,
  .qd-leave-to .drawer {
    transform: translateY(100%);
  }
  .remove {
    opacity: 1;
  }
  .row {
    min-height: 44px;
  }
  .gb {
    width: 44px;
    height: 44px;
  }
}
</style>
