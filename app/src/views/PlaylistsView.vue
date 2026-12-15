<script setup lang="ts">
import { RouterLink, useRouter } from "vue-router";
import { coverSrc, fmtPlayCount, type Playlist } from "../api";
import NoSources from "../components/NoSources.vue";
import { usePlaylistSquare } from "../composables/usePlaylistSquare";
import { platformInfos } from "../platforms";

const router = useRouter();
const { tabs, platform, lists, cats, catId, loading, ready, onCatChange } = usePlaylistSquare();

function open(p: Playlist) {
  void router.push({
    name: "playlist-detail",
    query: { platform: p.platform || platform.value, id: p.id, kind: "playlist", name: p.name },
  });
}

const hideBroken = (e: Event) => ((e.target as HTMLImageElement).style.opacity = "0");
</script>

<template>
  <div class="page">
    <header class="page-head has-tabs">
      <h1>发现</h1>
    </header>
    <nav class="tab-row" aria-label="发现分区">
      <RouterLink to="/playlists" active-class="active">歌单广场</RouterLink>
      <RouterLink to="/toplist" active-class="active">榜单</RouterLink>
    </nav>

    <div class="toolbar">
      <div class="chips" aria-label="平台">
        <button
          v-for="p in tabs"
          :key="p.id"
          type="button"
          class="chip"
          :class="{ active: platform === p.id }"
          :aria-pressed="platform === p.id"
          @click="platform = p.id"
        >
          {{ p.label }}
        </button>
      </div>
      <span class="spacer" />
      <select v-if="cats.length" v-model="catId" class="select" aria-label="分类" @change="onCatChange">
        <option value="">推荐</option>
        <option v-for="c in cats" :key="c.id" :value="c.id">
          {{ c.group ? `${c.group} / ` : "" }}{{ c.name }}
        </option>
      </select>
    </div>

    <div v-if="!ready || loading" class="state"><div class="spinner" /></div>
    <NoSources v-else-if="!platformInfos.length" />
    <div v-else-if="!tabs.length" class="state">
      <strong>还没有启用任何平台</strong>
      <span>先在设置里开启至少一个平台</span>
      <RouterLink to="/settings" class="btn">去设置</RouterLink>
    </div>
    <div v-else-if="!lists.length" class="state">
      <strong>暂无歌单</strong>
      <span>该平台可能不支持推荐</span>
    </div>
    <div v-else class="cover-grid">
      <button v-for="p in lists" :key="p.id" type="button" class="cover-card" @click="open(p)">
        <img
          v-if="coverSrc(p.cover)"
          :src="coverSrc(p.cover)"
          alt=""
          class="art"
          loading="lazy"
          decoding="async"
          referrerpolicy="no-referrer"
          @error="hideBroken"
        />
        <div v-else class="art" />
        <strong>{{ p.name }}</strong>
        <span>
          {{ p.creator || "" }}
          <template v-if="p.playCount"> · {{ fmtPlayCount(p.playCount) }}</template>
          <template v-else-if="p.count"> · {{ p.count }} 首</template>
        </span>
      </button>
    </div>
  </div>
</template>

<style scoped>
.state .btn {
  margin-top: 8px;
  text-decoration: none;
}
</style>
