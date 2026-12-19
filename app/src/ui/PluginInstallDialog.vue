<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { useDialogFocus } from "../composables/useDialogFocus";
import { capLabels, changeLines, hostRows, installTitle, installVerb, originLabel, previewSourceLines, requester, settingsLine, shortSha } from "../utils/pluginView";
import Icon from "./Icon.vue";
import { pluginInstallRequest } from "./pluginInstall";

/* The one install confirmation: by hand (settings) and for the assistant / external agents (PLUGIN-SPEC §7.4). */
const req = pluginInstallRequest;
const box = ref<HTMLElement | null>(null);
const pv = computed(() => req.value?.preview);
const hosts = computed(() => (pv.value ? hostRows(pv.value.hosts, pv.value.newHosts, pv.value.kind) : []));
const caps = computed(() => capLabels(pv.value?.caps));
/** Each source with its own sites and settings; a plugin may bring several. */
const srcs = computed(() => (pv.value ? previewSourceLines(pv.value) : []));
/** What an upgrade adds or drops and what an install takes over. */
const changes = computed(() => (pv.value ? changeLines(pv.value) : []));
const asker = computed(() => requester(req.value?.source));

const left = ref(0);
let tick: ReturnType<typeof setInterval> | undefined;
watch(
  () => req.value?.deadline,
  (d) => {
    clearInterval(tick);
    if (!d) return;
    const upd = () => (left.value = Math.max(0, Math.ceil((d - Date.now()) / 1000)));
    upd();
    tick = setInterval(upd, 1000);
  },
  { immediate: true },
);
onBeforeUnmount(() => clearInterval(tick));

function choose(ok: boolean) {
  req.value?.choose(ok);
}
useDialogFocus(() => !!req.value, box, () => choose(false));
</script>

<template>
  <Teleport to="body">
    <Transition name="dlg">
      <div v-if="req && pv" class="scrim" @click.self="choose(false)">
        <div ref="box" class="dialog plugin-install" role="dialog" aria-modal="true" :aria-label="installTitle(pv)" tabindex="-1">
          <header class="dlg-head">
            <h2>{{ installTitle(pv) }}</h2>
            <button type="button" class="icon-btn" aria-label="关闭" @click="choose(false)"><Icon name="x" /></button>
          </header>
          <p v-if="asker" class="asker"><Icon name="sparkle" :size="14" /> {{ asker }}</p>
          <dl class="kv">
            <div><dt>版本</dt><dd class="num">{{ pv.version }}</dd></div>
            <div v-if="pv.author"><dt>作者</dt><dd>{{ pv.author }}</dd></div>
            <div v-if="pv.homepage"><dt>主页</dt><dd class="mono">{{ pv.homepage }}</dd></div>
            <div v-if="pv.description"><dt>说明</dt><dd>{{ pv.description }}</dd></div>
            <div><dt>来源</dt><dd class="src">{{ originLabel(pv.origin, pv.sourceUrl) }}</dd></div>
            <!-- 一个插件带的音源：每个音源自己的网站、能力与设置 -->
            <template v-if="srcs.length">
              <div v-for="(s, i) in srcs" :key="s.id" :data-testid="`install-source-${s.id}`">
                <dt>{{ srcs.length > 1 ? `音源 ${i + 1}` : "音源" }}</dt>
                <dd>
                  <div class="src-title"><strong>{{ s.name }}</strong><span class="mono faint">{{ s.id }}</span></div>
                  <div class="src-caps">{{ s.caps.join("、") || "—" }}</div>
                  <ul v-if="s.hosts.length" class="hosts" aria-label="将访问的网站">
                    <li v-for="h in s.hosts" :key="h.host" :class="{ fresh: h.isNew }">
                      <span class="mono">{{ h.host }}</span>
                      <span v-if="h.isNew" class="tag warn">新增</span>
                    </li>
                  </ul>
                  <span v-else class="muted">不联网</span>
                  <div v-if="s.settings.length" class="src-settings">
                    需要填写：{{ settingsLine(s.settings) }}<span class="faint">（装好后在「设置 → 音源」里填）</span>
                  </div>
                </dd>
              </div>
            </template>
            <template v-else>
              <div>
                <dt>将访问的网站</dt>
                <dd>
                  <ul v-if="hosts.length" class="hosts" aria-label="将访问的网站">
                    <li v-for="h in hosts" :key="h.host" :class="{ fresh: h.isNew }">
                      <span class="mono">{{ h.host }}</span>
                      <span v-if="h.isNew" class="tag warn">新增</span>
                    </li>
                  </ul>
                  <span v-else class="muted">不联网</span>
                </dd>
              </div>
              <div><dt>提供的功能</dt><dd>{{ caps.join("、") || "—" }}</dd></div>
              <div v-if="pv.settings.length"><dt>需要填写</dt><dd>{{ settingsLine(pv.settings) }}<span class="faint">（装好后在「设置 → 音源」里填）</span></dd></div>
            </template>
            <div><dt>校验码</dt><dd class="mono">{{ shortSha(pv.sha256) }}</dd></div>
          </dl>
          <ul v-if="changes.length" class="changes" data-testid="install-changes">
            <li v-for="c in changes" :key="c"><Icon name="alert" :size="12" />{{ c }}</li>
          </ul>
          <p class="warn-note">
            <Icon name="alert" :size="14" />
            <span>这是第三方代码，OpenTone 不提供也不审核；它能访问上面列出的网站，能占用本机资源。只安装你信任的音源。</span>
          </p>
          <div class="dialog-actions">
            <span v-if="req.deadline" class="faint left">{{ left }} 秒内不操作视为拒绝</span>
            <button type="button" class="btn" @click="choose(false)">取消</button>
            <button type="button" class="btn primary" @click="choose(true)">{{ installVerb(pv.kind) }}</button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.plugin-install {
  width: min(520px, calc(100vw - 32px));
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
.asker {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 0 0 12px;
  color: var(--accent);
  font-size: var(--fs-s);
}
.kv > div {
  grid-template-columns: 96px minmax(0, 1fr);
}
.src {
  overflow-wrap: anywhere;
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
.changes {
  display: grid;
  gap: 4px;
  margin: 12px 0 0;
  padding: 0;
  list-style: none;
  color: var(--text-2);
  font-size: var(--fs-s);
  line-height: 1.5;
}
.changes li {
  display: flex;
  gap: 6px;
  align-items: flex-start;
  overflow-wrap: anywhere;
}
.changes :deep(svg) {
  flex: none;
  margin-top: 3px;
}
.warn-note {
  display: flex;
  gap: 8px;
  align-items: flex-start;
  margin: 16px 0 0;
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
.left {
  margin-right: auto;
  align-self: center;
  font-size: var(--fs-xs);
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
  .plugin-install {
    width: 100%;
  }
  .kv > div {
    grid-template-columns: minmax(0, 1fr);
    gap: 2px;
  }
  .dialog-actions {
    flex-wrap: wrap;
  }
  .left {
    flex-basis: 100%;
  }
}
</style>
