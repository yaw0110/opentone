<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import type { PluginInfo } from "../../api";
import { useAnchored } from "../../composables/useAnchored";
import { usePluginsStore } from "../../stores/plugins";
import { toast } from "../../stores/toast";
import Icon from "../../ui/Icon.vue";
import { askConfirm } from "../../ui/confirmBar";
import { capLabels, originLabel, shortSha } from "../../utils/pluginView";
import PluginSettingsDialog from "./PluginSettingsDialog.vue";

/* 设置 → 音源 (PLUGIN-SPEC §7.5): installed plugins, their switches, and adding one from a file or a link. */
const plugins = usePluginsStore();
const err = ref("");
const fileInput = ref<HTMLInputElement | null>(null);
const linkOpen = ref(false);
const link = ref("");
const expanded = ref<string>("");
const settingsFor = ref<PluginInfo | null>(null);

onMounted(() => {
  void plugins.load().catch(() => (err.value = "读不到音源列表"));
});

/* ---- menus: one open at a time, anchored to the button that opened it ---- */
const menuFor = ref<string>(""); // plugin id, or "add"
const menuBtn = ref<HTMLElement | null>(null);
const menuBox = ref<HTMLElement | null>(null);
const anchor = computed(() => (menuFor.value ? menuBtn.value : null));
function closeMenu() {
  menuFor.value = "";
}
const { style: menuStyle } = useAnchored(anchor, menuBox, closeMenu);
function openMenu(e: MouseEvent, id: string) {
  if (menuFor.value === id) return closeMenu();
  menuBtn.value = e.currentTarget as HTMLElement;
  menuFor.value = id;
}
const menuPlugin = computed(() => plugins.list.find((p) => p.id === menuFor.value) ?? null);

/* ---- adding ---- */
function fromFile() {
  closeMenu();
  err.value = "";
  fileInput.value?.click();
}
function fromLink() {
  closeMenu();
  err.value = "";
  linkOpen.value = true;
}
async function finish(result: Promise<string | null>) {
  const e = await result;
  if (e === null) return; // cancelled in the confirmation
  if (e) err.value = e;
  else {
    err.value = "";
    linkOpen.value = false;
    link.value = "";
    toast("音源已安装", { kind: "success" });
  }
}
async function onFile(e: Event) {
  const input = e.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = "";
  if (!file) return;
  if (file.size > 1 << 20) {
    err.value = "插件文件超过 1 MB";
    return;
  }
  await finish(plugins.installFrom({ text: await file.text(), origin: "file" }));
}
async function checkLink() {
  const url = link.value.trim();
  if (!url) return;
  await finish(plugins.installFrom({ url }));
}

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
function openSettings(p: PluginInfo) {
  closeMenu();
  settingsFor.value = p;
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
      <button type="button" class="btn sm" aria-haspopup="menu" :aria-expanded="menuFor === 'add'" :disabled="plugins.busy" @click="openMenu($event, 'add')">
        <Icon name="plus" :size="14" />
        添加音源
      </button>
    </div>
    <p class="muted blurb">
      音源决定歌从哪里来：一个音源是一个 JS 插件文件，由你自己导入。OpenTone 不提供也不审核插件，只安装你信任的。
    </p>
    <input ref="fileInput" type="file" accept=".js,text/javascript,application/javascript" class="sr-only" aria-label="选择插件文件" @change="onFile" />

    <form v-if="linkOpen" class="link-row" @submit.prevent="checkLink">
      <input v-model="link" class="input" type="url" inputmode="url" placeholder="https://…/plugin.js" aria-label="插件链接" />
      <button type="submit" class="btn primary" :disabled="plugins.busy || !link.trim()">检查</button>
      <button type="button" class="btn ghost" @click="linkOpen = false">取消</button>
    </form>
    <p v-if="err" class="tag danger err" role="alert">{{ err }}</p>

    <ul v-if="plugins.list.length" class="plugin-list" aria-label="已安装的音源">
      <li v-for="p in plugins.list" :key="p.id" :class="{ off: !p.enabled }">
        <div class="row">
          <div class="main">
            <div class="title">
              <strong class="ellipsis">{{ p.name }}</strong>
              <span class="tag num">{{ p.version }}</span>
              <span v-if="p.error" class="tag danger">加载失败</span>
              <span v-else-if="p.enabled && !p.running" class="tag warn">未运行</span>
              <span v-if="p.settings.some((s) => s.type === 'password' && !s.set)" class="tag">待填写</span>
            </div>
            <div class="sub muted ellipsis">
              <span v-if="p.author">{{ p.author }} · </span>
              <span>{{ capLabels(p.caps).join("、") || "启用后可查看功能" }}</span>
            </div>
            <p v-if="p.error" class="faint error-line">{{ p.error }}</p>
          </div>
          <label class="check">
            <input type="checkbox" class="switch" :checked="p.enabled" :aria-label="`启用 ${p.name}`" @change="toggle(p)" />
            <span class="on-label">启用</span>
          </label>
          <button type="button" class="icon-btn" :aria-label="`${p.name} 的更多操作`" aria-haspopup="menu" :aria-expanded="menuFor === p.id" @click="openMenu($event, p.id)">
            <Icon name="more" />
          </button>
        </div>
        <dl v-if="expanded === p.id" class="kv details">
          <div><dt>id</dt><dd class="mono">{{ p.id }}</dd></div>
          <div v-if="p.description"><dt>说明</dt><dd>{{ p.description }}</dd></div>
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
          <button type="button" class="menu-item" role="menuitem" @click="fromFile"><Icon name="folder" :size="16" />从文件</button>
          <button type="button" class="menu-item" role="menuitem" @click="fromLink"><Icon name="link" :size="16" />从链接</button>
        </template>
        <template v-else-if="menuPlugin">
          <button v-if="menuPlugin.settings.length" type="button" class="menu-item" role="menuitem" @click="openSettings(menuPlugin)"><Icon name="settings" :size="16" />设置</button>
          <button type="button" class="menu-item" role="menuitem" @click="details(menuPlugin)"><Icon name="eye" :size="16" />{{ expanded === menuPlugin.id ? "收起详情" : "详情" }}</button>
          <button type="button" class="menu-item" role="menuitem" @click="reload(menuPlugin)"><Icon name="retry" :size="16" />重新加载</button>
          <button type="button" class="menu-item danger" role="menuitem" @click="remove(menuPlugin)"><Icon name="trash" :size="16" />卸载</button>
        </template>
      </div>
    </Teleport>
    <PluginSettingsDialog :plugin="settingsFor" @close="settingsFor = null" @saved="plugins.load()" />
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
.link-row {
  display: flex;
  gap: 8px;
  margin-bottom: 12px;
}
.link-row .input {
  flex: 1;
  min-width: 0;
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
  .link-row {
    flex-wrap: wrap;
  }
  .link-row .input {
    flex-basis: 100%;
  }
}
</style>
