<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { ApiError, createRule, deleteRule, getAgentConfig, getConfig, healthz, installMCP, listRules, mcpClients as fetchMCPClients, mcpStatus, putAgentConfig, putConfig, rankWeights, updateRule, type FilterRule, type MCPClientsResult, type MCPStatus, type RankWeights } from "../api";
import { platformInfos, platformLabel } from "../platforms";
import { APPROVAL_OPTIONS, type AgentForm } from "../utils/agentConfigForm";
import { readAgentFailure } from "../utils/agentStream";
import { useBlacklistStore } from "../stores/blacklist";
import { themeChoices, useSettingsStore } from "../stores/settings";
import { useSidecarStore } from "../stores/sidecar";
import { useWelcomeStore } from "../stores/welcome";
import { useOpenLinkStore } from "../stores/openLink";
import Icon from "../ui/Icon.vue";
import SetupGuide from "../components/agent/SetupGuide.vue";
import FeedSection from "../components/settings/FeedSection.vue";
import PluginSection from "../components/settings/PluginSection.vue";
import LocalSection from "../components/settings/LocalSection.vue";
import { desktopDownloadTools, openExternal } from "../platform";
import { downloadLabel, installHint, useUpdateStore } from "../stores/update";
import { cliPathNote, formatLastClient, isMCPSetupId, mcpAllowDownload, mcpClients, mcpDisabledNote, mcpDownloadNote, mcpInstallText, mcpReconnectText, mcpSnippet, workbuddyEntryDisabled, workbuddyNote, type MCPClientId } from "../utils/mcpSetup";
import { askMCPSetup } from "../ui/mcpSetup";
import type { MCPSetupId } from "../utils/mcpSetup";
import {
  FIELD_LABEL,
  FIELDS,
  OP_LABEL,
  draftFrom,
  emptyDraft,
  fieldChange,
  isField,
  opsFor,
  ruleError,
  ruleSummary,
  submitRule,
  type Draft,
} from "../rulesForm";

const settings = useSettingsStore();
/** 跟随系统, 暖白, 墨黑 (Fastctx's looks), on every platform. */
const themes = themeChoices();
const desktopTools = desktopDownloadTools();
const sidecar = useSidecarStore();
const welcome = useWelcomeStore();
const openLinks = useOpenLinkStore();
const blacklist = useBlacklistStore();
const update = useUpdateStore();
const route = useRoute();
const updateSection = ref<HTMLElement>();
const updRel = computed(() => update.state?.latest ?? null);
const updError = computed(() => update.failed || update.state?.error || "");
function updDate(iso?: string) {
  const d = iso ? new Date(iso) : null;
  return d && !Number.isNaN(d.getTime()) ? d.toLocaleDateString("zh-CN") : "";
}
function updChecked(ms?: number) {
  return ms ? new Date(ms).toLocaleString("zh-CN", { hour12: false }) : "";
}
/** The update toast's 更新内容 opens /settings#update. */
async function showUpdateSection() {
  if (route.hash !== "#update") return;
  await nextTick();
  updateSection.value?.scrollIntoView({ block: "start" });
}
watch(() => route.hash, () => void showUpdateSection());
const newKeyword = ref("");
async function addKeyword() {
  if (await blacklist.addKeyword(newKeyword.value)) newKeyword.value = "";
}

const rules = ref<FilterRule[]>([]);
const editing = ref(false);
const draft = ref<Draft>(emptyDraft());
const ruleErrorText = ref("");

function startRule() {
  draft.value = emptyDraft();
  ruleErrorText.value = "";
  editing.value = true;
}
function editRule(rule: FilterRule) {
  draft.value = draftFrom(rule);
  ruleErrorText.value = "";
  editing.value = true;
}
function onField(i: number, field: string) {
  const cur = draft.value.conditions[i];
  if (!cur || !isField(field)) return;
  draft.value.conditions[i] = fieldChange(cur, field);
}
function addCondition() {
  draft.value.conditions.push({ field: "title", op: "contains", value: "", valueTo: "" });
}
async function saveRule() {
  ruleErrorText.value = "";
  try {
    rules.value = (await submitRule(draft.value, { create: createRule, update: updateRule })).rules;
    editing.value = false;
  } catch (err) {
    ruleErrorText.value = ruleError(err);
  }
}
async function toggleRule(rule: FilterRule) {
  try {
    rules.value = (await updateRule(rule.id, { ...rule, enabled: !rule.enabled })).rules;
  } catch (err) {
    ruleErrorText.value = ruleError(err);
  }
}
async function removeRule(rule: FilterRule) {
  try {
    rules.value = (await deleteRule(rule.id)).rules;
    if (draft.value.id === rule.id) editing.value = false;
  } catch (err) {
    ruleErrorText.value = ruleError(err);
  }
}
/* Model services are the same cards as Agent mode's 「模型设置」 (SetupGuide); approval is saved on its own. */
const agentApproval = ref<AgentForm["approval"]>("auto");
const agentMsg = ref("");

async function loadAgent() {
  try {
    const cfg = await getAgentConfig();
    agentApproval.value = cfg.approval === "readonly" || cfg.approval === "ask" ? cfg.approval : "auto";
  } catch {
    /* sidecar unreachable */
  }
}

async function saveApproval() {
  agentMsg.value = "";
  try {
    await putAgentConfig({ approval: agentApproval.value });
    agentMsg.value = "已保存";
  } catch (err) {
    agentMsg.value = err instanceof ApiError ? readAgentFailure(err.body).message : "出错了";
  }
}

const ok = ref<boolean | null>(null);
const dragId = ref("");

const weights = ref<RankWeights>({ title: 50, original: 30, platform: 20 });

const mcpEnabled = ref(false);
const mcpWrite = ref(true);
const mcpDownload = ref(false);
const mcpOn = ref<MCPStatus | null>(null);
const mcpBusy = ref(false);
const mcpTab = ref<MCPClientId>("claude-code");
const mcpCopied = ref(false);
const mcpPre = ref<HTMLElement | null>(null);
const mcpClient = computed(() => mcpClients.find((c) => c.id === mcpTab.value) ?? mcpClients[0]);
const mcpText = computed(() => mcpSnippet(mcpTab.value, mcpOn.value?.command ?? "", mcpOn.value?.args ?? ["mcp"]));
const mcpLast = computed(() => formatLastClient(mcpOn.value?.lastClient ?? null));
const mcpInstallBusy = ref(false);
const mcpInstallMsg = ref("");
const mcpInstallErr = ref(false);
const mcpInstallDisabled = ref(false);
/** Which client's entry is left disabled (only that client's own line is shown). */
const mcpDisabledClient = ref<MCPSetupId | null>(null);
/**
 * The config read (master switch, download permission) reached the sidecar. Until it
 * did, mcpEnabled/mcpDownload hold their defaults, and a default is not the truth:
 * 一键接入 stays disabled so the confirm cannot take "off" for "-- and open it" or
 * "off" for downloads when they are on.
 */
const mcpLoaded = ref(false);
/** GET /api/mcp/clients: installed / written per client, and the home to shorten paths with. */
const mcpList = ref<MCPClientsResult | null>(null);

/** The client state row for the open tab, when this build can write that client. */
const mcpTarget = computed(() => {
  if (!isMCPSetupId(mcpTab.value)) return null;
  return mcpList.value?.clients.find((c) => c.id === mcpTab.value) ?? null;
});
const mcpWritten = computed(() => mcpTarget.value?.written === true);

function selectMCP(id: MCPClientId) {
  mcpTab.value = id;
  mcpInstallMsg.value = "";
  mcpInstallErr.value = false;
  mcpInstallDisabled.value = false;
  mcpDisabledClient.value = null;
}

async function loadMCPClients() {
  try {
    mcpList.value = await fetchMCPClients();
  } catch {
    /* sidecar unreachable */
  }
}

/**
 * 一键接入: confirm first (the dialog also states that [mcp].enabled is opened when it
 * is off; allowDownload is never touched), then write. Nothing happens on cancel.
 */
async function oneClickSetup() {
  const target = mcpTarget.value;
  if (!target) return;
  if (!mcpLoaded.value) {
    // Read the real switches first (both the dialog's wording and openMaster depend on them).
    await loadMCP();
    if (!mcpLoaded.value || !mcpTarget.value) return;
  }
  mcpInstallMsg.value = "";
  mcpInstallErr.value = false;
  mcpInstallDisabled.value = false;
  mcpDisabledClient.value = null;
  const masterOn = mcpEnabled.value;
  const allowDownload = mcpDownload.value;
  const openMaster = !masterOn;
  if (!(await askMCPSetup({ id: target.id, name: target.name, path: target.path, masterOn, allowDownload }))) return;
  mcpInstallBusy.value = true;
  try {
    const res = await installMCP(target.id, { openMaster });
    mcpInstallMsg.value = mcpInstallText(res) + " " + mcpReconnectText(target.name, target.id);
    mcpInstallDisabled.value = workbuddyEntryDisabled(res);
    mcpDisabledClient.value = workbuddyEntryDisabled(res) ? target.id : null;
    if (res.mcpEnabled) mcpEnabled.value = true;
    await Promise.all([loadMCP(), loadMCPClients()]);
  } catch (err) {
    mcpInstallErr.value = true;
    mcpInstallMsg.value = err instanceof ApiError ? err.body.trim() : "写入失败";
  } finally {
    mcpInstallBusy.value = false;
  }
}

async function loadMCP() {
  try {
    const [cfg, st] = await Promise.all([getConfig(), mcpStatus()]);
    mcpEnabled.value = cfg.mcp?.enabled === true;
    mcpWrite.value = cfg.mcp?.allowWrite !== false;
    mcpDownload.value = mcpAllowDownload(cfg.mcp);
    mcpOn.value = st;
    mcpLoaded.value = true;
    void loadMCPClients();
  } catch {
    /* sidecar unreachable: mcpLoaded stays false, 一键接入 stays disabled */
  }
}

async function onMCPToggle(ev: Event) {
  const on = (ev.target as HTMLInputElement).checked;
  mcpBusy.value = true;
  mcpEnabled.value = on;
  try {
    const cfg = await putConfig({ mcp: { enabled: on } });
    mcpEnabled.value = cfg.mcp?.enabled === true;
    mcpOn.value = await mcpStatus();
  } catch {
    mcpEnabled.value = !on;
  } finally {
    mcpBusy.value = false;
  }
}

async function onMCPWrite(ev: Event) {
  const on = (ev.target as HTMLInputElement).checked;
  mcpBusy.value = true;
  mcpWrite.value = on;
  try {
    const cfg = await putConfig({ mcp: { enabled: mcpEnabled.value, allowWrite: on } });
    mcpWrite.value = cfg.mcp?.allowWrite !== false;
    mcpEnabled.value = cfg.mcp?.enabled === true;
  } catch {
    mcpWrite.value = !on;
  } finally {
    mcpBusy.value = false;
  }
}

async function onMCPDownload(ev: Event) {
  const on = (ev.target as HTMLInputElement).checked;
  mcpBusy.value = true;
  mcpDownload.value = on;
  try {
    const cfg = await putConfig({ mcp: { enabled: mcpEnabled.value, allowDownload: on } });
    mcpDownload.value = mcpAllowDownload(cfg.mcp);
    mcpEnabled.value = cfg.mcp?.enabled === true;
  } catch {
    mcpDownload.value = !on;
  } finally {
    mcpBusy.value = false;
  }
}

async function copyMCP() {
  try {
    await navigator.clipboard.writeText(mcpText.value);
    mcpCopied.value = true;
    setTimeout(() => (mcpCopied.value = false), 1500);
  } catch {
    const el = mcpPre.value;
    if (!el) return;
    const range = document.createRange();
    range.selectNodeContents(el);
    const sel = window.getSelection();
    sel?.removeAllRanges();
    sel?.addRange(range);
  }
}

onMounted(async () => {
  void update.load().then(showUpdateSection);
  await settings.fetchConfig();
  if (desktopTools) void loadMCP();
  void loadAgent();
  ok.value = await healthz();
  try {
    weights.value = await rankWeights();
  } catch {
    /* sidecar unreachable: keep the defaults the server ships */
  }
  try {
    rules.value = (await listRules()).rules;
  } catch {
    /* sidecar unreachable */
  }
});

/** Display-only. Same formula as sidecar rank.PlatformScore: first platform 1, last 0, linear. */
function platformPoints(id: string) {
  const order = settings.platformOrder;
  const i = order.indexOf(id);
  const score = i < 0 ? 0 : order.length > 1 ? 1 - i / (order.length - 1) : 1;
  return weights.value.platform * score;
}

async function save() {
  await settings.saveConfig();
  ok.value = await healthz();
}

/**
 * Pointer-event sorting: Tauri's native file drag-drop handler swallows HTML5 drag events
 * in the webview, so `draggable` rows never receive dragover/drop inside the app.
 */
const priorityList = ref<HTMLOListElement>();

function startDrag(e: PointerEvent, id: string) {
  if (e.button !== 0 || (e.target as HTMLElement).closest("input, button")) return;
  e.preventDefault();
  (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
  dragId.value = id;
}

function onDrag(e: PointerEvent) {
  if (!dragId.value || !priorityList.value) return;
  const rows = [...priorityList.value.children] as HTMLElement[];
  let to = rows.findIndex((r) => {
    const b = r.getBoundingClientRect();
    return e.clientY < b.top + b.height / 2;
  });
  const from = settings.platformOrder.indexOf(dragId.value);
  if (to === -1) to = rows.length - 1;
  else if (to > from) to -= 1;
  if (to !== from) settings.movePlatform(dragId.value, to);
}

async function pickDownloadDir() {
  const { pickDirectory } = await import("../platform");
  const dir = await pickDirectory();
  if (dir) settings.config.downloadDir = dir;
}
</script>

<template>
  <div class="page">
    <header class="page-head">
      <h1>设置</h1>
    </header>

    <section class="card block">
      <h2>界面风格</h2>
      <div class="theme-picker" role="radiogroup" aria-label="界面风格">
        <label
          v-for="t in themes"
          :key="t.id"
          class="theme-option"
          :class="{ active: settings.theme === t.id }"
        >
          <input v-model="settings.theme" type="radio" name="theme" :value="t.id" class="sr-only" />
          <span class="theme-swatch" aria-hidden="true">
            <i v-for="c in t.swatch" :key="c" :style="{ background: c }" />
          </span>
          <span class="theme-label">{{ t.label }}</span>
        </label>
      </div>
    </section>

    <PluginSection />
    <FeedSection />
    <LocalSection />

    <section class="card block">
      <h2>平台</h2>
      <p class="muted blurb">
        勾选启用的平台；拖动或用 ↑↓ 调整优先级。搜索「全部」按 标题相似度 {{ weights.title }}% + 原唱
        {{ weights.original }}% + 平台优先级 {{ weights.platform }}% 综合排序。
      </p>
      <ol ref="priorityList" class="priority-list" :class="{ sorting: dragId }">
        <li
          v-for="(id, i) in settings.platformOrder"
          :key="id"
          :class="{ dragging: dragId === id, off: !settings.selectedPlatforms.includes(id) }"
          @pointerdown="startDrag($event, id)"
          @pointermove="onDrag"
          @pointerup="dragId = ''"
          @pointercancel="dragId = ''"
        >
          <span class="rank num">{{ i + 1 }}</span>
          <span class="grip" aria-hidden="true">⠿</span>
          <label class="check">
            <input
              type="checkbox"
              :checked="settings.selectedPlatforms.includes(id)"
              @change="settings.togglePlatform(id)"
            />
            {{ platformLabel(id) }}
            <span v-if="platformInfos.find((x) => x.id === id)?.plugin" class="tag">插件 {{ platformInfos.find((x) => x.id === id)?.version }}</span>
          </label>
          <span class="weight faint num">+{{ platformPoints(id).toFixed(1) }}</span>
          <button
            type="button"
            class="icon-btn"
            :disabled="i === 0"
            title="上移"
            aria-label="上移"
            @click="settings.movePlatform(id, i - 1)"
          >
            <Icon name="up" :size="16" />
          </button>
          <button
            type="button"
            class="icon-btn"
            :disabled="i === settings.platformOrder.length - 1"
            title="下移"
            aria-label="下移"
            @click="settings.movePlatform(id, i + 1)"
          >
            <Icon name="down" :size="16" />
          </button>
        </li>
      </ol>
    </section>

    <section class="card block">
      <h2>下载</h2>
      <label class="field">
        <span>下载目录</span>
        <div class="dir-row">
          <input v-model="settings.config.downloadDir" type="text" class="input" :readonly="!desktopTools" />
          <button v-if="desktopTools" type="button" class="btn" @click="pickDownloadDir">选择下载目录</button>
        </div>
      </label>
      <p v-if="desktopTools" class="muted blurb">转 MP3 为有损转码；选「原始格式」可保留 FLAC 无损。</p>
      <p v-else class="muted blurb">手机版保存原始格式</p>
      <label v-if="desktopTools" class="field">
        <span>格式</span>
        <select v-model="settings.config.downloadFormat" class="select">
          <option value="mp3">统一 MP3（默认）</option>
          <option value="original">原始格式</option>
        </select>
      </label>
      <label v-if="desktopTools && settings.config.downloadFormat !== 'original'" class="field">
        <span>MP3 码率</span>
        <select v-model.number="settings.config.mp3Bitrate" class="select">
          <option :value="320">320 kbps</option>
          <option :value="192">192 kbps</option>
          <option :value="128">128 kbps</option>
        </select>
      </label>
      <div class="dl-flags">
        <label class="check">
          <input v-model="settings.config.writeLrc" type="checkbox" /> 同时写入 .lrc 歌词文件
        </label>
        <label class="check check-gap">
          <input v-model="settings.config.embedLyrics" type="checkbox" /> 将歌词嵌入音频标签
        </label>
      </div>
      <p class="muted blurb note">
        OpenTone 不收集或保存各平台 Cookie；仅使用公开可访问能力。无权曲目会跳过，可在「待映射」中手动确认换源。
      </p>
      <button type="button" class="btn primary" :disabled="settings.saving" @click="save">
        {{ settings.saving ? "保存中" : "保存" }}
      </button>
    </section>

    <section class="card block">
      <h2>替代版本</h2>
      <label class="check">
        <input v-model="settings.config.autoConfirm" type="checkbox" class="switch" />
        自动确认替代版本
      </label>
      <label class="field hours-field">
        <span>小时数（1–720）</span>
        <input
          v-model.number="settings.config.autoConfirmHours"
          class="input hours"
          type="number"
          min="1"
          max="720"
          step="1"
        />
      </label>
      <p class="muted blurb">
        开启后，自动换源播放的版本在 {{ settings.config.autoConfirmHours || 24 }} 小时内没被你修改就自动保存为映射。
      </p>
      <button type="button" class="btn primary" :disabled="settings.saving" @click="save">
        {{ settings.saving ? "保存中" : "保存" }}
      </button>
    </section>

    <section class="card block">
      <h2>助手模型</h2>
      <p class="muted blurb">Key 只保存在这台电脑上。对话内容和你的歌单名、搜索词会发给你填的模型服务。</p>
      <SetupGuide compact class="services" />
      <h3 class="sub">审批模式</h3>
      <div class="choice">
        <label v-for="o in APPROVAL_OPTIONS" :key="o.id" class="check">
          <input v-model="agentApproval" type="radio" name="agent-approval" :value="o.id" @change="saveApproval" />
          <span><b>{{ o.label }}</b> {{ o.note }}</span>
        </label>
      </div>
      <p v-if="agentMsg" class="muted blurb">{{ agentMsg }}</p>
    </section>

    <section v-if="desktopTools" class="card block">
      <h2>外部 agent（MCP）</h2>
      <label class="check">
        <input type="checkbox" class="switch" :checked="mcpEnabled" :disabled="mcpBusy" @change="onMCPToggle" />
        开启
      </label>
      <p class="muted blurb">
        允许本机的 Claude、Cursor 等 agent 客户端操作 OpenTone。你的搜索词、歌单名等会经由该客户端发给它所用的模型服务。
      </p>
      <template v-if="mcpEnabled">
        <label class="check">
          <input type="checkbox" class="switch" :checked="mcpWrite" :disabled="mcpBusy" @change="onMCPWrite" />
          允许修改歌单与控制播放
        </label>
        <label class="check">
          <input type="checkbox" class="switch" :checked="mcpDownload" :disabled="mcpBusy" @change="onMCPDownload" />
          允许下载
        </label>
        <p class="muted blurb">{{ mcpDownloadNote }}</p>
        <p v-if="mcpOn && !mcpOn.running" class="muted blurb">当前环境不支持外部 agent。</p>
        <template v-else-if="mcpOn">
          <div class="tab-row mcp-tabs" role="tablist">
            <button
              v-for="c in mcpClients"
              :key="c.id"
              type="button"
              :class="{ active: mcpTab === c.id }"
              role="tab"
              :aria-selected="mcpTab === c.id"
              @click="selectMCP(c.id)"
            >
              {{ c.label }}
            </button>
          </div>
          <p v-if="mcpClient.file" class="muted blurb">
            写入 <code class="mono">{{ mcpClient.file }}</code>
          </p>
          <pre ref="mcpPre" class="mcp-pre mono">{{ mcpText }}</pre>
          <p v-if="mcpTab === 'cli'" class="muted blurb">{{ cliPathNote }}</p>
          <p v-if="mcpTab === 'workbuddy'" class="muted blurb">{{ workbuddyNote }}</p>
          <div class="mcp-actions">
            <button type="button" class="btn sm" @click="copyMCP">
              <Icon :name="mcpCopied ? 'check' : 'copy'" :size="14" />
              {{ mcpCopied ? "已复制" : "复制" }}
            </button>
            <button
              v-if="mcpTarget"
              type="button"
              class="btn sm"
              :disabled="mcpInstallBusy || !mcpLoaded"
              :title="mcpLoaded ? '' : '正在读取外部 agent 设置'"
              @click="oneClickSetup"
            >
              <Icon name="download" :size="14" />
              {{ mcpInstallBusy ? "写入中" : mcpWritten ? "重新接入" : "一键接入" }}
            </button>
          </div>
          <p v-if="mcpTarget && !mcpLoaded" class="muted blurb mcp-state">正在读取外部 agent 设置，读完才能接入。</p>
          <p v-if="mcpTarget" class="muted blurb mcp-state">
            <template v-if="!mcpTarget.installed">这台机器上没找到 {{ mcpTarget.name }}（没有 <code class="mono">{{ mcpTarget.path }}</code> 的目录），接入会在下面这个位置新建配置。</template>
            <template v-else-if="mcpWritten">已接入：<code class="mono">{{ mcpTarget.path }}</code> 里有 OpenTone 条目。</template>
            <template v-else>已找到 {{ mcpTarget.name }}，还没接入。</template>
          </p>
          <p v-if="mcpTarget && mcpLoaded && !mcpEnabled" class="muted blurb mcp-state">
            外部 agent 总开关是关的；点「一键接入」后，确认框里会说明并一并打开。
          </p>
          <p v-if="mcpTarget && mcpTarget.restart" class="muted blurb mcp-state">
            {{ mcpTarget.note || `${mcpTarget.name} 只在启动时读这份配置：写好后要重启 ${mcpTarget.name}。` }}
          </p>
          <p v-if="mcpTarget && mcpInstallMsg" class="muted blurb mcp-msg" :class="{ 'mcp-err': mcpInstallErr }">{{ mcpInstallMsg }}</p>
          <p v-if="mcpTarget && mcpInstallDisabled && mcpDisabledClient === mcpTarget.id" class="muted blurb mcp-msg mcp-warn">
            {{ mcpDisabledNote(mcpTarget.id, mcpTarget.name) }}
          </p>
        </template>
        <p class="muted blurb mcp-last">{{ mcpLast }}</p>
      </template>
    </section>

    <section class="card block">
      <h2>过滤规则</h2>
      <p class="muted blurb">
        搜索结果和换源候选按这里的规则隐藏或降权。隐藏的歌不再出现；降权的歌排在后面，换源不会自动选中，换版本时仍可以手选。
      </p>
      <ul v-if="rules.length" class="rule-list">
        <li v-for="rule in rules" :key="rule.id">
          <span class="ellipsis">
            <strong>{{ rule.name }}</strong>
            <span class="muted rule-sum">{{ ruleSummary(rule) }}</span>
          </span>
          <label class="check">
            <input type="checkbox" class="switch" :checked="rule.enabled" @change="toggleRule(rule)" />
            启用
          </label>
          <button type="button" class="btn sm" @click="editRule(rule)">编辑</button>
          <button type="button" class="icon-btn" :title="`删除 ${rule.name}`" @click="removeRule(rule)"><Icon name="x" :size="14" /></button>
        </li>
      </ul>
      <p v-else class="faint">还没有过滤规则。</p>

      <form v-if="editing" class="rule-form" @submit.prevent="saveRule">
        <label class="field">
          <span>名称</span>
          <input v-model="draft.name" class="input" maxlength="64" aria-label="规则名称" />
        </label>
        <div v-for="(c, i) in draft.conditions" :key="i" class="cond-row">
          <select class="select" :value="c.field" aria-label="字段" @change="onField(i, ($event.target as HTMLSelectElement).value)">
            <option v-for="f in FIELDS" :key="f" :value="f">{{ FIELD_LABEL[f] }}</option>
          </select>
          <select v-model="c.op" class="select" aria-label="运算">
            <option v-for="op in opsFor(c.field)" :key="op" :value="op">{{ OP_LABEL[op] }}</option>
          </select>
          <template v-if="c.field === 'duration' && c.op === 'between'">
            <input v-model="c.value" class="input" inputmode="decimal" aria-label="起始秒数" />
            <input v-model="c.valueTo" class="input" inputmode="decimal" aria-label="结束秒数" />
          </template>
          <input v-else-if="c.field === 'duration'" v-model="c.value" class="input" inputmode="decimal" aria-label="秒数" />
          <select v-else-if="c.field === 'vip'" v-model="c.value" class="select" aria-label="VIP">
            <option value="true">是</option>
            <option value="false">否</option>
          </select>
          <input v-else v-model="c.value" class="input" :placeholder="c.field === 'platform' ? '音源 id，逗号分隔' : ''" :aria-label="c.op === 'regex' ? '正则' : '值'" />
          <button type="button" class="icon-btn" title="删除条件" :disabled="draft.conditions.length === 1" @click="draft.conditions.splice(i, 1)"><Icon name="x" :size="14" /></button>
        </div>
        <button type="button" class="btn" @click="addCondition">添加条件</button>
        <div class="choice">
          <label class="check"><input v-model="draft.match" type="radio" value="all" />全部满足</label>
          <label class="check"><input v-model="draft.match" type="radio" value="any" />任一满足</label>
          <label class="check"><input v-model="draft.action" type="radio" value="hide" />隐藏</label>
          <label class="check"><input v-model="draft.action" type="radio" value="demote" />降权</label>
        </div>
        <p v-if="ruleErrorText" class="tag danger">{{ ruleErrorText }}</p>
        <div class="rule-actions">
          <button type="submit" class="btn primary">保存</button>
          <button type="button" class="btn" @click="editing = false">取消</button>
        </div>
      </form>
      <button v-else type="button" class="btn" @click="startRule">新增规则</button>

      <h3>关键词</h3>
      <p class="muted blurb">匹配歌名和歌手，不分大小写，效果是隐藏。搜索词或原曲标题里自己写了这个词时不过滤。</p>
      <form class="bl-add" @submit.prevent="addKeyword">
        <input v-model="newKeyword" class="input" placeholder="例如 DJ、翻唱、某个歌手" maxlength="32" aria-label="新关键词" />
        <button type="submit" class="btn" :disabled="!newKeyword.trim()">添加</button>
      </form>
      <div v-if="blacklist.keywords.length" class="chips">
        <span v-for="k in blacklist.keywords" :key="k" class="chip bl-chip">
          {{ k }}
          <button type="button" class="bl-x" :title="`移除关键词 ${k}`" @click="blacklist.removeKeyword(k)"><Icon name="x" :size="12" /></button>
        </span>
      </div>
      <p v-else class="faint">还没有关键词。</p>
      <h3>歌曲</h3>
      <ul v-if="blacklist.songs.length" class="bl-songs">
        <li v-for="s in blacklist.songs" :key="`${s.source}:${s.id}`">
          <span class="ellipsis"><strong>{{ s.name }}</strong><span class="muted"> · {{ s.artist }}</span></span>
          <span class="tag">{{ platformLabel(s.source) }}</span>
          <button type="button" class="icon-btn" title="移出黑名单" @click="blacklist.removeSong(s)"><Icon name="x" :size="14" /></button>
        </li>
      </ul>
      <p v-else class="faint">还没有歌曲。在搜索结果里点歌曲行上的禁止图标，或在换源提示里点「不是这首」，会加到这里。</p>
    </section>
    <section id="update" ref="updateSection" class="card block">
      <h2>版本与更新</h2>
      <dl class="kv">
        <div>
          <dt>当前版本</dt>
          <dd><span class="mono" data-testid="update-current">{{ update.state?.current ?? "—" }}</span></dd>
        </div>
        <div v-if="update.state?.checkedAt">
          <dt>上次检查</dt>
          <dd>{{ updChecked(update.state.checkedAt) }}</dd>
        </div>
      </dl>
      <label class="check upd-auto">
        <input
          type="checkbox"
          class="switch"
          data-testid="update-auto"
          :checked="update.state?.auto ?? true"
          @change="update.setAuto(($event.target as HTMLInputElement).checked)"
        />
        自动检查更新
      </label>
      <p class="muted blurb">
        开启后每周向 GitHub 查询一次最新版本号，有新版本时提醒你，由你决定是否下载。不会自动下载或安装；只发出这一个查询，不带任何个人数据。
      </p>
      <div class="upd-actions">
        <button type="button" class="btn" :disabled="update.checking" @click="update.check(true)">
          {{ update.checking ? "检查中…" : "检查更新" }}
        </button>
      </div>
      <p v-if="updError" class="upd-msg upd-err" data-testid="update-error">{{ updError }}</p>
      <div v-if="updRel && update.state?.available" class="upd-new" data-testid="update-new">
        <p class="upd-msg">
          <strong>新版本 {{ updRel.version }}</strong>
          <span v-if="updDate(updRel.publishedAt)" class="muted"> · 发布于 {{ updDate(updRel.publishedAt) }}</span>
          <span v-if="update.state.skipped === updRel.version" class="tag">已跳过</span>
        </p>
        <pre v-if="updRel.notes" class="upd-notes">{{ updRel.notes }}</pre>
        <p class="muted blurb">{{ installHint(updRel) }}</p>
        <div class="upd-actions">
          <button type="button" class="btn primary" @click="update.download()">{{ downloadLabel(updRel) }}</button>
          <button v-if="updRel.asset && updRel.url" type="button" class="btn" @click="openExternal(updRel.url)">打开发布页</button>
          <button v-if="update.state.skipped !== updRel.version" type="button" class="btn" @click="update.skip(updRel.version)">
            跳过这个版本
          </button>
          <button v-else type="button" class="btn" @click="update.skip('')">不再跳过</button>
        </div>
      </div>
      <p v-else-if="update.state?.checkedAt && !updError" class="upd-msg muted" data-testid="update-latest">已是最新版本。</p>
    </section>
    <section class="card block">
      <h2>后台服务</h2>
      <dl class="kv">
        <div>
          <dt>Sidecar 地址</dt>
          <dd><code class="mono">{{ sidecar.url || "—" }}</code></dd>
        </div>
        <div>
          <dt>健康检查</dt>
          <dd>
            <span v-if="ok === null" class="faint">—</span>
            <span v-else-if="ok" class="tag ok">ok</span>
            <span v-else class="tag danger">失败</span>
            <span class="faint"> · alive={{ sidecar.alive }}</span>
          </dd>
        </div>
      </dl>
      <label class="check">
        <input type="checkbox" class="switch" data-testid="clipboard-links" :checked="openLinks.watching" @change="openLinks.setWatching(($event.target as HTMLInputElement).checked)" />
        识别剪贴板里的 OpenTone 链接
      </label>
      <p class="muted blurb">回到 OpenTone 时，如果剪贴板里是音源订阅或配置链接，会提示一次。只在本机判断，点了「订阅」或「导入」才会联网；别的内容看完即丢。</p>
      <p class="muted blurb">首次启动时看过的引导可以再看一遍。</p>
      <button type="button" class="btn" @click="welcome.reopen()">重新打开首次启动引导</button>
    </section>
  </div>
</template>

<style scoped>
.mcp-tabs {
  margin: 12px 0 14px;
}
.mcp-pre {
  margin: 0 0 10px;
  padding: 12px 14px;
  max-width: 100%;
  overflow: auto;
  border: var(--border-w) solid var(--line);
  border-radius: calc(var(--r-s) + 4px);
  background: var(--well);
  white-space: pre-wrap;
  user-select: text;
}
.upd-auto {
  margin-top: 12px;
}
.upd-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.upd-msg {
  margin: 12px 0 0;
}
.upd-err {
  color: var(--danger);
}
.upd-new .upd-msg .tag {
  margin-left: 6px;
}
.upd-notes {
  margin: 10px 0;
  padding: 12px 14px;
  max-width: 100%;
  max-height: 260px;
  overflow: auto;
  border: var(--border-w) solid var(--line);
  border-radius: calc(var(--r-s) + 4px);
  background: var(--well);
  white-space: pre-wrap;
  user-select: text;
}
.mcp-last {
  margin-top: 12px;
  margin-bottom: 0;
}
.mcp-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.mcp-msg {
  margin: 10px 0 0;
}
.mcp-err {
  color: var(--danger);
}
.mcp-warn {
  color: var(--warn);
}
.block h3 {
  margin: 22px 0 8px;
  color: var(--text-2);
  font-size: var(--fs-s);
  font-weight: 500;
}
.bl-add {
  display: flex;
  gap: 8px;
  max-width: 360px;
  margin-bottom: 10px;
}
.bl-add .input {
  flex: 1;
  min-width: 0;
}
.bl-chip {
  padding-right: 4px;
  cursor: default;
}
.bl-x {
  display: grid;
  place-items: center;
  width: 18px;
  height: 18px;
  padding: 0;
  border: 0;
  border-radius: 50%;
  background: none;
  color: inherit;
  cursor: pointer;
}
.bl-x:hover {
  background: var(--press);
}
.bl-songs {
  margin: 0;
  padding: 0;
  list-style: none;
}
.bl-songs li {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto;
  align-items: center;
  gap: 10px;
  height: 36px;
}
.rule-list {
  margin: 0 0 12px;
  padding: 0;
  list-style: none;
}
.rule-list li {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto auto;
  align-items: center;
  gap: 8px;
  min-height: 44px;
}
.rule-sum {
  display: block;
  font-size: var(--fs-xs);
}
.rule-form {
  margin: 12px 0;
}
.cond-row {
  display: flex;
  gap: 8px;
  margin-bottom: 8px;
}
.cond-row .select,
.cond-row .input {
  flex: 1;
  min-width: 0;
}
.choice {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  margin: 8px 0;
}
.rule-actions {
  display: flex;
  gap: 8px;
}
.blurb.note {
  margin-top: 12px;
}
.theme-picker {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
  gap: 10px;
}
.theme-option {
  display: grid;
  gap: 10px;
  padding: 10px;
  border: 2px solid var(--line);
  border-radius: calc(var(--r-m) + 2px);
  background: none;
  cursor: pointer;
  transition: border-color var(--fast) var(--ease), background var(--fast) var(--ease);
}
.theme-option:hover {
  background: var(--hover);
}
.theme-option.active {
  border-color: var(--text);
}
.theme-swatch {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 4px;
  height: 28px;
}
.theme-swatch i {
  display: block;
  border-radius: var(--r-s);
  border: var(--border-w) solid var(--line);
}
.theme-label {
  font-size: var(--fs-s);
}
.priority-list {
  margin: 0;
  padding: 0;
  list-style: none;
}
.priority-list li {
  display: grid;
  grid-template-columns: 24px 16px minmax(0, 1fr) auto auto auto;
  align-items: center;
  gap: 8px;
  height: 40px;
  padding: 0 6px;
  border-radius: calc(var(--r-s) + 3px);
  cursor: grab;
  transition: background var(--fast) var(--ease);
}
.priority-list li:hover {
  background: var(--hover);
}
.priority-list.sorting,
.priority-list.sorting li {
  cursor: grabbing;
  user-select: none;
}
.priority-list li.dragging {
  background: var(--select);
}
.priority-list li.off label {
  color: var(--text-3);
}
.rank {
  color: var(--text-3);
  font-size: var(--fs-xs);
  text-align: center;
}
.grip {
  color: var(--text-3);
  font-size: 12px;
  letter-spacing: -2px;
}
.weight {
  font-size: var(--fs-xs);
  min-width: 36px;
  text-align: right;
}
.dir-row {
  display: flex;
  gap: 8px;
}
.dir-row .input {
  flex: 1;
  min-width: 0;
}
.check-gap {
  margin-top: 8px;
}
.hours-field {
  max-width: 200px;
  margin-top: 12px;
}
.hours {
  width: 96px;
}
@media (max-width: 640px) {
  .dl-flags {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
  }
  .priority-list li {
    grid-template-columns: 20px 12px minmax(0, 1fr) auto auto;
    height: auto;
    min-height: 48px;
  }
  .weight {
    display: none;
  }
  .dir-row,
  .bl-add,
  .cond-row {
    flex-direction: column;
    align-items: stretch;
    max-width: none;
  }
  .cond-row .icon-btn {
    align-self: flex-end;
  }
  .rule-list li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    height: auto;
  }
  .rule-list li > .ellipsis {
    flex: 1 0 100%;
  }
  .hours,
  .hours-field {
    max-width: none;
    width: 100%;
  }
  .bl-x {
    width: 44px;
    height: 44px;
  }
}
.services {
  max-width: none;
  margin: 12px 0 4px;
}
.sub {
  margin: 18px 0 8px;
  font-size: var(--fs-s);
  font-weight: 600;
}
</style>
