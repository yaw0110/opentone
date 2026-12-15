<script setup lang="ts">
import { onActivated, onMounted } from "vue";
import { useGoApp } from "../../../composables/useGoApp";
import { platformLabel } from "../../../platforms";
import { useSourceMapStore } from "../../../stores/sourceMap";
import Icon from "../../../ui/Icon.vue";

const sm = useSourceMapStore();
const goApp = useGoApp();
const refresh = () => void sm.refresh().catch(() => {});
onMounted(refresh);
onActivated(refresh);
</script>

<template>
  <div class="pd">
    <section class="card" :class="{ quiet: !sm.remaining }">
      <div class="big num">{{ sm.remaining }}</div>
      <div class="tx">
        <strong>首歌待映射</strong>
        <p class="muted">{{ sm.remaining ? "这些歌在原平台不能播放，需要你选一个替代版本。" : "没有需要处理的歌。" }}</p>
      </div>
      <button v-if="sm.remaining" type="button" class="cap sm primary" @click="goApp('/source-maps')">去处理<Icon name="chevron" :size="13" /></button>
    </section>
    <h4>试用中的版本 <span class="faint num">{{ sm.trials.length }}</span></h4>
    <p v-if="!sm.trials.length" class="faint empty">没有试用中的版本。自动换源找到的替代版本会先在这里试用，由你决定留不留。</p>
    <TransitionGroup v-else name="tr" tag="ul">
      <li v-for="t in sm.trials" :key="t.fromKey">
        <div class="tx">
          <div class="name ellipsis">{{ t.fromSong.name }} <span class="faint">· {{ t.fromSong.artist }}</span></div>
          <div class="sub ellipsis">
            {{ platformLabel(t.fromSong.platform || t.fromSong.source) }} → {{ platformLabel(t.toSong.platform || t.toSong.source) }}：{{ t.toSong.name }}
          </div>
        </div>
        <button type="button" class="cap sm" title="保留这个版本" @click="sm.confirmTrial(t.fromKey)">保留</button>
        <button type="button" class="icon-btn danger" title="不要这个版本" aria-label="不要" @click="sm.rejectTrial(t.fromKey)"><Icon name="x" :size="14" /></button>
      </li>
    </TransitionGroup>
  </div>
</template>

<style scoped>
.pd {
  padding: 12px 10px 20px;
}
.card {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 18px 20px;
  border-radius: var(--ag-r-card);
  background: var(--ag-card);
}
.big {
  font-size: 30px;
  font-weight: 400;
  line-height: 1;
  color: var(--ag-text);
}
.quiet .big {
  color: var(--text-3);
}
.card .tx {
  flex: 1;
  min-width: 0;
}
.card p {
  font-size: var(--fs-xs);
}
h4 {
  margin: 18px 4px 6px;
  font-size: var(--fs-s);
  font-weight: 600;
}
.empty {
  margin: 0 4px;
  font-size: var(--fs-xs);
  line-height: 1.6;
}
ul {
  list-style: none;
  margin: 0;
  padding: 0;
}
li {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px;
  border-radius: var(--r-m);
}
li:hover {
  background: var(--hover);
}
li .tx {
  flex: 1;
  min-width: 0;
}
.name {
  font-weight: 500;
}
.sub {
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.tr-enter-active,
.tr-leave-active {
  transition: opacity var(--enter) var(--ease-out), transform var(--enter) var(--ease-out);
}
.tr-enter-from,
.tr-leave-to {
  opacity: 0;
  transform: translateX(8px);
}
</style>
