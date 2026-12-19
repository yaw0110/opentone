<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useDialogFocus } from "../composables/useDialogFocus";
import { useSetupStore } from "../stores/setup";
import type { SetupPlugin } from "../api";
import { capLabels, changeLines, hostRows, originLabel, previewSourceLines, settingsLine, shortSha } from "../utils/pluginView";
import Icon from "./Icon.vue";
import {
  cancelSetupImport,
  importTitle,
  initialPicks,
  isBlocked,
  keyLabel,
  needsModelChoice,
  pluginKindLabel,
  selectedCount,
  selectedModelIndexes,
  selectedModels,
  selectedPlugins,
  setupImportRequest,
  togglePick,
  type SetupPicks,
} from "./setupImport";

/*
 * The one import confirmation (R4, docs/wiki/platform/setup-import.md): every plugin and model the
 * input held, ticked or not, and one button that imports exactly the ticked ones. A single plugin is
 * just a list of one. What the user ticks is kept here; the store only hears the answer.
 */
const req = setupImportRequest;
const store = useSetupStore();
const box = ref<HTMLElement | null>(null);
const res = computed(() => req.value?.result);
const picks = ref<SetupPicks>({ picked: { plugins: [], models: [] }, models: [] });
/** Rows whose details are open (keyed "p3", "m0"). */
const open = ref<Record<string, boolean>>({});
/** 没认出的项: folded, and this is the element that keeps it that way (binding :open fights the user's clicks). */
const skippedEl = ref<HTMLDetailsElement | null>(null);
/** The hosts a plugin visits, the new ones marked (hostRows wants the install kind); a null list is none. */
const hostsOf = (p: { hosts?: string[]; newHosts?: string[]; kind: string }) => hostRows(p.hosts ?? [], p.newHosts ?? [], p.kind as "install");
/** The sources of a checked plugin, each with its own sites (new ones marked) and settings. */
const srcsOf = (p: Pick<SetupPlugin, "kind" | "sources">) => previewSourceLines(p);
const activate = ref(-1);
/** Model names fetched from a service for a model that came without one (by model index). */
const names = ref<Record<number, string[]>>({});
const listing = ref<Record<number, boolean>>({});
const nameErr = ref<Record<number, string>>({});

/** 「测试」 per model row: the answer (or the reason it did not answer). */
const testing = ref<Record<number, boolean>>({});
const testResult = ref<Record<number, { ok: boolean; message?: string }>>({});

/** Test one service with the key the import brought (the sidecar keeps the key). */
async function testModel(i: number) {
  const m = res.value?.models[i];
  if (!m || testing.value[i]) return;
  testing.value[i] = true;
  testResult.value[i] = await store.testModel(res.value!.stageId, m.index, picks.value.models[i] ?? "");
  testing.value[i] = false;
}

/** Fetch the names a model service lists, once per row (or with `again`). */
async function loadNames(i: number, again = false) {
  const m = res.value?.models[i];
  if (!m || !m.needsModel || listing.value[i]) return;
  if (!again && (names.value[i]?.length || nameErr.value[i])) return;
  listing.value[i] = true;
  try {
    const got = await store.listModels(res.value!.stageId, m.index);
    if (got.models.length) names.value[i] = got.models;
    else nameErr.value[i] = got.error || "这个服务没有列出模型";
  } finally {
    listing.value[i] = false;
  }
}

/** 「将更新已有服务」 per row, once a name is typed for a copy that brought none (the inspect could not tell). */
const dupOf = ref<Record<number, string>>({});
let dupSeq = 0;
watch(
  () => res.value,
  (r) => {
    picks.value = r ? initialPicks(r) : { picked: { plugins: [], models: [] }, models: [] };
    open.value = {};
    if (skippedEl.value) skippedEl.value.open = false;
    activate.value = -1;
    names.value = {};
    dupOf.value = {};
    listing.value = {};
    nameErr.value = {};
    testResult.value = {};
  },
  { immediate: true },
);

async function checkDuplicate(i: number, name: string) {
  const r = res.value;
  const m = r?.models[i];
  if (!r || !m || !m.needsModel) return;
  const mine = ++dupSeq;
  const dup = await store.duplicateOf(r.stageId, m.index, name);
  // a late answer for another import (or an older keystroke) must not land on these rows
  if (mine === dupSeq && res.value?.stageId === r.stageId) dupOf.value = { ...dupOf.value, [i]: dup };
}

const count = computed(() => (res.value ? selectedCount(res.value, picks.value) : 0));
const blocked = computed(() => !res.value || isBlocked(res.value, picks.value));
const chosenModels = computed(() => (res.value ? selectedModelIndexes(res.value, picks.value) : []));
const title = computed(() => (res.value ? importTitle(res.value) : ""));

/** A row that cannot be ticked yet: the model's name has to be picked or typed first. */
function locked(i: number) {
  const m = res.value?.models[i];
  return !!m && needsModelChoice(m, picks.value.models[i] ?? "");
}

/** 「导入所选（N）」: the rows that will be imported, counted the same way the button counts. */
const importLabel = computed(() => `导入所选（${count.value}）`);

function tick(kind: "plugins" | "models", i: number, on: boolean) {
  if (res.value) togglePick(picks.value, res.value, kind, i, on);
  if (kind === "models" && !picks.value.picked.models[i]) activate.value = -1;
}

/** Typing a name for a model that came without one ticks its row; clearing the name unticks it. */
function setName(i: number, v: string) {
  if (res.value) togglePick(picks.value, res.value, "models", i, !!v.trim(), v);
  void checkDuplicate(i, v);
}



function toggle(row: string) {
  open.value[row] = !open.value[row];
}

function choose(ok: boolean) {
  if (!ok || !res.value) {
    cancelSetupImport();
    return;
  }
  const r = res.value;
  req.value?.choose({
    plugins: selectedPlugins(r, picks.value),
    models: selectedModels(r, picks.value),
    // no 「设为当前使用」 chosen is "none", which the request leaves out: the sidecar refuses a negative index
    ...(chosenModels.value.includes(activate.value) ? { activate: activate.value } : {}),
  });
}
useDialogFocus(() => !!req.value, box, () => choose(false));

</script>

<template>
  <Teleport to="body">
    <Transition name="dlg">
      <div v-if="req && res" class="scrim" @click.self="choose(false)">
        <div ref="box" class="dialog import-dlg" role="dialog" aria-modal="true" :aria-label="title" tabindex="-1">
          <header class="dlg-head">
            <h2>{{ title }}</h2>
            <button type="button" class="icon-btn" aria-label="关闭" @click="choose(false)"><Icon name="x" /></button>
          </header>
          <p v-if="res.name && res.name !== title" class="faint blink">{{ res.name }}</p>

          <div class="body">
            <section v-if="res.plugins.length" class="group" aria-label="音源">
              <h3>音源</h3>
              <ul class="rows">
                <li v-for="(p, i) in res.plugins" :key="p.stageId" class="row" :class="{ off: !picks.picked.plugins[i] }">
                  <div class="row-main">
                    <label class="check pick">
                      <input type="checkbox" :checked="picks.picked.plugins[i]" :aria-label="`导入 ${p.name}`" @change="tick('plugins', i, ($event.target as HTMLInputElement).checked)" />
                      <span class="name">{{ p.name }}</span>
                    </label>
                    <span class="tag num">{{ p.version }}</span>
                    <span class="tag" :class="{ warn: p.kind !== 'install' }">{{ pluginKindLabel(p) }}</span>
                  </div>
                  <p class="line">
                    <span>{{ capLabels(p.caps).join("、") || "启用后可查看功能" }}</span>
                    <span v-if="p.hosts?.length" class="hosts-inline">· 访问 {{ p.hosts.join("、") }}</span>
                    <span v-else class="hosts-inline">· 不联网</span>
                  </p>
                  <p v-if="p.settings.length" class="line">
                    需要填写：{{ settingsLine(p.settings) }}<span class="faint">（装好后在「设置 → 音源」里填）</span>
                  </p>
                  <ul v-if="(p.sources?.length ?? 0) > 1" class="src-list" aria-label="这个插件带的音源">
                    <li v-for="s in srcsOf(p)" :key="s.id">
                      <span class="name">{{ s.name }}</span>
                      <span class="mono faint">{{ s.id }}</span>
                      <span class="faint">· {{ s.caps.join("、") || "—" }} · {{ s.hosts.map((h) => h.host).join("、") || "不联网" }}</span>
                      <span v-for="h in s.hosts.filter((x) => x.isNew)" :key="h.host" class="tag warn">新增 {{ h.host }}</span>
                      <span v-if="s.settings.length" class="faint">需要填写：{{ settingsLine(s.settings) }}</span>
                    </li>
                  </ul>
                  <p v-for="c in changeLines(p)" :key="c" class="line warn-line">{{ c }}</p>
                  <button type="button" class="more" :aria-expanded="!!open[`p${i}`]" @click="toggle(`p${i}`)">
                    <Icon name="chevron" :size="12" :class="{ turned: open[`p${i}`] }" />
                    {{ open[`p${i}`] ? "收起" : "更多" }}
                  </button>
                  <dl v-if="open[`p${i}`]" class="kv details">
                    <div v-if="p.author"><dt>作者</dt><dd>{{ p.author }}</dd></div>
                    <div v-if="p.description"><dt>说明</dt><dd>{{ p.description }}</dd></div>
                    <div><dt>来源</dt><dd class="wrap">{{ originLabel(p.origin, p.sourceUrl) }}<span v-if="p.source" class="faint">（{{ p.source }}）</span></dd></div>
                    <div>
                      <dt>将访问的网站</dt>
                      <dd>
                        <ul v-if="hostsOf(p).length" class="hosts" aria-label="将访问的网站">
                          <li v-for="h in hostsOf(p)" :key="h.host">
                            <span class="mono">{{ h.host }}</span>
                            <span v-if="h.isNew" class="tag warn">新增</span>
                          </li>
                        </ul>
                        <span v-else class="muted">不联网</span>
                      </dd>
                    </div>
                    <div><dt>校验码</dt><dd class="mono">{{ shortSha(p.sha256) }}</dd></div>
                  </dl>
                </li>
              </ul>
            </section>

            <section v-if="res.models.length" class="group" aria-label="模型">
              <h3>模型服务</h3>
              <ul class="rows">
                <li v-for="(m, i) in res.models" :key="m.index" class="row" :class="{ off: !picks.picked.models[i] }">
                  <div class="row-main">
                    <label class="check pick">
                      <input
                        type="checkbox"
                        :checked="picks.picked.models[i]"
                        :disabled="locked(i)"
                        :aria-label="`导入模型 ${m.model || m.host}`"
                        @change="tick('models', i, ($event.target as HTMLInputElement).checked)"
                      />
                      <span class="name">{{ m.name && m.name !== m.host ? `${m.name}（${m.host}）` : m.host }}</span>
                    </label>
                    <span class="tag" :class="{ accent: m.hasKey }">{{ keyLabel(m) }}</span>
                    <span v-if="m.duplicateOf || dupOf[i]" class="tag warn">将更新已有服务</span>
                  </div>
                  <div class="model-line">
                    <template v-if="m.needsModel">
                      <label class="faint" :for="`setup-model-${m.index}`">模型名</label>
                      <!--
                        The names the service lists when the sidecar can ask it (POST /api/agent/models,
                        O1c); until then (and whenever it fails) a name is typed. A datalist, not a
                        select: a typed name is always allowed.
                      -->
                      <input
                        :id="`setup-model-${m.index}`"
                        class="input model-input"
                        :value="picks.models[i]"
                        :list="names[m.index]?.length ? `setup-names-${m.index}` : undefined"
                        :placeholder="`${m.host} 上要用的模型名，例如 deepseek-chat`"
                        :aria-label="`${m.host} 的模型名`"
                        @focus="loadNames(i)"
                        @input="setName(i, ($event.target as HTMLInputElement).value)"
                      />
                      <datalist :id="`setup-names-${m.index}`">
                        <option v-for="n in names[m.index] ?? []" :key="n" :value="n" />
                      </datalist>
                      <button type="button" class="quiet" :disabled="listing[i]" @click="loadNames(i, true)">
                        {{ listing[i] ? "正在取模型名…" : names[i]?.length ? "重新取模型名" : "从服务取模型名" }}
                      </button>
                      <span v-if="names[i]?.length" class="faint names-hint">可从中选，也可以自己填</span>
                      <span v-else-if="nameErr[i]" class="faint names-hint">{{ nameErr[i] }}，请手填</span>
                    </template>
                    <template v-else>
                      <span class="mono">{{ m.model }}</span>
                    </template>
                  </div>
                  <label v-if="picks.picked.models[i] && (m.model || picks.models[i])" class="check set-active">
                    <input type="radio" name="setup-activate" :checked="activate === m.index" :aria-label="`把 ${m.host} 设为当前使用`" @change="activate = m.index" />
                    设为当前使用
                  </label>
                  <div class="test-line">
                    <button type="button" class="quiet" :disabled="testing[i]" @click="testModel(i)">
                      {{ testing[i] ? "正在测试…" : "测试" }}
                    </button>
                    <span v-if="testResult[i]" class="faint" :class="{ bad: !testResult[i].ok }" role="status">
                      {{ testResult[i].ok ? "连得上，可以用" : testResult[i].message }}
                    </span>
                  </div>
                  <button type="button" class="more" :aria-expanded="!!open[`m${i}`]" @click="toggle(`m${i}`)">
                    <Icon name="chevron" :size="12" :class="{ turned: open[`m${i}`] }" />
                    {{ open[`m${i}`] ? "收起" : "更多" }}
                  </button>
                  <dl v-if="open[`m${i}`]" class="kv details">
                    <div><dt>接口地址</dt><dd class="mono">{{ m.baseURL }}</dd></div>
                    <div v-if="m.contextWindow"><dt>上下文</dt><dd class="num">{{ m.contextWindow }}</dd></div>
                    <div v-if="m.duplicateOf || dupOf[i]"><dt>已有服务</dt><dd>导入会更新它{{ m.hasKey ? "，用新的 Key" : "，保留原来的 Key" }}</dd></div>
                  </dl>
                </li>
              </ul>
              <p class="faint hint">不选「设为当前使用」时，现在没有任何服务在用才会自动使用第一个。</p>
            </section>

            <details v-if="res.skipped.length" ref="skippedEl" class="skipped">
              <summary class="faint">没认出的 {{ res.skipped.length }} 项</summary>
              <ul>
                <li v-for="(s, i) in res.skipped" :key="i"><span class="mono">{{ s.name }}</span><span class="muted">{{ s.message }}</span></li>
              </ul>
            </details>

            <p class="warn-note">
              <Icon name="alert" :size="14" />
              <span>音源是第三方代码，OpenTone 不提供也不审核；它能访问上面列出的网站，能占用本机资源。只安装你信任的音源。</span>
            </p>
          </div>

          <div class="dialog-actions">
            <button type="button" class="btn" @click="choose(false)">取消</button>
            <button type="button" class="btn primary" :disabled="blocked" @click="choose(true)">{{ importLabel }}</button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.import-dlg {
  display: flex;
  flex-direction: column;
  width: min(560px, calc(100vw - 32px));
  max-height: calc(100vh - 64px);
  overflow: hidden; /* the list scrolls, the buttons stay */
}
.dlg-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex: none;
}
.dlg-head h2 {
  margin: 0;
  font-weight: 500;
  overflow-wrap: anywhere;
}
.blink {
  flex: none;
  margin: 4px 0 0;
  font-size: var(--fs-s);
}
.body {
  flex: 1;
  min-height: 0;
  overflow: auto;
  margin: 12px -4px 0;
  padding: 0 4px;
}
.group + .group {
  margin-top: 16px;
}
.group h3 {
  margin: 0 0 6px;
  color: var(--text-3);
  font-size: var(--fs-s);
  font-weight: 500;
}
.rows {
  display: grid;
  margin: 0;
  padding: 0;
  list-style: none;
}
.row {
  padding: 10px 0;
  border-top: 1px solid var(--line);
}
.row:first-child {
  border-top: 0;
}
.row.off .name,
.row.off .line,
.row.off .model-line {
  opacity: 0.55;
}
.row-main {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 8px;
}
.pick {
  gap: 8px;
  min-width: 0;
  margin-right: auto;
}
.name {
  overflow-wrap: anywhere;
}
.line {
  margin: 4px 0 0;
  color: var(--text-2);
  font-size: var(--fs-s);
  line-height: 1.5;
}
.warn-line {
  color: var(--text-2);
}
.src-list {
  display: grid;
  gap: 3px;
  margin: 6px 0 0;
  padding: 0 0 0 10px;
  list-style: none;
  border-left: 2px solid var(--line);
  font-size: var(--fs-s);
}
.src-list li {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 8px;
  overflow-wrap: anywhere;
}
.hosts-inline {
  color: var(--text-3);
}
.model-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-top: 6px;
  font-size: var(--fs-s);
}
.model-input {
  flex: 1;
  min-width: 180px;
  height: 30px;
}
.names-hint {
  flex-basis: 100%;
  font-size: var(--fs-xs);
}
.test-line .quiet,
.model-line .quiet {
  color: var(--accent);
  font-size: var(--fs-xs);
}
.test-line,
.names-hint + .test-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-top: 6px;
  font-size: var(--fs-xs);
}
.test-line .bad {
  color: var(--danger);
}
.set-active {
  margin-top: 6px;
  color: var(--text-2);
  font-size: var(--fs-s);
}
.more {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  margin-top: 6px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--text-3);
  font-size: var(--fs-xs);
  cursor: pointer;
}
.more :deep(svg) {
  transition: transform var(--fast) var(--ease);
}
.more :deep(svg.turned) {
  transform: rotate(90deg);
}
.details {
  margin-top: 8px;
  padding: 10px 12px;
  border-radius: var(--r-m);
  background: var(--hover);
}
.details > div {
  grid-template-columns: 88px minmax(0, 1fr);
}
.wrap {
  overflow-wrap: anywhere;
}
.hosts {
  display: grid;
  gap: 4px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.hosts li {
  display: flex;
  align-items: center;
  gap: 8px;
}
.hint {
  margin: 8px 0 0;
  font-size: var(--fs-xs);
}
.skipped {
  margin-top: 16px;
  font-size: var(--fs-s);
}
.skipped summary {
  cursor: pointer;
}
.skipped ul {
  display: grid;
  gap: 6px;
  margin: 8px 0 0;
  padding: 0 0 0 14px;
}
.skipped li {
  display: grid;
  gap: 2px;
}
.warn-note {
  display: flex;
  gap: 8px;
  align-items: flex-start;
  margin: 16px 0 0;
  padding: 10px 12px;
  border-radius: var(--r-m);
  background: var(--hover);
  color: var(--text-2);
  font-size: var(--fs-s);
  line-height: 1.55;
}
.warn-note :deep(svg) {
  flex: none;
  margin-top: 3px;
}
.dialog-actions {
  flex: none;
  padding-top: 14px;
  border-top: 1px solid var(--line);
  margin-top: 12px;
}
.dlg-enter-active,
.dlg-leave-active {
  transition: opacity var(--slow) var(--ease);
}
.dlg-enter-from,
.dlg-leave-to {
  opacity: 0;
}
@media (max-width: 640px) {
  /* base.css turns .dialog into a full-width bottom sheet on phones; the list scrolls, the buttons stay put. */
  .import-dlg {
    width: 100%;
    max-height: calc(100% - var(--safe-top) - 12px);
    padding-bottom: 0;
  }
  .dialog-actions {
    padding-bottom: calc(16px + var(--safe-bottom));
  }
  .details > div {
    grid-template-columns: minmax(0, 1fr);
    gap: 2px;
  }
}
</style>
