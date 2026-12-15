<script setup lang="ts">
import { computed } from "vue";
import { openExternal } from "../../platform";
import { renderMarkdown } from "../../utils/markdown";

const props = defineProps<{ text: string; streaming?: boolean }>();
const blocks = computed(() => renderMarkdown(props.text, { streaming: props.streaming }));
</script>

<template>
  <div class="md" :class="{ streaming }">
    <template v-for="(b, bi) in blocks" :key="bi">
      <p v-if="b.type === 'p'">
        <template v-for="(n, ni) in b.inlines" :key="ni">
          <strong v-if="n.type === 'strong'">{{ n.text }}</strong>
          <code v-else-if="n.type === 'code'">{{ n.text }}</code>
          <a v-else-if="n.type === 'link'" :href="n.href" @click.prevent="openExternal(n.href)">{{ n.text }}</a>
          <template v-else>{{ n.text }}</template>
        </template>
      </p>
      <component :is="`h${b.level + 2}`" v-else-if="b.type === 'h'" class="h">
        <template v-for="(n, ni) in b.inlines" :key="ni">
          <code v-if="n.type === 'code'">{{ n.text }}</code>
          <template v-else>{{ n.text }}</template>
        </template>
      </component>
      <pre v-else-if="b.type === 'pre'"><code>{{ b.text }}</code></pre>
      <component :is="b.type" v-else :start="b.type === 'ol' && b.start !== 1 ? b.start : undefined">
        <li v-for="(line, li) in b.items" :key="li">
          <template v-for="(n, ni) in line" :key="ni">
            <strong v-if="n.type === 'strong'">{{ n.text }}</strong>
            <code v-else-if="n.type === 'code'">{{ n.text }}</code>
            <a v-else-if="n.type === 'link'" :href="n.href" @click.prevent="openExternal(n.href)">{{ n.text }}</a>
            <template v-else>{{ n.text }}</template>
          </template>
        </li>
      </component>
    </template>
  </div>
</template>

<style scoped>
.md {
  font-size: var(--fs-chat);
  line-height: 1.75;
  color: var(--text);
  overflow-wrap: anywhere;
  user-select: text;
}
.md > * + * {
  margin-top: 0.6em;
}
.md p,
.md ul,
.md ol,
.md pre {
  margin: 0;
}
.md ul,
.md ol {
  padding-left: 1.4em;
}
.md li + li {
  margin-top: 0.2em;
}
.md li::marker {
  color: var(--text-3);
}
.md .h {
  margin: 0.9em 0 0;
  font: 600 var(--fs-m) / 1.5 var(--font-display);
}
.md strong {
  font-weight: 600;
}
.md code {
  padding: 1px 5px;
  border-radius: 4px;
  background: var(--hover);
  font-family: var(--font-num);
  font-size: 0.9em;
}
.md pre {
  padding: 10px 12px;
  border-radius: var(--r-m);
  background: var(--well);
  border: var(--border-w) solid var(--line);
  overflow-x: auto;
  font-size: var(--fs-xs);
  line-height: 1.6;
}
.md pre code {
  padding: 0;
  background: none;
}
.md a {
  color: var(--accent);
}
.md a:hover {
  text-decoration: underline;
}
/* The caret that trails streaming text. */
.streaming > p:last-child::after,
.streaming > :is(ul, ol):last-child > li:last-child::after {
  content: "";
  display: inline-block;
  width: 0.5em;
  height: 1.05em;
  margin-left: 3px;
  border-radius: 1px;
  vertical-align: -0.18em;
  background: var(--accent);
  animation: caret 1s steps(2, jump-none) infinite;
}
@keyframes caret {
  50% {
    opacity: 0;
  }
}
@media (prefers-reduced-motion: reduce) {
  .streaming > p:last-child::after,
  .streaming > :is(ul, ol):last-child > li:last-child::after {
    animation: none;
  }
}
</style>
