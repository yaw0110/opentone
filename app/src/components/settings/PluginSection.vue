<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import type { PluginInfo } from "../../api";
import { useAnchored } from "../../composables/useAnchored";
import { usePluginsStore } from "../../stores/plugins";
import { useSettingsStore } from "../../stores/settings";
import { useSetupStore } from "../../stores/setup";
import { toast } from "../../stores/toast";
import Icon from "../../ui/Icon.vue";
import SetupImportControl, { IMPORT_ACCEPT } from "../../ui/SetupImportControl.vue";
import { askConfirm } from "../../ui/confirmBar";
import type { SetupSummary } from "../../ui/setupImport";
import { capLabels, isFeedPlugin, missingSettings, originLabel, shortSha, sourceLines, versionOlder } from "../../utils/pluginView";
import PluginSettingsDialog from "./PluginSettingsDialog.vue";

/*
 * 设置 → 音源 (PLUGIN-SPEC §7.5): installed plugins, their switches, and adding one — through the same
 * import as everywhere else (R4): a single plugin file is just an import of one, and the confirmation
 * lists it next to any models that came with it.
 */
const plugins = usePluginsStore();
const settings = useSettingsStore();
const setup = useSetupStore();
const err = ref("");
/** An import just finished: what it installed, including anything that still needs a setting filled in. */
const lastImport = ref<SetupSummary | null>(null);
/**
 * The control closes itself once an import is done (it renders the result for a moment first). What it
 * reported is kept here: any still-empty setting stays on the page after it.
 */
watch(
  () => setup.last,
  (o) => {
    if (o?.kind === "done") {
      lastImport.value = o.summary;
      adding.value = "";
    }
    // a failed import keeps the control open with its reason in it: the link or text can be fixed and
    // tried again without opening the control a second time
  },
);
/**
 * Which way in is open under 「添加音源」 ("" = the control is closed). The control is keyed by it, and a
 * bump makes it mount again: 从文件 then opens the picker every time, even when it is the same way in.
 */
const adding = ref<"" | "file" | "paste" | "link">("");
const addKey = ref(0);
const fileInput = ref<HTMLInputElement | null>(null);
/**
 * 从文件: the picker the menu item opened. Whatever it hands back is what the control imports (the control
 * may mount first: the picker is a native dialog and can take seconds); cancelled, nothing arrives.
 */
const pickedFile = ref<{ name: string; size: number; bytes: Promise<Uint8Array> } | null>(null);
const expanded = ref<string>("");
/** The settings dialog's plugin and, when it has several sources, which one. */
const settingsFor = ref<{ plugin: PluginInfo; source: PluginInfo["sources"][number] | null } | null>(null);
/** An older payload may have no sources yet: read the list defensively. */
const sourcesOf = (p: PluginInfo) => p.sources ?? [];
const sourceOn = (id: string) => settings.selectedPlatforms.includes(id);
function toggleSource(id: string) {
  settings.togglePlatform(id);
}
/** 设置 entry of the menu: the one source, else the first that declares any. */
function hasSettings(p: PluginInfo) {
  return p.settings.length > 0 || sourcesOf(p).some((s) => s.settings.length > 0);
}
function openFirstSettings(p: PluginInfo) {
  const only = sourcesOf(p);
  openSettings(p, only.length === 1 ? only[0].id : only.find((s) => s.settings.length)?.id);
}

onMounted(() => {
  void plugins.load().catch(() => (err.value = "读不到音源列表"));
});

/* ---- menus: one open at a time, anchored to the button that opened it ---- */
// Declared before anything that may run while the section mounts (#plugin-import): it is used there.
const menuFor = ref<string>(""); // plugin id, or "add"
const menuBtn = ref<HTMLElement | null>(null);
const menuBox = ref<HTMLElement | null>(null);
const anchor = computed(() => (menuFor.value ? menuBtn.value : null));
function closeMenu() {
  if (menuFor.value) menuFor.value = "";
}
const { style: menuStyle } = useAnchored(anchor, menuBox, closeMenu);
function openMenu(e: MouseEvent, id: string) {
  if (menuFor.value === id) return closeMenu();
  menuBtn.value = e.currentTarget as HTMLElement;
  menuFor.value = id;
}
const menuPlugin = computed(() => plugins.list.find((p) => p.id === menuFor.value) ?? null);

/* ---- #plugin-import: 还没有音源's 「去导入音源」 lands here with the 添加音源 menu already open ---- */
const route = useRoute();
const addBtn = ref<HTMLElement | null>(null);
async function openImportFromHash() {
  await nextTick();
  addBtn.value?.scrollIntoView({ block: "center" });
  // 已经打开的菜单不关（同一个按钮点一下会收起）：hash 来的时候直接开
  if (menuFor.value !== "add") addBtn.value?.click();
}
onMounted(() => {
  if (route.hash === "#plugin-import") void openImportFromHash();
});
watch(
  () => route.hash,
  (h) => {
    if (h === "#plugin-import") void openImportFromHash();
  },
);

/* ---- adding: the one import control, opened on the way in the menu picked ---- */
/**
 * 从文件: the control is mounted first and opens its own picker — a file picker needs a click of its own
 * turn, and the control's click happens on the next tick (the menu closes in this one). Mounting it
 * from a click that opened a picker before would leave the control unmounted if that picker is cancelled.
 */
function addFile() {
  closeMenu();
  err.value = "";
  pickedFile.value = null;
  // the page's own file input (in the DOM: a detached one's change event is not delivered everywhere)
  fileInput.value?.click();
  // the control shows; it picks up whatever the picker hands back (or nothing, if the picker is cancelled)
  adding.value = "file";
  addKey.value++;
}

function onAddFile(e: Event) {
  const input = e.target as HTMLInputElement;
  const f = input.files?.[0];
  input.value = ""; // so picking the same file again still fires
  if (f) pickedFile.value = { name: f.name, size: f.size, bytes: f.arrayBuffer().then((b) => new Uint8Array(b)) };
}

/* 装上 Jamendo (R10): the bundled CC source, through the same confirmation as any import. */
const jamendo = computed(() => plugins.list.find((p) => p.id === "jamendo-cc"));
const bundled = computed(() => plugins.builtin.find((b) => b.id === "jamendo-cc"));
const jamendoOld = computed(() => !!jamendo.value && !!bundled.value && versionOlder(jamendo.value.version, bundled.value.version));
const showJamendo = computed(() => !!bundled.value && (!jamendo.value || jamendoOld.value));

function addJamendo() {
  closeMenu();
  err.value = "";
  void setup.installBuiltin("jamendo-cc", "settings");
}

function add(way: "paste" | "link") {
  closeMenu();
  err.value = "";
  pickedFile.value = null;
  adding.value = way;
  addKey.value++; // a fresh control: the same way in picked twice opens the picker twice
  // the control's field, focused once it is in (the menu closed without handing focus back)
  void nextTick(() => document.querySelector<HTMLElement>(".adding .input")?.focus());
}

/** The control finished (or the user closed it): keep what it reported, show nothing when cancelled. */

/* ---- one plugin ---- */
async function toggle(p: PluginInfo) {
  err.value = await plugins.setEnabled(p.id, !p.enabled);
}
async function reload(p: PluginInfo) {
  closeMenu();
  err.value = await plugins.reload(p.id);
  if (!err.value) toast(`已重新加载 ${p.name}`);
}
async function remove(p: PluginInfo) {
  closeMenu();
  const ok = await askConfirm(`卸载音源「${p.name}」？歌单里它的歌会保留，但暂时不能播放。`, { confirm: "卸载", cancel: "保留" }, 60_000);
  if (!ok) return;
  err.value = await plugins.uninstall(p.id);
  if (!err.value) toast(`已卸载 ${p.name}`);
}
function openSettings(p: PluginInfo, sid?: string) {
  closeMenu();
  settingsFor.value = { plugin: p, source: (sid ? (p.sources ?? []).find((s) => s.id === sid) : null) ?? null };
}
function details(p: PluginInfo) {
  closeMenu();
  expanded.value = expanded.value === p.id ? "" : p.id;
}
function by(v: string) {
  if (v === "user") return "你";
  if (v.startsWith("mcp")) return "外部 agent";
  if (v === "cli") return "命令行";
  if (v === "system") return "系统";
  return "助手";
}
function when(ms: number) {
  return ms ? new Date(ms).toLocaleString() : "";
}
</script>

<template>
  <section class="card block plugins" aria-labelledby="plugins-h">
    <div class="head">
      <h2 id="plugins-h">音源</h2>
      <button ref="addBtn" type="button" class="btn sm" aria-haspopup="menu" :aria-expanded="menuFor === 'add'" :disabled="plugins.busy" @click="openMenu($event, 'add')">
        <Icon name="plus" :size="14" />
        添加音源
      </button>
    </div>
    <p class="muted blurb">
      音源决定歌从哪里来：插件是你自己导入的 JS 文件，一个插件可以带一个或多个音源。OpenTone 不提供也不审核插件，只安装你信任的。
    </p>
    <input ref="fileInput" type="file" :accept="IMPORT_ACCEPT" class="sr-only" tabindex="-1" aria-hidden="true" @change="onAddFile" />
    <div v-if="adding" class="adding">
      <SetupImportControl
        :key="addKey"
        source="settings"
        :initial="adding === 'paste' || adding === 'link' ? adding : undefined"
        :file="pickedFile ?? undefined"
        @close="adding = ''"
      />
    </div>
    <p v-if="err" class="tag danger err" role="alert">{{ err }}</p>
    <!-- 结果：全部成功只有一条 toast；有失败在这里逐项写出原因（成功的已经生效） -->
    <div v-if="lastImport?.failed" class="import-result" role="status">
      <strong>{{ lastImport.text }}：</strong>
      <ul>
        <li v-for="(r, i) in [...lastImport.plugins, ...lastImport.models].filter((x) => !x.ok)" :key="i" class="bad">
          <span>{{ r.name }}</span><span class="faint">{{ r.message }}</span>
        </li>
      </ul>
    </div>
    <p v-if="lastImport?.fill.length" class="import-fill" role="status">
      <Icon name="alert" :size="14" />
      <span>
        刚导入的
        <template v-for="(f, i) in lastImport.fill" :key="f.name">{{ i ? "、" : "" }}「{{ f.name }}」（{{ f.settings.join("、") }}）</template>
        还要填写设置才能用：点它的「⋯ → 设置」填。
      </span>
    </p>

    <ul v-if="plugins.list.length" class="plugin-list" aria-label="已安装的音源">
      <li v-for="p in plugins.list" :key="p.id" :class="{ off: !p.enabled && !isFeedPlugin(p) }" data-testid="plugin-row" :data-origin="p.origin">
        <div class="row">
          <div class="main">
            <div class="title">
              <strong class="ellipsis">{{ p.name }}</strong>
              <span class="tag num">{{ p.version }}</span>
              <span v-if="isFeedPlugin(p)" class="tag accent" data-testid="plugin-feed-tag" title="来自订阅：只放在内存里，取消订阅才会移除">订阅</span>
              <span v-if="p.error" class="tag danger">加载失败</span>
              <span v-else-if="p.enabled && !p.running" class="tag warn">未运行</span>
              <span v-if="missingSettings(p).length" class="tag">待填写</span>
            </div>
            <div class="sub muted ellipsis">
              <span v-if="p.author">{{ p.author }} · </span>
              <span>{{ capLabels(p.caps).join("、") || "启用后可查看功能" }}</span>
            </div>
            <!-- 只有一个音源的插件把那一行并进卡头：名字就是插件名，id 与网站写在这里 -->
            <div v-if="sourcesOf(p).length === 1" class="sub muted ellipsis" data-testid="plugin-source-single">
              <span class="mono">{{ sourcesOf(p)[0].id }}</span> ·
              <span>{{ sourcesOf(p)[0].hosts.join("、") || "不联网" }}</span>
            </div>
            <p v-if="p.error" class="faint error-line">{{ p.error }}</p>
          </div>
          <div class="head-actions">
            <label v-if="sourcesOf(p).length === 1" class="check">
              <input
                type="checkbox"
                class="switch"
                :checked="sourceOn(sourcesOf(p)[0].id)"
                :disabled="!p.enabled"
                :aria-label="`在搜索和榜单里启用 ${sourcesOf(p)[0].name}`"
                @change="toggleSource(sourcesOf(p)[0].id)"
              />
              <span class="on-label">搜索</span>
            </label>
            <label v-if="!isFeedPlugin(p)" class="check">
              <input type="checkbox" class="switch" :checked="p.enabled" :aria-label="`启用 ${p.name}`" @change="toggle(p)" />
              <span class="on-label">启用</span>
            </label>
            <button type="button" class="icon-btn" :aria-label="`${p.name} 的更多操作`" aria-haspopup="menu" :aria-expanded="menuFor === p.id" @click="openMenu($event, p.id)">
              <Icon name="more" />
            </button>
          </div>
        </div>
        <!-- 一个插件多个音源：每个音源一行，自己的开关、网站、设置与错误 -->
        <ul v-if="sourcesOf(p).length > 1" class="source-list" aria-label="插件里的音源">
          <li v-for="s in sourceLines(p)" :key="s.id" class="source-row" data-testid="plugin-source-row" :data-source="s.id">
            <div class="source-main">
              <div class="source-title">
                <strong class="ellipsis">{{ s.name }}</strong>
                <span class="mono faint">{{ s.id }}</span>
                <span v-if="s.error" class="tag danger">未载入</span>
                <span v-else-if="!s.running" class="tag warn">未运行</span>
              </div>
              <div class="source-sub muted">
                <span>{{ s.caps.join("、") || "—" }}</span>
                <span> · </span>
                <span class="mono wrap">{{ s.hosts.join("、") || "不联网" }}</span>
              </div>
              <p v-if="s.error" class="faint error-line">{{ s.error }}</p>
            </div>
            <div class="source-actions">
              <label class="check">
                <input
                  type="checkbox"
                  class="switch"
                  :checked="sourceOn(s.id)"
                  :disabled="!p.enabled"
                  :aria-label="`在搜索和榜单里启用 ${s.name}`"
                  @change="toggleSource(s.id)"
                />
                <span class="on-label">搜索</span>
              </label>
              <button v-if="s.settings.length" type="button" class="btn sm ghost" @click="openSettings(p, s.id)">设置</button>
            </div>
          </li>
        </ul>
        <dl v-if="expanded === p.id" class="kv details">
          <div><dt>id</dt><dd class="mono">{{ p.id }}</dd></div>
          <div v-if="p.description"><dt>说明</dt><dd>{{ p.description }}</dd></div>
          <div v-if="sourcesOf(p).length > 1"><dt>音源</dt><dd>{{ sourceLines(p).map((s) => s.name).join("、") }}</dd></div>
          <div><dt>访问的网站</dt><dd class="mono">{{ p.hosts.join("、") || "不联网" }}</dd></div>
          <div v-if="p.homepage"><dt>主页</dt><dd class="mono">{{ p.homepage }}</dd></div>
          <div><dt>来源</dt><dd class="wrap">{{ originLabel(p.origin, p.sourceUrl) }}</dd></div>
          <div><dt>安装</dt><dd>{{ when(p.installedAt) }}（{{ by(p.createdBy) }}）</dd></div>
          <div v-if="p.updatedAt !== p.installedAt"><dt>最近更改</dt><dd>{{ when(p.updatedAt) }}（{{ by(p.updatedBy) }}）</dd></div>
          <div><dt>校验码</dt><dd class="mono">{{ shortSha(p.sha256) }}</dd></div>
        </dl>
      </li>
    </ul>
    <p v-else-if="plugins.loaded" class="faint">还没有音源插件。</p>

    <Teleport to="body">
      <div v-if="menuFor" ref="menuBox" class="menu" role="menu" :style="menuStyle">
        <template v-if="menuFor === 'add'">
          <button type="button" class="menu-item" role="menuitem" @click="addFile"><Icon name="folder" :size="16" />从文件</button>
          <button type="button" class="menu-item" role="menuitem" @click="add('paste')"><Icon name="compose" :size="16" />粘贴文本</button>
          <button type="button" class="menu-item" role="menuitem" @click="add('link')"><Icon name="link" :size="16" />从链接</button>
          <button v-if="showJamendo" type="button" class="menu-item" role="menuitem" @click="addJamendo">
            <Icon name="plus" :size="16" />{{ jamendoOld ? "更新 Jamendo" : "装上 Jamendo（CC 音乐）" }}
          </button>
        </template>
        <template v-else-if="menuPlugin">
          <button v-if="hasSettings(menuPlugin)" type="button" class="menu-item" role="menuitem" @click="openFirstSettings(menuPlugin)"><Icon name="settings" :size="16" />设置</button>
          <button type="button" class="menu-item" role="menuitem" @click="details(menuPlugin)"><Icon name="eye" :size="16" />{{ expanded === menuPlugin.id ? "收起详情" : "详情" }}</button>
          <button type="button" class="menu-item" role="menuitem" @click="reload(menuPlugin)"><Icon name="retry" :size="16" />重新加载</button>
          <button v-if="!isFeedPlugin(menuPlugin)" type="button" class="menu-item danger" role="menuitem" @click="remove(menuPlugin)"><Icon name="trash" :size="16" />卸载</button>
        </template>
      </div>
    </Teleport>
    <PluginSettingsDialog :plugin="settingsFor?.plugin ?? null" :source="settingsFor?.source ?? null" @close="settingsFor = null" @saved="plugins.load()" />
  </section>
</template>

<style scoped>
.head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 14px;
}
.head h2 {
  margin: 0;
}
.adding {
  margin-bottom: 14px;
  padding: 12px 14px;
  border-radius: var(--r-m);
  background: var(--hover);
}
.import-result {
  margin-bottom: 12px;
  font-size: var(--fs-s);
}
.import-result ul {
  display: grid;
  gap: 3px;
  margin: 6px 0 0;
  padding: 0;
  list-style: none;
}
.import-result li {
  display: flex;
  gap: 8px;
  overflow-wrap: anywhere;
}
.import-result li.bad {
  color: var(--danger);
}
.import-fill {
  display: flex;
  gap: 6px;
  align-items: flex-start;
  margin: 0 0 12px;
  color: var(--text-2);
  font-size: var(--fs-s);
  line-height: 1.55;
}
.import-fill :deep(svg) {
  flex: none;
  margin-top: 3px;
}
.err {
  display: inline-block;
  margin-bottom: 12px;
  white-space: normal;
  height: auto;
  line-height: 1.5;
  padding: 4px 8px;
}
.plugin-list {
  display: grid;
  gap: 0;
  margin: 0;
  padding: 0;
  list-style: none;
}
.plugin-list > li {
  padding: 10px 0;
  border-top: 1px solid var(--line);
}
.plugin-list > li:first-child {
  border-top: 0;
}
.row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto;
  align-items: center;
  gap: 12px;
}
.head-actions {
  display: flex;
  align-items: center;
  gap: 10px;
}
/* 一个插件多个音源：缩进的子行，自己的开关与设置 */
.source-list {
  display: grid;
  gap: 0;
  margin: 8px 0 0 2px;
  padding: 0 0 0 10px;
  list-style: none;
  border-left: 2px solid var(--line);
}
.source-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px;
  padding: 8px 0;
  border-top: 1px dashed var(--line);
}
.source-row:first-child {
  border-top: 0;
}
.source-title {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.source-sub {
  margin-top: 2px;
  font-size: var(--fs-s);
  overflow-wrap: anywhere;
}
.source-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
.title {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.sub {
  margin-top: 2px;
  font-size: var(--fs-s);
}
.off .title strong,
.off .sub {
  opacity: 0.6;
}
.error-line {
  margin: 4px 0 0;
  font-size: var(--fs-xs);
}
.details {
  margin-top: 10px;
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
.menu-item.danger {
  color: var(--danger);
}
@media (max-width: 640px) {
  .on-label {
    display: none;
  }
  .head-actions {
    gap: 6px;
  }
  .source-row {
    grid-template-columns: minmax(0, 1fr);
    gap: 4px;
  }
}
</style>
