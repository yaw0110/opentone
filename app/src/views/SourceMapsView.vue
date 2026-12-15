<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { fmtDuration, type Song } from "../api";
import { platformLabel } from "../platforms";
import { usePlayerStore } from "../stores/player";
import { songKey, useSourceMapStore } from "../stores/sourceMap";
import Icon from "../ui/Icon.vue";
import { openVersionPicker } from "../ui/versionPickerState";

const maps = useSourceMapStore();
const player = usePlayerStore();
const route = useRoute();
const tab = ref<"trial" | "pending" | "done">("pending");
const saving = ref(false);
const checked = ref<Set<string>>(new Set());
const q = ref("");
const debouncedQ = ref("");
const recent = ref(false);
let timer: ReturnType<typeof setTimeout> | undefined;

const filtering = computed(() => debouncedQ.value.trim() !== "" || recent.value);
const stateText = { trial: "试用中", pending: "待确认", mapped: "已映射" } as const;

function stateClass(state: keyof typeof stateText) {
  if (state === "trial") return "warn";
  if (state === "mapped") return "ok";
  return "";
}

/** confirmAt is unix seconds; 0 means auto-confirm is off. */
function trialWhen(confirmAt: number) {
  if (!confirmAt) return "等你确认";
  const left = confirmAt * 1000 - Date.now();
  if (left < 3_600_000) return "即将自动确认";
  return `约 ${Math.round(left / 3_600_000)} 小时后自动确认`;
}

function pushSearch() {
  if (!filtering.value) {
    maps.clearSearch();
    return;
  }
  void maps.search(debouncedQ.value.trim(), recent.value);
}

const selected = computed(() => maps.current);
const selectedOption = computed({
  get: () => maps.selectedKey,
  set: (v: string) => {
    maps.selectedKey = v;
  },
});

const mapKeys = computed(() => maps.maps.map((m) => m.fromKey));
const selectable = computed(() => maps.selectableKeys);
const tabKeys = computed(() => {
  if (tab.value === "trial") return maps.trials.map((t) => t.fromKey);
  if (tab.value === "done") return maps.maps.map((m) => m.fromKey);
  return maps.pending.map((p) => p.fromKey);
});
const allTrialsSelected = computed(
  () => maps.trials.length > 0 && maps.trials.every((t) => checked.value.has(t.fromKey)),
);

const allPendingSelected = computed(
  () => selectable.value.length > 0 && selectable.value.every((k) => checked.value.has(k)),
);
const allMapsSelected = computed(
  () => mapKeys.value.length > 0 && mapKeys.value.every((k) => checked.value.has(k)),
);

onMounted(async () => {
  await maps.refresh();
  const keyed = typeof route.query.key === "string" && route.query.key !== "";
  await applyQuery();
  if (keyed) return;
  if (!maps.pending.length && maps.trials.length) tab.value = "trial";
  else if (!maps.pending.length && maps.maps.length) tab.value = "done";
});

watch(
  () => route.query.key,
  () => void applyQuery(),
);

watch(tab, () => {
  checked.value = new Set();
  if (tab.value === "pending" && maps.current) void maps.loadTargetsFor(maps.current.fromKey);
});

watch(q, (v) => {
  clearTimeout(timer);
  timer = setTimeout(() => {
    debouncedQ.value = v;
    pushSearch();
  }, 250);
});

watch(recent, () => {
  clearTimeout(timer);
  debouncedQ.value = q.value;
  pushSearch();
});

watch(
  () => [maps.maps, maps.trials, maps.pending],
  () => {
    if (filtering.value) void maps.search(debouncedQ.value.trim(), recent.value);
  },
);

onBeforeUnmount(() => clearTimeout(timer));

watch(tabKeys, (keys) => {
  checked.value = new Set([...checked.value].filter((k) => keys.includes(k)));
});

async function applyQuery() {
  const key = typeof route.query.key === "string" ? route.query.key : "";
  if (key) {
    if (maps.trials.some((t) => t.fromKey === key)) tab.value = "trial";
    else if (maps.maps.some((m) => m.fromKey === key)) tab.value = "done";
    else {
      tab.value = "pending";
      await maps.selectPending(key);
    }
    return;
  }
  if (maps.pending.length) {
    await maps.selectPending(maps.current?.fromKey ?? maps.pending[0]!.fromKey);
  }
}

async function pickRow(key: string) {
  tab.value = "pending";
  await maps.selectPending(key);
}

function toggle(key: string, e?: Event) {
  e?.stopPropagation();
  const next = new Set(checked.value);
  if (next.has(key)) next.delete(key);
  else next.add(key);
  checked.value = next;
}

function toggleAllPending() {
  checked.value = allPendingSelected.value ? new Set() : new Set(selectable.value);
}

function toggleAllMaps() {
  checked.value = allMapsSelected.value ? new Set() : new Set(mapKeys.value);
}

function toggleAllTrials() {
  checked.value = allTrialsSelected.value ? new Set() : new Set(tabKeys.value);
}

async function runSaving(fn: () => Promise<void>) {
  saving.value = true;
  try {
    await fn();
  } finally {
    saving.value = false;
  }
}

async function onConfirm() {
  await runSaving(async () => {
    const from = maps.current?.fromSong;
    const to = await maps.confirm();
    if (!from || !to) return;
    if (player.currentSong && songKey(player.currentSong) === songKey(from)) {
      player.replaceCurrent(to);
      void player.playCurrent();
    } else {
      player.playNow(to);
    }
  });
}

async function onSkip() {
  await runSaving(() => maps.skip());
}

async function batchConfirm() {
  const keys = [...checked.value].filter((k) => maps.hasTarget(k));
  if (!keys.length) return;
  await runSaving(async () => {
    await maps.confirmKeys(keys);
    checked.value = new Set();
  });
}

async function batchSkip() {
  const keys = [...checked.value];
  if (!keys.length) return;
  await runSaving(async () => {
    await maps.skipKeys(keys);
    checked.value = new Set();
  });
}

async function batchRemoveMaps() {
  const keys = [...checked.value].filter((k) => mapKeys.value.includes(k));
  if (!keys.length) return;
  await runSaving(async () => {
    await maps.removeMaps(keys);
    checked.value = new Set();
  });
}

function rematchChecked() {
  const keys = [...checked.value];
  if (!keys.length || maps.rematchLeft) return;
  checked.value = new Set();
  void maps.rematch(keys);
}

function rematchAll() {
  if (!tabKeys.value.length || maps.rematchLeft) return;
  void maps.rematch([...tabKeys.value]);
}

async function refreshAll() {
  await maps.refresh();
  if (!filtering.value && tab.value === "pending" && maps.current) {
    await maps.loadTargetsFor(maps.current.fromKey, true);
  }
}

function playMapped(song?: Song) {
  if (song) player.playNow(song);
}
</script>

<template>
  <div class="page">
    <header class="page-head">
      <h1>待映射</h1>
      <span v-if="maps.rematchLeft" class="muted">重新匹配中 {{ maps.rematchLeft }} 首</span>
      <button type="button" class="btn ghost sm" title="刷新" @click="refreshAll">
        <Icon name="retry" :size="14" />
        刷新
      </button>
    </header>
    <p class="lead muted">试用中的替代版本、还没选定的歌，以及已经确认的映射。可按歌名或歌手搜索。</p>

    <div class="toolbar">
      <input v-model="q" class="input search" type="search" placeholder="搜索歌名或歌手" aria-label="搜索映射" />
      <label class="check">
        <input v-model="recent" type="checkbox" />
        最近播放
      </label>
    </div>

    <div v-if="!filtering" class="toolbar">
      <div class="tab-row map-tabs">
        <button type="button" :class="{ active: tab === 'trial' }" @click="tab = 'trial'">
          试用中
          <span v-if="maps.trials.length" class="count num">{{ maps.trials.length }}</span>
        </button>
        <button type="button" :class="{ active: tab === 'pending' }" @click="tab = 'pending'">
          待确认
          <span v-if="maps.remaining" class="count num">{{ maps.remaining }}</span>
        </button>
        <button type="button" :class="{ active: tab === 'done' }" @click="tab = 'done'">
          已映射
          <span v-if="maps.maps.length" class="count num">{{ maps.maps.length }}</span>
        </button>
      </div>
    </div>

    <template v-if="filtering">
      <div v-if="maps.searchLoading" class="state"><div class="spinner" /></div>
      <div v-else-if="!maps.searchItems.length" class="state">
        <strong>没有匹配的结果</strong>
      </div>
      <section v-else class="mapped card" aria-label="搜索结果">
        <div v-for="item in maps.searchItems" :key="item.state + item.fromKey" class="map-row">
          <div class="map-meta">
            <div class="from">
              <span class="name ellipsis">{{ item.fromSong.name }}</span>
              <span class="muted ellipsis">{{ item.fromSong.artist }}</span>
              <span class="tag">{{ platformLabel(item.fromSong.source) }}</span>
            </div>
            <template v-if="item.toSong">
              <span class="arrow faint" aria-hidden="true">→</span>
              <div class="to">
                <span class="name ellipsis">{{ item.toSong.name }}</span>
                <span class="muted ellipsis">{{ item.toSong.artist }}</span>
                <span class="tag accent">{{ platformLabel(item.toSong.source) }}</span>
              </div>
            </template>
          </div>
          <span class="tag" :class="stateClass(item.state)">{{ stateText[item.state] }}</span>
          <div class="map-acts">
            <template v-if="item.state === 'trial'">
              <button type="button" class="btn ghost sm" :disabled="saving" @click="runSaving(() => maps.confirmTrial(item.fromKey))">确认</button>
              <button type="button" class="btn ghost sm" title="更换版本" @click="openVersionPicker(item.fromSong)">更换</button>
              <button type="button" class="btn ghost sm danger" :disabled="saving" @click="runSaving(() => maps.rejectTrial(item.fromKey))">拒绝</button>
            </template>
            <template v-else-if="item.state === 'pending'">
              <button type="button" class="btn ghost sm" title="选择替代版本" @click="openVersionPicker(item.fromSong)">选择</button>
              <button type="button" class="btn ghost sm" :disabled="saving" @click="runSaving(() => maps.skipKeys([item.fromKey]))">跳过</button>
            </template>
            <template v-else>
              <button type="button" class="btn ghost sm" title="播放替代来源" @click="playMapped(item.toSong)">
                <Icon name="play" :size="14" filled />
                播放
              </button>
              <button type="button" class="btn ghost sm" title="更换替代版本" @click="openVersionPicker(item.fromSong)">更换</button>
              <button type="button" class="btn ghost sm danger" :disabled="saving" @click="runSaving(() => maps.removeMap(item.fromKey))">
                <Icon name="trash" :size="14" />
                删除
              </button>
            </template>
          </div>
        </div>
      </section>
    </template>

    <template v-else-if="tab === 'trial'">
      <div v-if="maps.trials.length" class="toolbar batch">
        <label class="check">
          <input type="checkbox" :checked="allTrialsSelected" @change="toggleAllTrials" />
          全选
        </label>
        <span class="muted">已选 {{ checked.size }} / {{ maps.trials.length }}</span>
        <span class="spacer" />
        <button type="button" class="btn sm" :disabled="!!maps.rematchLeft || !checked.size" @click="rematchChecked">重新匹配</button>
        <button type="button" class="btn sm" :disabled="!!maps.rematchLeft || !maps.trials.length" @click="rematchAll">全部重新匹配</button>
      </div>
      <div v-if="!maps.trials.length" class="state">
        <strong>没有试用中的版本</strong>
        <span>自动换源播放的版本会出现在这里，等你确认或拒绝。</span>
      </div>
      <section v-else class="mapped card" aria-label="试用中列表">
        <div v-for="t in maps.trials" :key="t.fromKey" class="map-row">
          <label class="check-wrap">
            <input type="checkbox" :checked="checked.has(t.fromKey)" @change="toggle(t.fromKey, $event)" />
          </label>
          <div class="map-meta">
            <div class="from">
              <span class="name ellipsis">{{ t.fromSong.name }}</span>
              <span class="muted ellipsis">{{ t.fromSong.artist }}</span>
              <span class="tag">{{ platformLabel(t.fromSong.source) }}</span>
            </div>
            <span class="arrow faint" aria-hidden="true">→</span>
            <div class="to">
              <span class="name ellipsis">{{ t.toSong.name }}</span>
              <span class="muted ellipsis">{{ t.toSong.artist }}</span>
              <span class="tag accent">{{ platformLabel(t.toSong.source) }}</span>
              <span class="remain faint">{{ trialWhen(t.confirmAt) }}</span>
            </div>
          </div>
          <div class="map-acts">
            <button type="button" class="btn ghost sm" :disabled="saving" @click="runSaving(() => maps.confirmTrial(t.fromKey))">确认</button>
            <button type="button" class="btn ghost sm" title="更换版本" @click="openVersionPicker(t.fromSong)">更换</button>
            <button type="button" class="btn ghost sm danger" :disabled="saving" @click="runSaving(() => maps.rejectTrial(t.fromKey))">拒绝</button>
          </div>
        </div>
      </section>
    </template>

    <template v-else-if="tab === 'pending'">
      <div v-if="maps.pending.length" class="toolbar batch">
        <label class="check">
          <input
            type="checkbox"
            :checked="allPendingSelected"
            :disabled="!selectable.length"
            @change="toggleAllPending"
          />
          全选可映射
        </label>
        <span class="muted">可勾选 {{ selectable.length }} / {{ maps.pending.length }} · 已选 {{ checked.size }}</span>
        <span class="spacer" />
        <button type="button" class="btn sm" :disabled="!!maps.rematchLeft || !checked.size" @click="rematchChecked">重新匹配</button>
        <button type="button" class="btn sm" :disabled="!!maps.rematchLeft || !maps.pending.length" @click="rematchAll">全部重新匹配</button>
        <button type="button" class="btn sm" :disabled="saving || !checked.size" @click="batchSkip">批量跳过</button>
        <button type="button" class="btn primary sm" :disabled="saving || !checked.size" @click="batchConfirm">
          批量确认
        </button>
      </div>

      <div v-if="!maps.pending.length" class="state">
        <strong>暂无待映射歌曲</strong>
        <span>播放队列里碰到无权曲时才会加入。</span>
      </div>

      <div v-else class="layout">
        <section class="list card" aria-label="待确认列表">
          <div
            v-for="p in maps.pending"
            :key="p.fromKey"
            role="button"
            tabindex="0"
            class="row"
            @keydown.enter.self="pickRow(p.fromKey)"
            :class="{
              active: selected?.fromKey === p.fromKey,
              disabled: !maps.hasTarget(p.fromKey),
            }"
            @click="pickRow(p.fromKey)"
          >
            <span class="check-wrap" @click.stop>
              <input
                type="checkbox"
                :checked="checked.has(p.fromKey)"
                title="勾选"
                @change="toggle(p.fromKey, $event)"
              />
            </span>
            <span class="meta">
              <span class="name ellipsis">{{ p.fromSong.name }}</span>
              <span class="sub ellipsis">
                <span class="muted">{{ p.fromSong.artist }}</span>
                <span class="tag">{{ platformLabel(p.fromSong.source) }}</span>
              </span>
              <span
                class="hint faint"
                :class="{
                  ok: maps.hasTarget(p.fromKey),
                  bad: !maps.hasTarget(p.fromKey) && (p.candidateCount === 0 || maps.targets[p.fromKey]?.status === 'empty' || maps.targets[p.fromKey]?.status === 'error'),
                }"
              >
                {{ maps.targetLabel(p.fromKey) }}
              </span>
            </span>
          </div>
        </section>

        <section class="form card">
          <h2>映射表单</h2>
          <template v-if="!selected">
            <p class="muted">请先在左侧列表选择一首歌。</p>
          </template>
          <template v-else>
            <div class="field">
              <span>原曲</span>
              <div>
                <strong>{{ selected.fromSong.name }}</strong>
                <span class="muted"> · {{ selected.fromSong.artist }}</span>
              </div>
            </div>
            <div class="field">
              <span>原平台</span>
              <div>
                {{ platformLabel(selected.fromSong.source) }}
                <span class="tag danger">无权</span>
              </div>
            </div>
            <div class="field">
              <span>目标源</span>
              <div v-if="maps.loading" class="state compact"><div class="spinner" /></div>
              <div v-else-if="!maps.candidates.length" class="state compact">
                <strong>暂无候选</strong>
                <span>换平台优先级或稍后再试</span>
              </div>
              <div v-else class="cands" role="radiogroup" aria-label="目标源候选">
                <label
                  v-for="c in maps.candidates"
                  :key="songKey(c.song)"
                  class="cand"
                  :class="{ active: selectedOption === songKey(c.song) }"
                >
                  <input v-model="selectedOption" type="radio" :value="songKey(c.song)" />
                  <span class="cand-body">
                    <span class="cand-top">
                      <span class="tag accent">{{ platformLabel(c.song.source) }}</span>
                      <span class="name ellipsis">{{ c.song.name }}</span>
                      <span class="score num faint">{{ c.score }}</span>
                    </span>
                    <span class="cand-sub muted ellipsis">
                      {{ c.song.artist }}
                      <span v-if="c.song.duration" class="num"> · {{ fmtDuration(c.song.duration) }}</span>
                    </span>
                  </span>
                </label>
              </div>
            </div>
            <p class="tip muted">有目标源后才能批量确认；勾选任意行可以重新匹配。</p>
            <div class="form-actions">
              <button type="button" class="btn" :disabled="saving || !selected" @click="onSkip">跳过此首</button>
              <button
                type="button"
                class="btn primary"
                :disabled="saving || maps.loading || !maps.hasTarget(selected.fromKey)"
                @click="onConfirm"
              >
                确认并重放
              </button>
            </div>
          </template>
        </section>
      </div>
    </template>

    <template v-else>
      <div v-if="maps.maps.length" class="toolbar batch">
        <label class="check">
          <input type="checkbox" :checked="allMapsSelected" @change="toggleAllMaps" />
          全选
        </label>
        <span class="muted">已选 {{ checked.size }} / {{ maps.maps.length }}</span>
        <span class="spacer" />
        <button type="button" class="btn sm" :disabled="!!maps.rematchLeft || !checked.size" @click="rematchChecked">重新匹配</button>
        <button type="button" class="btn sm" :disabled="!!maps.rematchLeft || !maps.maps.length" @click="rematchAll">全部重新匹配</button>
        <button type="button" class="btn danger sm" :disabled="saving || !checked.size" @click="batchRemoveMaps">
          批量删除
        </button>
      </div>

      <div v-if="!maps.maps.length" class="state">
        <strong>还没有确认过的映射</strong>
        <span>在「待确认」里选好替代来源后会出现在这里。</span>
      </div>

      <section v-else class="mapped card" aria-label="已映射列表">
        <div v-for="m in maps.maps" :key="m.fromKey" class="map-item">
          <div class="map-row">
            <label class="check-wrap">
              <input type="checkbox" :checked="checked.has(m.fromKey)" @change="toggle(m.fromKey, $event)" />
            </label>
            <div class="map-meta">
              <div class="from">
                <span class="name ellipsis">{{ m.fromSong.name }}</span>
                <span class="muted ellipsis">{{ m.fromSong.artist }}</span>
                <span class="tag">{{ platformLabel(m.fromSong.source) }}</span>
              </div>
              <span class="arrow faint" aria-hidden="true">→</span>
              <div class="to">
                <span class="name ellipsis">{{ m.toSong.name }}</span>
                <span class="muted ellipsis">{{ m.toSong.artist }}</span>
                <span class="tag accent">{{ platformLabel(m.toSong.source) }}</span>
              </div>
            </div>
            <div class="map-acts">
              <button type="button" class="btn ghost sm" title="播放替代来源" @click="player.playNow(m.toSong)">
                <Icon name="play" :size="14" filled />
                播放
              </button>
              <button type="button" class="btn ghost sm" title="更换替代版本" @click="openVersionPicker(m.fromSong)">
                更换
              </button>
              <button type="button" class="btn ghost sm danger" title="删除映射" @click="maps.removeMap(m.fromKey)">
                <Icon name="trash" :size="14" />
                删除
              </button>
            </div>
          </div>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.lead {
  margin: -8px 0 20px;
  max-width: 52em;
  line-height: 1.55;
}
.toolbar .count {
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.map-tabs {
  flex: 1;
  margin-bottom: 4px;
}
.batch {
  margin-bottom: 12px;
}
.layout {
  display: grid;
  grid-template-columns: minmax(0, 1.3fr) minmax(280px, 0.9fr);
  gap: 16px;
  align-items: start;
}
.list {
  display: flex;
  flex-direction: column;
  padding: 4px;
  overflow: auto;
  max-height: min(70vh, 640px);
}
.row {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  width: 100%;
  padding: 10px 10px;
  border: 0;
  border-radius: calc(var(--r-s) + 3px);
  background: none;
  text-align: left;
  cursor: pointer;
  transition: background var(--fast) var(--ease);
}
.row:hover {
  background: var(--hover);
}
.row.active {
  background: var(--accent-soft);
}
.row.disabled {
  opacity: 0.72;
}
.check-wrap {
  display: grid;
  place-items: center;
  width: 20px;
  height: 22px;
  flex: none;
}
.meta {
  min-width: 0;
  display: grid;
  gap: 2px;
  flex: 1;
}
.name {
  font-weight: 500;
}
.sub {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--fs-xs);
}
.hint {
  font-size: var(--fs-xs);
}
.hint.ok {
  color: var(--text-2);
}
.hint.bad {
  color: var(--danger);
}
.form {
  padding: var(--pad) 22px 22px;
}
.form h2 {
  margin-bottom: 14px;
}
.state.compact {
  padding: 20px 8px;
}
.cands {
  display: grid;
  gap: 4px;
  max-height: 280px;
  overflow: auto;
}
.cand {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 8px 10px;
  border: var(--border-w) solid transparent;
  border-radius: calc(var(--r-s) + 3px);
  cursor: pointer;
  transition: background var(--fast), border-color var(--fast);
}
.cand:hover {
  background: var(--hover);
}
.cand.active {
  background: var(--select);
  border-color: var(--line-2);
}
.cand input {
  margin-top: 3px;
}
.cand-body {
  min-width: 0;
  flex: 1;
  display: grid;
  gap: 2px;
}
.cand-top {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.cand-top .name {
  flex: 1;
  min-width: 0;
}
.score {
  flex: none;
  font-size: var(--fs-xs);
}
.cand-sub {
  font-size: var(--fs-xs);
}
.tip {
  margin: 12px 0 16px;
  font-size: var(--fs-xs);
  line-height: 1.5;
}
.form-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
.mapped {
  display: flex;
  flex-direction: column;
  padding: 4px;
}
.map-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px;
  border-radius: calc(var(--r-s) + 3px);
}
.map-row:hover {
  background: var(--hover);
}
.map-meta {
  flex: 1;
  min-width: 0;
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);
  gap: 10px;
  align-items: center;
}
.from,
.to {
  min-width: 0;
  display: grid;
  gap: 2px;
}
.from .name,
.to .name {
  font-weight: 500;
}
.arrow {
  font-size: var(--fs-m);
}
.map-acts {
  display: flex;
  gap: 4px;
  flex: none;
}
.map-item {
  display: flex;
  flex-direction: column;
}
.from .tag,
.to .tag {
  justify-self: start;
  width: fit-content;
}
.search {
  flex: 1;
  min-width: 160px;
  max-width: 320px;
}
.map-row > .tag {
  flex: none;
}
.remain {
  font-size: var(--fs-xs);
}
@media (max-width: 640px) {
  .layout {
    grid-template-columns: 1fr;
  }
  .list {
    max-height: 40vh;
  }
  .map-meta {
    grid-template-columns: 1fr;
    gap: 4px;
  }
  .arrow {
    display: none;
  }
  .map-row {
    flex-wrap: wrap;
  }
  .map-acts {
    width: 100%;
    justify-content: flex-end;
  }
  .search {
    min-width: 0;
    max-width: none;
  }
}
</style>
