<script setup lang="ts">
import { ref } from "vue";
import { RouterLink } from "vue-router";
import Icon from "../ui/Icon.vue";
import SetupImportControl from "../ui/SetupImportControl.vue";

/* 还没有音源: nothing to search on, so offer the import itself (R4) instead of walking to the settings page. */
const importing = ref(false);
</script>

<template>
  <div class="state no-sources">
    <strong>还没有音源</strong>
    <span>OpenTone 不自带商业音乐平台。有别人给你的配置文件（音源插件、插件清单、zip、带模型的 .env），选它一次配好；也可以导入一个音源插件（一个文件可以带多个音源），或在「本地音乐」里添加电脑上的音乐文件夹。本机已有的歌单与下载不受影响。</span>
    <button v-if="!importing" type="button" class="btn primary" @click="importing = true">
      <Icon name="folder" :size="14" />
      导入音源
    </button>
    <div v-else class="import-box">
      <SetupImportControl source="nosources" @close="importing = false" />
    </div>
    <!-- 「去导入音源」: the settings page, with its 音源 → 添加音源 menu already open (#plugin-import). -->
    <RouterLink to="/settings#plugin-import" class="faint more">或者去设置里管理音源</RouterLink>
  </div>
</template>

<style scoped>
.no-sources .btn {
  margin-top: 12px;
}
.import-box {
  width: min(520px, 100%);
  margin-top: 12px;
  padding: 14px 16px;
  border-radius: var(--r-m);
  background: var(--raised);
  border: var(--card-line-w) solid var(--line);
  text-align: left;
}
.more {
  margin-top: 10px;
  font-size: var(--fs-s);
}
</style>
