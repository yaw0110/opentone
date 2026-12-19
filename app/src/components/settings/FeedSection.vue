<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import type { FeedPluginResult, FeedStatus } from "../../api";
import { useFeedsStore } from "../../stores/feeds";
import { toast } from "../../stores/toast";
import Icon from "../../ui/Icon.vue";
import { askConfirm } from "../../ui/confirmBar";
import { feedPluginStatus, feedStateLine } from "../../utils/pluginView";

/*
 * 设置 → 订阅: subscriptions to a plugin list address. Their plugins live in the sidecar's memory only
 * (fetched again on every start), so a subscription can only be refreshed or cancelled as a whole. The
 * address is a secret: it is typed into a password-style field, handed to inspect and dropped — never
 * shown, toasted, kept in storage or put in the URL; the list shows only its host.
 */
const feeds = useFeedsStore();
const err = ref("");
const adding = ref(false);
const url = ref("");
const urlInput = ref<HTMLInputElement | null>(null);
/** The subscription whose 重新确认 is being checked. */
const checking = ref("");

onMounted(() => {
  void feeds.load().catch(() => (err.value = "读不到订阅列表"));
});

/* The sidecar announces a change over the event stream; while something is still loading the list is also
   looked at now and then, so a missed event cannot leave 「正在获取…」 on the page. */
const anyLoading = computed(() => feeds.list.some((f) => f.state === "loading"));
let poll: ReturnType<typeof setInterval> | undefined;
watch(
  anyLoading,
  (on) => {
    clearInterval(poll);
    poll = on ? setInterval(() => void feeds.load().catch(() => {}), 2500) : undefined;
  },
  { immediate: true },
);
onBeforeUnmount(() => clearInterval(poll));

function openAdd() {
  err.value = "";
  adding.value = true;
  void nextTick(() => urlInput.value?.focus());
}
function closeAdd() {
  adding.value = false;
  url.value = "";
}

async function submit() {
  const u = url.value.trim();
  if (!u || feeds.busy) return;
  err.value = "";
  const r = await feeds.subscribe({ url: u });
  if (r.kind === "error") {
    err.value = r.message; // the address stays in the field so it can be corrected
    return;
  }
  closeAdd(); // subscribed or cancelled: the address is not kept
  if (r.kind === "ok") toast(`已订阅，载入 ${r.loaded} 个音源`);
}

async function reconfirm(f: FeedStatus) {
  err.value = "";
  checking.value = f.id;
  const r = await feeds.subscribe({ id: f.id });
  checking.value = "";
  if (r.kind === "error") err.value = r.message;
  else if (r.kind === "ok") toast(`已确认，载入 ${r.loaded} 个音源`);
}

async function refresh(f: FeedStatus) {
  err.value = await feeds.refresh(f.id);
}

async function remove(f: FeedStatus) {
  err.value = "";
  const ok = await askConfirm(`取消订阅 ${f.host}？会移除它提供的所有音源。`, { confirm: "取消订阅", cancel: "保留" }, 60_000);
  if (!ok) return;
  err.value = await feeds.remove(f.id);
  if (!err.value) toast(`已取消订阅 ${f.host}`);
}

function pluginName(p: FeedPluginResult) {
  return p.name || p.id || "未命名";
}
function statusClass(p: FeedPluginResult) {
  return p.status === "loaded" ? "ok" : p.status === "needs_approval" ? "warn" : "danger";
}
</script>

<template>
  <section class="card block feeds" data-testid="feed-section" aria-labelledby="feeds-h">
    <div class="head">
      <h2 id="feeds-h">订阅</h2>
      <button v-if="!adding" type="button" class="btn sm" data-testid="feed-add" @click="openAdd">
        <Icon name="plus" :size="14" />
        添加订阅
      </button>
    </div>
    <p class="muted blurb">
      订阅一个音源清单的 https 地址，它提供的音源（一个插件可以带多个音源）只放在内存里：不保存到这台设备，每次启动重新获取，退出后清除，所以不能单独停用或卸载，只能取消订阅。订阅方可以随时更换插件代码，所以只订阅你信任的人给的地址。
    </p>

    <form v-if="adding" class="adding" data-testid="feed-form" @submit.prevent="submit">
      <input
        ref="urlInput"
        v-model="url"
        type="password"
        class="input"
        data-testid="feed-url"
        name="feed-address"
        autocomplete="off"
        autocapitalize="off"
        spellcheck="false"
        placeholder="订阅地址（https://…）"
        aria-label="订阅地址"
        @keydown.esc.stop="closeAdd"
      />
      <div class="actions">
        <button type="button" class="btn sm" data-testid="feed-url-cancel" @click="closeAdd">取消</button>
        <button type="submit" class="btn sm primary" data-testid="feed-url-submit" :disabled="feeds.busy || !url.trim()">
          {{ feeds.busy ? "检查中…" : "确定" }}
        </button>
      </div>
    </form>
    <p v-if="err" class="tag danger err" role="alert" data-testid="feed-error">{{ err }}</p>

    <ul v-if="feeds.list.length" class="feed-list" aria-label="已订阅">
      <li v-for="f in feeds.list" :key="f.id" data-testid="feed-block" :data-feed-id="f.id" :data-state="f.state">
        <div class="row">
          <div class="main">
            <div class="title">
              <strong class="ellipsis" data-testid="feed-host">{{ f.host }}</strong>
              <span v-if="f.state === 'loading'" class="tag">获取中</span>
              <span v-else-if="f.state === 'error'" class="tag danger">获取失败</span>
              <span v-else class="tag ok">正常</span>
            </div>
            <p class="sub" :class="f.state === 'error' ? 'bad' : 'muted'" data-testid="feed-state">{{ feedStateLine(f) }}</p>
          </div>
          <div class="btns">
            <button type="button" class="btn sm" data-testid="feed-refresh" :disabled="f.state === 'loading'" @click="refresh(f)">
              <Icon name="retry" :size="14" />刷新
            </button>
            <button type="button" class="btn sm danger" data-testid="feed-remove" @click="remove(f)">
              <Icon name="trash" :size="14" />取消订阅
            </button>
          </div>
        </div>
        <div v-if="f.attention" class="attention" role="status" data-testid="feed-attention">
          <Icon name="alert" :size="14" />
          <span>有音源需要你确认</span>
          <button type="button" class="btn sm" data-testid="feed-reconfirm" :disabled="feeds.busy" @click="reconfirm(f)">
            {{ checking === f.id ? "检查中…" : "重新确认" }}
          </button>
        </div>
        <ul v-if="f.plugins.length" class="results" aria-label="这个订阅的音源">
          <li v-for="(p, i) in f.plugins" :key="p.id ?? i" data-testid="feed-plugin" :data-status="p.status">
            <span class="name ellipsis">{{ pluginName(p) }}</span>
            <span v-if="p.version" class="tag num">{{ p.version }}</span>
            <span class="tag" :class="statusClass(p)">{{ feedPluginStatus(p) }}</span>
            <span v-if="p.message" class="faint msg">{{ p.message }}</span>
          </li>
        </ul>
      </li>
    </ul>
    <p v-else-if="feeds.loaded && !adding" class="faint">还没有订阅。</p>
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
  display: grid;
  gap: 10px;
  margin-bottom: 14px;
  padding: 12px 14px;
  border-radius: var(--r-m);
  background: var(--hover);
}
.actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
.err {
  display: inline-block;
  margin-bottom: 12px;
  white-space: normal;
  height: auto;
  line-height: 1.5;
  padding: 4px 8px;
}
.feed-list {
  display: grid;
  margin: 0;
  padding: 0;
  list-style: none;
}
.feed-list > li {
  padding: 12px 0;
  border-top: 1px solid var(--line);
}
.feed-list > li:first-child {
  border-top: 0;
}
.row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 12px;
}
.main {
  min-width: 0;
}
.title {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.sub {
  margin: 2px 0 0;
  font-size: var(--fs-s);
  overflow-wrap: anywhere;
}
.sub.bad {
  color: var(--danger);
}
.btns {
  display: flex;
  gap: 6px;
}
.attention {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-top: 10px;
  padding: 8px 12px;
  border-radius: var(--r-m);
  background: color-mix(in srgb, var(--warn) 14%, transparent);
  color: var(--warn);
  font-size: var(--fs-s);
}
.attention :deep(svg) {
  flex: none;
}
.attention .btn {
  margin-left: auto;
}
.results {
  display: grid;
  gap: 4px;
  margin: 10px 0 0;
  padding: 0;
  list-style: none;
  font-size: var(--fs-s);
}
.results > li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
  min-width: 0;
}
.results .name {
  min-width: 0;
  max-width: 100%;
}
.results .msg {
  flex-basis: 100%;
  overflow-wrap: anywhere;
}
@media (max-width: 640px) {
  .row {
    grid-template-columns: minmax(0, 1fr);
  }
  .btns {
    flex-wrap: wrap;
  }
}
</style>
