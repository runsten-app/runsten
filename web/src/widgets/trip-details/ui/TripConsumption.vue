<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { bandOf } from '@/entities/stats'
import { tripLevels, type Trip } from '@/entities/trip'
import { useVehicle } from '@/features/select-vehicle'
import { useBandLabel, useStats } from '@/features/view-stats'
import {
  burnedDigits,
  datedAt,
  parsePeriod,
  shortcutDays,
  useFormat,
  type Unit,
} from '@/shared/lib'
import { FactItem } from '@/shared/ui'

// TripConsumption sets a trip's consumption beside its month's: the average of every
// trip, and that of the trips of the same band of distance, as the statistics give them
// over the month the trip started in, in the reader's time zone. A plug-in hybrid's
// trip tells the fuel it burned and its l/100 km instead, its energy being the battery's
// part only, unless it was driven on the battery alone.
const props = defineProps<{ vehicle: string; trip: Trip }>()
const { t } = useI18n()
const f = useFormat()
const bandLabel = useBandLabel()

// Until the vehicle is read, its powertrain is unknown: no card rather than a hybrid's
// figures for a moment, or for good when the read fails.
const { vehicle: details } = useVehicle(() => props.vehicle)
const hybrid = computed(() => details.value?.model.powertrain === 'plugin_hybrid')
// The month the trip is dated in, as the statistics count it (datedAt).
const days = computed(() => shortcutDays('thisMonth', new Date(datedAt(props.trip))))
const period = computed(() => parsePeriod(days.value.from, days.value.to))
const { stats } = useStats(
  () => props.vehicle,
  () => (period.value.valid ? period.value.from : undefined),
  () => (period.value.valid ? period.value.to : undefined),
)
// The month's name alone: the trip's day is in the page's heading.
const month = computed(() => f.month(new Date(datedAt(props.trip)).getMonth() + 1, 'long'))

// The fuel of a plug-in hybrid's trip, and why it is unknown.
const fuel = computed(() => (hybrid.value ? props.trip.fuel : null))
const unknownFuel = computed(() => {
  if (props.trip.imported) return t('trip.consumption.fuelImported')
  return props.trip.sources.includes('volvo')
    ? t('trip.consumption.fuelMeter')
    : t('trip.consumption.fuelSource')
})

// The trip's own: its energy over a positive distance, the one its figures show (a
// completing recording's, when the API uploaded no level around the drive).
const energyPer100 = computed(() => {
  const { energy_kwh: e } = tripLevels(props.trip)
  const d = props.trip.distance_km
  return e === null || d === null || d <= 0 ? null : (e * 100) / d
})
// What is compared with the month: the energy, or the fuel where the engine ran, none
// for a hybrid's trip of unknown fuel.
type Compared = { own: number | null; month: number | null; unit: Unit }
const compared = computed<Compared | null>(() => {
  const totals = stats.value?.totals.trips
  if (!hybrid.value) {
    const month = totals?.consumption_kwh_per_100km ?? null
    return { own: energyPer100.value, month, unit: 'kWhPer100km' }
  }
  if (!fuel.value) return null
  if (fuel.value.electric) {
    const month = totals?.fuel?.electric.consumption_kwh_per_100km ?? null
    return { own: energyPer100.value, month, unit: 'kWhPer100km' }
  }
  const d = props.trip.distance_km
  if (d === null || d <= 0) return null
  return {
    own: (fuel.value.litres * 100) / d,
    month: totals?.fuel?.l_per_100km ?? null,
    unit: 'lPer100km',
  }
})
const burned = computed(() => {
  if (!fuel.value || fuel.value.electric) return null
  return f.quantity(fuel.value.litres, 'l', burnedDigits(fuel.value.litres))
})
// A reconstructed trip may hold several: no band holds it. A hybrid's bands have no
// consumption.
const band = computed(() =>
  hybrid.value || props.trip.reconstructed || props.trip.distance_km === null || !stats.value
    ? undefined
    : bandOf(stats.value.trips_by_distance.bands, props.trip.distance_km),
)

// against is a reference, and how far the trip lies from it, when both are known. Not
// for a fuel: the month's counts the kilometres the battery drove, and a trip with the
// engine on lies far above it without having drunk much.
function against(ref: number | null, c: Compared): { value: string; gap?: string } {
  const value = f.quantity(ref, c.unit)
  if (c.unit === 'lPer100km' || ref === null || c.own === null || ref <= 0) return { value }
  const pct = Math.round((c.own / ref - 1) * 100)
  return { value, gap: t('trip.consumption.gap', { pct: f.signedPercent(pct) }) }
}
const average = computed(() =>
  compared.value ? against(compared.value.month, compared.value) : undefined,
)
const similar = computed(() =>
  band.value && compared.value
    ? against(band.value.consumption_kwh_per_100km, compared.value)
    : undefined,
)
</script>

<template>
  <v-card v-if="details" class="h-100 consumption">
    <v-card-title tag="h2" class="text-title-medium">{{
      t('trip.consumption.title')
    }}</v-card-title>
    <v-card-text>
      <p v-if="hybrid && !fuel" class="fuel-unknown text-body-medium">{{ unknownFuel }}</p>
      <p v-if="fuel?.electric" class="battery-alone text-body-medium mb-3">
        {{ t('trip.consumption.battery') }}
      </p>
      <dl v-if="!hybrid || fuel" class="facts">
        <FactItem
          v-if="burned !== null"
          class="burned"
          :label="t('trip.consumption.fuel')"
          :value="burned"
        />
        <FactItem
          v-if="compared"
          class="own"
          :label="
            compared.unit === 'lPer100km'
              ? t('trip.consumption.fuelPer100')
              : t('trip.consumption.own')
          "
          :value="f.quantity(compared.own, compared.unit)"
        />
        <template v-if="stats">
          <FactItem
            v-if="average"
            class="average"
            :label="t('trip.consumption.average', { month })"
            :value="average.value"
          >
            <span v-if="average.gap" class="gap d-block text-body-medium text-medium-emphasis">
              {{ average.gap }}
            </span>
          </FactItem>
          <FactItem
            v-if="band && similar"
            class="similar"
            :label="t('trip.consumption.similar', { band: bandLabel(band), month })"
            :value="similar.value"
          >
            <span v-if="similar.gap" class="gap d-block text-body-medium text-medium-emphasis">
              {{ similar.gap }}
            </span>
          </FactItem>
        </template>
      </dl>
      <p v-if="!hybrid || fuel" class="note text-body-small text-medium-emphasis mt-3">
        {{ burned === null ? t('trip.consumption.note') : t('trip.consumption.fuelNote') }}
      </p>
      <v-btn
        v-if="!hybrid || fuel"
        :to="{ name: 'stats', params: { vehicle }, query: days }"
        variant="text"
        color="primary"
        size="small"
        class="stats-link px-0 mt-1"
      >
        {{ t('trip.consumption.statsLink', { month }) }}
      </v-btn>
    </v-card-text>
  </v-card>
</template>

<style scoped>
.facts {
  display: grid;
  gap: 1rem;
}
</style>
