<script lang="ts">
/** What a file picker may offer: plugins (one or merged), manifests, zips, models. */
export const IMPORT_ACCEPT = ".js,.json,.zip,.toml,.yaml,.yml,.env,.txt";
</script>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import { RouterLink } from "vue-router";
import { useSetupStore, type SetupOutcome } from "../stores/setup";
import { useOpenLinkStore } from "../stores/openLink";
import { findOpenLink } from "../utils/openLink";
import Icon from "./Icon.vue";
import { setupImportRequest } from "./setupImport";

/*
 * 导入配置 (R4, docs/wiki/platform/setup-import.md): a file, pasted text or a link, recognised by the
 * sidecar, confirmed in the one import dialog, then applied. The settings page and 还没有音源 both
 * use this: what changes between them is only how loud it is.
 */
const props = defineProps<{
  /** Which entry opened it: "settings" or "nosources". */
  source: string;
  /** A short line above the buttons (the guide page's pitch). */
  blurb?: string;
  /** Open on this way in (the settings menu's 粘贴文本 / 从链接). */
  initial?: "paste" | "link";
  /** 从文件: a file was picked (by the settings page, in the menu item's own click) before this showed. */
  file?: { name: string; size: number; bytes: Promise<Uint8Array> };
}>();

const emit = defineEmits<{ close: [] }>();

/** The store refuses anything past this before it is read (setup.MaxInputBytes). */
const MAX_MB = 16;

const store = useSetupStore();
const mode = ref<"file" | "paste" | "link">(props.initial ?? "file");
const text = ref("");
const link = ref("");
const fileInput = ref<HTMLInputElement | null>(null);
const fileName = ref("");
const outcome = ref<SetupOutcome | null>(null);

const busy = computed(() => store.busy || !!setupImportRequest.value);
const err = computed(() => (outcome.value?.kind === "failed" ? outcome.value.message : ""));
const done = computed(() => (outcome.value?.kind === "done" ? outcome.value : null));
/** The one thing to do next when a plugin is waiting for a setting (a cookie, a client id). */
const fill = computed(() => done.value?.summary.fill ?? []);

function pickFile() {
  mode.value = "file";
  fileInput.value?.click();
}

/**
 * 选择文件: one file is one import (R4). Picking several at once (the system picker allows it) is
 * refused with a sentence rather than guessed at: a zip is a whole import of its own, and joining
 * two files into one text would misread both.
 */
async function onFile(e: Event) {
  const input = e.target as HTMLInputElement;
  const picked = Array.from(input.files ?? []);
  input.value = ""; // so picking the same file again still fires
  if (!picked.length) return;
  outcome.value = null;
  if (picked.length > 1) {
    outcome.value = { kind: "failed", message: "一次导入一个文件：音源可以合在一个 .js 文件里，也可以都放进一个 .zip" };
    return;
  }
  fileName.value = picked[0].name;
  outcome.value = await store.inspectFile(picked[0], props.source);
  try {
    settle(outcome.value);
  } finally {
    fileName.value = "";
  }
}

/**
 * After an import that went through the confirmation, the box closes again (the settings page shows
 * the result itself). A failure while recognising is shown right here, in the box, which stays open.
 */
function settle(o: SetupOutcome) {
  if (o.kind === "done") emit("close");
}

/** An opentone:// link or a setup code pasted into either field is opened as if it had been pressed (stores/openLink). */
function openLinkIn(field: { value: string }): boolean {
  const found = findOpenLink(field.value);
  if (!found) return false;
  field.value = "";
  useOpenLinkStore().open(found);
  return true;
}

async function paste() {
  outcome.value = null;
  if (openLinkIn(text)) return;
  outcome.value = await store.inspectText(text.value, props.source);
  if (outcome.value.kind !== "cancelled" && outcome.value.kind !== "empty") text.value = "";
  settle(outcome.value);
}

async function fromLink() {
  outcome.value = null;
  if (openLinkIn(link)) return;
  outcome.value = await store.inspectURL(link.value, props.source);
  if (outcome.value.kind !== "cancelled" && outcome.value.kind !== "empty") link.value = "";
  settle(outcome.value);
}

/**
 * 粘贴文本 / 从链接: shows the field; picking the open one again folds it away — the way in goes back to
 * 选择文件, the box stays (the user is still importing, not leaving).
 */
function show(it: "paste" | "link") {
  outcome.value = null;
  mode.value = mode.value === it ? "file" : it;
}

/*
 * 从文件: the settings page opens the picker in the menu item's own click — a picker opened a tick later
 * (once this control exists and its 「选择文件」 clicks) does not open — and hands the file over here: one
 * store call either way (useSetupStore.inspectFile), the same 16 MB refusal as the store's.
 */
onMounted(() => {
  void waitForFile();
});

/** 从文件: the settings page opened the picker; the file arrives when it is picked (never, if cancelled). */
async function waitForFile() {
  while (!props.file && !unmounted.value) await new Promise((r) => setTimeout(r, 100));
  if (props.file && !unmounted.value) await importPicked(props.file);
}

/** The control went away (closed, or the window moved on): stop waiting for a picker's answer. */
const unmounted = ref(false);
onUnmounted(() => (unmounted.value = true));

async function importPicked(f: { name: string; size: number; bytes: Promise<Uint8Array> }) {
  if (f.size > MAX_MB << 20) {
    outcome.value = { kind: "failed", message: `文件超过 ${MAX_MB} MB，一次最多 ${MAX_MB} MB` };
    return;
  }
  fileName.value = f.name;
  try {
    outcome.value = await store.inspectFile(new File([(await f.bytes).slice().buffer], f.name), props.source);
  } finally {
    fileName.value = "";
    if (outcome.value) settle(outcome.value);
  }
}
</script>

<template>
  <div class="import">
    <input ref="fileInput" type="file" :accept="IMPORT_ACCEPT" class="sr-only" aria-label="选择要导入的文件" @change="onFile" />
    <p v-if="blurb" class="blurb muted">{{ blurb }}</p>
    <div class="actions">
      <button type="button" class="btn primary" :disabled="busy" @click="pickFile">
        <Icon name="folder" :size="14" />
        选择文件
      </button>
      <button type="button" class="btn" :aria-expanded="mode === 'paste'" :disabled="busy" @click="show('paste')">
        <Icon name="compose" :size="14" />
        粘贴文本
      </button>
      <button type="button" class="btn" :aria-expanded="mode === 'link'" :disabled="busy" @click="show('link')">
        <Icon name="link" :size="14" />
        从链接
      </button>
    </div>
    <p class="faint formats">
      认得的：音源插件（.js，多个可以合在一个文件里）、插件清单（.json）、zip、模型服务（.env、LiteLLM 的 YAML、agent.toml、JSON）。一个文件 ≤ {{ MAX_MB }} MB。
    </p>

    <form v-if="mode === 'paste'" class="field paste" @submit.prevent="paste">
      <textarea v-model="text" class="input" rows="5" aria-label="粘贴配置文本" placeholder="把别人给你的文本贴在这里：OpenTone 配置码、.env 的内容、LiteLLM 的 model_list、插件清单、插件代码…" />
      <div class="field-actions">
        <button type="submit" class="btn primary" :disabled="busy || !text.trim()">识别</button>
        <button type="button" class="btn ghost" @click="show('paste')">收起</button>
      </div>
    </form>
    <form v-else-if="mode === 'link'" class="field link" @submit.prevent="fromLink">
      <div class="link-row">
        <input v-model="link" class="input" type="url" inputmode="url" placeholder="https://…/bundle.zip" aria-label="配置文件的链接" />
        <button type="submit" class="btn primary" :disabled="busy || !link.trim()">识别</button>
        <button type="button" class="btn ghost" @click="show('link')">收起</button>
      </div>
      <p class="faint">链接只收 https；可以指向一个插件、清单、zip 或模型配置。</p>
    </form>

    <p v-if="store.busy" class="faint working" role="status">正在识别{{ fileName ? ` ${fileName}` : "" }}…</p>
    <p v-if="err" class="tag danger err" role="alert">{{ err }}</p>
    <p v-else-if="outcome?.kind === 'empty'" class="faint">内容是空的。</p>

    <div v-if="done" class="result" role="status">
      <strong>{{ done.summary.text }}</strong>
      <ul v-if="done.summary.plugins.length || done.summary.models.length" class="result-rows">
        <li v-for="(r, i) in [...done.summary.plugins, ...done.summary.models]" :key="i" :class="{ bad: !r.ok }">
          <span>{{ r.name }}</span>
          <span class="faint">{{ r.ok ? "已导入" : r.message }}</span>
        </li>
      </ul>
      <p v-if="fill.length" class="fill">
        <Icon name="alert" :size="14" />
        <span>
          <template v-for="(f, i) in fill" :key="f.name">{{ i ? "、" : "" }}{{ f.name }}（{{ f.settings.join("、") }}）</template>
          还需要填写才能用：<RouterLink to="/settings" class="link">去「设置 → 音源」填</RouterLink>
        </span>
      </p>
    </div>
  </div>
</template>

<style scoped>
.import {
  display: grid;
  gap: 10px;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.formats {
  margin: 0;
  font-size: var(--fs-xs);
  line-height: 1.55;
}
.field {
  display: grid;
  gap: 8px;
}
.field .input {
  width: 100%;
  resize: vertical;
  line-height: 1.55;
}
.field-actions,
.link-row {
  display: flex;
  gap: 8px;
}
.link-row .input {
  flex: 1;
  min-width: 0;
}
.working {
  margin: 0;
  font-size: var(--fs-s);
}
.err {
  display: inline-block;
  height: auto;
  padding: 4px 8px;
  line-height: 1.5;
  white-space: normal;
}
.result {
  padding: 10px 12px;
  border-radius: var(--r-m);
  background: var(--hover);
  font-size: var(--fs-s);
}
.result strong {
  font-weight: 500;
}
.result-rows {
  display: grid;
  gap: 3px;
  margin: 6px 0 0;
  padding: 0;
  list-style: none;
}
.result-rows li {
  display: flex;
  gap: 8px;
  overflow-wrap: anywhere;
}
.result-rows li.bad {
  color: var(--danger);
}
.fill {
  display: flex;
  gap: 6px;
  align-items: flex-start;
  margin: 8px 0 0;
  color: var(--text-2);
  font-size: var(--fs-xs);
  line-height: 1.55;
}
.fill :deep(svg) {
  flex: none;
  margin-top: 2px;
}
.link {
  color: var(--accent);
}
@media (max-width: 640px) {
  .link-row {
    flex-wrap: wrap;
  }
  .link-row .input {
    flex-basis: 100%;
  }
}
</style>
