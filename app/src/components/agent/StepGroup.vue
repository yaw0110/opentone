<script setup lang="ts">
import { computed, nextTick, ref } from "vue";
import { useChatStore } from "../../stores/chat";
import Icon from "../../ui/Icon.vue";
import type { ToolItem } from "../../utils/agentStream";
import { anchorBeforeFold, foldable, toggleAll, toggleAllLabel, toggleOne } from "../../utils/fold";
import { groupOpenByDefault, groupTitle } from "../../utils/toolSteps";
import ApprovalCard from "./ApprovalCard.vue";
import ToolStep from "./ToolStep.vue";

const props = defineProps<{ steps: ToolItem[]; firstApproval?: string }>();
const chat = useChatStore();
const root = ref<HTMLElement | null>(null);
const headBtn = ref<HTMLButtonElement | null>(null);
const override = ref<boolean | null>(null);
/** Which steps are open. Lives here so 「全部展开 / 全部收起」 always says what is true. */
const openSteps = ref<Set<string>>(new Set());
const single = computed(() => props.steps.length === 1);
const open = computed(() => override.value ?? groupOpenByDefault(props.steps));
const running = computed(() => props.steps.some((s) => s.phase !== "done"));
/** Collapsed still shows what is live: a running step and an approval card never hide. */
const visible = computed(() => (single.value || open.value ? props.steps : props.steps.filter((s) => s.phase !== "done")));
const keys = computed(() => foldable(props.steps));
const allLabel = computed(() => toggleAllLabel(keys.value, openSteps.value));

function foldGroup() {
  anchorBeforeFold(root.value, 0);
  override.value = false;
  void nextTick(() => headBtn.value?.focus({ preventScroll: true }));
}
function toggle() {
  if (open.value) foldGroup();
  else override.value = true;
}
function onAll() {
  openSteps.value = toggleAll(keys.value, openSteps.value);
}
function onStep(key: string) {
  openSteps.value = toggleOne(key, openSteps.value);
}
/** Esc that no open step took: fold the group (never while a turn runs: then Esc stops it). */
function onEsc(e: KeyboardEvent) {
  if (chat.running || single.value || !open.value) return;
  e.preventDefault();
  e.stopPropagation();
  foldGroup();
}
</script>

<template>
  <div ref="root" class="group" :class="{ single, multi: !single, open, running }" @keydown.esc="onEsc">
    <div v-if="!single" class="ghead">
      <button ref="headBtn" type="button" class="gtoggle" :aria-expanded="open" @click="toggle">
        <span class="gico"><span v-if="running" class="spin" /><Icon v-else name="steps" :size="15" /></span>
        <span>{{ groupTitle(steps) }}</span>
        <Icon name="chevron" :size="14" class="chev" />
      </button>
      <span class="grow" />
      <button v-if="open && keys.length" type="button" class="quiet small" @click="onAll">{{ allLabel }}</button>
    </div>
    <TransitionGroup name="step" tag="div" class="gbody">
      <template v-for="s in visible" :key="s.key">
        <ApprovalCard v-if="s.phase === 'approval'" :step="s" :primary="s.key === firstApproval" />
        <ToolStep v-else :step="s" :open="openSteps.has(s.key)" @toggle="onStep(s.key)" />
      </template>
    </TransitionGroup>
    <button v-if="!single && open && steps.length > 1" type="button" class="gfoot" @click="foldGroup">
      <Icon name="up" :size="13" />收起这 {{ steps.length }} 步
    </button>
  </div>
</template>

<style scoped>
.group {
  margin: 2px 0;
}
/* Steps in a group stick under the group's header. */
.group.multi {
  --step-top: 30px;
}
.ghead {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 30px;
}
.group.multi.open > .ghead {
  position: sticky;
  top: 0;
  z-index: 3;
  background: var(--surface);
}
.gtoggle {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  height: 30px;
  padding: 0 8px 0 6px;
  border: 0;
  border-radius: var(--r-s);
  background: none;
  color: var(--text-2);
  font-size: var(--fs-s);
  font-weight: 500;
  cursor: pointer;
  transition: background var(--fast) var(--ease), color var(--fast) var(--ease);
}
.gtoggle:hover {
  background: var(--hover);
  color: var(--text);
}
.gico {
  display: inline-grid;
  place-items: center;
  width: 18px;
  height: 18px;
  color: var(--text-3);
}
.chev {
  color: var(--text-3);
  transition: transform var(--slow) var(--ease);
}
.open > .ghead .chev {
  transform: rotate(90deg);
}
.grow {
  flex: 1;
}
.small {
  font-size: var(--fs-xs);
}
.spin {
  width: 13px;
  height: 13px;
  border: 1.6px solid var(--press);
  border-top-color: var(--accent);
  border-radius: 50%;
  animation: spin 0.7s linear infinite;
}
/* Steps under a header hang off a thin rule, like a timeline. */
.group.multi .gbody {
  margin-left: 14px;
  padding-left: 8px;
  border-left: 1.5px solid var(--line);
}
.group.multi:not(.open) .gbody:empty {
  display: none;
}
.gfoot {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 28px;
  margin: 2px 0 0 14px;
  padding: 0 10px;
  border: 0;
  border-radius: var(--r-full);
  background: none;
  color: var(--text-3);
  font-size: var(--fs-xs);
  cursor: pointer;
  transition: background var(--fast) var(--ease), color var(--fast) var(--ease);
}
.gfoot:hover {
  background: var(--hover);
  color: var(--text);
}
.step-enter-active {
  transition: opacity var(--enter) var(--ease-out), transform var(--enter) var(--ease-out);
}
.step-leave-active {
  transition: opacity var(--fast) var(--ease);
}
.step-enter-from {
  opacity: 0;
  transform: translateY(-4px);
}
.step-leave-to {
  opacity: 0;
}
@media (max-width: 640px) {
  .group.multi {
    --step-top: 44px;
  }
  .ghead,
  .gtoggle {
    height: 44px;
  }
  .gfoot {
    height: 44px;
  }
  .small {
    min-height: 44px;
  }
}
</style>
