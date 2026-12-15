<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { platformLabel } from "../platforms";
import { useDownloadsStore } from "../stores/downloads";
import Icon from "../ui/Icon.vue";
import {
  filterTasks,
  fmtBytes,
  fmtEta,
  fmtSpeed,
  downloadErrorText,
  stageLabel,
  verifySummary,
  type DlFilter,
} from "../utils/downloadStatus";
import { coverSrc, type DownloadTask, type ExportRequest } from "../api";
import { desktopDownloadTools } from "../platform";

const dl = useDownloadsStore();
const desktopTools = desktopDownloadTools();
const tab = ref<"downloads" | "exports">("downloads");
const filter = ref<DlFilter>("all");
const selected = ref<Set<string>>(new Set());
const confirm = ref<{ id: string; deleteFile: boolean } | null>(null);
const exportDlg = ref(false);
const exportForm = ref({
  format: "mp3" as ExportRequest["format"],
  bitrate: 320,
  outDir: "",
  embedTags: true,
  writeLrc: true,
});

function onKey(e: KeyboardEvent) {
  if (e.key !== "Escape") return;
  if (exportDlg.value) exportDlg.value = false;
  else if (confirm.value) confirm.value = null;
}

onMounted(() => {
  dl.start();
  window.addEventListener("keydown", onKey);
});
onUnmounted(() => {
  /* keep SSE alive globally via store.start — don't stop */
  window.removeEventListener("keydown", onKey);
});

const shown = computed(() => filterTasks(dl.tasks, filter.value));

const allSelected = computed(
  () => shown.value.length > 0 && shown.value.every((t) => selected.value.has(t.id)),
);

function toggleAll() {
  if (allSelected.value) {
    selected.value = new Set();
    return;
  }
  selected.value = new Set(shown.value.map((t) => t.id));
}

function toggle(id: string) {
  const next = new Set(selected.value);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  selected.value = next;
}

function openExport(ids?: string[]) {
  if (ids?.length) selected.value = new Set(ids);
  if (!selected.value.size && !ids?.length) return;
  exportDlg.value = true;
}

async function pickOutDir() {
  const { pickDirectory } = await import("../platform");
  const dir = await pickDirectory();
  if (dir) exportForm.value.outDir = dir;
}

async function pickLocalFiles() {
  const { pickFiles } = await import("../platform");
  const paths = await pickFiles(["mp3", "flac", "m4a", "ogg", "wav", "aac"]);
  if (!paths.length) return;
  await dl.startExport({
    items: paths.map((path) => ({ path })),
    format: exportForm.value.format,
    bitrate: exportForm.value.bitrate,
    outDir: exportForm.value.outDir || undefined,
    embedTags: exportForm.value.embedTags,
    writeLrc: exportForm.value.writeLrc,
  });
  tab.value = "exports";
}

async function submitExport() {
  const ids = [...selected.value];
  if (!ids.length) {
    exportDlg.value = false;
    return;
  }
  await dl.startExport({
    items: ids.map((downloadId) => ({ downloadId })),
    format: exportForm.value.format,
    bitrate: exportForm.value.bitrate,
    outDir: exportForm.value.outDir || undefined,
    embedTags: exportForm.value.embedTags,
    writeLrc: exportForm.value.writeLrc,
  });
  exportDlg.value = false;
  selected.value = new Set();
  tab.value = "exports";
}

function askRemove(id: string, deleteFile: boolean) {
  confirm.value = { id, deleteFile };
}

async function doRemove() {
  if (!confirm.value) return;
  await dl.remove(confirm.value.id, confirm.value.deleteFile);
  confirm.value = null;
}

function progressPct(t: DownloadTask) {
  return Math.round((t.progress || 0) * 100);
}

const hideBroken = (e: Event) => ((e.target as HTMLImageElement).style.opacity = "0");

const filters: { id: DlFilter; label: string }[] = [
  { id: "all", label: "全部" },
  { id: "active", label: "进行中" },
  { id: "done", label: "已完成" },
  { id: "error", label: "失败" },
];

watch(tab, () => {
  selected.value = new Set();
});
</script>

<template>
  <div class="page">
    <header class="page-head" :class="{ 'has-tabs': desktopTools }">
      <h1>下载</h1>
      <span class="spacer" />
      <span v-if="desktopTools">
        <button type="button" class="btn sm" @click="pickLocalFiles">添加本地文件…</button>
      </span>
    </header>
    <div v-if="desktopTools" class="tab-row">
      <button type="button" :class="{ active: tab === 'downloads' }" @click="tab = 'downloads'">下载</button>
      <button type="button" :class="{ active: tab === 'exports' }" @click="tab = 'exports'">导出</button>
    </div>

    <template v-if="tab === 'downloads'">
      <div class="toolbar">
        <div class="chips" role="group" aria-label="筛选">
          <button
            v-for="f in filters"
            :key="f.id"
            type="button"
            class="chip"
            :class="{ active: filter === f.id }"
            @click="filter = f.id"
          >
            {{ f.label }}
          </button>
        </div>
        <span class="spacer" />
        <template v-if="selected.size">
          <span class="muted">已选 {{ selected.size }}</span>
          <span v-if="desktopTools">
            <button type="button" class="btn primary sm" @click="openExport()">导出为…</button>
          </span>
        </template>
      </div>

      <div v-if="shown.length" class="list">
        <label class="select-all check muted">
          <input type="checkbox" :checked="allSelected" @change="toggleAll" />
          全选
        </label>
        <div v-for="t in shown" :key="t.id" class="row">
          <input
            type="checkbox"
            class="pick"
            :checked="selected.has(t.id)"
            :aria-label="`选择 ${t.song.name}`"
            @change="toggle(t.id)"
          />
          <img
            v-if="coverSrc(t.song.cover)"
            :src="coverSrc(t.song.cover)"
            alt=""
            class="cover"
            loading="lazy"
            decoding="async"
            referrerpolicy="no-referrer"
            @error="hideBroken"
          />
          <div v-else class="cover" />
          <div class="meta">
            <div class="title ellipsis" :title="`${t.song.name} — ${t.song.artist}`">
              {{ t.song.name }}
              <span class="artist muted">{{ t.song.artist }}</span>
            </div>
            <div class="status">
              <span class="tag">{{ platformLabel(t.source || t.song.source) }}</span>
              <span class="pill" :class="{ ok: t.status === 'done', danger: t.status === 'error', idle: t.status === 'queued' }">{{ stageLabel(t.stage, t.status) }}</span>
              <template v-if="t.status === 'running' || t.status === 'queued'">
                <span class="tag num">{{ progressPct(t) }}%</span>
                <span v-if="t.bytes || t.total" class="faint num">
                  {{ fmtBytes(t.bytes) }}/{{ fmtBytes(t.total) }}
                </span>
                <span v-if="fmtSpeed(t.speed)" class="tag">{{ fmtSpeed(t.speed) }}</span>
                <span v-if="fmtEta(t.eta)" class="faint">剩余 {{ fmtEta(t.eta) }}</span>
              </template>
              <template v-if="t.status === 'done' && t.verify">
                <span class="tag ok">{{ verifySummary(t) }}</span>
                <span v-if="t.verify.preview" class="tag warn">试听片段</span>
                <span v-if="t.verify.warnings?.length" class="tag warn">{{ t.verify.warnings.join("；") }}</span>
              </template>
              <span v-if="t.error" class="tag danger">{{ downloadErrorText(t) }}</span>
            </div>
            <div v-if="t.status === 'running' || t.status === 'queued'" class="progress">
              <i :style="{ width: progressPct(t) + '%' }" />
            </div>
          </div>
          <div class="actions">
            <button
              v-if="t.status === 'error'"
              type="button"
              class="icon-btn"
              title="重试"
              aria-label="重试"
              @click="dl.retry(t.id)"
            >
              <Icon name="retry" />
            </button>
            <button
              v-if="desktopTools && t.path"
              type="button"
              class="icon-btn"
              title="在 Finder 中显示"
              aria-label="在 Finder 中显示"
              @click="dl.reveal(t.path!)"
            >
              <Icon name="folder" />
            </button>
            <span v-if="desktopTools && t.status === 'done'">
              <button
                type="button"
                class="icon-btn"
                title="导出"
                aria-label="导出"
                @click="openExport([t.id])"
              >
                <Icon name="export" />
              </button>
            </span>
            <button
              type="button"
              class="icon-btn"
              title="删除记录"
              aria-label="删除记录"
              @click="askRemove(t.id, false)"
            >
              <Icon name="x" />
            </button>
            <button
              v-if="t.path"
              type="button"
              class="icon-btn danger"
              title="删除文件"
              aria-label="删除文件"
              @click="askRemove(t.id, true)"
            >
              <Icon name="trash" />
            </button>
          </div>
        </div>
      </div>
      <div v-else class="state"><strong>暂无下载任务</strong></div>
    </template>

    <template v-else>
      <div v-if="dl.exports.length" class="list">
        <div v-for="t in dl.exports" :key="t.id" class="row export-row">
          <img
            v-if="coverSrc(t.song?.cover)"
            :src="coverSrc(t.song.cover)"
            alt=""
            class="cover"
            loading="lazy"
            decoding="async"
            referrerpolicy="no-referrer"
            @error="hideBroken"
          />
          <div v-else class="cover" />
          <div class="meta">
            <div class="title ellipsis">{{ t.song?.name || t.inPath || t.id }}</div>
            <div class="status">
              <span class="pill" :class="{ ok: t.status === 'done', danger: t.status === 'error', idle: t.status === 'queued' }">{{ stageLabel(t.stage, t.status) }}</span>
              <span class="tag">{{ t.format }}</span>
              <span class="tag num">{{ progressPct(t) }}%</span>
              <span v-if="t.error" class="tag danger">{{ downloadErrorText(t) }}</span>
            </div>
            <div v-if="t.status === 'running' || t.status === 'queued'" class="progress">
              <i :style="{ width: progressPct(t) + '%' }" />
            </div>
          </div>
          <div class="actions">
            <button
              v-if="desktopTools && (t.path || t.outPath)"
              type="button"
              class="icon-btn"
              title="在 Finder 中显示"
              aria-label="在 Finder 中显示"
              @click="dl.reveal(t.path || t.outPath!)"
            >
              <Icon name="folder" />
            </button>
          </div>
        </div>
      </div>
      <div v-else class="state"><strong>暂无导出任务</strong></div>
    </template>

    <div
      v-if="confirm"
      class="scrim"
      role="presentation"
      @click.self="confirm = null"
    >
      <div class="dialog" role="dialog" aria-modal="true" :aria-label="confirm.deleteFile ? '删除文件' : '删除记录'">
        <p>{{ confirm.deleteFile ? "删除记录并删除本地文件？" : "仅删除下载记录（保留文件）？" }}</p>
        <div class="dialog-actions">
          <button type="button" class="btn" @click="confirm = null">取消</button>
          <button type="button" class="btn primary" @click="doRemove">确认</button>
        </div>
      </div>
    </div>

    <div
      v-if="exportDlg"
      class="scrim"
      role="presentation"
      @click.self="exportDlg = false"
    >
      <div class="dialog" role="dialog" aria-modal="true" aria-label="导出为">
        <h2>导出为…</h2>
        <label class="field">
          <span>格式</span>
          <select v-model="exportForm.format" class="select">
            <option value="mp3">MP3</option>
            <option value="flac">FLAC</option>
            <option value="m4a">M4A</option>
            <option value="wav">WAV</option>
          </select>
        </label>
        <label v-if="exportForm.format === 'mp3' || exportForm.format === 'm4a'" class="field">
          <span>码率</span>
          <select v-model.number="exportForm.bitrate" class="select">
            <option :value="320">320</option>
            <option :value="192">192</option>
            <option :value="128">128</option>
          </select>
        </label>
        <label class="field">
          <span>输出目录</span>
          <div class="dir-row">
            <input
              v-model="exportForm.outDir"
              type="text"
              class="input"
              placeholder="默认 downloadDir/export/<format>"
            />
            <button type="button" class="btn" @click="pickOutDir">选择</button>
          </div>
        </label>
        <label class="check check-gap">
          <input v-model="exportForm.embedTags" type="checkbox" /> 嵌入标签
        </label>
        <label class="check check-gap">
          <input v-model="exportForm.writeLrc" type="checkbox" /> 生成 .lrc
        </label>
        <div class="dialog-actions">
          <button type="button" class="btn" @click="exportDlg = false">取消</button>
          <button type="button" class="btn primary" @click="submitExport">开始导出</button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.list {
  display: grid;
  gap: 2px;
}
.select-all {
  margin: 4px 0 8px;
  padding: 0 8px;
}
.row {
  display: grid;
  grid-template-columns: 20px 40px minmax(0, 1fr) auto;
  align-items: center;
  gap: 12px;
  min-height: 60px;
  padding: 8px 10px;
  border-radius: calc(var(--r-s) + 4px);
  transition: background var(--fast) var(--ease);
}
.export-row {
  grid-template-columns: 40px minmax(0, 1fr) auto;
}
.row:hover,
.row:focus-within {
  background: var(--hover);
}
.pick {
  margin: 0;
}
.cover {
  width: 40px;
  height: 40px;
  border-radius: var(--r-s);
  background: var(--select);
  object-fit: cover;
}
.meta {
  min-width: 0;
  display: grid;
  gap: 4px;
}
.title {
  font-weight: 500;
}
.artist {
  font-weight: 400;
  margin-left: 6px;
  color: var(--text-3);
}
.status {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  color: var(--text-2);
  font-size: var(--fs-xs);
}
.status .tag.danger {
  white-space: normal;
  min-width: 0;
  max-width: 100%;
}
.progress {
  margin-top: 2px;
}
.actions {
  display: flex;
  gap: 2px;
  opacity: 0;
  transition: opacity var(--fast) var(--ease);
}
.row:hover .actions,
.row:focus-within .actions {
  opacity: 1;
}
.dir-row {
  display: flex;
  gap: 8px;
}
.dir-row .input {
  flex: 1;
  min-width: 0;
}
.dialog .check {
  display: flex;
}
.check-gap + .check-gap {
  margin-top: 8px;
}
@media (max-width: 640px) {
  .row {
    grid-template-columns: auto 36px minmax(0, 1fr) auto;
    gap: 8px;
    min-height: 0;
    padding: 4px;
  }
  .export-row {
    grid-template-columns: 36px minmax(0, 1fr) auto;
  }
  .actions {
    flex-wrap: nowrap;
    opacity: 1;
  }
}
</style>
