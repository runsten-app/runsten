<script setup lang="ts">
import type { RouteLocationRaw } from 'vue-router'
import AttentionDot from './AttentionDot.vue'

// SubNav leads to the areas of a settings page, each a route of its own: links in a <nav>,
// the one shown marked by the router (aria-current="page"), never a tablist, whose roving
// tabindex would leave them to the arrow keys. A column beside the content from md up,
// its active item a neutral pill; on a phone, one row under the title, which scrolls
// sideways rather than the page. An item's attention puts a dot after its label, read
// with it, as the menus' items do. row: one row at every width, for a switch between two
// lists.
defineProps<{
  label: string
  items: { to: RouteLocationRaw; label: string; attention?: string }[]
  row?: boolean
}>()
</script>

<template>
  <nav class="sub-nav" :class="{ 'sub-nav--row': row }" :aria-label="label">
    <ul>
      <li v-for="item in items" :key="item.label">
        <router-link :to="item.to" class="item text-body-large"
          >{{ item.label }}<AttentionDot v-if="item.attention" :label="item.attention" class="dot"
        /></router-link>
      </li>
    </ul>
  </nav>
</template>

<style scoped>
ul {
  display: flex;
  flex-direction: column;
  gap: 4px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.item {
  display: block;
  padding: 8px 14px;
  border-radius: var(--v-control-radius);
  color: rgb(var(--v-theme-text-secondary));
  text-decoration: none;
  white-space: nowrap;
}
.sub-nav--row ul {
  flex-direction: row;
}
.dot {
  margin-inline-start: 8px;
  vertical-align: middle;
}
.item:hover {
  color: rgb(var(--v-theme-on-background));
  background: rgba(var(--v-theme-on-background), 0.04);
}
.item[aria-current='page'] {
  font-weight: 500;
  color: rgb(var(--v-theme-on-surface));
  background: rgb(var(--v-theme-surface));
}
.item:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}
@media (max-width: 959.98px) {
  .sub-nav {
    overflow-x: auto;
    /* The focus ring stays inside the scrolling row. */
    padding: 3px;
    margin: -3px;
  }
  ul {
    flex-direction: row;
  }
}
</style>
