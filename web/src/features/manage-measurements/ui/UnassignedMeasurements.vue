<script setup lang="ts">
import { ref, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { useUnassigned } from '../composables/useMeasurements'
import ReadingSummary from './ReadingSummary.vue'
defineProps<{ labels?: Map<string, string> }>()
const { t } = useI18n()
const open = ref(false)
const { items, error, isFetching, hasNextPage, fetchNextPage, refetch } = useUnassigned(open)
const root = ref<HTMLElement>()
const loadingMore = ref(false)
async function loadMore() {
  if (isFetching.value || loadingMore.value) return
  loadingMore.value = true
  try {
    if (hasNextPage.value) await fetchNextPage()
    else await refetch()
  } finally {
    await nextTick()
    const section = root.value
    if (
      !hasNextPage.value &&
      !error.value &&
      section?.querySelector('#unassigned button') === document.activeElement
    ) {
      section?.querySelector<HTMLButtonElement>('[aria-controls="unassigned"]')?.focus()
    }
    loadingMore.value = false
  }
}
</script>
<template>
  <section ref="root">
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
      <div v-for="r in items" :key="r.id" class="mb-3">
        <ReadingSummary :reading="r" />
        <RouterLink
          v-for="target in r.targets"
          :key="target.vehicle + target.charge"
          class="d-block text-primary"
          :to="{ name: 'charge', params: { vehicle: target.vehicle, id: target.charge } }"
        >
          {{ t('readings.review') }} {{ labels?.get(target.vehicle) }}
        </RouterLink>
      </div>
      <v-alert v-if="error" type="error" variant="tonal">{{ t('readings.error') }}</v-alert>
      <p v-else-if="!items.length && !isFetching && !hasNextPage" role="status">
        {{ t('readings.none') }}
      </p>
      <v-progress-linear v-if="isFetching" indeterminate :aria-label="t('readings.unassigned')" />
      <v-btn
        v-if="hasNextPage || error || loadingMore"
        :aria-disabled="isFetching || loadingMore"
        variant="tonal"
        @click="loadMore"
        >{{ t('readings.more') }}</v-btn
      >
    </div>
  </section>
</template>
