<script setup lang="ts">
import { ref, watch } from "vue";
import {
  getPluginSettings,
  getPluginSourceSettings,
  pluginFailure,
  putPluginSettings,
  putPluginSourceSettings,
  type PluginInfo,
  type PluginSettingView,
  type PluginSourceInfo,
} from "../../api";
import { useDialogFocus } from "../../composables/useDialogFocus";
import Icon from "../../ui/Icon.vue";

/*
 * A plugin's settings (PLUGIN-SPEC §4.4, §5.1): password values never come back from the sidecar. A
 * plugin with several sources keeps each source's settings apart, so `source` picks which one.
 */
const props = defineProps<{ plugin: PluginInfo | null; source?: PluginSourceInfo | null }>();
const emit = defineEmits<{ close: []; saved: [] }>();

const box = ref<HTMLElement | null>(null);
const rows = ref<PluginSettingView[]>([]);
/** Edited values; a password left out stays as it is (sent as null). */
const values = ref<Record<string, string>>({});
const replacing = ref<Record<string, boolean>>({});
const cleared = ref<Record<string, boolean>>({});
const msg = ref("");
const loading = ref(false);
const saving = ref(false);

watch(
  () => `${props.plugin?.id ?? ""}|${props.source?.id ?? ""}`,
  async (key) => {
    const id = props.plugin?.id;
    const sid = props.source?.id;
    rows.value = [];
    values.value = {};
    replacing.value = {};
    cleared.value = {};
    msg.value = "";
    if (!id || !key) return;
    loading.value = true;
    try {
      rows.value = (sid ? await getPluginSourceSettings(id, sid) : await getPluginSettings(id)).settings;
      for (const r of rows.value) {
        if (r.type !== "password") values.value[r.key] = r.value ?? r.default ?? (r.type === "switch" ? "false" : "");
      }
    } catch (err) {
      msg.value = pluginFailure(err);
    } finally {
      loading.value = false;
    }
  },
  { immediate: true },
);

function close() {
  emit("close");
}
useDialogFocus(() => !!props.plugin, box, close);

async function save() {
  const id = props.plugin?.id;
  if (!id) return;
  const sid = props.source?.id;
  const out: Record<string, string | null> = {};
  for (const r of rows.value) {
    if (r.type === "password") {
      if (cleared.value[r.key]) out[r.key] = "";
      else if (replacing.value[r.key] && values.value[r.key]) out[r.key] = values.value[r.key]!;
      else out[r.key] = null;
    } else out[r.key] = values.value[r.key] ?? "";
  }
  saving.value = true;
  msg.value = "";
  try {
    await (sid ? putPluginSourceSettings(id, sid, out) : putPluginSettings(id, out));
    emit("saved");
    close();
  } catch (err) {
    msg.value = pluginFailure(err);
  } finally {
    saving.value = false;
  }
}
</script>

<template>
  <Teleport to="body">
    <div v-if="plugin" class="scrim" @click.self="close">
      <div
        ref="box"
        class="dialog"
        role="dialog"
        aria-modal="true"
        :aria-label="source ? `${plugin.name} · ${source.name} 的设置` : `${plugin.name} 的设置`"
        tabindex="-1"
      >
        <header class="dlg-head">
          <h2>{{ source ? `${plugin.name} · ${source.name} 的设置` : `${plugin.name} 的设置` }}</h2>
          <button type="button" class="icon-btn" aria-label="关闭" @click="close"><Icon name="x" /></button>
        </header>
        <p class="muted blurb">这些值只保存在本机，只交给这个插件用；不会进日志，助手也看不到。</p>
        <div v-if="loading" class="state compact"><div class="spinner" /></div>
        <form v-else @submit.prevent="save">
          <template v-for="r in rows" :key="r.key">
            <label v-if="r.type === 'switch'" class="check field-check">
              <input v-model="values[r.key]" type="checkbox" class="switch" true-value="true" false-value="false" />
              {{ r.label }}
            </label>
            <div v-else-if="r.type === 'password'" class="field">
              <span>{{ r.label }}</span>
              <div v-if="r.set && !replacing[r.key] && !cleared[r.key]" class="secret-row">
                <span class="tag ok">已填写</span>
                <button type="button" class="btn sm" @click="replacing[r.key] = true">更换</button>
                <button type="button" class="btn sm ghost" @click="cleared[r.key] = true">清空</button>
              </div>
              <div v-else-if="cleared[r.key]" class="secret-row">
                <span class="faint">保存后清空</span>
                <button type="button" class="btn sm ghost" @click="cleared[r.key] = false">撤销</button>
              </div>
              <input
                v-else
                v-model="values[r.key]"
                class="input"
                type="password"
                autocomplete="off"
                :aria-label="r.label"
                :placeholder="r.placeholder || '粘贴后保存'"
                @input="replacing[r.key] = true"
              />
              <small v-if="r.help" class="faint">{{ r.help }}</small>
            </div>
            <label v-else-if="r.type === 'select'" class="field">
              <span>{{ r.label }}</span>
              <select v-model="values[r.key]" class="select" :aria-label="r.label">
                <option value="">（不设置）</option>
                <option v-for="o in r.options" :key="o" :value="o">{{ o }}</option>
              </select>
              <small v-if="r.help" class="faint">{{ r.help }}</small>
            </label>
            <label v-else class="field">
              <span>{{ r.label }}</span>
              <input v-model="values[r.key]" class="input" :aria-label="r.label" :placeholder="r.placeholder" />
              <small v-if="r.help" class="faint">{{ r.help }}</small>
            </label>
          </template>
          <p v-if="!rows.length && !msg" class="faint">这个插件没有设置项。</p>
          <p v-if="msg" class="tag danger">{{ msg }}</p>
          <div class="dialog-actions">
            <button type="button" class="btn" @click="close">取消</button>
            <button type="submit" class="btn primary" :disabled="saving || !rows.length">保存</button>
          </div>
        </form>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.dlg-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 8px;
}
.dlg-head h2 {
  margin: 0;
  font-weight: 500;
}
.secret-row {
  display: flex;
  align-items: center;
  gap: 8px;
}
.field-check {
  margin-bottom: 14px;
}
.state.compact {
  padding: 24px;
}
</style>
