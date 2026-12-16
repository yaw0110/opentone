<script setup lang="ts">
import { computed, ref } from "vue";
import { useDialogFocus } from "../composables/useDialogFocus";
import { mcpSetupConfirmText, mcpSetupDownloadText } from "../utils/mcpSetup";
import Icon from "./Icon.vue";
import { mcpSetupRequest } from "./mcpSetup";

/* The one one-click setup confirmation (Claude Desktop / Cursor / WorkBuddy). */
const req = mcpSetupRequest;
const box = ref<HTMLElement | null>(null);
const masterOn = computed(() => req.value?.masterOn === true);
/** Read from the live config when the dialog opens, never assumed. */
const allowDownload = computed(() => req.value?.allowDownload === true);

function choose(ok: boolean) {
  req.value?.choose(ok);
}
useDialogFocus(() => !!req.value, box, () => choose(false));
</script>

<template>
  <Teleport to="body">
    <Transition name="dlg">
      <div v-if="req" class="scrim" @click.self="choose(false)">
        <div ref="box" class="dialog mcp-setup" role="dialog" aria-modal="true" :aria-label="`接入 ${req.name}`" tabindex="-1">
          <header class="dlg-head">
            <h2>接入 {{ req.name }}</h2>
            <button type="button" class="icon-btn" aria-label="关闭" @click="choose(false)"><Icon name="x" /></button>
          </header>
          <p class="blurb">{{ mcpSetupConfirmText(req.name, masterOn, allowDownload) }}</p>
          <dl class="kv">
            <div><dt>写入文件</dt><dd class="mono wrap">{{ req.path }}</dd></div>
            <div>
              <dt>外部 agent 总开关</dt>
              <dd>{{ masterOn ? "已开启，保持不动" : "现在是关的，确认后打开" }}</dd>
            </div>
            <div><dt>下载权限</dt><dd>{{ mcpSetupDownloadText(allowDownload) }}</dd></div>
          </dl>
          <p class="blurb note">
            <Icon name="alert" :size="14" />
            <span>只增改这个客户端配置里的 <code class="mono">mcpServers.opentone</code>；保留其它条目与设置，改之前备份原文件（每个文件只留最近 3 份备份）。</span>
          </p>
          <div class="dialog-actions">
            <button type="button" class="btn" @click="choose(false)">取消</button>
            <button type="button" class="btn primary" @click="choose(true)">接入{{ masterOn ? "" : "并开启" }}</button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.mcp-setup {
  width: min(480px, calc(100vw - 32px));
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
.kv > div {
  grid-template-columns: 112px minmax(0, 1fr);
}
.wrap {
  overflow-wrap: anywhere;
}
.note {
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
.note :deep(svg) {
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
  .mcp-setup {
    width: 100%;
  }
  .kv > div {
    grid-template-columns: minmax(0, 1fr);
    gap: 2px;
  }
  .dialog-actions {
    flex-wrap: wrap;
  }
}
</style>
