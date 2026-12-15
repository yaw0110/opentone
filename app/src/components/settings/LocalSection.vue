<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { RouterLink } from "vue-router";
import { getConfig } from "../../api";
import { hasFolderPicker, pickDirectory } from "../../platform";
import { useLocalStore } from "../../stores/local";
import { toast } from "../../stores/toast";
import Icon from "../../ui/Icon.vue";

/* 设置 → 本地音乐: the folders scanned into the built-in 本地音乐 source. */
const local = useLocalStore();
const err = ref("");
const busy = ref(false);
const typing = ref(false);
const path = ref("");
const downloadDir = ref("");
const picker = hasFolderPicker();

onMounted(() => {
  void local.refresh().catch(() => (err.value = "读不到本地音乐的状态"));
  void getConfig()
    .then((c) => (downloadDir.value = c.downloadDir))
    .catch(() => {});
});

const st = computed(() => local.status);
const offerDownloads = computed(() => !!downloadDir.value && !st.value.folders.includes(downloadDir.value));

async function run(job: () => Promise<string>, done?: string) {
  busy.value = true;
  err.value = "";
  try {
    const e = await job();
    if (e) err.value = e;
    else if (done) toast(done, { kind: "success" });
    return !e;
  } finally {
    busy.value = false;
  }
}

async function add() {
  if (!picker) {
    typing.value = true;
    return;
  }
  const dir = await pickDirectory();
  if (dir) await run(() => local.addFolder(dir), "已添加，正在扫描");
}
async function addTyped() {
  if (await run(() => local.addFolder(path.value), "已添加，正在扫描")) {
    typing.value = false;
    path.value = "";
  }
}
function remove(f: string) {
  void run(() => local.removeFolder(f), "已移出本地音乐");
}
function rescan() {
  void run(() => local.rescan());
}

const summary = computed(() => {
  const s = st.value;
  if (s.scanning) return "正在扫描…";
  const parts = [`共 ${s.count} 首`];
  if (s.scannedAt) parts.push(`上次扫描 ${new Date(s.scannedAt).toLocaleString()}`);
  if (s.scannedAt && s.added + s.updated + s.removed > 0) parts.push(`新增 ${s.added}、更新 ${s.updated}、移除 ${s.removed}`);
  return parts.join(" · ");
});
</script>

<template>
  <section class="card block local" aria-labelledby="local-h">
    <div class="head">
      <h2 id="local-h">本地音乐</h2>
      <div class="actions">
        <button v-if="st.folders.length" type="button" class="btn sm" :disabled="busy || st.scanning" @click="rescan">
          <Icon name="retry" :size="14" />
          重新扫描
        </button>
        <button type="button" class="btn sm" :disabled="busy" @click="add">
          <Icon name="plus" :size="14" />
          添加文件夹
        </button>
      </div>
    </div>
    <p class="muted blurb">
      把电脑上的音乐文件夹加进来（mp3、flac、m4a、ogg、opus、wav），它们会作为「本地音乐」音源参与搜索和换源，优先于其他音源；也可以在
      <RouterLink to="/local">我的 → 本地音乐</RouterLink> 里浏览。文件只在本机读取，不会上传或改动。
    </p>

    <form v-if="typing" class="path-row" @submit.prevent="addTyped">
      <input v-model="path" class="input mono" type="text" placeholder="/完整/路径/到/音乐文件夹" aria-label="文件夹路径" spellcheck="false" />
      <button type="submit" class="btn primary" :disabled="busy || !path.trim()">添加</button>
      <button type="button" class="btn ghost" @click="typing = false">取消</button>
    </form>
    <p v-if="err" class="tag danger err" role="alert">{{ err }}</p>

    <ul v-if="st.folders.length" class="folders" aria-label="本地音乐文件夹">
      <li v-for="f in st.folders" :key="f">
        <Icon name="folder" :size="16" class="faint" />
        <span class="mono path" :title="f">{{ f }}</span>
        <span v-if="st.missing?.includes(f)" class="tag warn">读不到</span>
        <button type="button" class="icon-btn" :aria-label="`移出 ${f}`" title="移出本地音乐（不删除文件）" :disabled="busy" @click="remove(f)">
          <Icon name="x" :size="14" />
        </button>
      </li>
    </ul>
    <p v-else-if="local.loaded" class="faint">还没有添加文件夹。</p>
    <p v-if="offerDownloads" class="shortcut">
      <button type="button" class="btn ghost sm" :disabled="busy" @click="run(() => local.addFolder(downloadDir), '已添加下载目录，正在扫描')">
        <Icon name="plus" :size="14" />
        添加下载目录
      </button>
      <span class="faint mono ellipsis">{{ downloadDir }}</span>
    </p>
    <p v-if="st.folders.length" class="faint status" aria-live="polite">
      <span v-if="st.scanning" class="spinner" />{{ summary }}
      <span v-if="st.truncated">（文件太多，只收录了前 50000 首）</span>
      <span v-if="st.error">（{{ st.error }}）</span>
    </p>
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
.actions {
  display: flex;
  gap: 8px;
}
.path-row {
  display: flex;
  gap: 8px;
  margin-bottom: 12px;
}
.path-row .input {
  flex: 1;
  min-width: 0;
}
.err {
  display: inline-block;
  margin-bottom: 12px;
  white-space: normal;
  height: auto;
  line-height: 1.5;
  padding: 4px 8px;
}
.folders {
  display: grid;
  margin: 0;
  padding: 0;
  list-style: none;
}
.folders > li {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto auto;
  align-items: center;
  gap: 8px;
  padding: 6px 0;
  border-top: 1px solid var(--line);
}
.folders > li:first-child {
  border-top: 0;
}
.path {
  overflow-wrap: anywhere;
  font-size: var(--fs-s);
}
.shortcut {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  margin: 8px 0 0;
}
.status {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  margin: 10px 0 0;
  font-size: var(--fs-s);
}
.status .spinner {
  width: 12px;
  height: 12px;
}
@media (max-width: 640px) {
  .head {
    flex-wrap: wrap;
  }
  .path-row {
    flex-wrap: wrap;
  }
  .path-row .input {
    flex-basis: 100%;
  }
}
</style>
