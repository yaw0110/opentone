import { defineStore } from "pinia";
import { computed, ref, watch } from "vue";
import { getState, putState, type Song } from "../api";
import { bannerText, decideEcho, echoTarget, revealTab, type EchoTarget, type WsTab } from "../utils/echo";
import { pickFocusKey } from "../utils/playlistSort";
import { useLibraryStore } from "./library";
import { useUiStore } from "./ui";

export interface EchoInput {
  /** Tool name (create_playlist, play, …). */
  tool: string;
  source?: string;
  /** What happened, without the 「助手刚刚：」 prefix. */
  text?: string;
  /** Takes the change back. `false` = it could not (the playlist is gone, or changed since): nothing was undone. */
  undo?: () => void | boolean;
  target?: EchoTarget;
  /** Playlist rows to flash, and rows that were removed (drawn struck through, then gone). */
  added?: string[];
  removed?: { song: Song; index: number }[];
  /** Queue rows to flash. */
  queueKeys?: string[];
}

/** A platform playlist or album opened from a conversation card (the workspace has no tab for these). */
export interface WsCollection {
  kind: "playlist" | "album";
  platform: string;
  id: string;
  name: string;
  cover?: string;
  sub?: string;
  count?: number;
  seq: number;
}

const LAYOUT_KEY = "agent_workspace";
export const WS_MIN = 300;
export const WS_MAX = 640;
const FLASH_MS = 2600;
const BANNER_MS = 9000;

export const useWorkspaceStore = defineStore("workspace", () => {
  const ui = useUiStore();
  /** Docked panel open (wide windows). */
  const open = ref(true);
  const width = ref(380);
  /** Below 900px the panel is an overlay drawer; `drawer` is whether it is out. */
  const narrow = ref(false);
  const drawer = ref(false);
  const tab = ref<WsTab>("now");
  const dots = ref<Partial<Record<WsTab, boolean>>>({});
  /** Something changed while the panel was hidden: a dot on the toggle. */
  const unseen = ref(false);
  const lastTouch = ref(0);
  const playlistId = ref("");
  const toplist = ref<{ platform: string; id?: string; seq: number } | null>(null);
  /** Shown over the current tab until the user goes back or picks a tab. */
  const collection = ref<WsCollection | null>(null);
  let collectionSeq = 0;
  const flash = ref<{
    playlistId: string;
    added: string[];
    removed: { song: Song; index: number }[];
    focusKey?: string;
    focusTick: number;
    at: number;
  } | null>(null);
  const queueFlash = ref<{ keys: string[]; at: number } | null>(null);
  const banner = ref<{ id: number; text: string; undo?: () => void; tab: WsTab } | null>(null);
  let bannerSeq = 0;
  let bannerTimer: ReturnType<typeof setTimeout> | undefined;
  let flashTimer: ReturnType<typeof setTimeout> | undefined;
  let queueTimer: ReturnType<typeof setTimeout> | undefined;
  let layoutLoaded = false;

  const visible = computed(() => ui.mode === "agent" && (narrow.value ? drawer.value : open.value));

  async function load() {
    try {
      const v = await getState<{ open?: boolean; width?: number }>(LAYOUT_KEY);
      if (v && typeof v.open === "boolean") open.value = v.open;
      if (v && typeof v.width === "number") width.value = clampWidth(v.width);
    } catch {
      /* defaults */
    }
    layoutLoaded = true;
  }
  let saveTimer: ReturnType<typeof setTimeout> | undefined;
  watch([open, width], () => {
    if (!layoutLoaded) return;
    clearTimeout(saveTimer);
    saveTimer = setTimeout(() => void putState(LAYOUT_KEY, { open: open.value, width: width.value }).catch(() => {}), 400);
  });

  function clampWidth(w: number) {
    return Math.round(Math.min(WS_MAX, Math.max(WS_MIN, w)));
  }
  function setWidth(w: number) {
    width.value = clampWidth(w);
  }

  function touch() {
    lastTouch.value = Date.now();
  }

  function setTab(t: WsTab) {
    collection.value = null;
    tab.value = t;
    dots.value = { ...dots.value, [t]: false };
  }

  function show() {
    if (narrow.value) drawer.value = true;
    else open.value = true;
    unseen.value = false;
  }
  function hide() {
    if (narrow.value) drawer.value = false;
    else open.value = false;
  }
  function toggle() {
    if (visible.value) hide();
    else show();
  }

  function goTarget(t: WsTab, target: EchoTarget) {
    setTab(t);
    if (t === "playlists") playlistId.value = target.playlistId ?? "";
    if (t === "toplists" && target.toplist) toplist.value = { ...target.toplist, seq: Date.now() };
  }

  function setBanner(text: string, t: WsTab, undo?: () => void) {
    clearTimeout(bannerTimer);
    banner.value = { id: ++bannerSeq, text, tab: t, ...(undo ? { undo } : {}) };
    bannerTimer = setTimeout(() => (banner.value = null), BANNER_MS);
  }
  function dismissBanner() {
    clearTimeout(bannerTimer);
    banner.value = null;
  }

  /**
   * An agent changed something. Switch to where it shows (unless the user is using the panel:
   * then a dot), flash what changed, and put a line with 撤销 on top. Returns whether the user
   * can see it, so the caller can skip its toast.
   */
  function echo(e: EchoInput): boolean {
    if (ui.mode !== "agent") return false;
    const decision = decideEcho(e.tool, Date.now(), lastTouch.value);
    if (!decision) return false;
    const t = "switchTo" in decision ? decision.switchTo : decision.dot;
    if ("switchTo" in decision) goTarget(t, e.target ?? {});
    else dots.value = { ...dots.value, [t]: true };
    if (e.target?.playlistId && (e.added?.length || e.removed?.length)) {
      clearTimeout(flashTimer);
      const tick = Date.now();
      const lib = useLibraryStore();
      const p = lib.find(e.target.playlistId);
      const focusKey = p && e.added?.length ? pickFocusKey(p.songs, p.sort, e.added) : undefined;
      flash.value = {
        playlistId: e.target.playlistId,
        added: e.added ?? [],
        removed: e.removed ?? [],
        focusKey,
        focusTick: tick,
        at: tick,
      };
      flashTimer = setTimeout(() => (flash.value = null), FLASH_MS);
    }
    if (e.queueKeys?.length) {
      clearTimeout(queueTimer);
      queueFlash.value = { keys: e.queueKeys, at: Date.now() };
      queueTimer = setTimeout(() => (queueFlash.value = null), FLASH_MS);
    }
    if (e.text) setBanner(bannerText(e.source, e.text), t, e.undo);
    if (!visible.value) unseen.value = true;
    return visible.value;
  }

  /** A row of a playlist / album card in the conversation: its songs, in the panel. */
  function openCollection(c: Omit<WsCollection, "seq">) {
    collection.value = { ...c, seq: ++collectionSeq };
    touch();
    show();
  }
  function closeCollection() {
    collection.value = null;
  }
  /** A chart row: the 榜单 tab on that chart. */
  function openToplist(platform: string, id: string) {
    goTarget("toplists", { toplist: { platform, id } });
    touch();
    show();
  }
  /** One of 我的歌单: the 歌单 tab on that list. */
  function openMine(id: string) {
    goTarget("playlists", { playlistId: id });
    touch();
    show();
  }

  /** 「在音乐区查看」 on a step: always switches and opens the panel. */
  function reveal(tool: string, args: unknown, result: unknown) {
    const t = revealTab(tool);
    if (!t) return;
    goTarget(t, echoTarget(tool, args, result));
    show();
  }

  return {
    open,
    width,
    narrow,
    drawer,
    tab,
    dots,
    unseen,
    lastTouch,
    playlistId,
    toplist,
    collection,
    flash,
    queueFlash,
    banner,
    visible,
    load,
    setWidth,
    touch,
    setTab,
    show,
    hide,
    toggle,
    echo,
    reveal,
    openCollection,
    closeCollection,
    openToplist,
    openMine,
    dismissBanner,
  };
});
