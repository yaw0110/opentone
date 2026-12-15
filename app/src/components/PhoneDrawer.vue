<script setup lang="ts">
/**
 * Phone navigation, after Fastctx's sidebar drawer: everything the desktop sidebar holds plus the
 * agent's conversations and your playlists, in one sheet pulled in from the left. Opened by the
 * menu button in the page head or by dragging the page to the right (usePhoneShell), closed by the
 * scrim, a pick, the system back or a drag to the left.
 */
import { computed, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import Icon, { type IconName } from "../ui/Icon.vue";
import BrandMark from "./BrandMark.vue";
import { useChatStore } from "../stores/chat";
import { useDownloadsStore } from "../stores/downloads";
import { DEFAULT_ID, useLibraryStore } from "../stores/library";
import { useSourceMapStore } from "../stores/sourceMap";
import { useUiStore } from "../stores/ui";

const ui = useUiStore();
const chat = useChatStore();
const lib = useLibraryStore();
const downloads = useDownloadsStore();
const sourceMap = useSourceMapStore();
const route = useRoute();
const router = useRouter();

type Entry = { to: string; label: string; icon: IconName; also?: string[]; badge?: () => number };
const entries: Entry[] = [
  { to: "/search", label: "搜索", icon: "search" },
  { to: "/playlists", label: "发现", icon: "compass", also: ["/toplist", "/playlist"] },
  { to: "/library", label: "我的", icon: "heart", also: ["/recent", "/local"] },
  { to: "/downloads", label: "下载", icon: "download", badge: () => downloads.active },
];
const RECENT = 8;
const sessions = computed(() => chat.sessions.slice(0, RECENT));
const inApp = computed(() => ui.mode === "app");
const isHere = (e: Entry) => inApp.value && [e.to, ...(e.also ?? [])].includes(route.path);
const playlistHere = (id: string) =>
  inApp.value && route.path === "/library" && String(route.query.id || DEFAULT_ID) === id;

/** While a finger drags it, the drawer follows; otherwise it is in or out. */
const share = computed(() => ui.drawerPull ?? (ui.drawerOpen ? 1 : 0));
const shown = computed(() => share.value > 0);
const dragging = computed(() => ui.drawerPull !== null);

watch(
  () => ui.drawerOpen,
  (open) => {
    if (open && !chat.sessionsLoaded) void chat.refreshSessions().catch(() => {});
  },
);

function go(to: string, query?: Record<string, string>) {
  ui.closeDrawer();
  ui.setMode("app");
  void router.push({ path: to, query });
}
function newChat() {
  ui.closeDrawer();
  chat.startNew();
  ui.agentView = "chat";
  ui.setMode("agent");
}
function allSessions() {
  ui.closeDrawer();
  ui.agentView = "sessions";
  ui.setMode("agent");
}
async function openSession(id: string) {
  ui.closeDrawer();
  ui.agentView = "chat";
  ui.setMode("agent");
  if (id !== chat.currentId) await chat.open(id).catch(() => {});
}
</script>

<template>
  <div class="pd-scrim" :class="{ shown, dragging }" :style="{ '--share': share }" aria-hidden="true" @click="ui.closeDrawer()" />
  <aside
    class="phone-drawer"
    :class="{ shown, dragging }"
    :style="{ '--share': share }"
    aria-label="导航抽屉"
    :aria-hidden="!ui.drawerOpen"
    :inert="!ui.drawerOpen && !dragging"
  >
    <div class="pd-head">
      <BrandMark />
      <span>Open<b>Tone</b></span>
    </div>
    <div class="pd-scroll">
      <nav class="pd-list" aria-label="手机导航">
        <a
          v-for="e in entries"
          :key="e.to"
          :href="`#${e.to}`"
          class="pd-row"
          :class="{ here: isHere(e) }"
          @click.prevent="go(e.to)"
        >
          <Icon :name="e.icon" :size="20" />
          <span class="pd-name">{{ e.label }}</span>
          <span v-if="e.badge && e.badge() > 0" class="pd-count num">{{ e.badge() }}</span>
        </a>
        <a
          v-if="sourceMap.remaining > 0 || route.path === '/source-maps'"
          href="#/source-maps"
          class="pd-row"
          :class="{ here: inApp && route.path === '/source-maps' }"
          @click.prevent="go('/source-maps')"
        >
          <Icon name="swap" :size="20" />
          <span class="pd-name">待映射</span>
          <span v-if="sourceMap.remaining > 0" class="pd-count num">{{ sourceMap.remaining }}</span>
        </a>
      </nav>

      <p class="pd-group">
        <span>Agent</span>
        <button v-if="chat.sessions.length" type="button" class="pd-all" @click="allSessions">全部 {{ chat.sessions.length }}</button>
      </p>
      <div class="pd-list">
        <button type="button" class="pd-row" :class="{ here: !inApp && ui.agentView === 'chat' && !chat.currentId }" @click="newChat">
          <Icon name="compose" :size="20" />
          <span class="pd-name">新对话</span>
        </button>
        <button
          v-for="s in sessions"
          :key="s.id"
          type="button"
          class="pd-row sub"
          :class="{ here: !inApp && ui.agentView === 'chat' && chat.currentId === s.id, busy: s.running }"
          @click="openSession(s.id)"
        >
          <Icon name="sparkle" :size="18" />
          <span class="pd-name">{{ s.title || "新对话" }}</span>
        </button>
      </div>

      <p class="pd-group">我的歌单</p>
      <div class="pd-list">
        <button
          v-for="p in lib.playlists"
          :key="p.id"
          type="button"
          class="pd-row sub"
          :class="{ here: playlistHere(p.id) }"
          @click="go('/library', { id: p.id })"
        >
          <Icon :name="p.id === DEFAULT_ID ? 'heart' : 'folder'" :size="18" />
          <span class="pd-name">{{ p.name }}</span>
          <span class="pd-meta num">{{ p.songs.length }}</span>
        </button>
      </div>
    </div>
    <div class="pd-foot">
      <a href="#/settings" class="pd-row" :class="{ here: inApp && route.path === '/settings' }" @click.prevent="go('/settings')">
        <Icon name="settings" :size="20" />
        <span class="pd-name">设置</span>
      </a>
    </div>
  </aside>
</template>

<style scoped>
/* Desktop never shows it; the phone breakpoint below brings it in. */
.pd-scrim,
.phone-drawer {
  display: none;
}
@media (max-width: 640px) {
  .pd-scrim {
    display: block;
    position: fixed;
    inset: 0;
    z-index: 35;
    background: var(--scrim);
    opacity: var(--share);
    pointer-events: none;
    transition: opacity var(--enter) var(--ease);
  }
  .pd-scrim.shown {
    pointer-events: auto;
  }
  .phone-drawer {
    display: flex;
    flex-direction: column;
    position: fixed;
    top: 0;
    bottom: 0;
    left: 0;
    z-index: 36;
    width: min(88vw, 344px);
    padding: var(--safe-top) 0 var(--safe-bottom) var(--safe-left);
    background: var(--bg);
    box-shadow: var(--shadow);
    transform: translateX(calc((var(--share) - 1) * 102%));
    /* Hidden only once it has slid out, so closing is seen too. */
    transition: transform var(--enter) var(--ease), visibility 0s linear var(--enter);
    visibility: hidden;
  }
  .phone-drawer.shown {
    visibility: visible;
    transition: transform var(--enter) var(--ease), visibility 0s;
  }
  /* The finger moves it; no easing behind the finger. */
  .dragging {
    transition: none;
  }
}
.pd-head {
  display: flex;
  align-items: center;
  gap: 10px;
  flex: none;
  height: 52px;
  padding: 0 20px;
  color: var(--text);
  font: 600 17px/1 var(--font-display);
  letter-spacing: -0.01em;
}
.pd-head :deep(svg) {
  width: 22px;
  height: 22px;
}
.pd-head span {
  font-weight: 400;
}
.pd-head b {
  font-weight: 600;
}
.pd-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 0 10px 12px;
}
.pd-list {
  display: grid;
  gap: 2px;
}
/* Section titles: the running size, set apart by ink and spacing, not by weight or size. */
.pd-group {
  margin: 18px 12px 6px;
  color: var(--text-3);
  font-size: var(--fs-body);
  letter-spacing: 0.04em;
}
.pd-group {
  display: flex;
  align-items: center;
  justify-content: space-between;
}
.pd-all {
  height: 28px;
  padding: 0 8px;
  border: 0;
  border-radius: var(--r-s);
  background: none;
  color: var(--text-3);
  font-size: var(--fs-s);
  letter-spacing: 0;
  cursor: pointer;
}
.pd-all:active {
  background: var(--select);
}
.pd-row {
  display: flex;
  align-items: center;
  gap: 14px;
  width: 100%;
  min-height: 44px;
  padding: 4px 12px;
  border: 0;
  border-radius: var(--r-m);
  background: none;
  color: var(--text-2);
  font-size: var(--fs-m);
  text-align: left;
  cursor: pointer;
  transition: background var(--fast) var(--ease), color var(--fast) var(--ease);
}
.pd-row :deep(svg) {
  flex: none;
}
.pd-row.sub {
  min-height: 42px;
  font-size: var(--fs-body);
}
.pd-row:active {
  background: var(--select);
}
.pd-row.here {
  background: var(--select);
  color: var(--text);
}
.pd-row.busy :deep(svg) {
  color: var(--accent);
}
.pd-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.pd-count {
  color: var(--accent);
  font-size: var(--fs-s);
}
.pd-meta {
  color: var(--text-3);
  font-size: var(--fs-s);
}
.pd-foot {
  flex: none;
  padding: 6px 10px 10px;
  border-top: var(--border-w) solid var(--line);
}
</style>
