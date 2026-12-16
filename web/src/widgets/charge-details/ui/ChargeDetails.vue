<script setup lang="ts">
import { mdiMapMarkerPlus, mdiOpenInNew } from '@mdi/js'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useCharge } from '@/features/browse-charges'
import { useAddressCredits } from '@/features/credit-addresses'
import { useSettings } from '@/features/edit-settings'
import { ChargeCostEditor } from '@/features/enter-charge-cost'
import { ChargePlaceEditor } from '@/features/set-charge-place'
import { FeatureUnavailable, useLimits } from '@/features/view-limits'
import { isApiError } from '@/shared/api'
import {
  datedAt,
  formatCoordinate,
  openedEvent,
  openStreetMapUrl,
  useFormat,
  useMapsOn,
} from '@/shared/lib'
import { EventWhen, FactItem, ImportedBadge, MapView, ReconstructedBadge } from '@/shared/ui'

import ChargeCapacity from './ChargeCapacity.vue'

// ChargeDetails is everything Runsten knows of a charge, and says what it does not. Its
// cost, where the account's offer leaves the costs out, is said to be part of another.
// inProgressFailed: the charge in progress could not be read, so an ID not found may be
// that of a charge still open, which is no charge yet: not said not to exist.
const props = defineProps<{ vehicle: string; id: string; inProgressFailed?: boolean }>()
const { t } = useI18n()
const mapsOn = useMapsOn()
const f = useFormat()
const { charge, isPending, error } = useCharge(
  () => props.vehicle,
  () => props.id,
)

const credits = useAddressCredits(() => [charge.value?.address_source])
const { settings } = useSettings()
const { lacks } = useLimits()
const noCosts = computed(() => lacks('costs'))
const currency = computed(() => settings.value?.currency ?? null)

// The heading names the day the charge is dated on (datedAt), as the list and the
// statistics do: times on it leave out their date.
const day = computed(() => (charge.value ? f.dayKey(datedAt(charge.value)) : undefined))

const placeRoute = computed(() => {
  const c = charge.value
  if (c?.place) return { name: 'place', params: { place: c.place.id } }
  if (c?.position)
    return {
      name: 'place',
      params: { place: 'new' },
      query: {
        lat: formatCoordinate(c.position.lat),
        lon: formatCoordinate(c.position.lon),
      },
    }
  return undefined
})

// minSoCRise is the API's: below it, the energy from the state of charge is noise, and
// the cost rests on the integrated power when there is one.
const minSoCRise = 2

// batteryEnergy is the energy that reached the battery, as a cost would take it without
// the grid's: the vehicle's measure; else the estimate from the state of charge, unless
// it rose by less than minSoCRise and the power was integrated.
function batteryEnergy(c: NonNullable<typeof charge.value>): number | null {
  if (c.energy_measured_kwh !== null) return c.energy_measured_kwh
  const rise =
    c.start_soc_pct !== null && c.end_soc_pct !== null ? c.end_soc_pct - c.start_soc_pct : null
  if (rise !== null && rise < minSoCRise && c.energy_power_kwh !== null) return c.energy_power_kwh
  return c.energy_soc_kwh
}

// losses are the energy drawn from the grid that did not reach the battery, when the
// vehicle's maker recorded the former. None when the battery's estimate exceeds the
// grid's, an error of the estimate rather than a gain.
const losses = computed(() => {
  const c = charge.value
  const battery = c ? batteryEnergy(c) : null
  if (!c || c.energy_grid_kwh === null || c.energy_grid_kwh <= 0 || battery === null) return null
  const kwh = c.energy_grid_kwh - battery
  if (kwh < 0) return null
  return {
    energy: f.quantity(kwh, 'kWh'),
    share: t('charge.lossesShare', {
      share: f.quantity((kwh / c.energy_grid_kwh) * 100, 'percent'),
    }),
  }
})

const cost = computed(() => f.chargeCost(charge.value?.cost ?? null))
// costNotes say where the cost comes from, and why it is a range: an estimate from a
// tariff (billed energy, assumed efficiency) or what was entered.
const costNotes = computed(() => {
  const c = charge.value?.cost
  if (!c) {
    if (!settings.value) return []
    if (!currency.value) return [t('charge.cost.noCurrency')]
    // At a place, with its energy and no entered cost: only a price is missing, before
    // the first of the tariff.
    const ch = charge.value
    const place = ch?.place
    if (
      place &&
      (ch?.energy_grid_kwh !== null ||
        ch?.energy_measured_kwh !== null ||
        ch?.energy_soc_kwh !== null)
    )
      return [t('charge.cost.unpriced', { place: place.name })]
    return [t('charge.cost.unknown')]
  }
  if (c.source === 'imported') return [t('charge.cost.imported')]
  if (c.source === 'entered') {
    const notes = [t('charge.cost.entered')]
    if (c.energy_kwh !== null)
      notes.push(t('charge.cost.billed', { energy: f.quantity(c.energy_kwh, 'kWh') }))
    if (c.note) notes.push(t('charge.cost.note', { note: c.note }))
    return notes
  }
  const notes = [t('charge.cost.tariff', { place: charge.value?.place?.name ?? '' })]
  if (c.energy_kwh !== null && c.efficiency === null)
    notes.push(t('charge.cost.grid', { energy: f.quantity(c.energy_kwh, 'kWh') }))
  if (c.energy_kwh !== null && c.efficiency !== null)
    notes.push(
      t('charge.cost.estimate', {
        energy: f.quantity(c.energy_kwh, 'kWh'),
        efficiency: f.quantity(c.efficiency * 100, 'percent'),
      }),
    )
  if (c.min_minor !== c.max_minor) notes.push(t('charge.cost.range'))
  return notes
})
</script>

<template>
  <v-alert
    v-if="isApiError(error, 'not_found') && !inProgressFailed"
    type="error"
    variant="tonal"
    class="not-found"
  >
    {{ t('charge.notFound') }}
  </v-alert>
  <v-alert v-else-if="error" type="error" variant="tonal">{{ t('charge.error') }}</v-alert>
  <v-progress-linear v-else-if="isPending" indeterminate :aria-label="t('charge.loading')" />
  <article v-else-if="charge" class="charge-details">
    <header class="mb-4" :class="{ 'vt-event': openedEvent === id }">
      <h1 class="text-headline-small">{{ t('charge.title') }}</h1>
      <p class="text-body-large text-medium-emphasis">{{ f.day(datedAt(charge)) }}</p>
    </header>

    <v-alert
      v-if="charge.reconstructed"
      type="info"
      variant="tonal"
      class="reconstructed-note mb-4"
    >
      <div class="d-flex flex-wrap align-center ga-2 mb-1">
        <ReconstructedBadge />
        <EventWhen
          :start="charge.start"
          :end="charge.end"
          reconstructed
          :day
          class="text-title-medium"
        />
      </div>
      <p class="text-body-medium">{{ t('event.reconstructedHelp') }}</p>
    </v-alert>
    <v-alert v-else-if="charge.imported" type="info" variant="tonal" class="imported-note mb-4">
      <ImportedBadge :source="charge.sources[0] ?? ''" class="mb-1" />
      <p class="text-body-medium">{{ t('event.importedHelp') }}</p>
    </v-alert>

    <!-- What goes first, above the figures: the page's curve. -->
    <slot />

    <v-row>
      <v-col v-if="!charge.reconstructed" cols="12" md="6">
        <v-card class="h-100 when">
          <v-card-title tag="h2" class="text-title-medium">{{ t('event.when') }}</v-card-title>
          <v-card-text>
            <dl class="facts">
              <FactItem :label="t('event.start')" :value="f.bounds(charge.start, day)" />
              <FactItem :label="t('event.end')" :value="f.bounds(charge.end, day)" />
              <FactItem
                :label="t('event.duration')"
                :value="f.duration(charge.start, charge.end)"
              />
            </dl>
            <p class="note text-body-small text-medium-emphasis mt-3">
              {{ charge.imported ? t('event.importedTimesNote') : t('event.boundsNote') }}
            </p>
          </v-card-text>
        </v-card>
      </v-col>

      <v-col cols="12" md="6">
        <v-card class="h-100 figures">
          <v-card-title tag="h2" class="text-title-medium">{{ t('charge.figures') }}</v-card-title>
          <v-card-text>
            <dl class="facts">
              <FactItem :label="t('charge.type')" :value="charge.type ?? f.unknown()" />
              <FactItem
                :label="t('charge.soc')"
                :value="f.change(charge.start_soc_pct, charge.end_soc_pct, 'percent')"
              />
              <FactItem
                :label="t('charge.target')"
                :value="f.quantity(charge.target_soc_pct, 'percent')"
              />
              <!-- Only for a car that tells them (a Tesla's AC charge, a Polestar's). -->
              <FactItem
                v-if="charge.max_current_a !== null"
                :label="t('charge.maxCurrent')"
                :value="f.quantity(charge.max_current_a, 'ampere')"
              />
              <FactItem
                v-if="charge.phases !== null"
                :label="t('charge.phases')"
                :value="f.number(charge.phases)"
              />
            </dl>
          </v-card-text>
        </v-card>
      </v-col>

      <v-col cols="12" md="6">
        <v-card class="h-100 energies">
          <v-card-title tag="h2" class="text-title-medium">{{ t('charge.energy') }}</v-card-title>
          <v-card-text>
            <dl class="facts">
              <FactItem
                v-if="charge.energy_grid_kwh !== null"
                :label="t('charge.energyGrid')"
                :value="f.quantity(charge.energy_grid_kwh, 'kWh')"
              />
              <FactItem v-if="losses" :label="t('charge.losses')" :value="losses.energy">
                <span class="losses-share d-block text-body-medium text-medium-emphasis mt-1">
                  {{ losses.share }}
                </span>
              </FactItem>
              <FactItem
                v-if="charge.energy_measured_kwh !== null"
                :label="t('charge.energyMeasured')"
                :value="f.quantity(charge.energy_measured_kwh, 'kWh')"
              />
              <FactItem
                :label="t('charge.energySoc')"
                :value="f.quantity(charge.energy_soc_kwh, 'kWh')"
              />
              <FactItem
                :label="t('charge.energyPower')"
                :value="f.quantity(charge.energy_power_kwh, 'kWh')"
              />
              <FactItem
                v-if="charge.average_power_kw !== null"
                :label="t('charge.averagePower')"
                :value="f.quantity(charge.average_power_kw, 'kW')"
              />
            </dl>
            <p class="note text-body-small text-medium-emphasis mt-3">
              {{
                charge.imported
                  ? t('charge.energyImportedNote')
                  : charge.energy_grid_kwh !== null
                    ? t('charge.energyGridNote')
                    : charge.energy_measured_kwh !== null
                      ? t('charge.energyMeasuredNote')
                      : t('charge.energyNote')
              }}
            </p>
            <ChargeCapacity :id="charge.id" :vehicle />
          </v-card-text>
        </v-card>
      </v-col>

      <v-col cols="12" md="6">
        <v-card class="h-100 cost">
          <v-card-title tag="h2" class="text-title-medium">{{
            t('charge.cost.title')
          }}</v-card-title>
          <v-card-text>
            <dl class="facts">
              <FactItem
                :label="t('charge.cost.place')"
                :value="charge.place?.name ?? t('charge.cost.noPlace')"
              >
                <span
                  v-if="charge.place_origin === 'hand'"
                  class="place-by-hand d-block text-body-medium text-medium-emphasis mt-1"
                >
                  {{ t('charge.cost.placeByHand') }}
                </span>
                <router-link
                  v-if="charge.place && placeRoute"
                  :to="placeRoute"
                  class="place-link d-block text-body-medium text-primary mt-1"
                >
                  {{ t('charge.cost.openPlace') }}
                </router-link>
              </FactItem>
              <FactItem
                v-if="!noCosts"
                :label="t('charge.cost.label')"
                :value="cost.text"
                :spoken="cost.spoken"
              >
                <span
                  v-for="n in costNotes"
                  :key="n"
                  class="cost-note d-block text-body-medium text-medium-emphasis mt-1"
                >
                  {{ n }}
                </span>
              </FactItem>
            </dl>
            <FeatureUnavailable v-if="noCosts" feature="costs" class="mt-4" />
            <div
              v-if="(settings && !currency && !noCosts) || (!charge.place && placeRoute)"
              class="d-flex flex-wrap ga-2 mt-4"
            >
              <v-btn
                v-if="settings && !currency && !noCosts"
                :to="{ name: 'settings' }"
                variant="tonal"
                color="primary"
                class="choose-currency"
              >
                {{ t('charge.cost.chooseCurrency') }}
              </v-btn>
              <v-btn
                v-if="!charge.place && placeRoute"
                :to="placeRoute"
                :prepend-icon="mdiMapMarkerPlus"
                variant="tonal"
                color="primary"
                class="create-place"
              >
                {{ t('charge.cost.createPlace') }}
              </v-btn>
            </div>
            <ChargePlaceEditor :key="charge.id" :vehicle :charge class="mt-4" />
            <ChargeCostEditor
              v-if="settings && currency && !noCosts && !charge.imported"
              :vehicle
              :charge
              :currency
              :limits="settings.limits.entered_cost"
              class="mt-4"
            />
          </v-card-text>
        </v-card>
      </v-col>

      <v-col cols="12" md="6">
        <v-card class="h-100 position">
          <v-card-title tag="h2" class="text-title-medium">{{ t('charge.position') }}</v-card-title>
          <v-card-text>
            <dl class="facts">
              <FactItem
                v-if="charge.address"
                :label="t('charge.address')"
                :value="charge.address"
              />
              <FactItem :label="t('charge.coordinates')" :value="f.coordinates(charge.position)" />
            </dl>
            <MapView
              v-if="charge.position"
              :label="t('charge.map')"
              :markers="[
                {
                  position: charge.position,
                  label: charge.place?.name ?? charge.address ?? t('charge.position'),
                },
              ]"
              :credits
              class="mt-4"
            />
            <v-btn
              v-if="charge.position && !mapsOn"
              :href="openStreetMapUrl(charge.position)"
              target="_blank"
              rel="noreferrer"
              variant="tonal"
              color="primary"
              :append-icon="mdiOpenInNew"
              class="mt-4"
            >
              {{ t('common.openInOsm') }}
            </v-btn>
          </v-card-text>
        </v-card>
      </v-col>
    </v-row>
  </article>
</template>

<style scoped>
.facts {
  display: grid;
  gap: 1rem;
}
</style>
