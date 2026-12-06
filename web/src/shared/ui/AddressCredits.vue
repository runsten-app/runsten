<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { Credit } from '@/shared/lib'

// AddressCredits is the line that credits the addresses shown where no map's corner does:
// under a list, or where the maps are hidden. Nothing without credits.
defineProps<{ credits: readonly Credit[] }>()
const { t } = useI18n()
</script>

<template>
  <p v-if="credits.length" class="address-credits text-body-small text-medium-emphasis">
    {{ t('addresses.credits') }}
    <template v-for="(c, i) in credits" :key="c.text">
      <span v-if="i > 0" aria-hidden="true"> · </span>
      <a v-if="c.url" :href="c.url" target="_blank" rel="noopener noreferrer">{{ c.text }}</a>
      <span v-else>{{ c.text }}</span>
    </template>
  </p>
</template>

<style scoped>
.address-credits a {
  color: inherit;
}
</style>
