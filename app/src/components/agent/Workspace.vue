<script setup lang="ts">
import { computed, ref } from "vue";
import { useDialogFocus } from "../../composables/useDialogFocus";
import { useDownloadsStore } from "../../stores/downloads";
import { useSourceMapStore } from "../../stores/sourceMap";
import { toast } from "../../stores/toast";
import { useWorkspaceStore } from "../../stores/workspace";
import Icon from "../../ui/Icon.vue";
import { WS_TABS, type WsTab } from "../../utils/echo";
import CollectionPane from "./ws/CollectionPane.vue";
import DownloadsPane from "./ws/DownloadsPane.vue";
import NowPane from "./ws/NowPane.vue";
import PendingPane from "./ws/PendingPane.vue";
import PlaylistsPane from "./ws/PlaylistsPane.vue";
import ToplistsPane from "./ws/ToplistsPane.vue";

const ws = useWorkspaceStore();
const downloads = useDownloadsStore();
const sourceMap = useSourceMapStore();
/** Narrow windows: the drawer takes focus while out and gives it back (F13). */
const aside = ref<HTMLElement | null>(null);
useDialogFocus(
  () => ws.narrow && ws.drawer,
  aside,
  () => ws.hide(),
);
const panes = { now: NowPane, playlists: PlaylistsPane, toplists: ToplistsPane, downloads: DownloadsPane, pending: PendingPane };
const counts = computed<Partial<Record<WsTab, number>>>(() => ({
  downloads: downloads.active,
  pending: sourceMap.remaining + sourceMap.trials.length,
}));

function undo() {
  const b = ws.banner;
  if (!b?.undo) return;
  b.undo();
  ws.dismissBanner();
  toast("已撤销", { kind: "success", ms: 2000 });
}
</script>

<template>
  <aside
    ref="aside"
    class="ws"
    :class="{ narrow: ws.narrow, out: ws.narrow && ws.drawer, closed: !ws.narrow && !ws.open }"
    aria-label="音乐区"
    data-menu-bounds
    :aria-hidden="!ws.visible"
    :inert="!ws.visible || undefined"
    @pointerdown.capture="ws.touch()"
    @wheel.passive="ws.touch()"
    @keydown.capture="ws.touch()"
  >
    <div class="inner">
      <header class="whead">
        <Icon name="sparkle" :size="16" class="wi" />
        <span class="wt">音乐区</span>
        <span class="grow" />
        <button type="button" class="icon-btn close" aria-label="收起音乐区" title="收起音乐区" @click="ws.hide()"><Icon name="x" :size="16" /></button>
      </header>
      <nav class="tabs" role="tablist">
        <button
          v-for="t in WS_TABS"
          :key="t.id"
          type="button"
          role="tab"
          class="tab"
          :class="{ on: ws.tab === t.id && !ws.collection }"
          :aria-selected="ws.tab === t.id && !ws.collection"
          @click="ws.setTab(t.id)"
        >
          <span class="tl">{{ t.label }}</span>
          <span v-if="counts[t.id]" class="tc num">{{ counts[t.id] }}</span>
          <i v-if="ws.dots[t.id]" class="dot" />
        </button>
      </nav>
      <Transition name="banner">
        <div v-if="ws.banner" :key="ws.banner.id" class="banner" role="status">
          <i class="bd" />
          <span class="bt">{{ ws.banner.text }}</span>
          <button v-if="ws.banner.undo" type="button" class="cap sm" @click="undo">撤销</button>
          <button type="button" class="icon-btn bx" aria-label="关闭" @click="ws.dismissBanner()"><Icon name="x" :size="13" /></button>
        </div>
      </Transition>
      <div class="pane" data-song-scroll>
        <Transition name="pane" mode="out-in">
          <CollectionPane v-if="ws.collection" :key="'c' + ws.collection.seq" />
          <KeepAlive v-else>
            <component :is="panes[ws.tab]" :key="ws.tab" />
          </KeepAlive>
        </Transition>
      </div>
    </div>
  </aside>
  <Transition name="scrim">
    <div v-if="ws.narrow && ws.drawer" class="ws-scrim" @click="ws.hide()" />
  </Transition>
</template>

<style scoped>
/* Its own rounded panel beside the conversation, like a browser side panel. */
.ws {
  position: relative;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  border-radius: var(--ag-r-panel) var(--ag-r-panel) 0 0;
  background: var(--ag-panel);
}
/* Fixed width inside a column that animates, so the content slides instead of reflowing. */
.inner {
  display: flex;
  flex-direction: column;
  width: var(--ws-w);
  height: 100%;
}
.whead {
  display: flex;
  align-items: center;
  gap: 8px;
  height: var(--topbar-h);
  padding: 0 10px 0 18px;
}
.wi {
  color: var(--ag-text-2);
}
.wt {
  font-size: var(--fs-m);
  font-weight: 500;
}
.grow {
  flex: 1;
}
.close {
  width: 30px;
  height: 30px;
}
.tabs {
  display: flex;
  gap: 2px;
  padding: 0 12px;
  border-bottom: var(--border-w) solid var(--ag-line);
}
.tab {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 38px;
  padding: 0 8px;
  border: 0;
  background: none;
  color: var(--ag-text-2);
  font-size: var(--fs-s);
  white-space: nowrap;
  cursor: pointer;
  transition: color var(--fast) var(--ease);
}
.tab::after {
  content: "";
  position: absolute;
  left: 6px;
  right: 6px;
  bottom: -1px;
  height: 2px;
  border-radius: 2px;
  background: var(--ag-text);
  transform: scaleX(0);
  transition: transform var(--enter) var(--ease-out);
}
.tab:hover,
.tab.on {
  color: var(--ag-text);
}
.tab.on::after {
  transform: scaleX(1);
}
.tc {
  color: var(--ag-text-3);
  font-size: 11px;
}
.dot {
  position: absolute;
  top: 8px;
  right: 2px;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--accent);
  animation: pop var(--slow) var(--ease-out);
}
.banner {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 12px 12px 0;
  padding: 10px 8px 10px 14px;
  border-radius: var(--ag-r-card);
  background: var(--ag-card);
  color: var(--ag-text);
  font-size: var(--fs-s);
}
.bd {
  flex: none;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--accent);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent) 20%, transparent);
}
.bt {
  flex: 1;
  min-width: 0;
  line-height: 1.45;
  text-wrap: pretty;
}
.bx {
  flex: none;
  width: 24px;
  height: 24px;
}
.banner-enter-active {
  transition: opacity var(--enter) var(--ease-out), transform var(--enter) var(--ease-out);
}
.banner-leave-active {
  transition: opacity var(--slow) var(--ease);
}
.banner-enter-from {
  opacity: 0;
  transform: translateY(-6px);
}
.banner-leave-to {
  opacity: 0;
}
.pane {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  scrollbar-gutter: stable;
}
.pane-enter-active,
.pane-leave-active {
  transition: opacity var(--fast) var(--ease), transform var(--fast) var(--ease);
}
.pane-enter-from {
  opacity: 0;
  transform: translateX(6px);
}
.pane-leave-to {
  opacity: 0;
}
/* Narrow windows: an overlay drawer from the right. */
.ws.narrow {
  position: fixed;
  z-index: 25;
  top: var(--ag-gap);
  right: var(--ag-gap);
  bottom: var(--player-zone);
  width: min(var(--ws-w), 92vw);
  border-radius: var(--ag-r-panel);
  box-shadow: var(--shadow);
  transform: translateX(110%);
  transition: transform var(--enter) var(--ease-out);
}
.ws.narrow.out {
  transform: none;
}
.ws.narrow .inner {
  width: 100%;
}
.ws-scrim {
  position: fixed;
  z-index: 24;
  inset: 0 0 var(--player-zone) 0;
  background: var(--scrim);
}
.scrim-enter-active,
.scrim-leave-active {
  transition: opacity var(--enter) var(--ease);
}
.scrim-enter-from,
.scrim-leave-to {
  opacity: 0;
}
@media (max-width: 640px) {
  .ws.narrow {
    top: 0;
    right: 0;
    width: 100vw;
    padding-top: var(--safe-top);
    border-radius: 0;
  }
  /* Tabs at the bottom, under the thumb. */
  .whead {
    order: 0;
  }
  .banner {
    order: 1;
  }
  .pane {
    order: 2;
  }
  .tabs {
    order: 3;
    justify-content: space-around;
    border-top: var(--border-w) solid var(--ag-line);
    border-bottom: 0;
  }
  .tab {
    height: 52px;
  }
  .tab::after {
    top: -1px;
    bottom: auto;
  }
  .close {
    width: 44px;
    height: 44px;
  }
}
</style>
