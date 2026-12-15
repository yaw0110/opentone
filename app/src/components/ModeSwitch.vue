<script setup lang="ts">
import { useUiStore, type UiMode } from "../stores/ui";
import Icon from "../ui/Icon.vue";

defineProps<{ compact?: boolean }>();
const ui = useUiStore();
const options: { id: UiMode; label: string; icon: "sparkle" | "grid" }[] = [
  { id: "agent", label: "Agent", icon: "sparkle" },
  { id: "app", label: "App", icon: "grid" },
];
</script>

<template>
  <div class="mode-switch" :class="{ compact }" role="radiogroup" aria-label="界面模式" :data-mode="ui.mode">
    <span class="thumb" aria-hidden="true" />
    <button
      v-for="o in options"
      :key="o.id"
      type="button"
      role="radio"
      :aria-checked="ui.mode === o.id"
      :class="{ on: ui.mode === o.id }"
      :title="o.id === 'agent' ? 'Agent 模式：对话 + 音乐区' : 'App 模式：传统界面'"
      @click="ui.setMode(o.id)"
    >
      <Icon :name="o.icon" :size="15" />
      <span v-if="!compact">{{ o.label }}</span>
    </button>
  </div>
</template>

<style scoped>
.mode-switch {
  position: relative;
  display: grid;
  grid-template-columns: 1fr 1fr;
  padding: 3px;
  border-radius: calc(var(--r-s) + 3px);
  background: var(--hover);
  isolation: isolate;
}
.thumb {
  position: absolute;
  z-index: -1;
  top: 3px;
  bottom: 3px;
  left: 3px;
  width: calc(50% - 3px);
  border-radius: var(--r-s);
  background: var(--raised);
  box-shadow: 0 0 0 var(--border-w) var(--line), var(--shadow-sm);
  transition: transform var(--enter) var(--ease-out);
}
.mode-switch[data-mode="app"] .thumb {
  transform: translateX(100%);
}
button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 28px;
  padding: 0 10px;
  border: 0;
  border-radius: var(--r-s);
  background: none;
  color: var(--text-2);
  font-weight: 500;
  font-size: var(--fs-s);
  cursor: pointer;
  transition: color var(--fast) var(--ease);
}
button:hover {
  color: var(--text);
}
button.on {
  color: var(--text);
}

.compact button {
  width: 34px;
  padding: 0;
}
</style>
