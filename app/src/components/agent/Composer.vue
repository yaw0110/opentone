<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useChatStore } from "../../stores/chat";
import { toast } from "../../stores/toast";
import Icon from "../../ui/Icon.vue";
import { APPROVAL_OPTIONS, type ApprovalMode } from "../../utils/agentConfigForm";
import { appendReturned, isSendKey } from "../../utils/composer";
import ToolsPanel from "./ToolsPanel.vue";

const chat = useChatStore();
const draft = defineModel<string>({ default: "" });
const box = ref<HTMLTextAreaElement | null>(null);
const root = ref<HTMLElement | null>(null);
const composing = ref(false);
const menu = ref<"" | "tools" | "mode">("");
const MAX_H = 220;

const mode = computed(() => APPROVAL_OPTIONS.find((o) => o.id === chat.approval) ?? APPROVAL_OPTIONS[1]!);
// A running turn does not block sending: the message waits for the assistant's next step (H1c).
const canSend = computed(() => !!draft.value.trim() && chat.configured !== false);
const placeholder = computed(() => {
  if (chat.awaiting) return "等待你确认上面的操作…";
  if (chat.running) return "补充或改方向，助手会在下一步看到；Esc 停止";
  return "想听什么、想整理什么，直接说";
});
const isMac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);

function grow() {
  const el = box.value;
  if (!el) return;
  el.style.height = "auto";
  el.style.height = `${Math.min(el.scrollHeight, MAX_H)}px`;
  el.style.overflowY = el.scrollHeight > MAX_H ? "auto" : "hidden";
}
watch(draft, () => void nextTick(grow));

async function submit() {
  if (!canSend.value) return;
  const text = draft.value;
  draft.value = "";
  focus();
  // Not sent: give the text back unless the user already typed something new (F8).
  if (!(await chat.send(text)) && !draft.value) draft.value = text;
}
/** Take the waiting message back into the box (above anything typed since). */
async function withdraw() {
  const text = await chat.withdraw();
  if (!text) return;
  draft.value = draft.value.trim() ? `${text}\n${draft.value}` : text;
  focus();
}
// The turn was stopped while input waited: that input comes back here, after anything typed since.
watch(
  () => chat.returnedText,
  (text) => {
    if (!text) return;
    draft.value = appendReturned(draft.value, text);
    chat.returnedText = "";
    focus();
  },
  { immediate: true },
);
function onKey(e: KeyboardEvent) {
  if (!isSendKey(e, composing.value)) return;
  e.preventDefault();
  void submit();
}
function focus() {
  box.value?.focus();
}
async function pickMode(m: ApprovalMode) {
  menu.value = "";
  try {
    await chat.setApproval(m);
  } catch {
    toast("没能切换审批模式", { kind: "error" });
  }
}
function onDoc(e: PointerEvent) {
  if (menu.value && root.value && !root.value.contains(e.target as Node)) menu.value = "";
}
function onEsc(e: KeyboardEvent) {
  if (e.key === "Escape" && menu.value) {
    menu.value = "";
    e.stopPropagation();
  }
}
onMounted(() => {
  grow();
  document.addEventListener("pointerdown", onDoc);
  document.addEventListener("keydown", onEsc, true);
});
onBeforeUnmount(() => {
  document.removeEventListener("pointerdown", onDoc);
  document.removeEventListener("keydown", onEsc, true);
});
defineExpose({ focus });
</script>

<template>
  <form ref="root" class="composer" :class="{ busy: chat.running }" @submit.prevent="submit">
    <Transition name="pop">
      <ToolsPanel v-if="menu === 'tools'" class="float" @close="menu = ''" />
    </Transition>
    <Transition name="pop">
      <div v-if="menu === 'mode'" class="float modes" role="menu" aria-label="审批模式">
        <button
          v-for="o in APPROVAL_OPTIONS"
          :key="o.id"
          type="button"
          role="menuitemradio"
          :aria-checked="chat.approval === o.id"
          class="mode-item"
          :class="{ on: chat.approval === o.id }"
          @click="pickMode(o.id)"
        >
          <span class="mode-name">{{ o.label }}<Icon v-if="chat.approval === o.id" name="check" :size="14" /></span>
          <span class="mode-note">{{ o.note }}</span>
        </button>
      </div>
    </Transition>
    <div v-if="chat.queuedText" class="queued" role="status">
      <p class="q-body">
        <span class="q-text">待发送：{{ chat.queuedText }}</span>
        <span class="q-note">（助手会在下一步看到）</span>
      </p>
      <button type="button" class="q-undo" @click="withdraw">撤回</button>
    </div>
    <textarea
      ref="box"
      v-model="draft"
      rows="1"
      :placeholder="placeholder"
      aria-label="消息"
      @keydown="onKey"
      @compositionstart="composing = true"
      @compositionend="composing = false"
      @input="grow"
    />
    <div class="bar">
      <button type="button" class="chip-btn" :class="{ on: menu === 'tools' }" title="查看助手能用的工具" @click="menu = menu === 'tools' ? '' : 'tools'">
        <Icon name="tools" :size="15" /><span>工具</span><span v-if="chat.tools.length" class="cnt num">{{ chat.tools.length }}</span>
      </button>
      <button type="button" class="chip-btn" :class="{ on: menu === 'mode', ro: chat.approval === 'readonly', auto: chat.approval === 'auto' }" title="审批模式" @click="menu = menu === 'mode' ? '' : 'mode'">
        <Icon name="shield" :size="15" /><span>{{ mode.label }}</span><Icon name="down" :size="12" class="caret" />
      </button>
      <span class="grow" />
      <span class="keys">{{ chat.running ? "Enter 补充 · Esc 停止" : `Enter 发送 · Shift+Enter 换行 · ${isMac ? "⌘" : "Ctrl+"}N 新对话` }}</span>
      <Transition name="swap" mode="out-in">
        <span :key="chat.running ? 'run' : 'idle'" class="btns">
          <button v-if="!chat.running || draft.trim()" type="submit" class="send" :disabled="!canSend" :title="chat.running ? '补充（Enter）' : '发送（Enter）'" :aria-label="chat.running ? '补充' : '发送'">
            <Icon name="up" :size="16" />
          </button>
          <button v-if="chat.running" type="button" class="send stop" title="停止（Esc）" aria-label="停止" @click="chat.cancel()">
            <Icon name="stop" :size="14" filled />
          </button>
        </span>
      </Transition>
    </div>
  </form>
</template>

<style scoped>
.composer {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 12px 10px 8px 16px;
  border: var(--field-line-w) solid var(--ag-line);
  border-radius: var(--ag-r-card);
  background: var(--ag-card);
  box-shadow: var(--float-shadow);
  transition: border-color var(--fast) var(--ease);
}
.composer:focus-within {
  border-color: color-mix(in srgb, var(--ag-text) 22%, transparent);
}
textarea {
  width: 100%;
  min-height: 24px;
  max-height: 220px;
  padding: 2px 0;
  border: 0;
  outline: none;
  resize: none;
  overflow-y: hidden;
  background: none;
  font-size: var(--fs-chat);
  line-height: 1.6;
}
textarea::placeholder {
  color: var(--text-3);
}
.bar {
  display: flex;
  align-items: center;
  gap: 4px;
}
.btns {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
/* What was sent during the turn and the assistant has not seen yet. */
.queued {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 6px 6px 6px 10px;
  border-radius: var(--r-s);
  background: var(--ag-select);
  color: var(--text-2);
  font-size: var(--fs-xs);
  line-height: 1.5;
}
.q-body {
  flex: 1;
  min-width: 0;
  margin: 0;
}
.q-text {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  color: var(--text);
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
.q-note {
  color: var(--text-3);
}
.q-undo {
  flex: none;
  height: 24px;
  padding: 0 10px;
  border: 0;
  border-radius: var(--r-full);
  background: none;
  color: var(--text-2);
  font-size: var(--fs-xs);
  font-weight: 500;
  cursor: pointer;
}
.q-undo:hover {
  background: var(--hover);
  color: var(--text);
}
.q-undo:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 1px;
}
.grow {
  flex: 1;
}
.chip-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 28px;
  padding: 0 9px;
  border: var(--border-w) solid transparent;
  border-radius: var(--r-full);
  background: none;
  color: var(--text-2);
  font-size: var(--fs-xs);
  font-weight: 500;
  cursor: pointer;
  transition: background var(--fast) var(--ease), color var(--fast) var(--ease);
}
.chip-btn:hover,
.chip-btn.on {
  background: var(--ag-select);
  color: var(--text);
}
.chip-btn.ro {
  color: var(--ok);
}
.chip-btn.auto {
  color: var(--warn);
}
.cnt {
  color: var(--text-3);
}
.keys {
  margin-right: 6px;
  color: var(--text-3);
  font-size: 11px;
  white-space: nowrap;
}
@media (max-width: 760px) {
  .keys {
    display: none;
  }
}
.caret {
  opacity: 0.6;
}
.send {
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  border: 0;
  border-radius: var(--r-full);
  background: var(--ag-btn-bg);
  color: var(--ag-btn-fg);
  cursor: pointer;
  transition: background var(--fast) var(--ease), opacity var(--fast) var(--ease), transform var(--fast) var(--ease);
}
.send:hover {
  background: var(--ag-btn-hover);
}
.send:active {
  transform: scale(0.94);
}
.send:disabled {
  background: var(--ag-btn2-bg);
  color: var(--text-3);
  cursor: default;
}
.float {
  position: absolute;
  bottom: calc(100% + 8px);
  left: 0;
  z-index: 20;
}
.modes {
  width: 300px;
  padding: 4px;
  border-radius: var(--ag-r-card);
  background: var(--ag-card);
  box-shadow: var(--shadow);
}
.mode-item {
  display: grid;
  gap: 2px;
  width: 100%;
  padding: 8px 10px;
  border: 0;
  border-radius: var(--r-s);
  background: none;
  text-align: left;
  cursor: pointer;
}
.mode-item:hover {
  background: var(--hover);
}
.mode-name {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-weight: 500;
}
.mode-item.on {
  background: var(--ag-select);
}
.mode-note {
  color: var(--text-2);
  font-size: var(--fs-xs);
  line-height: 1.45;
}
.pop-enter-active,
.pop-leave-active {
  transition: opacity var(--slow) var(--ease-out), transform var(--slow) var(--ease-out);
}
.pop-enter-from,
.pop-leave-to {
  opacity: 0;
  transform: translateY(6px) scale(0.98);
}
.swap-enter-active,
.swap-leave-active {
  transition: opacity var(--fast) var(--ease), transform var(--fast) var(--ease);
}
.swap-enter-from,
.swap-leave-to {
  opacity: 0;
  transform: scale(0.8);
}
@media (max-width: 640px) {
  .q-undo {
    height: 36px;
    padding: 0 12px;
  }
  .chip-btn {
    height: 36px;
  }
  .chip-btn span:not(.cnt) {
    max-width: 4em;
  }
  .send {
    width: 40px;
    height: 40px;
  }
  .modes {
    width: min(300px, calc(100vw - 24px));
  }
}
</style>
