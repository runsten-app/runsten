<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, type RouteLocationRaw } from 'vue-router'
import { useSupply } from '@/entities/charge'
import { useChargerEnergy, useStats } from '@/features/view-stats'
import { isApiError } from '@/shared/api'
import { burnedDigits, useFormat, type Bucket } from '@/shared/lib'
import { FuelPriceCredits, TileFigure } from '@/shared/ui'

// StatsTiles are the totals of the period, and the odometer at its end: each figure with what it lacks (unknown
// values, reconstructed events) and whether it is an estimate. The cost of the charges
// needs the account's currency; the entered costs no charge takes are told apart, never
// added to it (they would count a charge twice).
const props = defineProps<{ vehicle: string; from?: string; to?: string; bucket: Bucket }>()
const { t } = useI18n()
const f = useFormat()
const chargerEnergy = useChargerEnergy()
const formatSupply = useSupply()
const route = useRoute()
const { stats, isPending, error } = useStats(
  () => props.vehicle,
  () => props.from,
  () => props.to,
  () => props.bucket,
)

// A range is shown as its two bounds, at least and at most: never a midpoint.
type Tile = {
  key: string
  label: string
  value: string
  spoken?: string
  range?: { min: string; max: string }
  notes: string[]
  // A page that details the figure, over the same period.
  link?: { text: string; to: RouteLocationRaw }
}

const tiles = computed<Tile[]>(() => {
  const s = stats.value?.totals
  if (!s) return []
  const { trips: tr, charges: ch, parked: pk, odometer: odo } = s
  const note = (cond: unknown, text: string) => (cond ? [text] : [])
  return [
    {
      key: 'distance',
      label: t('stats.tile.distance'),
      value: f.distance(tr.distance_km),
      notes: note(tr.distance_unknown, t('stats.tile.distanceUnknown', tr.distance_unknown)),
    },
    // The odometer at the end of the period, and how far it went: not the trips' sum,
    // which misses those without a distance.
    {
      key: 'mileage',
      label: t('stats.tile.mileage'),
      value: f.quantity(odo.end_km, 'km'),
      notes: note(
        odo.distance_km !== null,
        t('stats.tile.mileageDriven', { distance: f.quantity(odo.distance_km, 'km') }),
      ),
    },
    {
      key: 'trips',
      label: t('stats.tile.trips'),
      value: String(tr.count),
      notes: note(tr.reconstructed, t('stats.trips.reconstructed', tr.reconstructed)),
    },
    {
      key: 'driving-time',
      label: t('stats.tile.drivingTime'),
      value: f.totalDuration(tr.driving_time_s),
      range: f.totalDurationBounds(tr.driving_time_s) ?? undefined,
      notes: note(
        tr.driving_time_unknown,
        t('stats.tile.withoutDuration', tr.driving_time_unknown),
      ),
    },
    // A plug-in hybrid has two, told with its fuel (fuelTiles).
    ...(tr.fuel
      ? []
      : [
          {
            key: 'consumption',
            label: t('stats.tile.consumption'),
            value: f.quantity(tr.consumption_kwh_per_100km, 'kWhPer100km'),
            notes: [t('stats.tile.consumptionNote')],
          },
        ]),
    {
      key: 'energy',
      label: t('stats.chart.energy.title'),
      value: chargerEnergy.value(ch),
      notes: chargerEnergy.coverage(ch),
    },
    {
      key: 'charges',
      label: t('stats.tile.charges'),
      value: String(ch.count),
      notes: [
        t('stats.charges.types', { ac: ch.by_type.ac.count, dc: ch.by_type.dc.count }),
        ...note(ch.by_type.unknown.count, t('stats.charges.typeUnknown', ch.by_type.unknown.count)),
      ],
    },
    ...(ch.supply
      ? [
          {
            key: 'supply',
            label: t('supply.inChart'),
            value: t('supply.sessions', { n: ch.supply.sessions, total: ch.count }),
            notes: formatSupply(ch.supply, stats.value?.currency),
          },
        ]
      : []),
    ...costTile(ch),
    ...drivingCostTiles(tr),
    ...fuelTiles(tr),
    ...refuelTile(s.refuels),
    {
      key: 'parked',
      label: t('stats.tile.parked'),
      value:
        pk.soc_loss_pct_per_day === null
          ? f.unknown()
          : t('stats.tile.perDay', { value: f.quantity(pk.soc_loss_pct_per_day, 'percent', 1) }),
      notes: [
        t('stats.tile.parkedNote'),
        ...note(pk.soc_loss_unknown, t('stats.tile.parkedUnknown', pk.soc_loss_unknown)),
        // The stops with the climate running, out of the rate as the short ones.
        ...note(pk.climate_left_out, t('stats.tile.parkedClimate', pk.climate_left_out)),
        // The power needs the battery's capacity, the time asleep a vehicle that tells it.
        ...note(
          pk.power_w !== null,
          t('stats.tile.parkedPower', { value: f.quantity(pk.power_w, 'W') }),
        ),
        ...note(
          pk.asleep_share !== null,
          t('stats.tile.parkedAsleep', {
            value: f.quantity(pk.asleep_share === null ? null : pk.asleep_share * 100, 'percent'),
          }),
        ),
      ],
      // Only when there is a stop to see.
      link: pk.intervals
        ? {
            text: t('stats.tile.parkedStops'),
            to: {
              name: 'parked',
              params: { vehicle: props.vehicle },
              query: { from: route.query.from, to: route.query.to },
            },
          }
        : undefined,
    },
  ]
})

function costTile(ch: NonNullable<typeof stats.value>['totals']['charges']): Tile[] {
  const currency = stats.value?.currency
  if (!currency) return []
  const note = (n: number, text: string) => (n ? [text] : [])
  // All unknown: no sum of nothing, which would read as free.
  const cost =
    ch.count && ch.cost_unknown === ch.count
      ? { text: f.unknown(), spoken: f.unknown() }
      : f.amounts(ch.cost, currency)
  return [
    {
      key: 'cost',
      label: t('stats.tile.cost'),
      value: cost.text,
      spoken: cost.spoken,
      notes: [
        t('stats.tile.costNote'),
        ...note(ch.cost_unknown, t('stats.tile.costUnknown', ch.cost_unknown)),
        ...note(ch.cost_entered, t('stats.charges.costEntered', ch.cost_entered)),
      ],
    },
  ]
}

// drivingCostTiles are what the period's trips used, each at the price of the kWh of the
// 30 days before it, and that over their distance: driving, as opposed to charging, which
// differ when a month charges and the next drives. A plug-in hybrid has no cost per
// 100 km, as it has no consumption, and its driving cost is its electricity's only.
function drivingCostTiles(tr: NonNullable<typeof stats.value>['totals']['trips']): Tile[] {
  const currency = stats.value?.currency
  if (!currency) return []
  const note = (n: number, text: string) => (n ? [text] : [])
  const per100 = f.estimate(tr.cost_per_100km, currency.code)
  // All unknown: no sum of nothing, which would read as free.
  const none = tr.count > 0 && tr.cost_unknown === tr.count
  const total = none ? { text: f.unknown(), spoken: f.unknown() } : f.amounts(tr.cost, currency)
  const bounds =
    !none && tr.cost.min_minor !== tr.cost.max_minor
      ? {
          min: f.amount(tr.cost.min_minor, currency),
          max: f.amount(tr.cost.max_minor, currency),
        }
      : undefined
  const unknown = note(tr.cost_unknown, t('stats.tile.tripCostUnknown', tr.cost_unknown))
  return [
    ...(tr.fuel
      ? []
      : [
          {
            key: 'cost-per-100km',
            label: t('stats.tile.costPer100km'),
            value: per100.text,
            spoken: per100.spoken,
            notes: [t('stats.tile.costPer100kmNote'), ...unknown],
          },
        ]),
    {
      key: 'driving-cost',
      label: t('stats.tile.drivingCost'),
      value: total.text,
      spoken: total.spoken,
      range: bounds,
      notes: tr.fuel
        ? [t('stats.tile.drivingCostElectricity'), ...unknown]
        : [t('stats.tile.drivingCostNote')],
    },
  ]
}

// fuelTiles are what a plug-in hybrid's trips burned, apart from what was put in (the
// refuels), and those driven on the battery alone, the only ones with a consumption in
// kWh. Nothing for another vehicle.
function fuelTiles(tr: NonNullable<typeof stats.value>['totals']['trips']): Tile[] {
  const fuel = tr.fuel
  if (!fuel) return []
  // All unknown: no sum of nothing, which would read as no fuel burned. Said once, with no
  // tile for the battery's trips: another make than Volvo never tells its fuel.
  const none = tr.count > 0 && fuel.unknown === tr.count
  const note = (cond: unknown, text: () => string) => (cond ? [text()] : [])
  const { count, distance_km: km, consumption_kwh_per_100km: kwh } = fuel.electric
  return [
    {
      key: 'fuel',
      label: t('stats.tile.fuel'),
      value: none ? f.unknown() : f.quantity(fuel.litres, 'l', burnedDigits(fuel.litres)),
      notes: [
        ...note(fuel.l_per_100km !== null, () =>
          t('stats.tile.fuelAverage', { value: f.quantity(fuel.l_per_100km, 'lPer100km') }),
        ),
        ...note(fuel.unknown, () => t('stats.tile.fuelUnknown', fuel.unknown)),
      ],
    },
    ...(none
      ? []
      : [
          {
            key: 'battery-alone',
            label: t('stats.tile.batteryAlone'),
            value: t('stats.tile.batteryTrips', count),
            notes: [
              ...note(km > 0, () => f.distance(km)),
              ...note(kwh !== null, () =>
                t('stats.trips.consumption', { value: f.quantity(kwh, 'kWhPer100km') }),
              ),
            ],
          },
        ]),
  ]
}

// refuelTile is a plug-in hybrid's fuel: what it cost, as entered or estimated, else what
// was put in, with what of the total is estimated, the refuels it lacks and the entered
// costs no refuel takes, never added to the sum. A total with an estimate in it is marked
// as one. Nothing for a vehicle without refuels.
function refuelTile(r: NonNullable<typeof stats.value>['totals']['refuels']): Tile[] {
  const currency = stats.value?.currency
  const orphaned = currency && r.orphaned_costs.count ? r.orphaned_costs : null
  if (!r.count && !orphaned) return []
  const litres = f.quantity(r.litres, 'l')
  const cost = currency && r.count > r.cost_unknown ? f.amounts(r.cost, currency) : null
  const estimated = currency && cost && r.cost_estimated.count ? r.cost_estimated : null
  const total =
    cost && estimated
      ? { text: `≈ ${cost.text}`, spoken: t('refuels.about', { value: cost.spoken }) }
      : cost
  const count = t('stats.refuels.count', r.count)
  const notes = [cost ? `${count} · ${litres}` : count]
  if (currency && estimated)
    notes.push(t('stats.refuels.estimated', { amount: f.amount(estimated.amount_minor, currency) }))
  // Without a currency no cost is told: none is said to lack either. The litres, told
  // when no cost is known, leave no refuel out.
  if (currency && r.cost_unknown)
    notes.push(
      cost
        ? t('stats.refuels.costUnknown', r.cost_unknown)
        : t('stats.refuels.unpriced', r.cost_unknown),
    )
  if (currency && orphaned)
    notes.push(
      t(
        'stats.refuels.orphans',
        { n: orphaned.count, amount: f.amount(orphaned.amount_minor, currency) },
        orphaned.count,
      ),
    )
  return [
    {
      key: 'refuels',
      label: t('stats.refuels.title'),
      value: total?.text ?? litres,
      spoken: total?.spoken,
      notes,
      link: orphaned ? { text: t('stats.orphansLink'), to: { name: 'settings' } } : undefined,
    },
  ]
}

// The average prices are credited when the refuels' total holds an estimate.
const estimatedFuel = computed(
  () => !!stats.value?.currency && stats.value.totals.refuels.cost_estimated.count > 0,
)

// orphans are the entered costs without a charge whose window starts in the period.
const orphans = computed(() => {
  const s = stats.value
  const o = s?.totals.charges.orphaned_costs
  if (!s?.currency || !o?.count) return ''
  return t('stats.orphans', { n: o.count, amount: f.amount(o.amount_minor, s.currency) }, o.count)
})

const errorMessage = computed(() => {
  if (isApiError(error.value, 'not_found')) return t('vehicle.notFound')
  if (isApiError(error.value, 'invalid_parameter')) return t('stats.tooMany')
  return t('stats.error')
})
</script>

<template>
  <v-alert v-if="error" type="error" variant="tonal" class="mb-4">{{ errorMessage }}</v-alert>
  <v-progress-linear v-else-if="isPending" indeterminate :aria-label="t('stats.loading')" />
  <!-- A <dl> holds div groups of dt and dd only: the notes are inside the dd. -->
  <dl v-else-if="tiles.length" class="stats-tiles tiles-rise mb-3">
    <div v-for="tile in tiles" :key="tile.key" :class="['tile', tile.key]">
      <dt class="label">{{ tile.label }}</dt>
      <dd>
        <span v-if="tile.range" class="value range">
          <span class="bound">
            <span class="caption">{{ t('common.atLeast') }}</span>{{ ' ' }}
            <TileFigure :text="tile.range.min" size="kpi" />
          </span>
          {{ ' ' }}
          <span class="bound">
            <span class="caption">{{ t('common.atMost') }}</span>{{ ' ' }}
            <TileFigure :text="tile.range.max" size="kpi" />
          </span>
        </span>
        <TileFigure
          v-else
          class="value"
          :text="tile.value"
          :spoken="tile.spoken"
          :unknown="tile.value === f.unknown()"
          size="kpi"
        />
        <details v-if="tile.key === 'supply'" class="mt-2">
          <summary class="text-primary">{{ t('energyBalance.provenance') }}</summary>
          <span v-for="n in tile.notes" :key="n" class="note d-block">{{ n }}</span>
        </details>
        <template v-else>
          <span v-for="n in tile.notes" :key="n" class="note d-block">{{ n }}</span>
        </template>
        <router-link
          v-if="tile.link"
          :to="tile.link.to"
          class="more text-primary d-inline-block mt-2"
          >{{ tile.link.text }}</router-link
        >
      </dd>
    </div>
  </dl>
  <FuelPriceCredits v-if="tiles.length && estimatedFuel" />
  <p v-if="tiles.length && orphans" class="orphans text-body-medium mb-4">
    {{ orphans }}
    <router-link :to="{ name: 'settings' }" class="text-primary">{{
      t('stats.orphansLink')
    }}</router-link>
  </p>
</template>

<style scoped>
summary {
  cursor: pointer;
  padding-block: 0.5rem;
}
.stats-tiles {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: var(--tile-gap);
}
.tile {
  padding: 20px;
  border-radius: var(--v-tile-radius);
  background: rgb(var(--v-theme-surface));
  min-width: 0;
}
@media (max-width: 959.98px) {
  .stats-tiles {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
@media (max-width: 599.98px) {
  .tile {
    padding: 16px;
    border-radius: var(--v-tile-radius-phone);
  }
}
.label {
  margin-bottom: 4px;
  font-size: 0.8125rem;
  color: rgb(var(--v-theme-text-secondary));
}
dd {
  margin: 0;
}
.range {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 20px;
}
.bound {
  display: flex;
  flex-direction: column;
}
.caption {
  font-size: 0.6875rem;
  color: rgb(var(--v-theme-text-secondary));
}
.note {
  margin-top: 6px;
  font-size: 0.75rem;
  line-height: 1.4;
  color: rgb(var(--v-theme-text-secondary));
}
</style>
