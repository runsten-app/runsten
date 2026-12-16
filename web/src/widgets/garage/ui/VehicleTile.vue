<script setup lang="ts">
import { mdiEye, mdiEyeOff } from '@mdi/js'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  isStale,
  vehicleLabel,
  vehicleMode,
  VehiclePicture,
  vehicleTitle,
  type Vehicle,
} from '@/entities/vehicle'
import {
  perHundred,
  rankedConsumption,
  rankingsShown,
  type Amounts,
  type GarageVehicle,
} from '@/features/compare-vehicles'
import { useFormat, useNow } from '@/shared/lib'
import { LevelBar, TileFigure } from '@/shared/ui'

// VehicleTile is a vehicle as the Garage shows it: its vendor's picture on a floor, or
// without one its name large in its place; its color in the comparison, its name, its
// state of charge large over its bar, its range, what it does now (parked, charging to its target,
// driving), and over the period its distance, its consumption and what 100 km cost it.
// A state no longer current (too old, or its connection lost) says when it was read rather
// than what the vehicle did then. The lowest consumption and cost among the vehicles
// compared are marked, an estimate over part of the trips never. The tile leads to
// the vehicle's page: its name is the link, stretched over the tile, so that the button
// that hides it from the comparison stays a button of its own.
const props = defineProps<{
  vehicle: Vehicle
  label: string
  color: string
  data: GarageVehicle
  hidden: boolean
  bestConsumption: number | null
  bestCost: number | null
}>()
defineEmits<{ toggle: [] }>()
const { t } = useI18n()
const f = useFormat()
const clock = useNow()

// Its name, and under it its model and year (vehicleTitle); the end of the VIN the labels
// add to two vehicles alike stays with the name.
const title = computed(() => {
  const own = vehicleTitle(props.vehicle)
  const suffix = props.label.startsWith(vehicleLabel(props.vehicle))
    ? props.label.slice(vehicleLabel(props.vehicle).length)
    : ''
  return { name: own.name + suffix, model: own.model }
})
const model = computed(() => title.value.model)
// Until its details are read a vehicle is named by its VIN: one word of 17 characters,
// too long for the large face, set smaller in the body's.
const serial = computed(() => title.value.name.startsWith(props.vehicle.vin))
const pictureFailed = ref(false)
watch(
  () => props.vehicle.sheet?.custom_picture,
  () => (pictureFailed.value = false),
)
const pictured = computed(() => !!props.vehicle.sheet?.picture && !pictureFailed.value)

const state = computed(() => props.data.state)
const soc = computed(() => state.value?.soc_pct?.value ?? null)
const range = computed(() => state.value?.range_km?.value ?? null)
const level = computed(() => f.quantity(soc.value, 'percent', 0))
const rangeText = computed(() => (range.value === null ? null : f.quantity(range.value, 'km', 0)))
const doing = computed(() => {
  const s = state.value
  if (!s) return null
  // Never checked: nothing to say of now.
  if (!s.checked_at) return null
  if (isStale(s.checked_at, clock.value, s.connection))
    return t('garage.tile.lastRead', { age: f.age(s.checked_at, clock.value) })
  const mode = vehicleMode(s)
  if (mode === 'charging') {
    const target = s.charging.target_soc_pct?.value
    return target === undefined || target === null
      ? t('garage.tile.charging')
      : t('garage.tile.chargingTo', { target: f.quantity(target, 'percent', 0) })
  }
  if (mode === 'driving') return t('garage.tile.driving')
  if (mode === 'parked') return t('garage.tile.parked')
  return null
})

const totals = computed(() => props.data.period?.totals)
const currency = computed(() => props.data.period?.currency ?? null)
const consumption = computed(() => totals.value?.trips.consumption_kwh_per_100km ?? null)
const ranked = computed(() => (totals.value ? rankedConsumption(totals.value.trips) : null))
const cost = computed<Amounts | null>(() => (totals.value ? perHundred(totals.value.trips) : null))
// A vehicle that drove nothing over the period is said so, not ranked: no figure of it
// is worse than another's.
const drove = computed(() => (totals.value?.trips.count ?? 0) > 0)
const isBest = (v: number | null, b: number | null) =>
  rankingsShown.value && !props.hidden && v !== null && b !== null && v === b
</script>

<template>
  <v-card
    flat
    :class="['vehicle-tile', { hidden, pictured, compact: !rankingsShown }]"
    :style="{ '--vehicle-color': color }"
  >
    <div class="head">
      <span class="dot" aria-hidden="true" />
      <div class="names">
        <h2 :class="['name', { 'name--serial': serial }]">
          <router-link
            :to="{ name: 'vehicle', params: { vehicle: vehicle.id } }"
            :aria-label="model ? `${title.name}, ${model}` : undefined"
            class="link"
            >{{ title.name }}</router-link
          >
        </h2>
        <p v-if="model" class="model text-body-small text-medium-emphasis mb-0">{{ model }}</p>
      </div>
      <div v-if="pictured" class="stage">
        <VehiclePicture :vehicle size="stage" class="picture" @unavailable="pictureFailed = true" />
      </div>
    </div>
    <div class="now">
      <div v-if="soc !== null" class="level">
        <div class="level-figures">
          <TileFigure :text="level" size="kpi" class="soc" />
          <span v-if="rangeText" class="range text-body-small text-medium-emphasis">{{
            rangeText
          }}</span>
        </div>
        <LevelBar :value="soc" :label="t('garage.tile.soc')" class="bar" />
      </div>
      <p v-if="doing" class="doing text-body-small mb-0">{{ doing }}</p>
    </div>
    <div class="period">
      <template v-if="totals">
        <dl v-if="drove" class="figures">
          <div class="distance">
            <dt class="label">{{ t('garage.tile.distance') }}</dt>
            <dd>
              <TileFigure :text="f.quantity(totals.trips.distance_km, 'km', 0)" size="small" />
              <span v-if="totals.trips.distance_unknown" class="note d-block">
                {{ t('stats.tile.distanceUnknown', totals.trips.distance_unknown) }}
              </span>
            </dd>
          </div>
          <div class="consumption">
            <dt class="label">{{ t('garage.tile.consumption') }}</dt>
            <dd>
              <TileFigure
                :text="f.quantity(consumption, 'kWhPer100km', 1)"
                :unknown="consumption === null"
                size="small"
              />
              <span v-if="isBest(ranked, bestConsumption)" class="best d-block">
                {{ t('garage.tile.best') }}
              </span>
            </dd>
          </div>
          <div v-if="currency" class="cost">
            <dt class="label">{{ t('garage.tile.cost') }}</dt>
            <dd>
              <TileFigure
                :text="f.amounts(cost, currency).text"
                :spoken="f.amounts(cost, currency).spoken"
                :unknown="cost === null"
                size="small"
              />
              <span v-if="isBest(cost?.max_minor ?? null, bestCost)" class="best d-block">
                {{ t('garage.tile.best') }}
              </span>
            </dd>
          </div>
        </dl>
        <p v-else class="idle text-body-small text-medium-emphasis mb-0">
          {{ t('garage.tile.noTrip') }}
        </p>
      </template>
    </div>
    <v-btn
      v-if="rankingsShown"
      size="small"
      variant="tonal"
      :prepend-icon="hidden ? mdiEye : mdiEyeOff"
      :aria-pressed="hidden"
      class="toggle"
      @click="$emit('toggle')"
    >
      {{ t('garage.tile.hide') }}
    </v-btn>
  </v-card>
</template>

<style scoped>
/* Four rows, shared with the tiles beside it (the Garage's grid, subgrid): the names and
   the picture, now, the period, the button; their figures on one line across the tiles. */
.vehicle-tile {
  position: relative;
  display: grid;
  grid-template-rows: subgrid;
  grid-row: span 4;
  /* Narrower than the space between the tiles. */
  row-gap: calc(var(--tile-gap) - 4px);
  padding: 24px;
  border-radius: var(--v-tile-radius);
  min-width: 0;
}
.vehicle-tile.compact {
  grid-row: span 3;
}
.vehicle-tile.hidden > :not(.toggle) {
  opacity: 0.45;
}
/* The picture, beside the names on its floor: as the vehicle's page shows it, smaller. A
   vehicle without one keeps its names alone, the row no taller for it. Clicked, it is the
   tile's link under it that opens the vehicle. */
.stage {
  position: relative;
  overflow: clip;
  pointer-events: none;
  isolation: isolate;
  flex: 0 1 38%;
  max-inline-size: 9rem;
  margin-block: -8px;
  margin-inline-end: -8px;
}
.stage::before {
  content: '';
  position: absolute;
  z-index: -1;
  inset-inline: 10%;
  inset-block-end: 2%;
  block-size: 24%;
  background: radial-gradient(
    50% 50% at 50% 50%,
    rgb(var(--v-theme-on-surface) / 0.14),
    rgb(var(--v-theme-on-surface) / 0.04) 55%,
    transparent 72%
  );
}
/* Each part on its row. */
.head {
  grid-row: 1;
  display: flex;
  align-items: center;
  gap: 10px;
}
.now {
  grid-row: 2;
}
.period {
  grid-row: 3;
}
.toggle {
  grid-row: 4;
}
.dot {
  flex: none;
  align-self: flex-start;
  inline-size: 10px;
  block-size: 10px;
  margin-block-start: 0.75em;
  border-radius: 50%;
  background: var(--vehicle-color);
}
.names {
  flex: 1;
  min-width: 0;
}
.name {
  margin: 0;
  font-family: var(--v-font-display);
  font-stretch: 114%;
  font-size: 1.75rem;
  font-weight: 400;
  line-height: 1.15;
  overflow-wrap: anywhere;
}
.name--serial {
  font-family: inherit;
  font-stretch: 100%;
  font-size: 1.25rem;
  line-height: 1.3;
}
.model {
  margin-block-start: 4px;
}
/* The name leads to the vehicle's page, from anywhere on the tile. */
.link {
  color: inherit;
  text-decoration: none;
}
.link::after {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: inherit;
}
.link:focus-visible {
  outline: none;
}
.link:focus-visible::after {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}
.vehicle-tile:hover .link {
  text-decoration: underline;
}
.now {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.level {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.level-figures {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
}
.period {
  padding-block-start: 16px;
  border-block-start: 1px solid rgb(var(--v-theme-line));
}
.figures {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 8px 20px;
  margin: 0;
}
.label {
  font-size: 0.75rem;
  color: rgb(var(--v-theme-text-secondary));
}
dd {
  margin: 0;
}
.note {
  font-size: 0.75rem;
  color: rgb(var(--v-theme-text-secondary));
}
.best {
  font-size: 0.75rem;
  font-weight: 600;
  color: rgb(var(--v-theme-success));
}
/* Above the stretched link, so that it is pressed on its own. */
.toggle {
  position: relative;
  z-index: 1;
  align-self: start;
  justify-self: start;
}
@media (max-width: 599.98px) {
  .vehicle-tile {
    border-radius: var(--v-tile-radius-phone);
    padding-inline: 20px;
  }
}
</style>
