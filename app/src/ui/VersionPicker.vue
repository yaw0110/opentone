<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { fmtDuration, type MatchCandidate } from "../api";
import { platformLabel } from "../platforms";
import { usePlayerStore } from "../stores/player";
import { songKey, useSourceMapStore } from "../stores/sourceMap";
import Icon from "./Icon.vue";
import { confirmVersion, loadVersions } from "./confirmVersion";
import { closePickerOnPath, closeVersionPicker, pickerRows, versionTarget } from "./versionPickerState";

const maps = useSourceMapStore();
const player = usePlayerStore();
const route = useRoute();
const candidates = ref<MatchCandidate[]>([]);
const pick = ref("");
const loading = ref(false);
const saving = ref(false);
const failed = ref(false);
let loadSeq = 0;

const song = computed(() => versionTarget.value);

/** Formal map, or the trial standing in when there is no formal map. */
const currentSong = computed(() => {
  const s = song.value;
  if (!s) return null;
  const key = songKey(s);
  return maps.maps.find((m) => m.fromKey === key)?.toSong
    ?? maps.trials.find((t) => t.fromKey === key)?.toSong
    ?? null;
});
const currentKey = computed(() => (currentSong.value ? songKey(currentSong.value) : ""));
const rows = computed(() => pickerRows(candidates.value, currentSong.value));

const formalKey = computed(() => {
  const s = song.value;
  if (!s) return "";
  const mapped = maps.maps.find((m) => m.fromKey === songKey(s))?.toSong;
  return mapped ? songKey(mapped) : "";
});

const chosen = computed(() => rows.value.find((c) => songKey(c.song) === pick.value)?.song);
const canConfirm = computed(
  () => !!chosen.value && !saving.value && !loading.value && songKey(chosen.value) !== formalKey.value,
);

function choose(list: MatchCandidate[]) {
  const shown = pickerRows(list, currentSong.value);
  const prev = pick.value;
  const cur = currentKey.value;
  pick.value = shown.some((c) => songKey(c.song) === prev)
    ? prev
    : cur && shown.some((c) => songKey(c.song) === cur)
      ? cur
      : shown[0]
        ? songKey(shown[0].song)
        : "";
}

async function load(refresh = false) {
  const from = song.value;
  if (!from) return;
  const seq = ++loadSeq;
  loading.value = true;
  failed.value = false;
  try {
    const res = await loadVersions(from, refresh);
    if (seq !== loadSeq || versionTarget.value !== from) return;
    const list = res.candidates ?? [];
    candidates.value = list;
    choose(list);
  } catch {
    if (seq !== loadSeq) return;
    failed.value = true;
    candidates.value = [];
    pick.value = "";
  } finally {
    if (seq === loadSeq) loading.value = false;
  }
}

watch(versionTarget, (s) => {
  pick.value = "";
  candidates.value = [];
  failed.value = false;
  if (s) void load(false);
});

watch(() => route.path, (path, prev) => {
  if (prev != null) closePickerOnPath(path, prev);
});

watch(currentSong, () => {
  if (song.value && !loading.value && !failed.value) choose(candidates.value);
});

async function onConfirm() {
  const from = song.value;
  const to = chosen.value;
  if (!from || !to || !canConfirm.value) return;
  saving.value = true;
  try {
    await confirmVersion(from, to);
    closeVersionPicker();
  } finally {
    saving.value = false;
  }
}

function onKey(e: KeyboardEvent) {
  if (e.key === "Escape" && versionTarget.value) closeVersionPicker();
}
onMounted(() => window.addEventListener("keydown", onKey));
onBeforeUnmount(() => window.removeEventListener("keydown", onKey));
</script>

<template>
  <div v-if="song" class="scrim" @click="closeVersionPicker">
    <div class="dialog picker" role="dialog" aria-modal="true" aria-label="换版本" @click.stop>
      <header class="picker-head">
        <h2>换版本</h2>
        <button type="button" class="icon-btn" title="关闭" aria-label="关闭" @click="closeVersionPicker">
          <Icon name="x" />
        </button>
      </header>
      <p class="muted song-line ellipsis">{{ song.name }} · {{ song.artist }}</p>
      <div v-if="loading" class="state compact"><div class="spinner" /></div>
      <div v-else-if="failed" class="state compact">
        <strong>加载失败</strong>
        <span>点重新匹配再试一次</span>
      </div>
      <div v-else-if="!rows.length" class="state compact">
        <strong>没找到其它版本</strong>
      </div>
      <div v-else class="cands" role="radiogroup" :aria-label="`更换${song.name}的版本`">
        <label
          v-for="c in rows"
          :key="songKey(c.song)"
          class="cand"
          :class="{ active: pick === songKey(c.song) }"
        >
          <input v-model="pick" type="radio" :value="songKey(c.song)" />
          <span class="cand-body">
            <span class="cand-top">
              <span class="tag accent">{{ platformLabel(c.song.source) }}</span>
              <span v-if="songKey(c.song) === currentKey" class="tag">当前</span>
              <span class="name ellipsis">{{ c.song.name }}</span>
              <span v-if="c.score != null" class="score num faint">{{ c.score }}</span>
              <button type="button" class="btn ghost sm" title="试听" @click.stop.prevent="player.playNow(c.song)">
                <Icon name="play" :size="14" filled />
                试听
              </button>
            </span>
            <span class="cand-sub muted ellipsis">
              {{ c.song.artist }}
              <span v-if="c.song.duration" class="num"> · {{ fmtDuration(c.song.duration) }}</span>
            </span>
          </span>
        </label>
      </div>
      <div class="dialog-actions">
        <button type="button" class="btn" :disabled="loading || saving" @click="load(true)">重新匹配</button>
        <button type="button" class="btn primary" :disabled="!canConfirm" @click="onConfirm">确认</button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.picker {
  width: min(520px, calc(100vw - 32px));
}
.picker-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 8px;
}
.picker-head h2 {
  margin: 0;
}
.song-line {
  margin: 4px 0 12px;
}
.state.compact {
  padding: 28px 8px;
}
.cands {
  display: grid;
  gap: 4px;
  max-height: min(360px, 50vh);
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
  font-weight: 500;
}
.cand-top .btn {
  flex: none;
}
.score,
.cand-sub {
  font-size: var(--fs-xs);
}
.score {
  flex: none;
}
@media (max-width: 640px) {
  .picker {
    width: 100%;
  }
  .cand {
    min-height: 44px;
    align-items: center;
  }
}
</style>
