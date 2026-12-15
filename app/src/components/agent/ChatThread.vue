<script setup lang="ts">
import { computed, nextTick, onActivated, onBeforeUnmount, onDeactivated, onMounted, ref, watch } from "vue";
import { CODE_DISCONNECTED, useChatStore } from "../../stores/chat";
import Icon from "../../ui/Icon.vue";
import { needsModelSettings, type ToolItem } from "../../utils/agentStream";
import { threadShortcut } from "../../utils/composer";
import { buildBlocks, continueBlockKey, fmtAttempt, fmtRetries, fmtUsage, isThinking, skippedText, type Block } from "../../utils/toolSteps";
import Composer from "./Composer.vue";
import MdText from "./MdText.vue";
import SetupGuide from "./SetupGuide.vue";
import SongsCard from "./SongsCard.vue";
import StepGroup from "./StepGroup.vue";

const emit = defineEmits<{ setup: [] }>();
const chat = useChatStore();
const scroller = ref<HTMLElement | null>(null);
const col = ref<HTMLElement | null>(null);
const composer = ref<InstanceType<typeof Composer> | null>(null);
const draft = ref("");
const away = ref(false);

const EXAMPLES: { label: string; icon: "search" | "heart" | "chart" | "download"; items: string[] }[] = [
  { label: "找歌", icon: "search", items: ["找几首适合写代码时听的歌", "周杰伦有哪些冷门但好听的歌"] },
  { label: "整理歌单", icon: "heart", items: ["把周杰伦的晴天、七里香、稻香建成一个歌单", "我的歌单里有没有重复的歌"] },
  { label: "榜单", icon: "chart", items: ["热歌榜前十是什么", "看看最近的飙升榜，挑几首放"] },
  { label: "下载", icon: "download", items: ["下载「我的歌单」里的前 5 首", "最近的下载有失败的吗"] },
];

const blocks = computed(() => buildBlocks(chat.items, chat.running));
const thinking = computed(() => isThinking(chat.items, chat.running));
const firstApproval = computed(() => (chat.items.find((it) => it.kind === "tool" && it.phase === "approval") as ToolItem | undefined)?.key ?? "");
const empty = computed(() => !chat.items.length && !chat.loading);

/** The note of the last turn when it stopped short and nothing runs: its 「继续」 button shows only there (H1c). */
const continueKey = computed(() => (chat.running || chat.configured === false ? "" : continueBlockKey(blocks.value)));
function goOn() {
  void chat.send("继续");
}

/** v-memo keys: a block re-renders only when its own data changed. */
function memoOf(b: Block): unknown[] {
  switch (b.kind) {
    case "user":
      return [b.item];
    case "assistant":
      return [b.item, b.streaming];
    case "steps":
      return [...b.steps, firstApproval.value];
    case "songs":
      return [b.step];
    case "error":
      return [b.item, chat.running];
    case "footer":
      return [b.steps, b.usage?.total_tokens, b.attempts?.length ?? 0];
    case "stopped":
      return [b.key, b.reason, continueKey.value === b.key];
    case "skipped":
      return [b.count, b.reason];
    case "compaction":
      return [b.key];
  }
}

function footText(b: Extract<Block, { kind: "footer" }>) {
  return [b.steps ? `${b.steps} 步` : "", fmtUsage(b.usage)].filter(Boolean).join(" · ");
}

/* ---- scrolling: follow the bottom unless the user scrolled up ---- */
function onScroll() {
  const el = scroller.value;
  if (!el) return;
  away.value = el.scrollHeight - el.scrollTop - el.clientHeight > 120;
}
function toBottom(smooth = false) {
  const el = scroller.value;
  if (!el) return;
  away.value = false;
  el.scrollTo({ top: el.scrollHeight, behavior: smooth ? "smooth" : "auto" });
}
/** A step or card is folding with its header kept in place: do not chase the bottom meanwhile. */
let holdUntil = 0;
function hold() {
  holdUntil = Date.now() + 800;
}
let ro: ResizeObserver | undefined;
watch(
  () => chat.currentId,
  () => {
    away.value = false;
    void nextTick(() => toBottom());
  },
);

function ask(text: string) {
  draft.value = "";
  void chat.send(text).then((ok) => {
    if (!ok && !draft.value) draft.value = text;
  });
  composer.value?.focus();
}

/** Window shortcuts belong to the visible thread only: KeepAlive keeps this
 *  component alive behind the sessions tab, so the listener follows
 *  activation, not just mounting (S4). */
const active = ref(false);
function onKey(e: KeyboardEvent) {
  const act = threadShortcut(e, {
    active: active.value,
    hasApproval: !!firstApproval.value,
    running: chat.running,
    overlay: !!document.querySelector(".scrim, .ws-scrim"),
  });
  if (act === "approve") {
    e.preventDefault();
    void chat.approve(firstApproval.value, true).catch(() => {});
  } else if (act === "cancel") {
    e.preventDefault();
    void chat.cancel().catch(() => {});
  }
}
function listen(on: boolean) {
  if (on === active.value) return;
  active.value = on;
  if (on) window.addEventListener("keydown", onKey);
  else window.removeEventListener("keydown", onKey);
}

onMounted(() => {
  ro = new ResizeObserver(() => {
    if (!away.value && Date.now() > holdUntil) toBottom();
  });
  if (col.value) ro.observe(col.value);
  listen(true);
  toBottom();
  composer.value?.focus();
});
onActivated(() => listen(true));
onDeactivated(() => listen(false));
onBeforeUnmount(() => {
  ro?.disconnect();
  listen(false);
});
defineExpose({ focus: () => composer.value?.focus() });
</script>

<template>
  <div class="thread">
    <div ref="scroller" class="scroll" data-song-scroll data-chat-scroll @scroll.passive="onScroll" @chat-hold="hold">
      <div ref="col" class="col" :class="{ 'is-empty': empty }">
        <Transition name="fade" mode="out-in">
          <div v-if="empty && chat.configured === false" key="setup" class="empty">
            <SetupGuide />
          </div>
          <div v-else-if="empty && chat.configured" key="hero" class="empty">
            <div class="hero">
              <div class="mark"><Icon name="sparkle" :size="26" /></div>
              <h1>想听点什么？</h1>
              <p class="muted"><span>找歌、整理歌单、看榜单、下载，说一句就行。</span><span>助手改了什么，右边音乐区会马上显示，都能撤销。</span></p>
            </div>
            <div class="examples">
              <section v-for="g in EXAMPLES" :key="g.label" class="ex-group">
                <h4><Icon :name="g.icon" :size="14" />{{ g.label }}</h4>
                <button v-for="t in g.items" :key="t" type="button" class="ex" @click="ask(t)">
                  <span>{{ t }}</span><Icon name="up" :size="14" class="go" />
                </button>
              </section>
            </div>
          </div>
          <div v-else-if="empty" key="wait" class="empty"><div class="spinner" /></div>
          <div v-else-if="chat.loading" key="loading" class="loading" aria-label="正在打开会话">
            <i class="sk r" /><i class="sk l" /><i class="sk l2" />
          </div>
        </Transition>

        <template v-for="b in blocks" :key="b.key">
          <div v-memo="memoOf(b)" class="blk" :class="b.kind">
            <div v-if="b.kind === 'user'" class="bubble">{{ b.item.text }}</div>
            <template v-else-if="b.kind === 'assistant'">
              <MdText :text="b.item.text" :streaming="b.streaming" />
              <p v-if="b.item.cancelled" class="note"><Icon name="stop" :size="12" />已停止</p>
              <p v-if="b.item.failed" class="note bad"><Icon name="alert" :size="12" />{{ b.item.failed.message }}</p>
            </template>
            <StepGroup v-else-if="b.kind === 'steps'" :steps="b.steps" :first-approval="firstApproval" />
            <SongsCard v-else-if="b.kind === 'songs'" :step="b.step" />
            <div v-else-if="b.kind === 'error'" class="err-card" :class="{ soft: b.item.error.code === 'cancelled' }">
              <Icon :name="b.item.error.code === 'cancelled' ? 'stop' : 'alert'" :size="16" class="ico" />
              <div class="err-body">
                <p class="msg">{{ b.item.error.code === "cancelled" ? "已停止这一轮" : b.item.error.message }}</p>
                <p v-if="b.item.error.hint && b.item.error.code !== 'cancelled'" class="muted">{{ b.item.error.hint }}</p>
              </div>
              <div class="err-act">
                <button v-if="needsModelSettings(b.item.error.code) || b.item.error.code.startsWith('model_')" type="button" class="cap sm" @click="emit('setup')">模型设置</button>
                <button v-if="!chat.running && chat.lastUserText" type="button" class="cap sm" @click="chat.retry()"><Icon name="retry" :size="13" />重试</button>
              </div>
            </div>
            <div v-else-if="b.kind === 'stopped'" class="stopped">
              <Icon name="steps" :size="13" />
              <span>{{ b.reason === "limit" ? "这一轮步数用完了，已先停下" : "回复被截断" }}</span>
              <button v-if="continueKey === b.key" type="button" class="cap sm" @click="goOn">继续</button>
            </div>
            <div v-else-if="b.kind === 'footer'" class="foot num">
              <span v-if="footText(b)">{{ footText(b) }}</span>
              <details v-if="b.attempts?.length" class="retries">
                <summary>{{ fmtRetries(b.attempts) }}</summary>
                <ul>
                  <li v-for="(a, i) in b.attempts" :key="i">{{ fmtAttempt(a, i) }}</li>
                </ul>
              </details>
            </div>
            <p v-else-if="b.kind === 'compaction'" class="skipped compaction">已压缩更早的对话</p>
            <p v-else-if="b.kind === 'skipped'" class="skipped"><Icon name="steps" :size="13" />{{ skippedText(b.count, b.reason) }}</p>
          </div>
        </template>

        <Transition name="fade">
          <div v-if="thinking" class="thinking" role="status"><span class="dots"><i /><i /><i /></span>思考中</div>
        </Transition>

        <div v-if="chat.turnError" class="err-card">
          <Icon name="alert" :size="16" class="ico" />
          <div class="err-body">
            <p class="msg">{{ chat.turnError.message }}</p>
            <p v-if="chat.turnError.hint" class="muted">{{ chat.turnError.hint }}</p>
          </div>
          <div class="err-act">
            <button v-if="chat.turnError.code === CODE_DISCONNECTED" type="button" class="cap sm primary" @click="chat.reload()"><Icon name="retry" :size="13" />重新载入</button>
            <button v-else-if="needsModelSettings(chat.turnError.code)" type="button" class="cap sm primary" @click="emit('setup')">设置模型</button>
            <button v-else-if="chat.lastUserText && !chat.unsent" type="button" class="cap sm" @click="chat.retry()"><Icon name="retry" :size="13" />重试</button>
          </div>
        </div>
      </div>
    </div>

    <Transition name="fade">
      <button v-if="away" type="button" class="jump" @click="toBottom(true)"><Icon name="down" :size="14" />回到底部</button>
    </Transition>

    <div class="dock">
      <div class="dock-col">
        <Composer ref="composer" v-model="draft" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.thread {
  position: relative;
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
}
.scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overflow-anchor: none;
  scrollbar-gutter: stable both-edges;
}
.col {
  max-width: var(--chat-w);
  margin: 0 auto;
  padding: 24px 24px 32px;
}
.col.is-empty {
  min-height: 100%;
  display: flex;
  flex-direction: column;
  justify-content: center;
}
.blk {
  animation: msg-in var(--enter) var(--ease-out) both;
}
@keyframes msg-in {
  from {
    opacity: 0;
    transform: translateY(6px);
  }
}
.blk + .blk {
  margin-top: 14px;
}
.blk.steps + .blk.steps,
.blk.assistant + .blk.steps,
.blk.steps + .blk.assistant {
  margin-top: 10px;
}
.blk.songs + .blk.songs {
  margin-top: 12px;
}
.blk.footer {
  margin-top: 6px;
}
/* Calls the step limit cut off: a note, not a failure. */
.skipped {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 2px 0 0 22px;
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.blk.user {
  display: flex;
  justify-content: flex-end;
  margin-top: 28px;
}
.blk.user:first-child {
  margin-top: 0;
}
.bubble {
  max-width: min(80%, 560px);
  padding: 9px 14px;
  border-radius: calc(var(--ag-r-card) + 4px) calc(var(--ag-r-card) + 4px) 6px calc(var(--ag-r-card) + 4px);
  background: var(--bubble);
  font-size: var(--fs-chat);
  line-height: 1.6;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  user-select: text;
}
.note {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  margin-top: 6px;
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.note.bad {
  color: var(--danger);
}
.blk.stopped {
  margin-top: 8px;
}
.stopped {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.foot {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 2px 10px;
  color: var(--text-3);
  font-size: 11px;
  letter-spacing: 0.02em;
}
/* 「重试过 N 次」: quiet, opens to one line per failed try. */
.retries {
  min-width: 0;
}
.retries[open] {
  flex-basis: 100%;
}
.retries summary {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  cursor: pointer;
  list-style: none;
  border-radius: var(--r-s);
}
.retries summary::-webkit-details-marker {
  display: none;
}
.retries summary::before {
  content: "";
  width: 5px;
  height: 5px;
  border-right: 1.5px solid currentColor;
  border-bottom: 1.5px solid currentColor;
  transform: rotate(-45deg);
  transition: transform var(--fast) var(--ease);
}
.retries[open] summary::before {
  transform: rotate(45deg);
}
.retries summary:hover {
  color: var(--text-2);
}
.retries ul {
  margin: 4px 0 0;
  padding: 0 0 0 14px;
  list-style: none;
}
.retries li {
  overflow-wrap: anywhere;
}
.thinking {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 14px;
  color: var(--text-3);
  font-size: var(--fs-s);
}
.dots {
  display: inline-flex;
  gap: 4px;
}
.dots i {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--accent);
  animation: bounce 1.2s var(--ease) infinite;
}
.dots i:nth-child(2) {
  animation-delay: 0.15s;
}
.dots i:nth-child(3) {
  animation-delay: 0.3s;
}
@keyframes bounce {
  0%,
  60%,
  100% {
    opacity: 0.35;
    transform: none;
  }
  30% {
    opacity: 1;
    transform: translateY(-3px);
  }
}
.err-card {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  margin-top: 14px;
  padding: 12px 14px;
  border-radius: var(--ag-r-card);
  background: var(--ag-card);
}
.blk .err-card {
  margin-top: 0;
}
.err-card .ico {
  flex: none;
  margin-top: 2px;
  color: var(--danger);
}
.err-card.soft {
  background: var(--ag-card);
}
.err-card.soft .ico {
  color: var(--text-3);
}
.err-body {
  flex: 1;
  min-width: 0;
  user-select: text;
}
.err-body .muted {
  margin-top: 2px;
  font-size: var(--fs-xs);
}
.err-act {
  display: flex;
  gap: 6px;
}
.empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 28px;
  padding: 24px 0;
}
.hero {
  display: grid;
  justify-items: center;
  gap: 10px;
  max-width: 520px;
  text-align: center;
}
.mark {
  display: grid;
  place-items: center;
  width: 52px;
  height: 52px;
  border-radius: 16px;
  background: var(--ag-card);
  color: var(--ag-text);
  animation: float 5s var(--ease) infinite;
}
@keyframes float {
  50% {
    transform: translateY(-3px);
  }
}
.hero h1 {
  font: 400 var(--fs-hero) / 1.25 var(--font-display);
  letter-spacing: -0.01em;
}
.hero p {
  line-height: 1.7;
}
.hero p span {
  display: block;
}
.examples {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px 16px;
  width: 100%;
}
.ex-group {
  display: grid;
  gap: 6px;
  align-content: start;
}
.ex-group h4 {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 0 0 2px 4px;
  color: var(--text-3);
  font-size: var(--fs-xs);
  font-weight: 600;
}
.ex {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 44px;
  padding: 10px 14px;
  border: 0;
  border-radius: var(--ag-r-card);
  background: var(--ag-card);
  color: var(--text);
  text-align: left;
  cursor: pointer;
  transition: border-color var(--fast) var(--ease), background var(--fast) var(--ease), transform var(--fast) var(--ease);
}
.ex span {
  flex: 1;
  min-width: 0;
}
.ex .go {
  flex: none;
  color: var(--text-3);
  opacity: 0;
  transform: translateY(2px);
  transition: opacity var(--fast) var(--ease), transform var(--fast) var(--ease);
}
.ex:hover {
  background: var(--ag-select);
}
.ex:hover .go {
  opacity: 1;
  transform: none;
  color: var(--ag-text);
}
.ex:active {
  transform: scale(0.99);
}
.loading {
  display: grid;
  gap: 14px;
  padding-top: 8px;
}
.sk {
  display: block;
  height: 38px;
  border-radius: var(--r-l);
  background: linear-gradient(90deg, var(--hover) 0%, var(--press) 50%, var(--hover) 100%) 0 0 / 200% 100%;
  animation: shimmer 1.4s linear infinite;
}
.sk.r {
  width: 40%;
  margin-left: auto;
}
.sk.l {
  width: 85%;
  height: 64px;
}
.sk.l2 {
  width: 60%;
}
@keyframes shimmer {
  to {
    background-position: -200% 0;
  }
}
.jump {
  position: absolute;
  left: 50%;
  bottom: calc(var(--dock-h, 120px));
  z-index: 3;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 30px;
  padding: 0 12px;
  border: 0;
  border-radius: var(--r-full);
  background: var(--ag-btn2-bg);
  color: var(--text-2);
  font-size: var(--fs-xs);
  cursor: pointer;
  transform: translateX(-50%);
}
.jump:hover {
  color: var(--text);
}
.dock {
  position: relative;
  padding: 0 24px 16px;
}
/* The conversation fades out under the composer instead of being cut by a line. */
.dock::before {
  content: "";
  position: absolute;
  left: 0;
  right: 0;
  bottom: 100%;
  height: 24px;
  background: linear-gradient(to bottom, transparent, var(--surface));
  pointer-events: none;
}
.dock-col {
  max-width: var(--chat-w);
  margin: 0 auto;
  padding: 0 24px;
}
.fade-enter-active,
.fade-leave-active {
  transition: opacity var(--slow) var(--ease);
}
.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}
@media (prefers-reduced-motion: reduce) {
  .blk,
  .mark {
    animation: none;
  }
}
@media (max-width: 640px) {
  .col {
    padding: 16px 14px 24px;
  }
  .examples {
    grid-template-columns: minmax(0, 1fr);
  }
  .hero h1 {
    font-size: var(--fs-xl);
  }
  .dock {
    padding: 0 10px 8px;
  }
  .dock-col {
    padding: 0;
  }
  .bubble {
    max-width: 88%;
  }
  .ex {
    min-height: 44px;
  }
}
</style>
