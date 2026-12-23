<script setup lang="ts">
import { mdiAlertOutline, mdiChevronDown, mdiMapMarkerPlus, mdiOpenInNew, mdiPencil } from '@mdi/js'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSupply } from '@/entities/charge'
import { useCharge } from '@/features/browse-charges'
import { useAddressCredits } from '@/features/credit-addresses'
import { useSettings } from '@/features/edit-settings'
import { ChargeCostEditor } from '@/features/enter-charge-cost'
import { ChargeMeasurements, ReadingSummary } from '@/features/manage-measurements'
import { ChargePlaceEditor } from '@/features/set-charge-place'
import { FeatureUnavailable, useLimits } from '@/features/view-limits'
import { isApiError } from '@/shared/api'
import {
  currencyUnit,
  datedAt,
  formatCoordinate,
  openedEvent,
  openStreetMapUrl,
  useFormat,
  useMapsOn,
} from '@/shared/lib'
import { EventWhen, FactItem, ImportedBadge, MapView, ReconstructedBadge } from '@/shared/ui'

import SolarCost from './SolarCost.vue'
import EnergyBalance from './EnergyBalance.vue'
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

// Older servers only expose the maker's total. Leave losses unknown there.
const manual = computed(() => charge.value?.energy?.measurement?.method === 'manual')
const external = computed(() => charge.value?.energy?.charger?.source === 'external')
const chargerKWh = computed(
  () => charge.value?.energy?.charger?.kwh ?? charge.value?.energy_grid_kwh ?? null,
)
const selectedReading = computed(() => {
  const energy = charge.value?.energy
  const m = energy?.measurement
  return (
    m &&
    energy?.measurements?.find(
      ({ origin }) =>
        origin.source === m.source && origin.instance === m.instance && origin.key === m.key,
    )
  )
})
const formatSupplyCosts = useSupply('costs')
const supply = computed(() => charge.value?.energy?.supply)
const solar = computed(() => {
  const totals = supply.value?.totals
  if (
    noCosts.value ||
    charge.value?.cost?.source !== 'tariff' ||
    !currency.value ||
    !totals ||
    totals.solar_kwh <= 0 ||
    totals.unknown_kwh > 0 ||
    totals.grid_spend_minor == null
  )
    return null
  return { totals, spend: totals.grid_spend_minor, currency: currency.value }
})
const losses = computed(() => charge.value?.energy?.losses)
const lossesBasis = computed(() => losses.value && charge.value?.energy?.battery?.source)

// A successful save updates the reading and its reason. Leave the editor
// open for the confirmation, and reset it only when changing charges.
const editing = ref(false)
const attention = computed(() => {
  const e = charge.value?.energy
  if (!e) return null
  if (['confirmation', 'conflict', 'ambiguous', 'unavailable'].includes(e.measurement_reason))
    return e.measurement_reason
  return e.measurements?.some((r) => r.confirmation_required) ? 'confirmation' : null
})
watch(
  [() => charge.value?.id, attention],
  ([id, reason], [previous]) => {
    if (id !== previous || reason) editing.value = !!reason
  },
  { immediate: true },
)
const conflict = computed(() => charge.value?.energy?.measurement_reason === 'conflict')
const cost = computed(() => f.chargeCost(charge.value?.cost ?? null))
// An average derived from the displayed tariff amount is illustrative only.
// Do not turn a range, an override or a grid/solar split into a unit price.
const averagePrice = computed(() => {
  const c = charge.value?.cost
  const unit = currency.value
  if (
    noCosts.value ||
    !unit ||
    !c ||
    c.currency !== unit.code ||
    c.source !== 'tariff' ||
    c.min_minor !== c.max_minor ||
    c.max_minor === 0 ||
    !c.energy_kwh ||
    c.energy_kwh <= 0 ||
    supply.value
  )
    return null
  return f.price(
    Math.round((c.min_minor * 10) / c.energy_kwh) / (10 ** unit.minor_digits * 10),
    unit,
  )
})
// costNotes say where the cost comes from, and why it is a range: an estimate from a
// tariff (billed energy, assumed efficiency) or what was entered.
const costNotes = computed(() => {
  const c = charge.value?.cost
  if (!c) {
    if (!settings.value) return []
    if (!currency.value) return [t('charge.cost.noCurrency')]
    if (supply.value) return [t('supply.unpriced')]
    // At a place, with its energy and no entered cost: only a price is missing, before
    // the first of the tariff.
    const ch = charge.value
    const place = ch?.place
    if (
      place &&
      (chargerKWh.value !== null || ch?.energy_measured_kwh !== null || ch?.energy_soc_kwh !== null)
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
  if (supply.value) return [...notes, t('supply.spend')]
  if (c.energy_kwh !== null && c.efficiency === null)
    notes.push(
      external.value && chargerKWh.value === c.energy_kwh
        ? t('charge.cost.billed', { energy: f.quantity(c.energy_kwh, 'kWh') })
        : t('charge.cost.grid', { energy: f.quantity(c.energy_kwh, 'kWh') }),
    )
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
      <p class="text-body-large text-medium-emphasis">
        {{ f.day(datedAt(charge))
        }}<template v-if="!charge.reconstructed">
          · {{ f.duration(charge.start, charge.end) }}</template
        ><template v-if="charge.type"> · {{ charge.type }}</template>
      </p>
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

    <v-row>
      <v-col cols="12" md="6">
        <v-card class="h-100 energies">
          <v-card-title tag="h2" class="text-title-medium">{{ t('charge.energy') }}</v-card-title>
          <v-card-text>
            <EnergyBalance :charge :delivered="chargerKWh" />
            <details :key="charge.id + '-sources'" class="energy-details">
              <summary>{{ t('energyBalance.provenance') }}</summary>
              <ReadingSummary v-if="selectedReading" :reading="selectedReading" class="mb-4" />
              <dl class="facts">
                <FactItem
                  v-if="chargerKWh !== null"
                  :label="
                    manual
                      ? t('readings.manual')
                      : external
                        ? t('charge.energyExternal')
                        : t('charge.energyGrid')
                  "
                  :value="f.quantity(chargerKWh, 'kWh')"
                />
                <FactItem
                  v-if="losses"
                  :label="losses.estimated ? t('charge.estimatedLosses') : t('charge.losses')"
                  :value="f.quantity(losses.kwh, 'kWh')"
                >
                  <span class="losses-share d-block text-body-medium text-medium-emphasis mt-1">
                    {{ t('charge.lossesShare', { share: f.quantity(losses.pct, 'percent') }) }}
                  </span>
                </FactItem>
                <FactItem
                  v-if="charge.energy_measured_kwh !== null"
                  :label="t('charge.energyMeasured')"
                  :value="f.quantity(charge.energy_measured_kwh, 'kWh')"
                >
                  <span
                    v-if="lossesBasis === 'counter'"
                    class="losses-basis d-block text-body-small text-medium-emphasis mt-1"
                  >
                    {{ t('charge.lossesBasis') }}
                  </span>
                </FactItem>
                <FactItem
                  :label="t('charge.energySoc')"
                  :value="f.quantity(charge.energy_soc_kwh, 'kWh')"
                >
                  <span
                    v-if="lossesBasis === 'soc'"
                    class="losses-basis d-block text-body-small text-medium-emphasis mt-1"
                  >
                    {{ t('charge.lossesBasis') }}
                  </span>
                </FactItem>
                <FactItem
                  :label="t('charge.energyPower')"
                  :value="f.quantity(charge.energy_power_kwh, 'kWh')"
                >
                  <span
                    v-if="lossesBasis === 'power' || lossesBasis === 'import'"
                    class="losses-basis d-block text-body-small text-medium-emphasis mt-1"
                  >
                    {{ t('charge.lossesBasis') }}
                  </span>
                </FactItem>
                <FactItem
                  v-if="charge.average_power_kw !== null"
                  :label="t('charge.averagePower')"
                  :value="f.quantity(charge.average_power_kw, 'kW')"
                />
              </dl>
              <p v-if="!manual && !supply" class="note text-body-small text-medium-emphasis mt-3">
                {{
                  external
                    ? t('charge.energyExternalNote')
                    : chargerKWh !== null
                      ? t('charge.energyGridNote')
                      : charge.imported
                        ? t('charge.energyImportedNote')
                        : charge.energy_measured_kwh !== null
                          ? t('charge.energyMeasuredNote')
                          : t('charge.energyNote')
                }}
              </p>
              <section v-if="supply" class="mt-4">
                <v-divider class="mb-4" />
                <h3 class="text-title-small">{{ t('supply.title') }}</h3>
                <p class="text-body-small text-medium-emphasis">
                  {{ supply.method === 'reported' ? t('supply.reported') : t('supply.estimated') }}
                  ·
                  {{
                    supply.coverage === 'complete'
                      ? t('readings.complete')
                      : supply.coverage === 'partial'
                        ? t('readings.partial')
                        : t('readings.unknown')
                  }}
                </p>
                <p
                  v-for="line in formatSupplyCosts(
                    supply.totals,
                    solar || noCosts ? null : currency,
                  )"
                  :key="line"
                  class="mt-1"
                >
                  {{ line }}
                </p>
                <p v-if="supply.valuation && !noCosts" class="text-body-small mt-2">
                  {{ t('supply.source') }} ·
                  {{
                    f.amount(supply.valuation.amount_minor, currencyUnit(supply.valuation.currency))
                  }}
                </p>
              </section>
              <ChargeCapacity :id="charge.id" :vehicle />
            </details>
            <details
              v-if="charge.energy?.measurements"
              :key="charge.id + '-edit'"
              class="energy-details"
              :open="editing"
              @toggle="editing = ($event.currentTarget as HTMLDetailsElement).open"
            >
              <summary class="edit-readings" :class="{ 'reading-conflict': conflict }">
                <v-icon
                  :icon="conflict ? mdiAlertOutline : mdiPencil"
                  :size="conflict ? 'default' : 'small'"
                  aria-hidden="true"
                />
                <span v-if="conflict">
                  {{
                    charge.energy.charger?.source === 'external'
                      ? t('readings.splitConflict', {
                          total: f.quantity(charge.energy.charger.kwh, 'kWh', 3),
                        })
                      : t('readings.conflict')
                  }}
                  <span
                    v-if="charge.energy.charger?.source !== 'external'"
                    class="d-block text-body-medium mt-1"
                  >
                    {{
                      charge.energy.charger?.source === 'manufacturer'
                        ? t('readings.maker')
                        : !noCosts && charge.cost?.efficiency != null
                          ? t('readings.estimate')
                          : t('readings.noTotal')
                    }}
                    <strong
                      v-if="!noCosts && charge.cost?.source === 'tariff'"
                      :aria-label="cost.spoken"
                      >{{ cost.text }}</strong
                    >
                  </span>
                </span>
                <span v-else>{{ t('energyBalance.edit') }}</span>
                <v-icon
                  class="edit-chevron"
                  :icon="mdiChevronDown"
                  size="small"
                  aria-hidden="true"
                />
              </summary>
              <ChargeMeasurements :key="charge.id" :charge :vehicle />
            </details>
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
                  {{ noCosts ? t('trip.openPlace') : t('charge.cost.openPlace') }}
                </router-link>
              </FactItem>
              <FactItem
                v-if="!noCosts && !solar"
                class="charge-price"
                :label="t('charge.cost.label')"
                :value="cost.text"
                :spoken="cost.spoken"
              >
                <span v-if="averagePrice" class="unit-price d-block text-body-medium mt-2">
                  {{ t('energyBalance.averagePrice', { price: averagePrice }) }}
                </span>
                <span
                  v-for="n in costNotes"
                  :key="n"
                  class="cost-note d-block text-body-medium text-medium-emphasis mt-1"
                >
                  {{ n }}
                </span>
              </FactItem>
            </dl>
            <p v-if="solar" class="cost-note text-body-medium text-medium-emphasis mt-3">
              {{ t('charge.cost.tariff', { place: charge.place?.name ?? '' }) }}
            </p>
            <SolarCost
              v-if="solar"
              :key="charge.id"
              v-bind="solar"
              :stored="losses ? charge.energy.battery?.kwh : undefined"
            />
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
    </v-row>
    <div v-if="$slots.default" class="my-4"><slot /></div>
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
.cost .charge-price :deep(.value) {
  font-size: clamp(1.35rem, 3vw, 1.8rem);
  white-space: normal;
}

.facts {
  display: grid;
  gap: 1rem;
}
.energy-details {
  border-top: 1px solid rgba(var(--v-theme-on-surface), 0.14);
}
.energy-details summary {
  cursor: pointer;
  padding: 0.85rem 0;
  color: rgb(var(--v-theme-primary));
}
.edit-readings {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-weight: 600;
  list-style: none;
}
.energy-details .reading-conflict {
  margin-top: 0.75rem;
  padding: 0.875rem;
  gap: 0.75rem;
  border-radius: var(--v-control-radius);
  background: rgb(var(--v-theme-warning-container));
  color: rgb(var(--v-theme-warning));
}
.edit-readings::-webkit-details-marker {
  display: none;
}
.edit-chevron {
  margin-inline-start: auto;
}
.energy-details[open] > .edit-readings .edit-chevron {
  transform: rotate(180deg);
}
.energy-details[open] {
  padding-bottom: 1rem;
}
.energy-details .facts {
  gap: 0.5rem;
}
.energy-details :deep(.fact) {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  align-items: baseline;
  gap: 0.5rem;
}
.energy-details :deep(dd) {
  text-align: end;
}
</style>
