<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from "vue";
import { useDialogFocus } from "../../composables/useDialogFocus";
import { useChatStore } from "../../stores/chat";
import { useUiStore } from "../../stores/ui";
import { useWorkspaceStore } from "../../stores/workspace";
import Icon from "../../ui/Icon.vue";
import { resizeDelta } from "../../utils/dialogFocus";
import { fmtSessionUsageLine, sessionUsage } from "../../utils/toolSteps";
import BrandMark from "../BrandMark.vue";
import ModeSwitch from "../ModeSwitch.vue";
import ChatThread from "./ChatThread.vue";
import SessionsPane from "./SessionsPane.vue";
import SetupGuide from "./SetupGuide.vue";
import Workspace from "./Workspace.vue";

const chat = useChatStore();
const ws = useWorkspaceStore();
const ui = useUiStore();
/** Chat or the session list; in the ui store so the phone drawer can open the list. */
const view = computed({
  get: () => ui.agentView,
  set: (v) => (ui.agentView = v),
});
const setupOpen = ref(false);
const dragging = ref(false);
const thread = ref<InstanceType<typeof ChatThread> | null>(null);
const setupBox = ref<HTMLElement | null>(null);
useDialogFocus(
  () => setupOpen.value,
  setupBox,
  () => (setupOpen.value = false),
);
const isMac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);

const title = computed(() => (chat.currentId ? chat.sessions.find((s) => s.id === chat.currentId)?.title || "新对话" : ""));
const docked = computed(() => !ws.narrow && ws.open);
/** This session's token total, beside its title (hover for the split). */
const usage = computed(() => (chat.currentId ? sessionUsage(chat.items) : null));
const usageText = computed(() => {
  const parts: string[] = [];
  if (usage.value) parts.push(fmtSessionUsageLine(usage.value));
  const w = chat.contextWindow;
  const p = chat.lastPromptTokens;
  if (w > 0 && p > 0) parts.push(`上下文 ${Math.round((p / w) * 100)}%`);
  return parts.join(" · ");
});
const usageTip = computed(() => {
  const u = usage.value;
  if (!u) return usageText.value;
  return `${fmtSessionUsageLine(u)} · 共 ${u.turns} 轮`;
});

function newChat() {
  chat.startNew();
  view.value = "chat";
  void nextTick(() => thread.value?.focus());
}
async function pick(id: string) {
  view.value = "chat";
  if (id !== chat.currentId) await chat.open(id).catch(() => {});
}

/* ---- drag the gap between the panels ---- */
let startX = 0;
let startW = 0;
function onMove(e: PointerEvent) {
  ws.setWidth(startW + (startX - e.clientX));
}
function onUp() {
  dragging.value = false;
  window.removeEventListener("pointermove", onMove);
  window.removeEventListener("pointerup", onUp);
}
function startResize(e: PointerEvent) {
  e.preventDefault();
  startX = e.clientX;
  startW = ws.width;
  dragging.value = true;
  window.addEventListener("pointermove", onMove);
  window.addEventListener("pointerup", onUp);
}

/** ← / → on the focused divider resize the workspace (F13). */
function onHandleKey(e: KeyboardEvent) {
  const d = resizeDelta(e.key, e.shiftKey);
  if (!d) return;
  e.preventDefault();
  ws.setWidth(ws.width + d);
}

function onKey(e: KeyboardEvent) {
  if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "n") {
    e.preventDefault();
    newChat();
  }
}

let mq: MediaQueryList | undefined;
function onMq() {
  ws.narrow = !!mq?.matches;
  if (!ws.narrow) ws.drawer = false;
}
onMounted(() => {
  mq = window.matchMedia("(max-width: 900px)");
  mq.addEventListener("change", onMq);
  onMq();
  window.addEventListener("keydown", onKey);
  void ws.load();
  void chat.refreshConfig();
  void chat.loadTools();
  void chat.refreshSessions().catch(() => {});
  void chat.restore();
});
onBeforeUnmount(() => {
  // Back in Agent mode it opens on the conversation, as before the view moved into the ui store.
  ui.agentView = "chat";
  mq?.removeEventListener("change", onMq);
  window.removeEventListener("keydown", onKey);
  onUp();
});
</script>

<template>
  <div class="agent" :class="{ docked, dragging }" :style="{ '--ws-w': `${ws.width}px` }">
    <section class="stage">
      <header class="top" data-tauri-drag-region>
        <div class="left" data-tauri-drag-region>
          <div class="brand"><BrandMark /><span>Open<b>Tone</b></span></div>
          <ModeSwitch class="ms" />
          <ModeSwitch class="ms-compact" compact />
          <span class="phone-title ellipsis">{{ view === "sessions" ? "全部会话" : title || "新对话" }}</span>
        </div>
        <div class="right">
          <button v-if="chat.model" type="button" class="model" title="模型设置" @click="setupOpen = true">
            <i class="live" :class="{ on: chat.configured }" />
            <span class="ellipsis">{{ chat.model }}</span>
          </button>
          <button type="button" class="cap new" :title="`新对话（${isMac ? '⌘' : 'Ctrl+'}N）`" @click="newChat">
            <Icon name="compose" :size="15" /><span>新对话</span>
          </button>
          <button type="button" class="icon-btn ws-btn" :class="{ on: ws.visible }" :title="ws.visible ? '收起音乐区' : '打开音乐区'" aria-label="音乐区" @click="ws.toggle()">
            <Icon name="panel" />
            <i v-if="ws.unseen && !ws.visible" class="unseen" />
          </button>
        </div>
      </header>
      <div class="tabrow">
        <nav class="tabs" role="tablist" aria-label="对话与会话">
          <button type="button" role="tab" :aria-selected="view === 'chat'" :class="{ on: view === 'chat' }" @click="view = 'chat'">对话</button>
          <button type="button" role="tab" :aria-selected="view === 'sessions'" :class="{ on: view === 'sessions' }" @click="view = 'sessions'">
            会话<span v-if="chat.sessions.length" class="cnt num">{{ chat.sessions.length }}</span>
          </button>
        </nav>
        <Transition name="title">
          <span v-if="view === 'chat' && title" :key="chat.currentId" class="subtitle ellipsis"
            >{{ title }}<span v-if="usageText" class="usage num" :title="usageTip"> · {{ usageText }}</span></span
          >
        </Transition>
      </div>
      <div class="body">
        <Transition name="view" mode="out-in">
          <KeepAlive>
            <ChatThread v-if="view === 'chat'" ref="thread" @setup="setupOpen = true" />
            <SessionsPane v-else @pick="pick" @new="newChat" />
          </KeepAlive>
        </Transition>
      </div>
    </section>
    <div
      v-if="!ws.narrow"
      class="handle"
      :class="{ off: !ws.open }"
      role="separator"
      aria-orientation="vertical"
      aria-label="调整音乐区宽度"
      :aria-valuenow="ws.width"
      :tabindex="ws.open ? 0 : -1"
      title="拖动或用 ← → 调整宽度，双击恢复"
      @pointerdown="startResize"
      @keydown="onHandleKey"
      @dblclick="ws.setWidth(380)"
    />
    <Workspace />
    <Teleport to="body">
      <Transition name="dlg">
        <div v-if="setupOpen" class="scrim agent-scope" @click.self="setupOpen = false">
          <div ref="setupBox" class="dialog setup" role="dialog" aria-modal="true" aria-label="模型设置" tabindex="-1">
            <header class="dlg-head">
              <h2>模型设置</h2>
              <button type="button" class="icon-btn" aria-label="关闭" @click="setupOpen = false"><Icon name="x" /></button>
            </header>
            <SetupGuide compact @done="setupOpen = false" />
          </div>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<style scoped>
/* Window ground, then two panels with a gap: the conversation and the workspace. */
.agent {
  --ws-col: 0px;
  display: grid;
  grid-template-columns: minmax(0, 1fr) var(--ag-gap) var(--ws-col);
  height: 100%;
  min-height: 0;
  padding: var(--ag-gap) var(--ag-gap) 0;
  background: var(--ag-bg);
  transition: grid-template-columns var(--enter) var(--ease-out);
}
.agent.docked {
  --ws-col: var(--ws-w);
}
.agent:not(.docked) {
  grid-template-columns: minmax(0, 1fr) 0 0;
}
.agent.dragging {
  transition: none;
  cursor: col-resize;
  user-select: none;
}
.stage {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  border-radius: var(--ag-r-panel) var(--ag-r-panel) 0 0;
  background: var(--ag-panel);
  overflow: hidden;
}
.top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  height: var(--topbar-h);
  padding: 0 12px 0 18px;
}
.left,
.right {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
}
.right {
  gap: 6px;
}
.brand {
  display: flex;
  align-items: center;
  gap: 7px;
  font: 500 15px/1 var(--font-display);
  white-space: nowrap;
}
.brand :deep(svg) {
  width: 22px;
  height: 22px;
  color: var(--ag-text);
}
.brand b {
  font-weight: 600;
}
.ms {
  width: 164px;
}
.ms-compact {
  display: none;
}
/* Underline tabs on a full-width hairline. */
.tabrow {
  display: flex;
  align-items: flex-end;
  gap: 16px;
  width: 100%;
  max-width: calc(var(--chat-w) + 48px);
  margin: 0 auto;
  padding: 0 24px;
}
.tabs {
  display: flex;
  gap: 4px;
  flex: none;
}
.tabrow::after {
  content: none;
}
.tabrow {
  border-bottom: var(--border-w) solid var(--ag-line);
}
.tabs button {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 38px;
  padding: 0 10px;
  border: 0;
  background: none;
  color: var(--ag-text-2);
  font-size: var(--fs-m);
  cursor: pointer;
  transition: color var(--fast) var(--ease);
}
.tabs button::after {
  content: "";
  position: absolute;
  left: 8px;
  right: 8px;
  bottom: -1px;
  height: 2px;
  border-radius: 2px;
  background: var(--ag-text);
  transform: scaleX(0);
  transition: transform var(--enter) var(--ease-out);
}
.tabs button:hover,
.tabs button.on {
  color: var(--ag-text);
}
.tabs button.on::after {
  transform: scaleX(1);
}
.cnt {
  color: var(--ag-text-3);
  font-size: var(--fs-xs);
}
.subtitle {
  flex: 1;
  min-width: 0;
  padding-bottom: 10px;
  color: var(--ag-text-3);
  font-size: var(--fs-xs);
  text-align: right;
}
.usage {
  cursor: default;
}
.model {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  max-width: 200px;
  height: 30px;
  padding: 0 12px;
  border: 0;
  border-radius: var(--r-full);
  background: var(--ag-btn2-bg);
  color: var(--ag-text-2);
  font: 12px var(--font-num);
  cursor: pointer;
  transition: background var(--fast) var(--ease), color var(--fast) var(--ease);
}
.model:hover {
  background: var(--ag-btn2-hover);
  color: var(--ag-text);
}
.live {
  flex: none;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--ag-text-3);
}
.live.on {
  background: var(--ok);
}
.ws-btn {
  position: relative;
  border-radius: var(--r-full);
}
.ws-btn.on {
  color: var(--ag-text);
  background: var(--ag-select);
}
.unseen {
  position: absolute;
  top: 5px;
  right: 5px;
  width: 7px;
  height: 7px;
  border: 1.5px solid var(--ag-panel);
  border-radius: 50%;
  background: var(--accent);
}
.body {
  position: relative;
  flex: 1;
  min-height: 0;
}
.body > * {
  height: 100%;
}
/* The gap between the panels is the drag handle. */
.handle {
  position: relative;
  z-index: 5;
  cursor: col-resize;
}
.handle::after {
  content: "";
  position: absolute;
  top: 40%;
  left: 50%;
  width: 3px;
  height: 36px;
  border-radius: 3px;
  background: var(--ag-line);
  transform: translateX(-50%);
  opacity: 0;
  transition: opacity var(--fast) var(--ease), background var(--fast) var(--ease);
}
.handle:hover::after,
.handle:focus-visible::after,
.dragging .handle::after {
  opacity: 1;
  background: var(--ag-text-3);
}
.handle.off {
  pointer-events: none;
}
.view-enter-active,
.view-leave-active {
  transition: opacity var(--slow) var(--ease), transform var(--slow) var(--ease);
}
.view-enter-from {
  opacity: 0;
  transform: translateY(4px);
}
.view-leave-to {
  opacity: 0;
}
.title-enter-active,
.title-leave-active {
  transition: opacity var(--slow) var(--ease);
}
.title-enter-from,
.title-leave-to {
  opacity: 0;
}
.setup {
  width: min(600px, calc(100vw - 32px));
  padding: 24px;
  border-radius: var(--ag-r-card);
  background: var(--ag-panel);
}
.dlg-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 14px;
}
.dlg-head h2 {
  margin: 0;
  font-weight: 500;
}
.dlg-enter-active,
.dlg-leave-active {
  transition: opacity var(--slow) var(--ease);
}
.dlg-enter-from,
.dlg-leave-to {
  opacity: 0;
}
@media (max-width: 1100px) {
  .brand span {
    display: none;
  }
  .model {
    max-width: 130px;
  }
}
@media (max-width: 900px) {
  .agent,
  .agent:not(.docked) {
    grid-template-columns: minmax(0, 1fr);
  }
  .new span {
    display: none;
  }
  .new {
    width: 34px;
    padding: 0;
  }
  .ms {
    display: none;
  }
  .ms-compact {
    display: grid;
  }
}
/* Phone: Fastctx's conversation page. The menu button (App.vue) sits at the head's left, then the
   conversation's title; sessions and the App pages are in the drawer, so no mode switch or tabs. */
.phone-title {
  display: none;
}
@media (max-width: 640px) {
  .agent {
    padding: 0;
  }
  .stage {
    border-radius: 0;
    background: var(--bg);
  }
  .top {
    height: auto;
    min-height: calc(52px + var(--safe-top));
    padding: var(--safe-top) 6px 0 60px;
    gap: 6px;
    border: 0;
  }
  .left {
    min-width: 0;
    flex: 1;
  }
  .brand,
  .model,
  .subtitle,
  .ms-compact,
  .tabrow {
    display: none;
  }
  .phone-title {
    display: block;
    min-width: 0;
    font: 600 18px / 1.3 var(--font-display);
    color: var(--text);
  }
  .new {
    width: 44px;
    border-radius: var(--r-m);
    background: none;
  }
  .right {
    gap: 0;
  }
}
</style>
