<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useUnassigned } from '../composables/useMeasurements'
import ReadingSummary from './ReadingSummary.vue'
const { t } = useI18n()
const open = ref(false)
const { items, error, isFetching, hasNextPage, fetchNextPage, refetch } = useUnassigned(open)
</script>
<template>
  <section>
    <h3 class="text-title-medium mb-2">{{ t('readings.unassigned') }}</h3>
    <v-btn
      :aria-expanded="open"
      aria-controls="unassigned"
      variant="tonal"
      color="primary"
      @click="open = !open"
      >{{ open ? t('readings.hide') : t('readings.show') }}</v-btn
    >
    <div v-show="open" id="unassigned" class="mt-3">
      <ReadingSummary v-for="r in items" :key="r.id" :reading="r" class="mb-3" />
      <v-alert v-if="error" type="error" variant="tonal">{{ t('readings.error') }}</v-alert>
      <p v-else-if="!items.length && !isFetching && !hasNextPage" role="status">
        {{ t('readings.none') }}
      </p>
      <v-progress-linear v-if="isFetching" indeterminate :aria-label="t('readings.unassigned')" />
      <v-btn
        v-else-if="hasNextPage || error"
        variant="tonal"
        @click="hasNextPage ? fetchNextPage() : refetch()"
        >{{ t('readings.more') }}</v-btn
      >
    </div>
  </section>
</template>
