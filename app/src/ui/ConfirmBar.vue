<script setup lang="ts">
import { confirmRequest } from "./confirmBar";
</script>

<template>
  <div v-if="confirmRequest" class="bar" role="alertdialog" aria-live="assertive">
    <p>{{ confirmRequest.message }}</p>
    <button type="button" class="btn danger sm" @click="confirmRequest.choose(true)">
      {{ confirmRequest.confirm }}
    </button>
    <button type="button" class="btn sm" @click="confirmRequest.choose(false)">
      {{ confirmRequest.cancel }}
    </button>
  </div>
</template>

<style scoped>
.bar {
  position: fixed;
  z-index: 70;
  left: 50%;
  bottom: calc(var(--player-zone) + 16px);
  transform: translateX(-50%);
  display: flex;
  align-items: center;
  gap: 12px;
  width: min(480px, calc(100% - 32px));
  padding: 12px 12px 12px 18px;
  background: var(--raised);
  color: var(--text);
  border-radius: calc(var(--r-m) + 2px);
  box-shadow: var(--shadow);
}
.bar p {
  margin: 0;
  flex: 1;
  font-size: var(--fs-s);
}
</style>
