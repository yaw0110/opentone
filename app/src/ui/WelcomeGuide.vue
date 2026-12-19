<script setup lang="ts">
import { computed, ref, watch } from "vue";
import {
  getAgentConfig,
  getConfig,
  installMCP,
  mcpClients as fetchMCPClients,
  type MCPClientsResult,
} from "../api";
import SetupGuide from "../components/agent/SetupGuide.vue";
import { useLocalStore } from "../stores/local";
import { usePluginsStore } from "../stores/plugins";
import { useSetupStore } from "../stores/setup";
import { useWelcomeStore } from "../stores/welcome";
import { mcpAllowDownload, mcpInstallText, mcpReconnectText } from "../utils/mcpSetup";
import { versionOlder } from "../utils/pluginView";
import { useDialogFocus } from "../composables/useDialogFocus";
import Icon from "./Icon.vue";
import { askMCPSetup, mcpSetupRequest } from "./mcpSetup";
import SetupImportControl from "./SetupImportControl.vue";
import { setupImportRequest } from "./setupImport";

/*
 * 首次启动引导 (R7, docs/wiki/business/startup.md). Shown only when nothing is configured and
 * welcome_done is unset (stores/welcome.ts decides). Every item is optional; closing — 跳过 or 进入 —
 * writes welcome_done. Each item shows its finished state and nothing has to be done in order.
 */
const welcome = useWelcomeStore();
const setup = useSetupStore();
const plugins = usePluginsStore();
const local = useLocalStore();

const box = ref<HTMLElement | null>(null);
// Its own confirmation dialogs are on top: Escape / Android back must close them first.
useDialogFocus(
  () => welcome.open,
  box,
  () => welcome.close(),
  () => !setupImportRequest.value && !mcpSetupRequest.value,
);

const importDone = ref(false);
const modelDone = ref(false);
/** Remounts SetupGuide after an import saved a model, so its saved-service cards show it. */
const modelKey = ref(0);
const jamendoDone = ref(false);
const localErr = ref("");
const jamendoErr = ref("");
const mcpErr = ref("");
const mcpMsg = ref("");
const mcpBusy = ref("");
const mcp = ref<MCPClientsResult | null>(null);
const mcpDownload = ref(false);

const jamendo = computed(() => plugins.list.find((p) => p.id === "jamendo-cc"));
const bundled = computed(() => plugins.builtin.find((b) => b.id === "jamendo-cc"));
/** The bundled one is newer than the installed one: offer an update instead of an install. */
const jamendoOld = computed(() => !!jamendo.value && !!bundled.value && versionOlder(jamendo.value.version, bundled.value.version));
/** Installed and current: the first start put it there (or the user did, here or in the settings). */
const jamendoReady = computed(() => !!jamendo.value && !jamendoOld.value);

const home = computed(() => local.status.homeMusic ?? "");
const homeAdded = computed(() => !!home.value && local.status.folders.includes(home.value));

/** Only clients this build can write, and that are actually on this machine. */
const clients = computed(() => (mcp.value?.clients ?? []).filter((c) => c.installed && c.writable));

watch(
  () => setup.last,
  (o) => {
    if (o?.kind !== "done") return;
    if (!o.builtin && (o.summary.plugins.length || o.summary.models.length)) importDone.value = true;
    if (o.summary.models.length) {
      modelDone.value = true;
      modelKey.value++;
    }
  },
);

async function init() {
  importDone.value = false;
  jamendoDone.value = false;
  localErr.value = jamendoErr.value = mcpErr.value = mcpMsg.value = "";
  modelKey.value++;
  await Promise.all([
    plugins.load().catch(() => {}),
    local.refresh().catch(() => {}),
    loadMCP(),
    getAgentConfig()
      .then((cfg) => (modelDone.value = (cfg.services?.length ?? 0) > 0))
      .catch(() => {}),
  ]);
}

async function loadMCP() {
  try {
    const [list, cfg] = await Promise.all([fetchMCPClients(), getConfig()]);
    mcp.value = list;
    mcpDownload.value = mcpAllowDownload(cfg.mcp);
  } catch {
    /* sidecar unreachable: the item simply does not show */
  }
}

async function addHome() {
  localErr.value = await local.addFolder(home.value);
}

async function installJamendo() {
  jamendoErr.value = "";
  const o = await setup.installBuiltin("jamendo-cc", "welcome");
  if (o.kind === "done") {
    jamendoDone.value = true;
    await plugins.load().catch(() => {});
  } else if (o.kind === "failed") {
    jamendoErr.value = o.message;
  }
}

/** 一键接入: the same confirmation as 设置 → 外部 agent; it opens the master switch only when it is off. */
async function connect(c: MCPClientsResult["clients"][number]) {
  const masterOn = mcp.value?.enabled === true;
  if (!(await askMCPSetup({ id: c.id, name: c.name, path: c.path, masterOn, allowDownload: mcpDownload.value }))) return;
  mcpBusy.value = c.id;
  mcpErr.value = "";
  try {
    const res = await installMCP(c.id, { openMaster: !masterOn });
    mcpMsg.value = mcpInstallText(res) + " " + mcpReconnectText(c.name, c.id);
    await loadMCP();
  } catch (e) {
    mcpErr.value = e instanceof Error ? e.message : "写入失败";
  } finally {
    mcpBusy.value = "";
  }
}

watch(() => welcome.open, (on) => { if (on) void init(); }, { immediate: true });
</script>

<template>
  <Teleport to="body">
    <Transition name="dlg">
      <div v-if="welcome.open" class="scrim" @click.self="welcome.close()">
        <div ref="box" class="dialog welcome" role="dialog" aria-modal="true" aria-label="欢迎使用 OpenTone" tabindex="-1">
          <header class="w-head">
            <h2>欢迎使用 OpenTone</h2>
            <button type="button" class="icon-btn" aria-label="关闭" @click="welcome.close()"><Icon name="x" /></button>
          </header>

          <div class="w-body">
            <p class="muted intro">
              {{ jamendoReady ? "OpenTone 自带 Jamendo 的 CC 音乐，现在就能搜索和播放。" : "" }}想听别的音源、本机的歌，或者用助手，在下面接上；每一项都可以以后再配。
            </p>

            <section class="item" :class="{ done: importDone }">
              <div class="sec-head">
                <h3>导入配置</h3>
                <span v-if="importDone" class="tag ok">已完成</span>
              </div>
              <SetupImportControl source="welcome" blurb="有别人给你的配置文件？选它，一次配完。" />
            </section>

            <section v-if="home" class="item" :class="{ done: homeAdded }">
              <div class="sec-head">
                <h3>本机音乐</h3>
                <span v-if="homeAdded" class="tag ok">已完成</span>
              </div>
              <template v-if="!homeAdded">
                <p class="muted">把 ~/Music 加为本地音乐文件夹，已有的歌会出现在「我的 → 本地」。</p>
                <button type="button" class="btn" @click="addHome"><Icon name="folder" :size="14" />把 ~/Music 加为本地音乐文件夹</button>
              </template>
              <p v-else class="muted">
                {{ local.status.scanning ? "已加入，正在扫描…" : local.status.count ? `已加入，扫到 ${local.status.count} 首` : "已加入（还没有音频文件）" }}
              </p>
              <p v-if="localErr" class="tag danger err">{{ localErr }}</p>
            </section>

            <section v-if="bundled" class="item" :class="{ done: jamendoReady }">
              <div class="sec-head">
                <h3>在线音乐</h3>
                <span v-if="jamendoDone" class="tag ok">已完成</span>
                <span v-else-if="jamendoReady" class="tag ok">已自带</span>
              </div>
              <p v-if="jamendoReady" class="muted">Jamendo（CC 授权的音乐库）已经装好并启用，不想要可以在 设置 → 音源 里停用或卸载。</p>
              <p v-else class="muted">Jamendo 是 CC 授权的音乐库，随 OpenTone 附带。</p>
              <button v-if="!jamendoReady" type="button" class="btn primary" :disabled="setup.busy" @click="installJamendo">
                <Icon name="plus" :size="14" />{{ jamendoOld ? "更新 Jamendo" : "装上 Jamendo（CC 音乐）" }}
              </button>
              <p v-if="jamendoErr" class="tag danger err">{{ jamendoErr }}</p>
            </section>

            <section class="item" :class="{ done: modelDone }">
              <div class="sec-head">
                <h3>模型</h3>
                <span v-if="modelDone" class="tag ok">已完成</span>
              </div>
              <p class="muted">助手用你自己的模型服务（OpenAI 兼容接口）。本机装了 Ollama 或 LM Studio 会列在下面。</p>
              <SetupGuide :key="modelKey" compact @done="modelDone = true" />
            </section>

            <section v-if="clients.length" class="item">
              <div class="sec-head"><h3>已经在用别的 AI 客户端？</h3></div>
              <p class="muted">接入后，它能搜索、播放和改歌单；不能下载。总开关原来关着的话，确认后一并打开。</p>
              <div v-for="c in clients" :key="c.id" class="client">
                <div class="client-name">
                  <strong>{{ c.name }}</strong>
                  <span class="faint">{{ c.path }}</span>
                </div>
                <span v-if="c.written" class="tag ok">已接入</span>
                <button v-else type="button" class="btn sm" :disabled="mcpBusy === c.id" @click="connect(c)">
                  {{ mcpBusy === c.id ? "写入中…" : "一键接入" }}
                </button>
              </div>
              <p v-if="mcpMsg" class="faint">{{ mcpMsg }}</p>
              <p v-if="mcpErr" class="tag danger err">{{ mcpErr }}</p>
            </section>
          </div>

          <footer class="w-foot">
            <button type="button" class="btn ghost" @click="welcome.close()">跳过，以后在设置里配</button>
            <button type="button" class="btn primary" @click="welcome.close()">进入</button>
          </footer>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.welcome {
  display: flex;
  flex-direction: column;
  width: min(640px, calc(100vw - 32px));
  max-height: calc(100vh - 64px);
  overflow: hidden;
  padding: 0;
}
.w-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex: none;
  padding: 20px 24px 0;
}
.w-head h2 {
  margin: 0;
  font-weight: 500;
}
.w-body {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: 0 24px;
}
.intro {
  margin: 8px 0 0;
}
.item {
  padding: 16px 0;
  border-top: 1px solid var(--line);
}
.item:first-of-type {
  margin-top: 12px;
}
.sec-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 6px;
}
.sec-head h3 {
  margin: 0;
  font-size: var(--fs-l);
  font-weight: 500;
}
.item p {
  margin: 0 0 10px;
  font-size: var(--fs-s);
  line-height: 1.55;
}
.err {
  display: inline-block;
  height: auto;
  padding: 4px 8px;
  white-space: normal;
}
.client {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 0;
}
.client + .client {
  border-top: 1px solid var(--line);
}
.client-name {
  display: grid;
  gap: 2px;
  min-width: 0;
  font-size: var(--fs-s);
}
.client-name .faint {
  overflow-wrap: anywhere;
}
.w-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex: none;
  padding: 16px 24px;
  border-top: 1px solid var(--line);
}
@media (max-width: 640px) {
  .welcome {
    width: 100%;
    max-width: 100%;
    max-height: calc(100% - var(--safe-top) - 12px);
  }
  .w-head {
    padding-top: 18px;
  }
  .w-foot {
    padding-bottom: calc(16px + var(--safe-bottom));
  }
}
</style>
