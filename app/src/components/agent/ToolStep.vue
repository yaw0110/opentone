<script setup lang="ts">
import { computed, nextTick, ref } from "vue";
import type { Song } from "../../api";
import { useNow } from "../../composables/useNow";
import { platformLabel } from "../../platforms";
import { useChatStore } from "../../stores/chat";
import { useWorkspaceStore } from "../../stores/workspace";
import Collapse from "../../ui/Collapse.vue";
import Icon from "../../ui/Icon.vue";
import { riskLabel, toolAction, type ToolItem } from "../../utils/agentStream";
import { revealTab } from "../../utils/echo";
import { anchorBeforeFold } from "../../utils/fold";
import { REF_TOOLS, kvRows, refCount, songPicks } from "../../utils/resultView";
import { STATUS_LABEL, fmtElapsed, fmtRoundUsage, stepStatus, stepSummary } from "../../utils/toolSteps";
import ToolResult from "./ToolResult.vue";

const props = defineProps<{ step: ToolItem; open: boolean }>();
const emit = defineEmits<{ toggle: [] }>();
const chat = useChatStore();
const ws = useWorkspaceStore();
const root = ref<HTMLElement | null>(null);
const rowBtn = ref<HTMLButtonElement | null>(null);
const rawBtn = ref<HTMLButtonElement | null>(null);
const raw = ref(false);

const status = computed(() => stepStatus(props.step));
const now = useNow(() => props.step.phase === "running");
const elapsed = computed(() => {
  const s = props.step;
  if (s.durationMs !== undefined) return fmtElapsed(s.durationMs);
  if (s.phase === "running" && s.startedAt !== undefined) return fmtElapsed(now.value - s.startedAt);
  return "";
});
const summary = computed(() => stepSummary(props.step.name, props.step.arguments, props.step.result, platformLabel));
const roundUsage = computed(() => fmtRoundUsage(props.step.roundUsage));
const risk = computed(() => props.step.risk || chat.tools.find((t) => t.name === props.step.name)?.risk || "read");
const riskText = computed(() => riskLabel(risk.value) || "只读");
const canReveal = computed(() => status.value === "ok" && !!revealTab(props.step.name));
const songs = computed<Song[] | undefined>(() => {
  const rows = chat.songs[props.step.key];
  return rows ? rows.filter((s): s is Song => !!s && !!s.id) : undefined;
});
/** Writes that take songs name them right under the row: which songs the assistant picked. */
const picks = computed(() => (REF_TOOLS.has(props.step.name) ? songPicks(songs.value, 5) : { lines: [], more: 0 }));
const pickTotal = computed(() => refCount(props.step.arguments));
const params = computed(() => kvRows(props.step.arguments, 12));

function pretty(v: unknown) {
  if (v === undefined) return "（无）";
  if (typeof v === "string") return v;
  try {
    return JSON.stringify(v, null, 2);
  } catch {
    return String(v);
  }
}
const rawText = computed(() =>
  pretty({ arguments: props.step.arguments, ...(props.step.ok === false ? { error: props.step.error } : { result: props.step.result }) }),
);

/** Sticky offset of this step's row: under its group's header when it has one. */
function stickyTop(): number {
  const head = root.value?.closest(".group.multi")?.querySelector<HTMLElement>(":scope > .ghead");
  return head?.offsetHeight ?? 0;
}
function fold() {
  anchorBeforeFold(root.value, stickyTop());
  raw.value = false;
  emit("toggle");
  void nextTick(() => rowBtn.value?.focus({ preventScroll: true }));
}
function onRow() {
  if (props.open) fold();
  else emit("toggle");
}
/** Esc folds this step; while a turn runs Esc keeps meaning 「停止」 (the thread handles it). */
function onEsc(e: KeyboardEvent) {
  if (chat.running || !props.open) return;
  e.preventDefault();
  e.stopPropagation();
  fold();
}
function closeRaw() {
  raw.value = false;
  void nextTick(() => rawBtn.value?.scrollIntoView({ block: "nearest" }));
}
function reveal() {
  ws.reveal(props.step.name, props.step.arguments, props.step.result);
}
</script>

<template>
  <div ref="root" class="step" :class="[status, { open }]" @keydown.esc="onEsc">
    <button ref="rowBtn" type="button" class="row" :aria-expanded="open" @click="onRow">
      <span class="st" :title="STATUS_LABEL[status]">
        <span v-if="status === 'running'" class="spin" />
        <Icon v-else-if="status === 'ok'" name="check" :size="15" />
        <Icon v-else-if="status === 'error'" name="alert" :size="15" />
        <Icon v-else-if="status === 'rejected'" name="ban" :size="15" />
        <Icon v-else-if="status === 'cancelled'" name="x" :size="15" />
        <Icon v-else name="shield" :size="15" />
      </span>
      <span class="act">{{ toolAction(step.name) }}</span>
      <span v-if="summary" class="sum ellipsis">{{ summary }}</span>
      <span v-if="status === 'error' || status === 'rejected' || status === 'cancelled'" class="tag" :class="status === 'error' ? 'danger' : ''">{{ STATUS_LABEL[status] }}</span>
      <span class="grow" />
      <span v-if="elapsed" class="time num">{{ elapsed }}</span>
      <Icon name="chevron" :size="14" class="chev" />
    </button>
    <p v-if="picks.lines.length" class="picks" :aria-label="`涉及的歌：${picks.lines.join('、')}`">
      <span v-for="(l, i) in picks.lines" :key="i" class="pk">{{ l }}</span>
      <span v-if="picks.more" class="pk more">等 {{ pickTotal }} 首</span>
    </p>
    <Collapse :open="open">
      <div class="detail">
        <p v-if="roundUsage" class="usage-line faint num">{{ roundUsage }}</p>
        <div class="meta">
          <code class="tname">{{ step.name }}</code>
          <span class="tag" :class="risk === 'destructive' ? 'danger' : risk === 'read' ? '' : 'warn'">{{ riskText }}</span>
          <span class="faint">{{ STATUS_LABEL[status] }}</span>
          <span class="grow" />
          <button v-if="canReveal" type="button" class="cap sm" @click="reveal"><Icon name="eye" :size="14" />在音乐区查看</button>
        </div>
        <div v-if="params.length" class="sec">
          <div class="sec-h">参数</div>
          <dl class="params">
            <template v-for="[k, v] in params" :key="k">
              <dt>{{ k }}</dt>
              <dd>{{ v }}</dd>
            </template>
          </dl>
        </div>
        <div v-if="step.phase === 'done'" class="sec">
          <div class="sec-h">结果</div>
          <template v-if="step.ok === false">
            <p class="err">{{ step.error?.message || "没有完成" }}</p>
            <p v-if="step.error?.hint" class="muted">{{ step.error.hint }}</p>
          </template>
          <ToolResult v-else :step="step" :songs="songs" />
        </div>
        <div class="raw">
          <button ref="rawBtn" type="button" class="quiet sub-toggle" :aria-expanded="raw" @click="raw = !raw">
            <Icon name="chevron" :size="12" class="sub-chev" :class="{ on: raw }" />{{ raw ? "收起原始结果" : "原始结果" }}
          </button>
          <Collapse :open="raw">
            <pre class="json">{{ rawText }}</pre>
            <button type="button" class="quiet sub-toggle end" @click="closeRaw"><Icon name="up" :size="12" />收起原始结果</button>
          </Collapse>
        </div>
        <button type="button" class="fold-foot" @click="fold">
          <Icon name="up" :size="13" />收起<span class="faint">{{ toolAction(step.name) }}</span>
        </button>
      </div>
    </Collapse>
  </div>
</template>

<style scoped>
.step {
  border-radius: var(--r-s);
}
.row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-width: 0;
  height: 32px;
  padding: 0 8px 0 6px;
  border: 0;
  border-radius: var(--r-s);
  background: none;
  color: var(--text);
  font-size: var(--fs-s);
  text-align: left;
  cursor: pointer;
  transition: background var(--fast) var(--ease);
}
.row:hover {
  background: var(--hover);
}
/* Open: the title stays in view while its content scrolls past (under the group's header).
   Always `.open > …` (child), never `.open …`: the step group around this step is `.open` too,
   and a descendant selector would match through it (C7: steps that could not be folded). */
.open > .row {
  position: sticky;
  top: var(--step-top, 0px);
  z-index: 2;
  border-radius: 0;
  background: var(--surface);
  box-shadow: 0 1px 0 var(--ag-line);
}
.open > .row:hover {
  background: linear-gradient(var(--hover), var(--hover)), var(--surface);
}
.row:focus-visible {
  outline: 2px solid var(--focus, var(--accent));
  outline-offset: -2px;
}
.st {
  display: inline-grid;
  place-items: center;
  flex: none;
  width: 18px;
  height: 18px;
  color: var(--text-3);
}
.ok .st {
  color: var(--ok);
}
.error .st {
  color: var(--danger);
}
.approval .st {
  color: var(--warn);
}
.spin {
  width: 13px;
  height: 13px;
  border: 1.6px solid var(--press);
  border-top-color: var(--accent);
  border-radius: 50%;
  animation: spin 0.7s linear infinite;
}
.act {
  flex: none;
  font-weight: 500;
}
.running .act {
  background: linear-gradient(90deg, var(--text) 0%, var(--text-3) 50%, var(--text) 100%) 0 0 / 200% 100%;
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
  animation: shimmer 1.6s linear infinite;
}
@keyframes shimmer {
  to {
    background-position: -200% 0;
  }
}
.sum {
  min-width: 0;
  color: var(--text-2);
}
.sum::before {
  content: "·";
  margin-right: 8px;
  color: var(--text-3);
}
.grow {
  flex: 1;
}
.time {
  flex: none;
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.chev {
  flex: none;
  color: var(--text-3);
  transition: transform var(--slow) var(--ease);
}
.open > .row .chev {
  transform: rotate(90deg);
}
.cancelled .act,
.rejected .act {
  color: var(--text-2);
}
/* The songs a write was given, under its row: what the assistant actually picked. */
.picks {
  display: flex;
  flex-wrap: wrap;
  gap: 2px 6px;
  margin: -2px 0 4px;
  padding-left: 32px;
  color: var(--text-2);
  font-size: var(--fs-xs);
  line-height: 1.6;
  user-select: text;
}
.pk {
  min-width: 0;
  overflow-wrap: anywhere;
}
.pk + .pk::before {
  content: "·";
  margin-right: 6px;
  color: var(--text-3);
}
.pk.more {
  color: var(--text-3);
}
/* Opening and closing are ui/Collapse: closed content is not in the DOM. */
.detail {
  margin: 4px 0 10px 15px;
  padding: 10px 12px 4px 18px;
  border-left: 1.5px solid var(--line);
  animation: fade var(--enter) var(--ease-out);
}
.meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
  font-size: var(--fs-xs);
}
.tname {
  padding: 1px 6px;
  border-radius: 4px;
  background: var(--hover);
  font-family: var(--font-num);
  font-size: var(--fs-xs);
  user-select: text;
}
.sec + .sec {
  margin-top: 12px;
}
.sec-h {
  margin-bottom: 6px;
  color: var(--text-3);
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.04em;
}
.params {
  display: grid;
  grid-template-columns: max-content minmax(0, 1fr);
  gap: 2px 12px;
  margin: 0;
  font-size: var(--fs-xs);
  user-select: text;
}
.params dt {
  color: var(--text-3);
  font-family: var(--font-num);
}
.params dd {
  margin: 0;
  color: var(--text-2);
  overflow-wrap: anywhere;
}
.sec p {
  margin: 0 0 6px;
  user-select: text;
}
.err {
  color: var(--danger);
}
.raw {
  margin-top: 10px;
}
.sub-toggle {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-height: 28px;
  font-size: var(--fs-xs);
}
.sub-chev {
  transition: transform var(--fast) var(--ease);
}
.sub-chev.on {
  transform: rotate(90deg);
}
.json {
  max-height: 260px;
  margin: 4px 0 0;
  padding: 10px 12px;
  overflow: auto;
  border-radius: calc(var(--ag-r-card) - 4px);
  background: var(--ag-bg);
  color: var(--text-2);
  font: 12px/1.55 var(--font-num);
  white-space: pre-wrap;
  word-break: break-word;
  user-select: text;
}
/* The way out at the bottom: no scrolling back up to the title to close a long result. */
.fold-foot {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  height: 32px;
  margin-top: 8px;
  padding: 0 8px;
  border: 0;
  border-top: 1px dashed var(--ag-line);
  border-radius: 0 0 var(--r-s) var(--r-s);
  background: none;
  color: var(--text-2);
  font-size: var(--fs-xs);
  cursor: pointer;
  transition: background var(--fast) var(--ease), color var(--fast) var(--ease);
}
.fold-foot:hover {
  background: var(--hover);
  color: var(--text);
}
.fold-foot .faint {
  margin-left: 2px;
}
@media (max-width: 640px) {
  .row {
    height: 44px;
  }
  .detail {
    margin-left: 8px;
    padding-left: 10px;
  }
  .picks {
    padding-left: 30px;
  }
  .fold-foot,
  .sub-toggle {
    min-height: 44px;
  }
}
</style>
