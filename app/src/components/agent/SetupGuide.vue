<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import {
  ApiError,
  createAgentService,
  deleteAgentService,
  getAgentConfig,
  testAgentConfig,
  updateAgentService,
  type AgentConfigView,
  type AgentService,
} from "../../api";
import { useChatStore } from "../../stores/chat";
import Icon from "../../ui/Icon.vue";
import { emptyServiceForm, serviceBody, serviceHost, serviceTestBody, type ServiceForm } from "../../utils/agentConfigForm";
import { readAgentFailure } from "../../utils/agentStream";

/*
 * Only the services the user saved, plus 「＋」 for a new one (no presets). Picking a card opens its
 * address and model to edit; 「测试并保存」 saves it and puts it in use. A local model (Ollama) is the
 * same form with the key left empty.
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

const current = computed(() => services.value.find((v) => v.id === picked.value));
const isNew = computed(() => picked.value === "new");
const hasKey = computed(() => !!current.value?.hasKey && !form.value.clearKey);
const step = computed(() => (!form.value.baseURL.trim() || !form.value.model.trim() ? 1 : 3));

function load(cfg: AgentConfigView, pick?: string) {
  services.value = cfg.services ?? [];
  active.value = cfg.active ?? "";
  select(pick && services.value.some((v) => v.id === pick) ? pick : active.value || services.value[0]?.id || "new", false);
}

function select(id: string, open = true) {
  picked.value = id;
  confirmDelete.value = false;
  result.value = null;
  const v = services.value.find((x) => x.id === id);
  form.value = v
    ? { baseURL: v.baseURL, model: v.model, apiKey: "", clearKey: false, contextWindow: v.contextWindow ? String(v.contextWindow) : "" }
    : emptyServiceForm();
  editing.value = open || id === "new";
}

onMounted(async () => {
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
  try {
    const t = await testAgentConfig(serviceTestBody(form.value, isNew.value ? null : picked.value));
    if (!t.ok) {
      result.value = { ok: false, message: t.error?.message ?? "连不上", hint: t.error?.hint };
      return;
    }
    const body = { ...serviceBody(form.value), activate: true };
    const cfg = isNew.value ? await createAgentService(body) : await updateAgentService(picked.value, body);
    load(cfg, cfg.id);
    result.value = { ok: true, message: "连接成功，已保存并使用" };
    await chat.refreshConfig();
    setTimeout(() => emit("done"), 600);
  } catch (e) {
    result.value = failure(e);
  } finally {
    busy.value = false;
  }
}

async function remove() {
  if (!confirmDelete.value) {
    confirmDelete.value = true;
    return;
  }
  busy.value = true;
  try {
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
          <div class="presets">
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
          <button v-if="!isNew" type="button" class="quiet small" @click="editing = !editing">{{ editing ? "收起" : "修改" }}</button>
          <div v-if="editing" class="adv">
            <label class="field"><span>接口地址</span><input v-model="form.baseURL" class="input" type="url" placeholder="https://…/v1" /></label>
            <label class="field"><span>模型名</span><input v-model="form.model" class="input" type="text" /></label>
            <label class="field">
              <span>上下文窗口（token，留空自动，最小 16384）</span>
              <input v-model="form.contextWindow" class="input" type="text" inputmode="numeric" placeholder="自动" />
            </label>
            <button v-if="!isNew" type="button" class="quiet small danger" :disabled="busy" @click="remove">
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
            v-model="form.apiKey"
            class="input key"
            type="password"
            autocomplete="off"
            :placeholder="hasKey ? '已保存（留空不改）' : '没有 Key 可留空（如本机 Ollama）'"
            aria-label="API Key"
            @input="form.clearKey = false"
          />
          <button v-if="hasKey" type="button" class="quiet small" @click="form.clearKey = true">清除已保存的 Key</button>
        </div>
      </li>
      <li :class="{ now: step === 3 && !result?.ok, done: result?.ok }">
        <div class="num">3</div>
        <div class="body">
          <h3>测试连接</h3>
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
.note,
.hint {
  margin-top: 8px;
  font-size: var(--fs-xs);
}
.small {
  margin-top: 8px;
  font-size: var(--fs-xs);
}
.adv {
  display: grid;
  margin-top: 10px;
}
.adv .input,
.key {
  width: 100%;
}
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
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
