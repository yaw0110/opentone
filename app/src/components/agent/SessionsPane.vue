<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from "vue";
import { useChatStore } from "../../stores/chat";
import Icon from "../../ui/Icon.vue";
import { neighbourAfterRemoval } from "../../utils/dialogFocus";
import { groupSessions } from "../../utils/sessionGroups";

const emit = defineEmits<{ pick: [id: string]; new: [] }>();
const chat = useChatStore();
const query = ref("");
const editing = ref("");
const nameDraft = ref("");
const confirming = ref("");
const search = ref<HTMLInputElement | null>(null);
const list = ref<HTMLElement | null>(null);
const groups = computed(() => groupSessions(chat.sessions, Date.now(), query.value));
const shownIds = computed(() => groups.value.flatMap((g) => g.items.map((s) => s.id)));

/** Keep keyboard focus on the list after a rename or delete instead of dropping it to <body> (F13). */
async function focusRow(id: string) {
  await nextTick();
  const row = id ? list.value?.querySelector<HTMLElement>(`[data-sid="${CSS.escape(id)}"]`) : null;
  (row ?? search.value)?.focus({ preventScroll: true });
}
function onRowKey(e: KeyboardEvent, id: string) {
  if (e.target !== e.currentTarget || (e.key !== "Enter" && e.key !== " ")) return;
  e.preventDefault();
  if (editing.value !== id && confirming.value !== id) emit("pick", id);
}
function keep(id: string) {
  confirming.value = "";
  void focusRow(id);
}
function cancelRename(id: string) {
  editing.value = "";
  void focusRow(id);
}

function when(ms: number) {
  const d = new Date(ms);
  if (d.toDateString() === new Date().toDateString()) return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
  return `${d.getMonth() + 1}月${d.getDate()}日`;
}
async function startRename(id: string, title: string) {
  confirming.value = "";
  editing.value = id;
  nameDraft.value = title || "新对话";
  await nextTick();
  document.querySelector<HTMLInputElement>(".rename input")?.select();
}
async function saveName(id: string, refocus = false) {
  if (editing.value !== id) return;
  const next = nameDraft.value.trim();
  editing.value = "";
  if (refocus) void focusRow(id);
  if (next) await chat.rename(id, next);
}
async function remove(id: string) {
  const after = neighbourAfterRemoval(shownIds.value, id);
  confirming.value = "";
  await chat.remove(id);
  void focusRow(after);
}
onMounted(() => {
  void chat.refreshSessions().catch(() => {});
  search.value?.focus();
});
</script>

<template>
  <div class="sessions">
    <div class="inner">
      <div class="head">
        <label class="search">
          <Icon name="search" :size="15" />
          <input ref="search" v-model="query" placeholder="搜索会话标题" aria-label="搜索会话" />
        </label>
        <button type="button" class="cap primary" @click="emit('new')"><Icon name="compose" :size="15" />新对话</button>
      </div>
      <div v-if="!chat.sessionsLoaded" class="state"><div class="spinner" /></div>
      <div v-else-if="!chat.sessions.length" class="state">
        <strong>还没有会话</strong>
        <span>发出第一条消息后，会话会出现在这里</span>
      </div>
      <div v-else-if="!groups.length" class="state">
        <strong>没有找到「{{ query }}」</strong>
      </div>
      <div v-else ref="list">
      <section v-for="g in groups" :key="g.label">
        <h4>{{ g.label }}</h4>
        <TransitionGroup name="list" tag="ul">
          <li
            v-for="s in g.items"
            :key="s.id"
            class="item"
            :class="{ on: s.id === chat.currentId, confirm: confirming === s.id }"
            :data-sid="s.id"
            role="button"
            tabindex="0"
            :aria-current="s.id === chat.currentId ? 'true' : undefined"
            :aria-label="s.title || '新对话'"
            @click="editing !== s.id && confirming !== s.id && emit('pick', s.id)"
            @keydown="onRowKey($event, s.id)"
          >
            <form v-if="editing === s.id" class="rename" @submit.prevent="saveName(s.id, true)" @click.stop>
              <input v-model="nameDraft" class="input" aria-label="会话标题" @keydown.esc.stop="cancelRename(s.id)" @blur="saveName(s.id)" />
            </form>
            <template v-else-if="confirming === s.id">
              <Icon name="trash" :size="15" class="ico warn" />
              <span class="ask ellipsis">删除「{{ s.title || "新对话" }}」？删除后不能恢复</span>
              <button type="button" class="cap sm danger" @click.stop="remove(s.id)">删除</button>
              <button type="button" class="cap sm" @click.stop="keep(s.id)">保留</button>
            </template>
            <template v-else>
              <Icon name="chat" :size="15" class="ico" />
              <span class="title ellipsis">{{ s.title || "新对话" }}</span>
              <span v-if="s.running" class="live" title="进行中"><i /></span>
              <span class="time num">{{ when(s.updatedAt) }}</span>
              <span class="ops">
                <button type="button" class="icon-btn" aria-label="改名" title="改名" @click.stop="startRename(s.id, s.title)"><Icon name="edit" :size="14" /></button>
                <button type="button" class="icon-btn" aria-label="导出" title="导出为文件" @click.stop="chat.exportSession(s.id)"><Icon name="export" :size="14" /></button>
                <button type="button" class="icon-btn danger" aria-label="删除" title="删除" @click.stop="confirming = s.id"><Icon name="trash" :size="14" /></button>
              </span>
            </template>
          </li>
        </TransitionGroup>
      </section>
      </div>
    </div>
  </div>
</template>

<style scoped>
.sessions {
  height: 100%;
  overflow: auto;
}
.inner {
  max-width: var(--chat-w);
  margin: 0 auto;
  padding: 20px 24px 40px;
}
.head {
  display: flex;
  gap: 8px;
  margin-bottom: 8px;
}
.search {
  flex: 1;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 36px;
  padding: 0 12px;
  border: var(--border-w) solid transparent;
  border-radius: var(--r-full);
  background: var(--ag-card);
  color: var(--text-3);
  transition: border-color var(--fast) var(--ease);
}
.search:focus-within {
  border-color: color-mix(in srgb, var(--ag-text) 22%, transparent);
}
.search input {
  flex: 1;
  min-width: 0;
  border: 0;
  outline: none;
  background: none;
  color: var(--text);
}
.head .cap {
  height: 36px;
}
h4 {
  margin: 18px 12px 6px;
  color: var(--text-3);
  font-size: var(--fs-xs);
  font-weight: 600;
}
ul {
  list-style: none;
  margin: 0;
  padding: 0;
}
.item {
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 44px;
  padding: 0 6px 0 12px;
  border-radius: var(--r-m);
  cursor: pointer;
  transition: background var(--fast) var(--ease);
}
.item:hover {
  background: var(--hover);
}
.item.on {
  background: var(--accent-soft);
}
.item.on .title,
.item.on .ico {
  color: var(--ag-text);
}
.item.confirm {
  background: var(--danger-soft);
  cursor: default;
}
.ico {
  flex: none;
  color: var(--text-3);
}
.ico.warn {
  color: var(--danger);
}
.title,
.ask {
  flex: 1;
  min-width: 0;
}
.time {
  flex: none;
  color: var(--text-3);
  font-size: var(--fs-xs);
}
.ops {
  display: flex;
  opacity: 0;
  transition: opacity var(--fast) var(--ease);
}
.item:hover .ops,
.item:focus-within .ops {
  opacity: 1;
}
.ops .icon-btn {
  width: 28px;
  height: 28px;
}
.live i {
  display: block;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--accent);
  animation: pulse 1.4s var(--ease) infinite;
}
@keyframes pulse {
  50% {
    opacity: 0.3;
  }
}
.rename {
  flex: 1;
}
.rename .input {
  width: 100%;
  height: 30px;
}
.list-enter-active,
.list-leave-active {
  transition: opacity var(--slow) var(--ease), transform var(--slow) var(--ease);
}
.list-enter-from,
.list-leave-to {
  opacity: 0;
  transform: translateX(-6px);
}
@media (max-width: 640px) {
  .inner {
    padding: 12px 12px 32px;
  }
  .ops {
    opacity: 1;
  }
  .ops .icon-btn {
    width: 40px;
    height: 40px;
  }
  .item {
    min-height: 52px;
  }
  .search,
  .head .cap {
    height: 44px;
  }
}
</style>
