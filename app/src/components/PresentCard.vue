<script setup lang="ts">
import { computed } from "vue";
import { usePresentStore } from "../stores/present";
import Icon from "../ui/Icon.vue";
import { confirmRequest } from "../ui/confirmBar";
import { presentOriginLabel } from "../utils/present";
import SongsCard from "./agent/SongsCard.vue";

/**
 * The song-list card an outside agent (MCP / command line) pushed with present_songs. It draws the same
 * SongsCard show_songs uses; there is no conversation behind it, and nothing runs until the user clicks.
 */
const present = usePresentStore();
const card = computed(() => present.card);
const from = computed(() => (card.value ? presentOriginLabel(card.value.source, card.value.by) : ""));
</script>

<template>
  <Transition name="present">
    <aside v-if="card" class="present" :class="{ lift: !!confirmRequest }" aria-label="外部 agent 的清单卡">
      <header class="ph">
        <span class="from"><Icon name="sparkle" :size="13" />来自 {{ from }}</span>
        <button type="button" class="icon-btn" aria-label="关闭清单卡" @click="present.close()"><Icon name="x" :size="14" /></button>
      </header>
      <SongsCard :key="card.id" :present="card" />
    </aside>
  </Transition>
</template>

<style scoped>
.present {
  position: fixed;
  z-index: 60;
  right: 16px;
  bottom: calc(var(--player-zone) + 16px);
  display: flex;
  flex-direction: column;
  width: min(440px, calc(100vw - 32px));
  max-height: calc(100vh - var(--player-zone) - 32px);
  overflow: auto;
  border: var(--border-w) solid var(--line);
  border-radius: var(--r-panel);
  background: var(--surface);
  box-shadow: var(--shadow);
}
.present.lift {
  bottom: calc(var(--player-zone) + 76px);
}
.ph {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 8px 8px 0 14px;
}
.from {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.present-enter-active,
.present-leave-active {
  transition: opacity var(--slow) var(--ease), transform var(--slow) var(--ease);
}
.present-enter-from,
.present-leave-to {
  opacity: 0;
  transform: translateY(6px);
}
@media (max-width: 640px) {
  .present {
    right: 8px;
    bottom: calc(var(--player-zone) + 8px);
    width: calc(100vw - 16px);
  }
}
</style>
