<script setup lang="ts">
import { computed, ref } from "vue";
import { useDialogFocus } from "../composables/useDialogFocus";
import { capLabels, feedHostRows, feedTitle, settingsLine, shortSha } from "../utils/pluginView";
import Icon from "./Icon.vue";
import { feedSubscribeRequest } from "./feedSubscribe";

/*
 * The one subscribe confirmation (订阅音源): the whole subscription is confirmed or declined together, with
 * no per-plugin boxes. 「新增」 marks a site only when this is a re-confirmation: on the first subscription everything is new. Only the host of the address is shown; the address itself is a secret.
 */
const req = feedSubscribeRequest;
const box = ref<HTMLElement | null>(null);
const pv = computed(() => req.value?.inspect);
const title = computed(() => (pv.value ? feedTitle(pv.value.host, pv.value.existing) : ""));
const rows = computed(() =>
  (pv.value?.plugins ?? []).map((p) => ({
    p,
    hosts: feedHostRows(p.hosts, pv.value?.existing ? (p.newHosts ?? []) : []),
    caps: capLabels(p.caps),
    srcs: (p.sources ?? []).map((s) => ({
      id: s.id,
      name: s.name,
      caps: capLabels(s.caps),
      hosts: feedHostRows(s.hosts, pv.value?.existing ? (s.newHosts ?? []) : []),
      settings: s.settings,
    })),
  })),
);

function choose(ok: boolean) {
  req.value?.choose(ok);
}
useDialogFocus(() => !!req.value, box, () => choose(false));
</script>

<template>
  <Teleport to="body">
    <Transition name="dlg">
      <div v-if="req && pv" class="scrim" data-testid="feed-dialog-scrim" @click.self="choose(false)">
        <div ref="box" class="dialog feed-dialog" data-testid="feed-dialog" role="dialog" aria-modal="true" :aria-label="title" tabindex="-1">
          <header class="dlg-head">
            <h2>{{ title }}</h2>
            <button type="button" class="icon-btn" aria-label="关闭" @click="choose(false)"><Icon name="x" /></button>
          </header>
          <p class="note">
            订阅的音源只放在内存里，不保存到这台设备；每次启动都会重新获取，退出后清除。订阅方可以随时更换插件代码；只有当它要访问新的网站时才会再问你。
          </p>

          <p class="count">将载入 {{ pv.plugins.length }} 个音源</p>
          <ul v-if="rows.length" class="plugins" aria-label="将载入的音源">
            <li v-for="r in rows" :key="r.p.id" data-testid="feed-dialog-plugin">
              <div class="title">
                <strong>{{ r.p.name }}</strong>
                <span class="tag num">{{ r.p.version }}</span>
              </div>
              <p v-if="r.p.description" class="muted desc">{{ r.p.description }}</p>
              <dl class="kv">
                <!-- 一个订阅项可以带多个音源：每个音源列出自己的网站、能力与设置 -->
                <template v-if="r.srcs.length">
                  <div v-for="sx in r.srcs" :key="sx.id" :data-testid="`feed-source-${sx.id}`">
                    <dt>音源</dt>
                    <dd>
                      <div class="src-title"><strong>{{ sx.name }}</strong><span class="mono faint">{{ sx.id }}</span></div>
                      <div class="src-caps">{{ sx.caps.join("、") || "—" }}</div>
                      <ul v-if="sx.hosts.length" class="hosts" aria-label="将访问的网站">
                        <li v-for="h in sx.hosts" :key="h.host" :class="{ fresh: h.isNew }">
                          <span class="mono">{{ h.host }}</span>
                          <span v-if="h.isNew" class="tag warn">新增</span>
                        </li>
                      </ul>
                      <span v-else class="muted">不联网</span>
                      <div v-if="sx.settings.length" class="src-settings">需要填写：{{ settingsLine(sx.settings) }}</div>
                    </dd>
                  </div>
                </template>
                <template v-else>
                  <div>
                    <dt>将访问的网站</dt>
                    <dd>
                      <ul v-if="r.hosts.length" class="hosts" aria-label="将访问的网站">
                        <li v-for="h in r.hosts" :key="h.host" :class="{ fresh: h.isNew }">
                          <span class="mono">{{ h.host }}</span>
                          <span v-if="h.isNew" class="tag warn">新增</span>
                        </li>
                      </ul>
                      <span v-else class="muted">不联网</span>
                    </dd>
                  </div>
                  <div v-if="r.p.settings.length"><dt>需要填写</dt><dd>{{ settingsLine(r.p.settings) }}</dd></div>
                  <div><dt>提供的功能</dt><dd>{{ r.caps.join("、") || "—" }}</dd></div>
                </template>
                <div><dt>校验码</dt><dd class="mono">{{ shortSha(r.p.sha256) }}</dd></div>
              </dl>
            </li>
          </ul>

          <template v-if="pv.skipped.length">
            <p class="count">不会载入 {{ pv.skipped.length }} 项</p>
            <ul class="skipped" aria-label="不会载入的项">
              <li v-for="(s, i) in pv.skipped" :key="i" data-testid="feed-dialog-skipped">
                <span class="tag danger">{{ s.status === "conflict" ? "同名冲突" : "读不了" }}</span>
                <span class="name">{{ s.name || s.id || "未命名" }}</span>
                <span v-if="s.message" class="faint msg">{{ s.message }}</span>
              </li>
            </ul>
          </template>

          <p class="warn-note">
            <Icon name="alert" :size="14" />
            <span>这是第三方代码，OpenTone 不提供也不审核；它能访问上面列出的网站，能占用本机资源。只订阅你信任的来源。</span>
          </p>
          <div class="dialog-actions">
            <button type="button" class="btn" data-testid="feed-dialog-cancel" @click="choose(false)">取消</button>
            <button type="button" class="btn primary" data-testid="feed-dialog-confirm" @click="choose(true)">
              {{ pv.existing ? "确认" : "订阅" }}
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.feed-dialog {
  width: min(560px, calc(100vw - 32px));
}
.dlg-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}
.dlg-head h2 {
  margin: 0;
  font-weight: 500;
  overflow-wrap: anywhere;
}
.note {
  margin: 0 0 14px;
  color: var(--text-2);
  font-size: var(--fs-s);
  line-height: 1.6;
}
.count {
  margin: 0 0 8px;
  color: var(--text-3);
  font-size: var(--fs-s);
}
.plugins,
.skipped {
  display: grid;
  gap: 0;
  margin: 0 0 14px;
  padding: 0;
  list-style: none;
}
.plugins > li {
  padding: 10px 0;
  border-top: 1px solid var(--line);
}
.plugins > li:first-child {
  border-top: 0;
}
.title {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.desc {
  margin: 4px 0 6px;
  font-size: var(--fs-s);
}
.kv {
  margin-top: 6px;
}
.kv > div {
  grid-template-columns: 96px minmax(0, 1fr);
}
.hosts {
  display: grid;
  gap: 4px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.hosts li {
  display: flex;
  align-items: center;
  gap: 8px;
}
.hosts li.fresh .mono {
  color: var(--text);
  font-weight: 500;
}
.src-title {
  display: flex;
  align-items: baseline;
  gap: 6px;
  flex-wrap: wrap;
}
.src-caps {
  color: var(--text-2);
  font-size: var(--fs-s);
}
.src-settings {
  margin-top: 4px;
  font-size: var(--fs-s);
  overflow-wrap: anywhere;
}
.skipped > li {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 8px;
  padding: 4px 0;
  font-size: var(--fs-s);
}
.skipped .msg {
  flex-basis: 100%;
  overflow-wrap: anywhere;
}
.warn-note {
  display: flex;
  gap: 8px;
  align-items: flex-start;
  margin: 4px 0 0;
  padding: 10px 12px;
  border-radius: var(--r-m);
  background: var(--hover);
  color: var(--text-2);
  font-size: var(--fs-s);
  line-height: 1.55;
}
.warn-note :deep(svg) {
  flex: none;
  margin-top: 3px;
}
.dlg-enter-active,
.dlg-leave-active {
  transition: opacity var(--slow) var(--ease);
}
.dlg-enter-from,
.dlg-leave-to {
  opacity: 0;
}
@media (max-width: 640px) {
  /* base.css turns .dialog into a full-width bottom sheet on phones; keep that width. */
  .feed-dialog {
    width: 100%;
  }
  .kv > div {
    grid-template-columns: minmax(0, 1fr);
    gap: 2px;
  }
}
</style>
