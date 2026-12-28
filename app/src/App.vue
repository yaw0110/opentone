<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import { RouterLink, RouterView, useRoute } from "vue-router";
import Icon, { type IconName } from "./ui/Icon.vue";
import PlayerBar from "./components/PlayerBar.vue";
import QueueDrawer from "./components/QueueDrawer.vue";
import NowPlaying from "./components/NowPlaying.vue";
import AddToPlaylistMenu from "./components/AddToPlaylistMenu.vue";
import VersionPicker from "./ui/VersionPicker.vue";
import BrandMark from "./components/BrandMark.vue";
import ConfirmBar from "./ui/ConfirmBar.vue";
import PresentCard from "./components/PresentCard.vue";
import FeedSubscribeDialog from "./ui/FeedSubscribeDialog.vue";
import PluginInstallDialog from "./ui/PluginInstallDialog.vue";
import SetupImportDialog from "./ui/SetupImportDialog.vue";
import WelcomeGuide from "./ui/WelcomeGuide.vue";
import MCPSetupDialog from "./ui/MCPSetupDialog.vue";
import AgentMode from "./components/agent/AgentMode.vue";
import ModeSwitch from "./components/ModeSwitch.vue";
import ToastStack from "./components/ToastStack.vue";
import PhoneDrawer from "./components/PhoneDrawer.vue";
import { usePhoneShell } from "./composables/usePhoneShell";
import { useUiStore } from "./stores/ui";
import { useWelcomeStore } from "./stores/welcome";
import { useOpenLinkStore } from "./stores/openLink";
import { onForeground, onOpenUrl, readClipboardText } from "./platform";
import { startAgentChannel } from "./stores/agent";
import { toast } from "./stores/toast";
import { useBlacklistStore } from "./stores/blacklist";
import { useDownloadsStore } from "./stores/downloads";
import { useLibraryStore } from "./stores/library";
import { usePlayerStore } from "./stores/player";
import { useSettingsStore } from "./stores/settings";
import { useSidecarStore } from "./stores/sidecar";
import { useSourceMapStore } from "./stores/sourceMap";
import { useUpdateStore } from "./stores/update";

const sidecar = useSidecarStore();
const library = useLibraryStore();
const player = usePlayerStore();
const downloads = useDownloadsStore();
const sourceMap = useSourceMapStore();
const settings = useSettingsStore();
const ui = useUiStore();
const route = useRoute();
let bootstrapped = false;
/** The shell could not hand us a sidecar address; recovers if a later restart event brings one. */
const startFailed = ref(false);

function bootstrapApp() {
  if (bootstrapped) return;
  bootstrapped = true;
  void ui.init();
  void useWelcomeStore().check();
  void settings.init().catch(() => toast("无法读取平台列表", { kind: "error" }));
  downloads.start();
  startAgentChannel();
  useUpdateStore().start();
  void startOpenLinks();
  Promise.all([library.init(), player.restore(), sourceMap.refresh(), useBlacklistStore().init()]).catch(() =>
    toast("无法读取本地数据库，歌单和播放队列的改动暂时不会保存", { kind: "error", sticky: true }),
  );
}

/** opentone:// links and the clipboard (stores/openLink): the welcome guide is decided first, so a
 * confirmation a link opens lies over it and not under. */
async function startOpenLinks() {
  const links = useOpenLinkStore();
  await useWelcomeStore().check();
  await links.start();
  onForeground(() => {
    if (links.watching) void readClipboardText().then((text) => links.checkClipboard(text));
  });
}

onMounted(() => {
  // from the first moment: the link that started the app is held until the sidecar answers
  onOpenUrl((url) => useOpenLinkStore().open(url));
  void sidecar.load().then(() => {
    if (sidecar.url) bootstrapApp();
    else startFailed.value = true;
  });
});

watch(
  () => sidecar.url,
  (url) => {
    if (!url || !startFailed.value) return;
    startFailed.value = false;
    bootstrapApp();
  },
);

/** Sidebar entries; `also` lists the other routes that belong to the same section. */
type NavEntry = { to: string; label: string; icon: IconName; also?: string[] };
const nav: NavEntry[] = [
  { to: "/search", label: "搜索", icon: "search" },
  { to: "/playlists", label: "发现", icon: "compass", also: ["/toplist", "/playlist"] },
  { to: "/library", label: "我的", icon: "heart", also: ["/recent", "/local"] },
];
const downloadsNav: NavEntry = { to: "/downloads", label: "下载", icon: "download" };
const settingsNav: NavEntry = { to: "/settings", label: "设置", icon: "settings" };
const isActive = (n: NavEntry) => [n.to, ...(n.also ?? [])].includes(route.path);

/* Phone: Fastctx's shell. The sidebar becomes a drawer behind a menu button in the page head;
   a page with its own back button (route meta `back`) shows that instead. */
const { phone } = usePhoneShell();
const showMenu = computed(() => phone.value && (ui.mode === "agent" || !route.meta.back));
const menuDot = computed(() => downloads.active > 0 || sourceMap.remaining > 0);
</script>

<template>
  <div v-if="startFailed" class="state start-failed" data-tauri-drag-region role="alert">
    <strong>本地服务没有启动</strong>
    <span>请退出 OpenTone 再重新打开。</span>
  </div>
  <div v-else class="shell" :class="[ui.mode, { 'agent-scope': ui.mode === 'agent' }]">
    <Transition name="mode" mode="out-in">
      <div v-if="!ui.loaded" key="boot" class="state boot"><div class="spinner" /></div>
      <AgentMode v-else-if="ui.mode === 'agent'" key="agent" class="area" />
      <div v-else key="app" class="area app">
        <div class="drag-strip" data-tauri-drag-region />
        <nav class="sidebar" aria-label="主导航">
          <div class="titlebar-room" data-tauri-drag-region />
          <div class="brand" data-tauri-drag-region>
            <BrandMark />
            <span>Open<b>Tone</b></span>
          </div>
          <p class="group">音乐</p>
          <template v-for="(n, i) in nav" :key="n.to">
            <RouterLink :to="n.to" class="nav-item" :class="{ active: isActive(n) }">
              <Icon :name="n.icon" />
              <span class="label">{{ n.label }}</span>
            </RouterLink>
            <!-- Phone: the tab bar has no room for the switch, so Agent is a tab. -->
            <button v-if="i === 0" type="button" class="nav-item agent-tab" @click="ui.setMode('agent')">
              <Icon name="sparkle" />
              <span class="label">Agent</span>
            </button>
          </template>
          <p class="group">管理</p>
          <RouterLink :to="downloadsNav.to" class="nav-item" :class="{ active: isActive(downloadsNav) }">
            <Icon :name="downloadsNav.icon" />
            <span class="label">{{ downloadsNav.label }}</span>
            <span v-if="downloads.active > 0" class="badge">{{ downloads.active }}</span>
          </RouterLink>
          <!-- Only shown while there is something to resolve (or when you are on the page). -->
          <RouterLink
            v-if="sourceMap.remaining > 0 || route.path === '/source-maps'"
            to="/source-maps"
            class="nav-item maps"
            :class="{ active: route.path === '/source-maps' }"
          >
            <Icon name="swap" />
            <span class="label">待映射</span>
            <span v-if="sourceMap.remaining > 0" class="badge">{{ sourceMap.remaining }}</span>
          </RouterLink>
          <div class="spacer" />
          <RouterLink :to="settingsNav.to" class="nav-item" :class="{ active: isActive(settingsNav) }">
            <Icon :name="settingsNav.icon" />
            <span class="label">{{ settingsNav.label }}</span>
          </RouterLink>
          <ModeSwitch class="mode-switch" />
        </nav>
        <main class="main">
          <RouterView v-if="settings.loaded" v-slot="{ Component }">
            <Transition name="page" mode="out-in">
              <component :is="Component" />
            </Transition>
          </RouterView>
          <div v-else class="state"><div class="spinner" /></div>
        </main>
      </div>
    </Transition>
    <button v-if="showMenu && ui.loaded" type="button" class="menu-btn" aria-label="打开导航" @click="ui.openDrawer()">
      <Icon name="menu" :size="22" />
      <i v-if="menuDot" class="menu-dot" />
    </button>
    <PhoneDrawer v-if="ui.loaded" />
    <PlayerBar />
    <NowPlaying />
    <QueueDrawer />
    <AddToPlaylistMenu />
    <VersionPicker />
    <PresentCard />
    <ConfirmBar />
    <WelcomeGuide />
    <PluginInstallDialog />
    <FeedSubscribeDialog />
    <SetupImportDialog />
    <MCPSetupDialog />
    <ToastStack class="toasts" />
  </div>
</template>

<style scoped>
.start-failed {
  min-height: 100vh;
  align-content: center;
}
.shell {
  display: grid;
  grid-template: minmax(0, 1fr) var(--player-zone) / minmax(0, 1fr);
  height: 100%;
}
.shell.agent {
  --seek-left: 0px;
}
.area {
  grid-row: 1;
  min-width: 0;
  min-height: 0;
}
/* App mode: a quiet sidebar on the window ground, then one panel, like Agent mode's. */
.area.app {
  position: relative;
  display: grid;
  grid-template-columns: var(--sidebar-w) minmax(0, 1fr);
  font-size: var(--fs-body);
  background: var(--bg);
}
.sidebar {
  display: flex;
  flex-direction: column;
  gap: 1px;
  min-height: 0;
  padding: 14px 10px 10px;
}
.brand {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 10px 14px;
  color: var(--text);
  font: 500 16px/1 var(--font-display);
  letter-spacing: -0.01em;
}
.brand :deep(svg) {
  width: 22px;
  height: 22px;
  color: var(--text);
}
.brand b {
  font-weight: 600;
}
.group {
  margin: 14px 10px 5px;
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.nav-item {
  display: flex;
  align-items: center;
  gap: 11px;
  height: 36px;
  padding: 0 10px;
  border: 0;
  border-radius: calc(var(--r-s) + 3px);
  background: none;
  color: var(--text-2);
  text-align: left;
  cursor: pointer;
  transition: background var(--fast) var(--ease), color var(--fast) var(--ease);
}
.nav-item:hover {
  background: var(--hover);
  color: var(--text);
}
.nav-item.active {
  background: var(--select);
  color: var(--text);
}
.nav-item .badge {
  margin-left: auto;
}
.agent-tab {
  display: none;
}
.spacer {
  flex: 1;
}
.mode-switch {
  margin: 8px 0 0;
}
.main {
  position: relative;
  overflow-y: auto;
  margin: 8px 8px 0 0;
  border-radius: var(--r-panel) var(--r-panel) 0 0;
  background: var(--surface);
}
.shell > :deep(.player) {
  grid-row: 2;
  grid-column: 1 / -1;
}
.boot {
  height: 100%;
}
.mode-enter-active,
.mode-leave-active {
  transition: opacity var(--slow) var(--ease), transform var(--slow) var(--ease-out);
}
.mode-enter-from {
  opacity: 0;
  transform: scale(0.992);
}
.mode-leave-to {
  opacity: 0;
}
.page-enter-active,
.page-leave-active {
  transition: opacity var(--fast) var(--ease);
}
.page-enter-from,
.page-leave-to {
  opacity: 0;
}
/* Agent mode: the workspace owns the right edge and the composer the bottom; toasts go on top. */
.shell.agent .toasts {
  top: calc(var(--topbar-h) + 10px);
  right: 50%;
  bottom: auto;
  transform: translateX(50%);
}

/* The phone's menu button (Fastctx's page-head menu): fixed over the page head's left end. */
.menu-btn {
  display: none;
}

/* Phone: Fastctx's shell. No sidebar and no tab bar; the page fills the screen, the menu button opens
   PhoneDrawer, and the player floats as a card above the gesture bar. See base.css for the 640px
   breakpoint and the page head. */
@media (max-width: 640px) {
  .area.app {
    grid-template-rows: minmax(0, 1fr);
    grid-template-columns: minmax(0, 1fr);
  }
  .main {
    grid-row: 1;
    min-width: 0;
    margin: 0;
    border: 0;
    border-radius: 0;
    background: var(--bg);
    overflow-x: hidden;
  }
  .sidebar {
    display: none;
  }
  .menu-btn {
    display: grid;
    place-items: center;
    position: fixed;
    top: calc(var(--safe-top) + 4px);
    left: calc(var(--safe-left) + 6px);
    z-index: 6;
    width: 44px;
    height: 44px;
    padding: 0;
    border: 0;
    border-radius: var(--r-m);
    background: none;
    color: var(--text-2);
    cursor: pointer;
  }
  .menu-btn:active {
    background: var(--select);
  }
  .menu-dot {
    position: absolute;
    top: 9px;
    right: 8px;
    width: 7px;
    height: 7px;
    border-radius: var(--r-full);
    background: var(--accent);
  }
  .shell .toasts {
    width: auto;
    left: calc(16px + var(--safe-left));
    right: calc(16px + var(--safe-right));
    bottom: calc(var(--player-zone) + 8px);
  }
}
</style>
