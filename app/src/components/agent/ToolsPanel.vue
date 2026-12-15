<script setup lang="ts">
import { computed, onMounted } from "vue";
import { useChatStore } from "../../stores/chat";
import { APPROVAL_OPTIONS } from "../../utils/agentConfigForm";
import { catalog } from "../../utils/toolCatalog";
import Icon from "../../ui/Icon.vue";

const emit = defineEmits<{ close: [] }>();
const chat = useChatStore();
const groups = computed(() => catalog(chat.tools, chat.approval));
const total = computed(() => chat.tools.length);
const usable = computed(() => groups.value.reduce((n, g) => n + g.items.filter((i) => !i.disabled).length, 0));
const modeLabel = computed(() => APPROVAL_OPTIONS.find((o) => o.id === chat.approval)?.label ?? "");
onMounted(() => {
  if (!chat.tools.length) void chat.loadTools();
});
</script>

<template>
  <div class="panel" role="dialog" aria-label="可用工具">
    <header>
      <div>
        <h3>可用工具</h3>
        <p class="faint">{{ usable }} / {{ total }} 个可用 · 当前「{{ modeLabel }}」模式</p>
      </div>
      <button type="button" class="icon-btn" aria-label="关闭" @click="emit('close')"><Icon name="x" :size="16" /></button>
    </header>
    <div class="body">
      <p v-if="!total" class="faint empty">正在读取工具清单…</p>
      <section v-for="g in groups" :key="g.risk">
        <h4><span class="dot" :class="g.risk" />{{ g.label }} <span class="faint num">{{ g.items.length }}</span></h4>
        <ul>
          <li v-for="t in g.items" :key="t.name" :class="{ off: t.disabled }" :title="t.disabled ? t.reason : t.name">
            <div class="line">
              <span class="act">{{ t.action }}</span>
              <code>{{ t.name }}</code>
              <span class="grow" />
              <span v-if="t.disabled" class="tag">{{ t.reason }}</span>
              <span v-else-if="t.note" class="note">{{ t.note }}</span>
            </div>
            <p class="blurb">{{ t.blurb }}</p>
          </li>
        </ul>
      </section>
    </div>
  </div>
</template>

<style scoped>
.panel {
  display: flex;
  flex-direction: column;
  width: min(440px, calc(100vw - 24px));
  max-height: min(560px, 70vh);
  border-radius: var(--ag-r-card);
  background: var(--ag-card);
  box-shadow: var(--shadow);
  animation: pop var(--slow) var(--ease-out);
}
header {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 14px 10px 10px 16px;
  border-bottom: var(--border-w) solid var(--line);
}
header > div {
  flex: 1;
}
h3 {
  margin: 0;
  font-size: var(--fs-m);
  font-weight: 600;
}
header p {
  font-size: var(--fs-xs);
}
.body {
  overflow: auto;
  padding: 6px 8px 12px;
}
.empty {
  padding: 16px 8px;
}
section + section {
  margin-top: 6px;
}
h4 {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 10px 8px 4px;
  color: var(--text-2);
  font-size: var(--fs-xs);
  font-weight: 600;
}
.dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--ok);
}
.dot.write {
  background: var(--accent);
}
.dot.destructive {
  background: var(--danger);
}
.dot.download {
  background: var(--warn);
}
ul {
  list-style: none;
  margin: 0;
  padding: 0;
}
li {
  padding: 6px 8px;
  border-radius: var(--r-s);
}
li:hover {
  background: var(--hover);
}
li.off {
  opacity: 0.5;
}
.line {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.act {
  font-weight: 500;
}
code {
  color: var(--text-3);
  font: 11px var(--font-num);
}
.grow {
  flex: 1;
}
.note {
  color: var(--text-3);
  font-size: 11px;
  white-space: nowrap;
}
.blurb {
  margin-top: 1px;
  color: var(--text-2);
  font-size: var(--fs-xs);
  line-height: 1.45;
}
</style>
