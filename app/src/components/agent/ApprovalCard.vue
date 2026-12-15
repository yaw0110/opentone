<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { useChatStore } from "../../stores/chat";
import Icon from "../../ui/Icon.vue";
import { riskLabel, toolAction, type ToolItem } from "../../utils/agentStream";
import { approvalSender } from "../../utils/approvalSend";
import { REF_TOOLS, refCount, songPicks } from "../../utils/resultView";

const props = defineProps<{ step: ToolItem; primary?: boolean }>();
const chat = useChatStore();
const sent = ref<"" | "allow" | "deny">("");
const failed = ref(false);
const showArgs = ref(false);
const risk = computed(() => props.step.risk || "write");
/** The songs this call would touch, by name, so 「允许」 is not a blind click. */
const picks = computed(() => (REF_TOOLS.has(props.step.name) ? songPicks(chat.songs[props.step.key] ?? undefined, 5) : { lines: [], more: 0 }));
const pickTotal = computed(() => refCount(props.step.arguments));
const isMac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);

const sender = approvalSender({
  send: (allow) => chat.approve(props.step.key, allow),
  stillPending: () => props.step.phase === "approval",
  onChange: (s) => {
    sent.value = s.sent;
    failed.value = s.failed;
  },
});
watch(
  () => props.step.phase,
  (p) => {
    if (p !== "approval") sender.settled();
  },
);
onBeforeUnmount(() => sender.dispose());
function answer(allow: boolean) {
  return sender.answer(allow);
}
defineExpose({ answer });
</script>

<template>
  <div class="approval" :class="risk" role="group" aria-label="需要你确认">
    <div class="head">
      <Icon name="shield" :size="16" class="ico" />
      <span class="title">需要你确认</span>
      <span class="pill" :class="{ danger: risk === 'destructive' }">{{ riskLabel(risk) || "修改" }}</span>
    </div>
    <p class="what">{{ step.summary || toolAction(step.name) }}</p>
    <ol v-if="picks.lines.length" class="songs">
      <li v-for="(l, i) in picks.lines" :key="i">{{ l }}</li>
      <li v-if="picks.more" class="faint">等 {{ pickTotal }} 首</li>
    </ol>
    <button type="button" class="link args-btn" @click="showArgs = !showArgs">
      {{ toolAction(step.name) }} · <code>{{ step.name }}</code> {{ showArgs ? "收起参数" : "查看参数" }}
    </button>
    <pre v-if="showArgs" class="json">{{ JSON.stringify(step.arguments, null, 2) }}</pre>
    <div class="actions">
      <button type="button" class="cap primary" :disabled="!!sent" @click="answer(true)">
        <span v-if="sent === 'allow'" class="spin" />允许
        <kbd v-if="primary && !sent">{{ isMac ? "⌘" : "Ctrl" }} ↵</kbd>
      </button>
      <button type="button" class="cap" :disabled="!!sent" @click="answer(false)">拒绝</button>
      <span v-if="failed" class="unsent" role="status">没有送达，重试</span>
    </div>
  </div>
</template>

<style scoped>
.approval {
  position: relative;
  margin: 6px 0 8px;
  padding: 18px 20px 18px 22px;
  border-radius: var(--ag-r-card);
  background: var(--ag-card);
  overflow: hidden;
  animation: rise var(--enter) var(--ease-out);
}
/* risk colour bar */
.approval::before {
  content: "";
  position: absolute;
  inset: 0 auto 0 0;
  width: 3px;
  background: var(--warn);
}
.approval.destructive::before {
  background: var(--danger);
}
.head {
  display: flex;
  align-items: center;
  gap: 8px;
}
.ico {
  color: var(--warn);
}
.destructive .ico {
  color: var(--danger);
}
.title {
  font-weight: 600;
}
.what {
  margin: 10px 0 4px;
  font-size: var(--fs-m);
  font-weight: 500;
  line-height: 1.5;
  user-select: text;
}
.songs {
  display: grid;
  gap: 1px;
  margin: 2px 0 6px;
  padding-left: 18px;
  color: var(--text-2);
  font-size: var(--fs-s);
  user-select: text;
}
.songs .faint {
  list-style: none;
  margin-left: -18px;
}
.args-btn {
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.args-btn code {
  font-family: var(--font-num);
}
.json {
  max-height: 200px;
  margin: 8px 0 0;
  padding: 8px 10px;
  overflow: auto;
  border-radius: var(--r-s);
  background: var(--ag-bg);
  color: var(--text-2);
  font: 12px/1.55 var(--font-num);
  white-space: pre-wrap;
}
.actions {
  display: flex;
  gap: 8px;
  margin-top: 12px;
}
.unsent {
  align-self: center;
  color: var(--warn);
  font-size: 12px;
}
.actions .btn {
  min-width: 76px;
}
kbd {
  padding: 0 4px;
  border-radius: 4px;
  background: color-mix(in srgb, var(--ag-btn-fg) 16%, transparent);
  font: 500 11px/16px var(--font);
}
.spin {
  width: 12px;
  height: 12px;
  border: 1.6px solid color-mix(in srgb, var(--ag-btn-fg) 40%, transparent);
  border-top-color: var(--ag-btn-fg);
  border-radius: 50%;
  animation: spin 0.7s linear infinite;
}
@keyframes rise {
  from {
    opacity: 0;
    transform: translateY(6px);
  }
}
</style>
