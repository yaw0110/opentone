<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from "vue";
import {
  ApiError,
  createAgentService,
  deleteAgentService,
  detectAgentModels,
  getAgentConfig,
  getAgentPreset,
  getAgentPresets,
  listStageModels,
  testAgentConfig,
  updateAgentService,
  type AgentConfigView,
  type AgentDetectResult,
  type AgentDetected,
  type AgentPresetDetail,
  type AgentPresetModel,
  type AgentPresetsView,
  type AgentService,
} from "../../api";
import { useChatStore } from "../../stores/chat";
import { useUiStore } from "../../stores/ui";
import Icon from "../../ui/Icon.vue";
import { emptyServiceForm, serviceBody, serviceHost, serviceTestBody, type ServiceForm } from "../../utils/agentConfigForm";
import { readAgentFailure } from "../../utils/agentStream";
import { forgetDraft, readModelDraft, rememberDraft, type ModelsFrom } from "../../utils/agentConfigDraft";
import { OTHER_CARD, detectedPick, modelOptions, presetCard, presetModels, type ModelCard } from "../../utils/modelOptions";

/*
 * The saved services, plus 「＋」 for a new one. A new one starts from the sidecar's provider cards
 * (GET /api/agent/presets: address, environment names, 「去申请 Key」 link) - no provider is written
 * here. Picking a card fills the address and puts the cursor in the Key box; the model names come from
 * the service itself (POST /api/agent/models), else the catalogue (GET /api/agent/presets/{id}), else
 * typing. A local service (Ollama, LM Studio) is found by GET /api/agent/detect when the new form
 * opens, and 「使用」 saves it and puts it in use after the usual connection test.
 *
 * The form is a module-memory draft (utils/agentConfigDraft): leaving the page and coming back keeps
 * what was typed, key included; a save or 「清空」 drops it. Nothing is written to disk.
 */
defineProps<{ compact?: boolean }>();
const emit = defineEmits<{ done: [] }>();
const chat = useChatStore();
const services = ref<AgentService[]>([]);
const active = ref("");
/** The card being edited: a saved service's id, or "new". */
const picked = ref("");
const form = ref<ServiceForm>(emptyServiceForm());
const editing = ref(false);
const busy = ref(false);
const confirmDelete = ref(false);
const result = ref<{ ok: boolean; message: string; hint?: string } | null>(null);
const presets = ref<AgentPresetsView | null>(null);
const presetQuery = ref("");
/** The card the form was filled from ("" = a saved service, "other" = 自己填地址). */
const preset = ref("");
const detail = ref<AgentPresetDetail | null>(null);
const listed = ref<string[]>([]);
const modelsFrom = ref<ModelsFrom>("none");
const manual = ref(false);
const detect = ref<AgentDetectResult | null>(null);
const detectedModel = ref<Record<string, string>>({});
const keyBox = ref<HTMLInputElement | null>(null);
const urlBox = ref<HTMLInputElement | null>(null);
const modelBox = ref<HTMLInputElement | null>(null);

const current = computed(() => services.value.find((v) => v.id === picked.value));
const isNew = computed(() => picked.value === "new");
const hasKey = computed(() => !!current.value?.hasKey && !form.value.clearKey);
const step = computed(() => (!form.value.baseURL.trim() || !form.value.model.trim() ? 1 : 3));
const cards = computed(() => presetCard(presets.value, presetQuery.value));
const chosen = computed(() => cards.value.find((c) => c.id === preset.value));
const catalog = computed<AgentPresetModel[]>(() => presetModels(detail.value));
const options = computed(() => modelOptions({ listed: listed.value, catalog: catalog.value, typed: manual.value ? form.value.model : "" }));
const found = computed(() => detect.value?.found ?? []);

function snapshot() {
  return { form: { ...form.value }, preset: preset.value, models: [...listed.value], modelsFrom: modelsFrom.value, detect: detect.value };
}

function remember() {
  rememberDraft(picked.value, snapshot());
}

function touch() {
  remember();
}

function load(cfg: AgentConfigView, pick?: string) {
  services.value = cfg.services ?? [];
  active.value = cfg.active ?? "";
  select(pick && services.value.some((v) => v.id === pick) ? pick : active.value || services.value[0]?.id || "new", false);
}

function select(id: string, open = true) {
  picked.value = id;
  confirmDelete.value = false;
  result.value = null;
  editing.value = open || id === "new";
  const d = readModelDraft(id);
  const saved = services.value.find((x) => x.id === id);
  const blank = !d.form.baseURL && !d.form.model && !d.form.apiKey && !d.preset && d.models.length === 0 && !d.detect;
  if (!blank) {
    form.value = { ...d.form };
    preset.value = d.preset;
    listed.value = [...d.models];
    modelsFrom.value = d.modelsFrom;
    detect.value = d.detect;
    manual.value = !d.models.length && !!d.form.model;
  } else if (saved) {
    form.value = { baseURL: saved.baseURL, model: saved.model, apiKey: "", clearKey: false, contextWindow: saved.contextWindow ? String(saved.contextWindow) : "" };
    preset.value = "";
    listed.value = [];
    modelsFrom.value = "none";
    detect.value = null;
    manual.value = true;
  } else {
    form.value = emptyServiceForm();
    preset.value = "";
    listed.value = [];
    modelsFrom.value = "none";
    detect.value = null;
    manual.value = false;
  }
  if (id === "new" && !detect.value) void loadDetect();
  // coming back to a draft: its models are only in the draft, the catalogue is asked again
  if (preset.value && preset.value !== OTHER_CARD.id) void loadDetail(preset.value);
}

async function loadPresets() {
  try {
    presets.value = await getAgentPresets();
  } catch {
    presets.value = null;
  }
}

async function loadDetect() {
  try {
    detect.value = await detectAgentModels();
  } catch {
    detect.value = { found: [] };
  }
}

async function pickCard(c: ModelCard) {
  if (preset.value !== c.id) {
    form.value.apiKey = "";
    form.value.clearKey = false;
  }
  preset.value = c.id;
  form.value.baseURL = c.baseURL;
  form.value.model = "";
  detail.value = null;
  listed.value = [];
  modelsFrom.value = "none";
  manual.value = c.id === OTHER_CARD.id;
  remember();
  if (c.id !== OTHER_CARD.id) {
    await loadDetail(c.id);
    if (!c.needsKey) await loadModels();
  }
  await nextTick();
  if (c.id === OTHER_CARD.id) urlBox.value?.focus();
  else if (c.needsKey) keyBox.value?.focus();
  else modelBox.value?.focus();
}

async function loadDetail(id: string) {
  let d: typeof detail.value = null;
  try {
    d = await getAgentPreset(id);
  } catch {
    d = null;
  }
  if (preset.value !== id) return; // another card was picked meanwhile: this answer is not for it
  detail.value = d;
  if (modelsFrom.value === "none" && catalog.value.length) modelsFrom.value = "catalog";
  remember();
}

/** The real model list first, the catalogue second, typing last. */
async function loadModels() {
  const baseURL = form.value.baseURL.trim();
  if (!baseURL) return;
  const asked = preset.value;
  let r: Awaited<ReturnType<typeof listStageModels>> | null = null;
  try {
    r = await listStageModels({ baseURL, apiKey: form.value.apiKey });
  } catch {
    r = null;
  }
  // another card (or address) was picked meanwhile: this list is not for it
  if (preset.value !== asked || form.value.baseURL.trim() !== baseURL) return;
  if (r && !r.error && r.models?.length) {
    listed.value = r.models;
    modelsFrom.value = "service";
  } else {
    listed.value = [];
    modelsFrom.value = catalog.value.length ? "catalog" : "none";
  }
  if (form.value.model && !options.value.some((m) => m.id === form.value.model)) manual.value = true;
  remember();
}

function changeCard() {
  preset.value = "";
  remember();
}

async function useDetected(f: AgentDetected) {
  const pick = detectedPick(f).pick(detectedModel.value[f.id]);
  preset.value = pick.preset;
  form.value.baseURL = pick.baseURL;
  form.value.model = pick.model;
  form.value.apiKey = "";
  listed.value = [...pick.models];
  modelsFrom.value = "service";
  manual.value = false;
  remember();
  if (pick.preset) await loadDetail(pick.preset); // the catalogue knows which models cannot call tools
  await testAndSave();
}

onMounted(async () => {
  void loadPresets();
  try {
    load(await getAgentConfig());
  } catch {
    select("new");
  }
});

function failure(e: unknown) {
  const f = e instanceof ApiError ? readAgentFailure(e.body) : { code: "", message: "出错了" };
  return { ok: false, message: f.message, hint: f.hint };
}

async function testAndSave() {
  busy.value = true;
  result.value = null;
  const key = picked.value;
  try {
    const t = await testAgentConfig(serviceTestBody(form.value, isNew.value ? null : picked.value));
    if (!t.ok) {
      result.value = { ok: false, message: t.error?.message ?? "连不上", hint: t.error?.hint };
      return;
    }
    const body = { ...serviceBody(form.value), activate: true };
    const cfg = isNew.value ? await createAgentService(body) : await updateAgentService(key, body);
    forgetDraft(key);
    load(cfg, cfg.id);
    result.value = { ok: true, message: "连接成功，已保存并使用" };
    await chat.refreshConfig();
    // R9: a model configured in the guide puts a window that never chose a mode into Agent mode.
    useUiStore().adoptAgentMode();
    setTimeout(() => emit("done"), 600);
  } catch (e) {
    result.value = failure(e);
  } finally {
    busy.value = false;
  }
}

/** 「清空」: this card's draft and its fields. A saved service goes back to what is saved. */
function clear() {
  forgetDraft(picked.value);
  const saved = services.value.find((x) => x.id === picked.value);
  form.value = saved
    ? { baseURL: saved.baseURL, model: saved.model, apiKey: "", clearKey: false, contextWindow: saved.contextWindow ? String(saved.contextWindow) : "" }
    : emptyServiceForm();
  preset.value = "";
  listed.value = [];
  modelsFrom.value = "none";
  manual.value = !!saved;
  result.value = null;
}

async function remove() {
  if (!confirmDelete.value) {
    confirmDelete.value = true;
    return;
  }
  busy.value = true;
  try {
    forgetDraft(picked.value);
    load(await deleteAgentService(picked.value));
    await chat.refreshConfig();
  } catch (e) {
    result.value = failure(e);
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <div class="guide" :class="{ compact }">
    <div v-if="!compact" class="intro">
      <h2>先接上一个模型</h2>
      <p class="muted">助手用你自己的模型服务（OpenAI 兼容接口）。Key 只存在本机，界面不会再显示它。</p>
    </div>
    <ol class="steps">
      <li :class="{ done: step > 1, now: step === 1 }">
        <div class="num">1</div>
        <div class="body">
          <h3>选择服务</h3>
          <div v-if="services.length" class="presets saved">
            <button
              v-for="v in services"
              :key="v.id"
              type="button"
              class="preset"
              :class="{ on: picked === v.id }"
              :aria-pressed="picked === v.id"
              :title="v.baseURL"
              @click="select(v.id)"
            >
              <strong class="ellipsis">{{ v.model }}</strong>
              <span class="faint ellipsis">
                <i v-if="v.id === active" class="live" aria-hidden="true" />{{ v.id === active ? "使用中 · " : "" }}{{ serviceHost(v.baseURL) }}
              </span>
            </button>
            <button type="button" class="preset add" :class="{ on: isNew }" aria-label="新建服务" title="新建服务" @click="select('new')">
              <Icon name="plus" :size="18" />
            </button>
          </div>

          <template v-if="isNew">
            <div v-if="found.length" class="local">
              <div v-for="f in found" :key="f.id" class="local-row">
                <div class="local-head">
                  <strong>{{ detectedPick(f).title }}</strong>
                  <button type="button" class="cap small-btn" :disabled="busy" @click="useDetected(f)">使用</button>
                </div>
                <div class="row">
                  <select v-if="f.models.length > 1" v-model="detectedModel[f.id]" class="input" aria-label="本机模型">
                    <option v-for="m in f.models" :key="m" :value="m">{{ m }}</option>
                  </select>
                  <span class="faint">{{ f.baseURL }}</span>
                </div>
              </div>
            </div>

            <div v-if="!preset" class="providers">
              <input v-model="presetQuery" class="input search" type="search" placeholder="搜索服务商（更多里找）" aria-label="搜索服务商" />
              <div class="presets cards">
                <button
                  v-for="c in cards"
                  :key="c.id"
                  type="button"
                  class="preset"
                  :class="{ other: c.id === OTHER_CARD.id }"
                  @click="pickCard(c)"
                >
                  <strong class="ellipsis">{{ c.name }}</strong>
                  <span class="faint ellipsis">{{ c.host }}</span>
                </button>
              </div>
            </div>

            <div v-else class="chosen">
              <div class="chosen-head">
                <strong>{{ chosen?.name || preset }}</strong>
                <span class="faint">{{ chosen?.host || serviceHost(form.baseURL) }}</span>
                <button type="button" class="quiet small" @click="changeCard">换一个</button>
              </div>
              <label class="field"><span>接口地址</span><input ref="urlBox" v-model="form.baseURL" class="input" type="url" placeholder="https://…/v1" @input="remember" /></label>
              <div v-if="chosen?.doc && !chosen?.local" class="doc">
                <a :href="chosen.doc" target="_blank" rel="noopener noreferrer">去申请 Key</a>
              </div>
              <p v-else-if="chosen?.local" class="faint doc">本机服务，不需要 Key</p>
            </div>
          </template>

          <button v-if="!isNew" type="button" class="quiet small" @click="editing = !editing">{{ editing ? "收起" : "修改" }}</button>
          <div v-if="editing && !isNew" class="adv">
            <label class="field"><span>接口地址</span><input v-model="form.baseURL" class="input" type="url" placeholder="https://…/v1" @input="remember" /></label>
            <label class="field">
              <span>上下文窗口（token，留空自动，最小 16384）</span>
              <input v-model="form.contextWindow" class="input" type="text" inputmode="numeric" placeholder="自动" @input="remember" />
            </label>
            <button type="button" class="quiet small danger" :disabled="busy" @click="remove">
              {{ confirmDelete ? "再点一次确认删除" : "删除这个服务" }}
            </button>
          </div>
        </div>
      </li>
      <li :class="{ done: step > 2 && (hasKey || !!form.apiKey.trim()), now: false }">
        <div class="num">2</div>
        <div class="body">
          <h3>填写 Key</h3>
          <input
            ref="keyBox"
            v-model="form.apiKey"
            class="input key"
            type="password"
            autocomplete="off"
            :placeholder="hasKey ? '已保存（留空不改）' : isNew && chosen?.local ? '本机服务不需要 Key' : '粘贴服务商给你的 Key'"
            aria-label="API Key"
            @input="form.clearKey = false; remember()"
            @blur="loadModels"
          />
          <button v-if="hasKey" type="button" class="quiet small" @click="form.clearKey = true; remember()">清除已保存的 Key</button>
        </div>
      </li>
      <li :class="{ now: step === 3 && !result?.ok, done: result?.ok }">
        <div class="num">3</div>
        <div class="body">
          <h3>测试连接</h3>
          <template v-if="isNew">
            <label class="field"><span>模型名</span>
              <template v-if="options.length && !manual">
                <select v-model="form.model" class="input" aria-label="模型名" @change="remember">
                  <option value="">请选择模型</option>
                  <option v-for="m in options" :key="m.id" :value="m.id" :disabled="!m.tools">
                    {{ m.name }}{{ m.tools ? "" : "（" + m.note + "）" }}
                  </option>
                </select>
              </template>
              <input v-else ref="modelBox" v-model="form.model" class="input" type="text" placeholder="模型名，如 deepseek-chat" aria-label="模型名" @input="touch" />
              <span class="faint from">{{ modelsFrom === "service" ? "来自这个服务列出的模型" : modelsFrom === "catalog" ? "取不到列表，来自目录；也可以手填" : "手填模型名" }}</span>
            </label>
            <div class="row">
              <button type="button" class="quiet small" @click="manual = !manual">{{ manual ? "从列表选" : "手填模型名" }}</button>
              <button type="button" class="quiet small" :disabled="busy || !form.baseURL.trim()" @click="loadModels">刷新模型列表</button>
              <button type="button" class="quiet small" @click="clear">清空</button>
            </div>
          </template>
          <div class="row">
            <button type="button" class="cap primary" :disabled="busy || step < 3" @click="testAndSave">
              <span v-if="busy" class="spin" />{{ busy ? "正在连接…" : "测试并保存" }}
            </button>
            <span v-if="result" class="res" :class="result.ok ? 'ok' : 'bad'">
              <Icon :name="result.ok ? 'check' : 'alert'" :size="15" />{{ result.message }}
            </span>
          </div>
          <p v-if="result?.hint" class="faint hint">{{ result.hint }}</p>
        </div>
      </li>
    </ol>
  </div>
</template>

<style scoped>
.guide {
  width: 100%;
  max-width: 560px;
  margin: 0 auto;
  text-align: left;
}
.intro {
  margin-bottom: 20px;
  text-align: center;
}
.intro h2 {
  font: 400 26px / 1.3 var(--font-display);
}
.intro p {
  margin-top: 6px;
}
.steps {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 6px;
}
.steps li {
  display: grid;
  grid-template-columns: 26px minmax(0, 1fr);
  gap: 12px;
  padding: 18px 20px;
  border: var(--border-w) solid transparent;
  border-radius: var(--ag-r-card);
  background: var(--ag-card);
  opacity: 0.6;
  transition: opacity var(--slow) var(--ease), border-color var(--slow) var(--ease);
}
.steps li.now {
  opacity: 1;
  border-color: var(--ag-line);
}
.steps li.done {
  opacity: 1;
}
.num {
  display: grid;
  place-items: center;
  width: 26px;
  height: 26px;
  border-radius: 50%;
  background: var(--hover);
  color: var(--text-2);
  font: 600 var(--fs-xs) var(--font-num);
}
.now .num {
  background: var(--ag-btn-bg);
  color: var(--ag-btn-fg);
}
.done .num {
  background: color-mix(in srgb, var(--ok) 16%, transparent);
  color: var(--ok);
}
h3 {
  margin: 3px 0 10px;
  font-size: var(--fs-s);
  font-weight: 600;
}
.presets {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
  gap: 6px;
}
.presets.saved {
  margin-bottom: 10px;
}
.preset {
  display: grid;
  gap: 1px;
  min-width: 0;
  padding: 9px 12px;
  border: var(--border-w) solid transparent;
  border-radius: calc(var(--ag-r-card) - 4px);
  background: var(--ag-btn2-bg);
  text-align: left;
  cursor: pointer;
  transition: border-color var(--fast) var(--ease), background var(--fast) var(--ease);
}
.preset:hover {
  background: var(--ag-btn2-hover);
}
.preset.on {
  border-color: var(--ag-text);
  background: var(--ag-select);
}
.preset.other {
  border-style: dashed;
}
.preset strong {
  font-weight: 500;
}
.preset span {
  font-size: 11px;
}
.preset.add {
  place-items: center;
  min-height: 52px;
  color: var(--text-2);
}
.preset.add:hover,
.preset.add.on {
  color: var(--text);
}
.live {
  display: inline-block;
  width: 6px;
  height: 6px;
  margin-right: 5px;
  border-radius: 50%;
  background: var(--ok);
  vertical-align: 1px;
}
.danger {
  justify-self: start;
  color: var(--danger);
}
.hint,
.from {
  margin-top: 8px;
  font-size: var(--fs-xs);
}
.from {
  display: block;
  margin: 4px 0 0;
}
.small {
  margin-top: 8px;
  font-size: var(--fs-xs);
}
.small-btn {
  font-size: var(--fs-xs);
  padding: 3px 10px;
}
.adv {
  display: grid;
  margin-top: 10px;
}
.adv .input,
.key,
.search {
  width: 100%;
}
.search {
  margin-bottom: 8px;
}
.cards {
  max-height: 260px;
  overflow: auto;
}
.chosen {
  display: grid;
  gap: 8px;
}
.chosen-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 8px;
}
.chosen-head .small {
  margin: 0;
  margin-left: auto;
}
.doc a {
  font-size: var(--fs-xs);
  color: var(--accent);
}
.local {
  display: grid;
  gap: 6px;
  margin-bottom: 10px;
}
.local-row {
  padding: 9px 12px;
  border-radius: calc(var(--ag-r-card) - 4px);
  background: var(--ag-btn2-bg);
}
.local-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
}
.row .small {
  margin-top: 0;
}
.res {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: var(--fs-s);
}
.res.ok {
  color: var(--ok);
}
.res.bad {
  color: var(--danger);
}
.spin {
  width: 12px;
  height: 12px;
  border: 1.6px solid color-mix(in srgb, var(--ag-btn-fg) 40%, transparent);
  border-top-color: var(--ag-btn-fg);
  border-radius: 50%;
  animation: spin 0.7s linear infinite;
}
</style>
