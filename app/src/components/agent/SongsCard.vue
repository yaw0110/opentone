<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { useChatStore } from "../../stores/chat";
import { useDownloadsStore } from "../../stores/downloads";
import { useLibraryStore } from "../../stores/library";
import { usePlayerStore } from "../../stores/player";
import { toast } from "../../stores/toast";
import { useWorkspaceStore } from "../../stores/workspace";
import { askConfirm } from "../../ui/confirmBar";
import Icon, { type IconName } from "../../ui/Icon.vue";
import SongList from "../../ui/SongList.vue";
import type { ToolItem } from "../../utils/agentStream";
import { actionKey, actionLabel, runCardAction, type CardActionDeps } from "../../utils/cardActions";
import { anchorBeforeFold } from "../../utils/fold";
import type { PresentedCard } from "../../utils/present";
import { externalOrigin, sessionOrigin } from "../../utils/queueOrigin";
import { CARD_PLAYLIST_NAME, showcaseOf, type SuggestedAction } from "../../utils/showcase";

/**
 * show_songs (step) and present_songs (present): the songs as a playable list card. The same markup and
 * styles draw both. A conversation card tells the conversation what the user clicked (a hidden note) and
 * reads 「已存为歌单」 from those notes; a presented card has no conversation at all: it never touches the
 * chat store, keeps its state locally, and writes library rows for the outside caller (`by`).
 */
const props = defineProps<{ step?: ToolItem; present?: PresentedCard }>();
const presented = computed(() => !!props.present);
const player = usePlayerStore();
const lib = useLibraryStore();
const chat = useChatStore();
const ws = useWorkspaceStore();
const downloads = useDownloadsStore();
onMounted(() => {
  if (!lib.loaded) void lib.init();
});
const root = ref<HTMLElement | null>(null);
const card = computed(() => (props.present ? props.present.card : showcaseOf(props.step!)));
const SHOWN = 10;
const more = ref(false);
/** Presented cards keep their click state here; nothing is written to any conversation. */
const presentDone = ref<Record<string, Record<string, unknown>>>({});
const savedHere = ref<{ id: string; name: string } | null>(null);
/** Cleared once the saved playlist is gone, so the card offers 「存为歌单」 again. */
const saved = computed(() => {
  if (presented.value) {
    const s = savedHere.value;
    return s && lib.find(s.id) ? s : null;
  }
  const s = props.step ? chat.savedPlaylistOf(props.step.key) : null;
  return s && lib.find(s.id) ? s : null;
});
const shown = computed(() => (more.value ? card.value.songs : card.value.songs.slice(0, SHOWN)));

/**
 * The one row of buttons on a presented card: the model's suggestions first, then the card's own
 * buttons the server says its suggestions did not cover (`builtins`) — each action once. A payload
 * without `builtins` / `play_button` (an older server) keeps the card's own three as before.
 *
 * The in-app (show_songs) card keeps its 播放全部 / 加入队列 in the header and draws the model's
 * suggestions below as 建议, as it always has.
 */
const merged = computed(() => presented.value && (props.present?.card.builtins !== undefined || props.present?.card.playButton === false));
/** The conversation the card lives in (or, for a presented card, the outside caller), as a play-queue group. */
const origin = computed(() =>
  props.present ? externalOrigin(props.present.source || "mcp") : sessionOrigin(chat.currentId, chat.sessions.find((s) => s.id === chat.currentId)?.title),
);

const ownIcons: Record<"save_playlist" | "add_to_playlist", IconName> = { save_playlist: "heart", add_to_playlist: "plus" };
/** One button of a presented card's row: a suggestion the model made, or the card's own button. */
interface RowButton {
  /** Set for a button that runs a suggested action. */
  action?: SuggestedAction;
  /** Set for the card's own 存为歌单 / 加入歌单. */
  own?: SuggestedAction;
  kind: string;
  label: string;
  icon: IconName;
  primary: boolean;
}
/** The row of a presented card: the model's suggestions, then the card's own buttons it did not cover. */
const rowButtons = computed<RowButton[]>(() => {
  const out: RowButton[] = [];
  const c = props.present?.card;
  for (const a of card.value.actions) out.push({ action: a, kind: a.kind, label: actionLabel(a), icon: iconOf(a), primary: out.length === 0 });
  for (const b of c?.builtins ?? []) {
    if (b.kind !== "save_playlist" && b.kind !== "add_to_playlist") continue;
    if (card.value.actions.some((a) => a.kind === b.kind)) continue;
    const own: SuggestedAction = b.kind === "save_playlist" ? { kind: b.kind, name: ownPlaylistName.value } : { kind: b.kind };
    out.push({ own, kind: b.kind, label: b.kind === "save_playlist" ? "存为歌单" : "加入歌单", icon: ownIcons[b.kind], primary: out.length === 0 });
  }
  // Nothing on the row plays the songs: the card's own 播放全部 comes first.
  if (!out.some((b) => b.kind === "play") && c?.playButton !== false) out.unshift({ action: { kind: "play" }, kind: "play", label: "播放全部", icon: "play", primary: true });
  return out;
});
/** present_songs' own 存为歌单 makes a fixed playlist: its title is model text, not a command. */
const ownPlaylistName = computed(() => (props.present?.card.actionsHandle ? CARD_PLAYLIST_NAME : card.value.title));
function onOwn(b: RowButton) {
  if (!b.own) return;
  if (b.own.kind === "save_playlist" && saved.value) toast(`已存为歌单「${saved.value.name}」`, { kind: "info" });
  else void run(b.own);
}
/** A used row button says what happened (a saved playlist keeps saying it). */
function ownDone(b: RowButton): { label: string } | null {
  if (b.own?.kind !== "save_playlist" || !saved.value) return null;
  return { label: `已存为歌单《${saved.value.name}》` };
}

const deps: CardActionDeps = {
  lib,
  player,
  downloads,
  confirm: (message) => askConfirm(message, { confirm: "下载", cancel: "取消" }, 60_000),
  say: (message, kind = "info") => toast(message, kind === "success" ? { kind, ms: 2600 } : { kind }),
  ...(props.present?.by ? { by: { actor: props.present.by } } : {}),
};
const busy = ref(new Set<string>());

/** Run one action on the card's songs and tell the conversation what happened. */
async function run(a: SuggestedAction) {
  const k = actionKey(a);
  const sid = presented.value ? "" : chat.currentId;
  if (busy.value.has(k) || (!presented.value && !sid)) return;
  busy.value = new Set(busy.value).add(k);
  try {
    const res = await runCardAction(a, card.value.songs, origin.value, deps);
    if (res) {
      if (presented.value) {
        presentDone.value = { ...presentDone.value, [k]: res.data };
        if (res.data.action === "save_playlist" && typeof res.data.playlistId === "string" && res.data.playlistId) {
          savedHere.value = { id: res.data.playlistId, name: typeof res.data.name === "string" ? res.data.name : "歌单" };
        }
      } else if (sid) {
        void chat.recordNote(sid, { kind: "card_action", text: res.text, ref: props.step?.key ?? "", data: res.data });
      }
    }
  } finally {
    const next = new Set(busy.value);
    next.delete(k);
    busy.value = next;
  }
}
const onPlay = () => run({ kind: "play" });
const onQueue = () => run({ kind: "queue" });
async function onSave() {
  if (saved.value) {
    if (presented.value) toast(`已存为歌单「${saved.value.name}」`, { kind: "info" });
    else ws.openMine(saved.value.id);
    return;
  }
  await run({ kind: "save_playlist", name: card.value.title });
}

/** A suggested button after it was used: what it says now, and where a click goes (the playlist it made). */
function doneOf(a: SuggestedAction): { label: string; open?: string } | null {
  if (presented.value) {
    if (a.kind === "save_playlist") return saved.value ? { label: `已存为歌单《${saved.value.name}》` } : null;
    if (a.kind === "add_to_playlist") {
      const d = presentDone.value[actionKey(a)];
      return d && a.playlistId && lib.find(a.playlistId) ? { label: `已加入《${a.playlistName}》` } : null;
    }
    if (a.kind === "download") return Object.values(presentDone.value).some((d) => d.action === "download") ? { label: "已加入下载" } : null;
    return null;
  }
  const key = props.step?.key ?? "";
  if (a.kind === "save_playlist") return saved.value ? { label: `已存为歌单《${saved.value.name}》`, open: saved.value.id } : null;
  if (a.kind === "add_to_playlist") {
    const n = chat.cardNote(key, "add_to_playlist", (d) => d.playlistId === a.playlistId);
    return n && a.playlistId && lib.find(a.playlistId) ? { label: `已加入《${a.playlistName}》`, open: a.playlistId } : null;
  }
  if (a.kind === "download") return chat.cardNote(key, "download") ? { label: "已加入下载" } : null;
  return null;
}
const iconOf = (a: SuggestedAction) =>
  ({ save_playlist: "heart", add_to_playlist: "plus", play: "play", queue: "queue", download: "download" })[a.kind] as "heart";
function onSuggested(a: SuggestedAction) {
  const done = doneOf(a);
  if (done?.open && !presented.value) ws.openMine(done.open);
  else if (!done) void run(a);
}
function fold() {
  anchorBeforeFold(root.value, 0);
  more.value = false;
}
</script>

<template>
  <section ref="root" class="card" :class="card.state" :aria-label="card.title">
    <header class="ch">
      <div class="ttl">
        <span class="mark"><Icon name="sparkle" :size="14" /></span>
        <div class="tt">
          <h3>
            <span class="tl ellipsis">{{ card.title }}</span>
            <span v-if="card.state === 'ok'" class="cnt num">{{ card.songs.length }} 首</span>
            <span v-else-if="card.state === 'loading'" class="cnt">正在整理…</span>
          </h3>
          <p v-if="card.note" class="note">{{ card.note }}</p>
        </div>
      </div>
      <!-- One row, one button per action: on a presented card the model's suggestions take the card's
           own button's place (the server merged them); the in-app card keeps its own here and the
           model's suggestions follow as 建议. -->
      <div v-if="card.state === 'ok' && card.songs.length && !merged" class="acts">
        <button type="button" class="cap sm" :class="{ primary: !card.actions.length }" @click="onPlay"><Icon name="play" :size="12" filled />播放全部</button>
        <button type="button" class="cap sm" @click="onQueue"><Icon name="queue" :size="13" />加入队列</button>
        <button type="button" class="cap sm" :title="saved ? `在音乐区打开「${saved.name}」` : '用这组歌新建一个我的歌单'" @click="onSave">
          <Icon :name="saved ? 'check' : 'heart'" :size="13" />{{ saved ? "已存为歌单" : "存为歌单" }}
        </button>
      </div>
    </header>
    <div v-if="merged ? card.state === 'ok' && card.songs.length && rowButtons.length : card.state === 'ok' && card.songs.length && card.actions.length" class="sugg" role="group" :aria-label="presented ? '对这张清单的操作' : '助手的建议操作'">
      <span v-if="!merged" class="sl"><Icon name="sparkle" :size="12" />建议</span>
      <template v-for="b in rowButtons" :key="b.action ? actionKey(b.action) : b.kind">
        <button
          v-if="b.action"
          type="button"
          class="cap sm"
          :class="{ primary: b.primary, used: !!doneOf(b.action) }"
          :disabled="busy.has(actionKey(b.action)) || (!!doneOf(b.action) && !doneOf(b.action)?.open)"
          :title="doneOf(b.action)?.open ? '在音乐区打开' : undefined"
          @click="onSuggested(b.action)"
        >
          <Icon :name="doneOf(b.action) ? 'check' : iconOf(b.action)" :size="13" :filled="!doneOf(b.action) && b.action.kind === 'play'" />
          <span class="sbl">{{ doneOf(b.action)?.label ?? actionLabel(b.action) }}</span>
        </button>
        <button
          v-else
          type="button"
          class="cap sm"
          :class="{ primary: b.primary, used: !!ownDone(b) }"
          :disabled="!b.own || busy.has(actionKey(b.own)) || !!ownDone(b)"
          :title="b.own?.kind === 'save_playlist' && saved ? `在音乐区打开「${saved.name}」` : undefined"
          @click="onOwn(b)"
        >
          <Icon :name="ownDone(b) ? 'check' : b.icon" :size="13" />
          <span class="sbl">{{ ownDone(b)?.label ?? b.label }}</span>
        </button>
      </template>
    </div>
    <div v-if="card.state === 'loading'" class="skeleton"><i /><i /><i /></div>
    <p v-else-if="card.state === 'error'" class="bad"><Icon name="alert" :size="13" />{{ card.error }}</p>
    <p v-else-if="!card.songs.length" class="muted pad">这组歌已经不可用</p>
    <template v-else>
      <SongList :songs="shown" :origin="origin" />
      <button v-if="card.songs.length > SHOWN && !more" type="button" class="more" @click="more = true">
        <Icon name="down" :size="12" />展开其余 {{ card.songs.length - SHOWN }} 首
      </button>
      <button v-else-if="more" type="button" class="more" @click="fold"><Icon name="up" :size="12" />收起到前 {{ SHOWN }} 首</button>
    </template>
  </section>
</template>

<style scoped>
.card {
  padding: 14px 8px 8px;
  border-radius: var(--ag-r-card);
  background: var(--ag-card);
  animation: rise var(--enter) var(--ease-out);
}
.ch {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 16px;
  padding: 0 8px 10px;
}
.ttl {
  display: flex;
  flex: 1 1 220px;
  align-items: center;
  gap: 10px;
  min-width: 0;
}
.mark {
  display: grid;
  place-items: center;
  flex: none;
  width: 32px;
  height: 32px;
  border-radius: 10px;
  background: var(--ag-select);
  color: var(--ag-text);
}
.tt {
  min-width: 0;
}
h3 {
  display: flex;
  align-items: baseline;
  gap: 8px;
  min-width: 0;
  margin: 0;
  font-size: var(--fs-m);
  font-weight: 600;
  line-height: 1.35;
}
.tl {
  min-width: 0;
}
.cnt {
  flex: none;
  color: var(--text-3);
  font-size: var(--fs-xs);
  font-weight: 400;
}
.note {
  margin: 2px 0 0;
  color: var(--text-2);
  font-size: var(--fs-xs);
  line-height: 1.5;
  user-select: text;
}
.acts {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.sugg {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  padding: 0 8px 10px;
}
.sl {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  margin-right: 2px;
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.sugg .cap {
  max-width: 100%;
}
/* Used: the button says what happened and quietly stays (it opens the playlist it made). */
.sugg .cap.primary.used {
  background: var(--btn2-bg);
  color: var(--text);
}
.sugg .cap.primary.used:hover {
  background: var(--btn2-hover);
}
.sbl {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.more {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  width: 100%;
  height: 34px;
  margin-top: 4px;
  border: 0;
  border-radius: calc(var(--ag-r-card) - 4px);
  background: none;
  color: var(--text-2);
  font-size: var(--fs-xs);
  cursor: pointer;
  transition: background var(--fast) var(--ease), color var(--fast) var(--ease);
}
.more:hover {
  background: var(--hover);
  color: var(--text);
}
.bad {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 0;
  padding: 0 8px 6px;
  color: var(--danger);
  font-size: var(--fs-s);
}
.pad {
  padding: 0 8px 6px;
}
.skeleton {
  display: grid;
  gap: 8px;
  padding: 0 8px 6px;
}
.skeleton i {
  display: block;
  height: 40px;
  border-radius: var(--r-s);
  background: linear-gradient(90deg, var(--hover) 0%, var(--press) 50%, var(--hover) 100%) 0 0 / 200% 100%;
  animation: shimmer 1.4s linear infinite;
}
@keyframes shimmer {
  to {
    background-position: -200% 0;
  }
}
@keyframes rise {
  from {
    opacity: 0;
    transform: translateY(6px);
  }
}
@media (max-width: 640px) {
  .card {
    margin: 0 -6px;
    padding: 12px 4px 6px;
  }
  .acts {
    width: 100%;
  }
  .acts .cap {
    flex: 1;
    justify-content: center;
    min-height: 44px;
  }
  .sugg {
    padding-bottom: 8px;
  }
  .sugg .sl {
    width: 100%;
  }
  .sugg .cap {
    flex: 1 1 auto;
    justify-content: center;
    min-height: 44px;
  }
  .more {
    height: 44px;
  }
}
</style>
