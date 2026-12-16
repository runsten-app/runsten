<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RouteLocationRaw } from 'vue-router'
import { useFormat } from '@/shared/lib'
import { EventWhen, ImportedBadge, ReconstructedBadge, SpokenText } from '@/shared/ui'
import type { Trip } from '../model/Trip'
import { tripLevels } from '../model/levels'
import { tripTimes } from '../model/times'

// TripSummary links to the trip's details and shows its times, route, distance,
// duration, charge levels and energy. With costs enabled it also shows the cost
// and cost per 100 km, or "Unknown cost".
const props = defineProps<{ trip: Trip; to: RouteLocationRaw; day?: string; costs?: boolean }>()
const { t } = useI18n()
const f = useFormat()

// A trip completed by a recording made in the car shows its exact times and levels.
const times = computed(() => tripTimes(props.trip))
// A reconstructed trip a recording completes is no longer somewhere within its interval.
const within = computed(() => props.trip.reconstructed && !props.trip.completion)
const figures = computed(() => {
  const trip = props.trip
  const out = [trip.distance_km === null ? t('trip.distanceUnknown') : f.distance(trip.distance_km)]
  // A reconstructed trip has no duration: it lies somewhere within its interval.
  if (!within.value) out.push(f.duration(times.value.start, times.value.end))
  const levels = tripLevels(trip)
  if (levels.start_soc_pct !== null || levels.end_soc_pct !== null)
    out.push(f.change(levels.start_soc_pct, levels.end_soc_pct, 'percent'))
  if (levels.energy_kwh !== null) out.push(f.quantity(levels.energy_kwh, 'kWh'))
  return out.join(' · ')
})
const cost = computed(() => {
  const c = props.trip.cost
  if (!c) return null
  const amount = f.estimate(c, c.currency)
  const per100 = c.per_100km && f.estimate(c.per_100km, c.currency)
  return {
    amount,
    per100: per100 && {
      text: t('trip.cost.per100km', { amount: per100.text }),
      spoken: t('trip.cost.per100kmSpoken', { amount: per100.spoken }),
    },
  }
})
const route = computed(() => {
  const trip = props.trip
  const from = trip.start_place?.name ?? trip.start_address
  const to = trip.end_place?.name ?? trip.end_address
  if (!from && !to) return null
  const names = { from: from ?? t('trip.elsewhere'), to: to ?? t('trip.elsewhere') }
  return { text: t('trip.route', names), spoken: t('trip.routeSpoken', names) }
})
</script>

<template>
  <v-list-item :to="to" :lines="route ? 'three' : 'two'" class="trip-summary">
    <v-list-item-title class="text-title-medium">
      <EventWhen :start="times.start" :end="times.end" :reconstructed="within" :day />
    </v-list-item-title>
    <v-list-item-subtitle v-if="route" class="route">
      <SpokenText :text="route.text" :spoken="route.spoken" />
    </v-list-item-subtitle>
    <v-list-item-subtitle class="figures">{{ figures }}</v-list-item-subtitle>
    <template v-if="trip.reconstructed || trip.imported || costs" #append>
      <div class="d-flex flex-wrap justify-end align-center ga-3 w-100">
        <ReconstructedBadge v-if="trip.reconstructed" />
        <ImportedBadge v-else-if="trip.imported" :source="trip.sources[0] ?? ''" />
        <div v-if="costs" class="trip-cost text-end">
          <template v-if="cost">
            <SpokenText
              class="amount d-block text-body-large"
              :text="cost.amount.text"
              :spoken="cost.amount.spoken"
            />
            {{ ' ' }}
            <SpokenText
              v-if="cost.per100"
              class="per-100km d-block text-body-small text-medium-emphasis"
              :text="cost.per100.text"
              :spoken="cost.per100.spoken"
            />
          </template>
          <span v-else class="unknown text-body-medium text-medium-emphasis">{{
            t('trip.cost.unknown')
          }}</span>
        </div>
      </div>
    </template>
  </v-list-item>
</template>

<style scoped>
.trip-summary {
  flex-shrink: 1;
  min-width: 0;
}
/* Centred as the row's other controls (the purpose beside it): Vuetify puts the append
   of a two- or three-line item at its top, below a padding. */
.trip-summary :deep(.v-list-item__append) {
  align-self: center;
  padding-top: 0;
}
.trip-cost {
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
/* Let the figures wrap past Vuetify's line limit without losing the energy. */
.figures {
  display: block;
  text-wrap: balance;
}
@media (max-width: 599.98px) {
  /* Give the figures the full width even with a badge and a cost range. */
  .trip-summary {
    grid-template-areas: 'content' 'append';
    grid-template-columns: minmax(0, 1fr);
    row-gap: 4px;
  }
}
</style>
