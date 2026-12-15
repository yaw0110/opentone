<script setup lang="ts">
import { RouterLink } from "vue-router";
</script>

<template>
  <div class="state no-sources">
    <strong>还没有音源</strong>
    <span>OpenTone 不自带音乐平台。在设置的「音源」里导入音源插件（.js 文件或链接），或在「本地音乐」里添加电脑上的音乐文件夹，就能搜索、看榜单和歌单；本机已有的歌单与下载不受影响。</span>
    <RouterLink to="/settings" class="btn primary">去导入音源</RouterLink>
  </div>
</template>

<style scoped>
.no-sources .btn {
  margin-top: 12px;
}
</style>
