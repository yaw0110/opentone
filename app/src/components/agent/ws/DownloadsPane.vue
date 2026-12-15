<script setup lang="ts">
import { computed } from "vue";
import { useGoApp } from "../../../composables/useGoApp";
import { useDownloadsStore } from "../../../stores/downloads";
import Icon from "../../../ui/Icon.vue";
import { downloadErrorText, isActiveTask, stageLabel } from "../../../utils/downloadStatus";

const downloads = useDownloadsStore();
const goApp = useGoApp();
const rows = computed(() => {
  const all = [...downloads.tasks];
  const active = all.filter(isActiveTask);
  const rest = all.filter((t) => !isActiveTask(t)).reverse();
  return [...active, ...rest].slice(0, 60);
});
</script>

<template>
  <div class="dl">
    <div v-if="!rows.length" class="state">
      <strong>还没有下载</strong>
      <span>对助手说「下载这几首」，进度会显示在这里</span>
    </div>
    <TransitionGroup v-else name="dl" tag="ul">
      <li v-for="t in rows" :key="t.id" :class="t.status">
        <span class="ic">
          <span v-if="isActiveTask(t)" class="spin" />
          <Icon v-else-if="t.status === 'done'" name="check" :size="15" />
          <Icon v-else name="alert" :size="15" />
        </span>
        <div class="tx">
          <div class="name ellipsis">{{ t.song.name }}<span class="faint"> · {{ t.song.artist }}</span></div>
          <div v-if="isActiveTask(t)" class="progress"><i :style="{ width: `${Math.round((t.progress || 0) * 100)}%` }" /></div>
          <div class="sub ellipsis" :class="{ bad: t.status === 'error' }">
            {{ t.status === "error" ? downloadErrorText(t) : stageLabel(t.stage, t.status) }}
          </div>
        </div>
        <span v-if="isActiveTask(t)" class="pct num">{{ Math.round((t.progress || 0) * 100) }}%</span>
        <button v-else-if="t.status === 'error'" type="button" class="icon-btn" title="重试" aria-label="重试" @click="downloads.retry(t.id)"><Icon name="retry" :size="15" /></button>
      </li>
    </TransitionGroup>
    <button type="button" class="quiet more" @click="goApp('/downloads')">在下载页查看全部</button>
  </div>
</template>

<style scoped>
.dl {
  padding: 10px 8px 20px;
}
ul {
  list-style: none;
  margin: 0;
  padding: 0;
}
li {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px;
  border-radius: var(--r-m);
}
li:hover {
  background: var(--hover);
}
.ic {
  display: grid;
  place-items: center;
  flex: none;
  width: 20px;
  color: var(--text-3);
}
.done .ic {
  color: var(--ok);
}
.error .ic {
  color: var(--danger);
}
.spin {
  width: 13px;
  height: 13px;
  border: 1.6px solid var(--press);
  border-top-color: var(--accent);
  border-radius: 50%;
  animation: spin 0.7s linear infinite;
}
.tx {
  flex: 1;
  min-width: 0;
  display: grid;
  gap: 3px;
}
.name {
  font-weight: 500;
}
.sub {
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.sub.bad {
  color: var(--danger);
}
.pct {
  flex: none;
  color: var(--accent);
  font-size: var(--fs-xs);
}
.more {
  display: block;
  margin: 12px auto 0;
  font-size: var(--fs-xs);
}
.dl-enter-active,
.dl-leave-active,
.dl-move {
  transition: opacity var(--enter) var(--ease-out), transform var(--enter) var(--ease-out);
}
.dl-enter-from,
.dl-leave-to {
  opacity: 0;
  transform: translateY(-6px);
}
</style>
