<script setup lang="ts">
import { computed, ref } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import { chargeKeys, fetchMeasurementSources } from '@/entities/charge'
import { useFormat } from '@/shared/lib'

defineProps<{ labels: Map<string, string> }>()
const { t } = useI18n()
const f = useFormat()
const open = ref(false)
const { data, error, isFetching, refetch } = useQuery({
  enabled: open,
  queryKey: chargeKeys.sources(),
  queryFn: fetchMeasurementSources,
})
const groups = computed(() => {
  const items = data.value?.items ?? []
  const byCharger = new Map<string, { first: (typeof items)[number]; paths: typeof items }>()
  for (const item of items) {
    const key = item.place_id + ':' + item.number
    const group = byCharger.get(key) ?? { first: item, paths: [] }
    group.paths.push(item)
    byCharger.set(key, group)
  }
  return Array.from(byCharger, ([key, group]) => ({ key, ...group }))
})
function stale(end: string) {
  return Date.now() - Date.parse(end) > 30 * 86400000
}
</script>
<template>
  <details @toggle="open = ($event.target as HTMLDetailsElement).open">
    <summary class="text-title-medium">{{ t('readings.sources') }}</summary>
    <p class="text-body-small text-medium-emphasis my-2">{{ t('readings.observed') }}</p>
    <v-progress-linear v-if="isFetching" indeterminate :aria-label="t('readings.sources')" />
    <v-alert v-if="error" type="error" variant="tonal"
      >{{ t('readings.error') }}
      <v-btn variant="text" @click="refetch()">{{ t('chargePlace.retry') }}</v-btn></v-alert
    >
    <p v-else-if="!groups.length && !isFetching" role="status">{{ t('readings.missing') }}</p>
    <section v-for="{ key, first, paths } in groups" :key="key" class="mt-4">
      <h4 class="text-title-small">
        {{ first.place }} · {{ first.charger === 'other' ? t('readings.device') : first.charger }}
        {{ first.number }}
      </h4>
      <ul class="paths">
        <li v-for="(path, index) in paths" :key="index" class="py-2 text-body-medium">
          <strong>{{
            (path.via === 'other' ? t('readings.integration') : path.via) + ' → Runsten'
          }}</strong>
          <p v-if="labels.get(path.vehicle)">{{ labels.get(path.vehicle) }}</p>
          <p>
            {{ t('readings.last', { time: f.time(path.ended_at) }) }} ·
            {{
              path.coverage === 'complete'
                ? t('readings.complete')
                : path.coverage === 'partial'
                  ? t('readings.partial')
                  : t('readings.unknown')
            }}
          </p>
          <p class="text-body-small text-medium-emphasis">
            {{
              path.received_at
                ? t('readings.received', { time: f.time(path.received_at) })
                : t('readings.noTime')
            }}
          </p>
          <p v-if="stale(path.ended_at)" class="font-weight-medium">{{ t('readings.stale') }}</p>
        </li>
      </ul>
    </section>
  </details>
</template>
<style scoped>
summary {
  cursor: pointer;
}
.paths {
  list-style: none;
  padding: 0;
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 17rem), 1fr));
  column-gap: 1rem;
}
li p {
  margin-block: 0.25rem;
}
section {
  overflow-wrap: anywhere;
}
</style>
