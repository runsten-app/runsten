<script setup lang="ts">
import { mdiTransmissionTower, mdiWhiteBalanceSunny, mdiHelpCircleOutline } from '@mdi/js'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useTheme } from 'vuetify'
import { useChargerEnergy, useStats, type StatsView } from '@/features/view-stats'
import { majorUnits, useFormat, type Bucket } from '@/shared/lib'
import { ChartFrame, type Series } from '@/shared/ui/chart'
import ChargePeriod from './ChargePeriod.vue'

// StatsCharts draws the intervals of the period: distance, the odometer, energy charged
// by type, consumption, the time spent driving and charging, the loss while parked, and, with the
// account's currency,
// the cost of the charges and what 100 km cost. Pressing an interval leads to its
// events, in the list of trips or of charges: the raw data behind the bar. The view
// keeps those of driving, of charging or of the costs.
const props = defineProps<{
  vehicle: string
  from?: string
  to?: string
  bucket: Bucket
  view: StatsView
  noCosts?: boolean
}>()
const { t } = useI18n()
const f = useFormat()
const chargerEnergy = useChargerEnergy()
const theme = useTheme()
const router = useRouter()
const { stats } = useStats(
  () => props.vehicle,
  () => props.from,
  () => props.to,
  () => props.bucket,
)

// The theme's colors are hex strings once computed.
function color(name: string): string {
  const c = theme.current.value.colors[name]
  return typeof c === 'string' ? c : '#000'
}
const intervals = computed(() => stats.value?.buckets ?? [])
const bucket = computed<Bucket>(() => stats.value?.bucket ?? props.bucket)
const labels = computed(() => intervals.value.map((b) => f.bucket(b.start, bucket.value)))
const intervalHeader = computed(
  () =>
    ({
      day: t('stats.bucket.dayHeader'),
      week: t('stats.bucket.weekHeader'),
      month: t('stats.bucket.monthHeader'),
    })[bucket.value],
)

// open leads to the list of an interval's events: its days, as the period filter keeps
// them, the last one the day before its end.
function open(list: 'trips' | 'charges', index: number) {
  const b = intervals.value[index]
  if (!b) return
  const lastDay = new Date(Date.parse(b.end) - 1).toISOString()
  const query = { from: f.dayKey(b.start), to: f.dayKey(lastDay) }
  return router.push({ name: list, params: { vehicle: props.vehicle }, query })
}

// peak is the largest known value and the label of its interval.
function peak(data: (number | null)[]): { value: number; at: string } | undefined {
  let best: { value: number; at: string } | undefined
  data.forEach((v, i) => {
    if (v !== null && (!best || v > best.value)) best = { value: v, at: labels.value[i] ?? '' }
  })
  return best
}

const distance = computed(() => {
  const data = intervals.value.map((b) => b.trips.distance_km)
  const series: Series[] = [
    { label: t('stats.chart.distance.series'), data, color: color('chart-1') },
  ]
  const top = peak(data)
  const total = stats.value?.totals.trips.distance_km ?? 0
  const summary =
    top && top.value > 0
      ? t('stats.chart.distance.summary', {
          total: f.quantity(total, 'km'),
          max: f.quantity(top.value, 'km'),
          at: top.at,
        })
      : t('stats.chart.distance.none')
  return { series, summary }
})

// odometer is the odometer at the end of each interval: a level, not a sum, so its axis
// follows the line rather than starting at zero. It holds over an interval without a
// trip; before the first reading it is unknown, a gap.
const odometer = computed(() => {
  const data = intervals.value.map((b) => b.odometer.end_km)
  const series: Series[] = [
    { label: t('stats.chart.odometer.series'), data, color: color('chart-1') },
  ]
  const o = stats.value?.totals.odometer
  const summary =
    o && o.start_km !== null && o.end_km !== null && o.distance_km !== null
      ? t('stats.chart.odometer.summary', {
          start: f.quantity(o.start_km, 'km'),
          end: f.quantity(o.end_km, 'km'),
          distance: f.quantity(o.distance_km, 'km'),
        })
      : t('stats.chart.odometer.none')
  return { series, summary }
})

const selectedStart = ref('')
watch(intervals, () => {
  selectedStart.value = ''
})
const deliveries = computed(() => {
  const total = stats.value?.totals.charges
  if (!total?.charger || total.supply) return null
  return {
    summary:
      t('energyBalance.delivered') +
      ' · ' +
      f.quantity(total.charger.delivered_kwh, 'kWh') +
      ' · ' +
      t('supply.sessions', { n: total.charger.sessions, total: total.count }),
    series: [
      {
        label: t('energyBalance.delivered'),
        color: color('chart-5'),
        data: intervals.value.map((b) => b.charges.charger?.delivered_kwh ?? null),
      },
    ],
  }
})
const supply = computed(() => {
  const charges = stats.value?.totals.charges
  const total = charges?.supply
  if (!total || !charges) return null
  const values = (key: 'solar_kwh' | 'grid_kwh' | 'unknown_kwh') =>
    intervals.value.map((b) => b.charges.supply?.[key] ?? null)
  const series: Series[] = [
    { label: t('supply.grid'), data: values('grid_kwh'), color: color('chart-2') },
    { label: t('supply.solar'), data: values('solar_kwh'), color: color('chart-1') },
  ]
  if (total.unknown_kwh > 0)
    series.push({
      label: t('supply.unknown'),
      data: values('unknown_kwh'),
      color: color('chart-3'),
    })
  const coverage = [
    { label: t('supply.totalCharges'), value: charges.count },
    { label: t('supply.shown'), value: total.sessions },
    { label: t('supply.notShown'), value: charges.count - total.sessions },
  ]
  const summary = coverage.map((item) => item.label + ' · ' + f.number(item.value)).join('. ')
  const chosen = intervals.value.find((b) => b.start === selectedStart.value)?.charges ?? charges
  const split = chosen.supply
  const currency = props.noCosts ? null : stats.value?.currency
  const kwh = split ? split.grid_kwh + split.solar_kwh + split.unknown_kwh : 0
  return {
    series,
    summary,
    coverage,
    split,
    count: chosen.count,
    share: split && kwh > 0 ? f.quantity((100 * split.solar_kwh) / kwh, 'percent', 1) : null,
    savings:
      currency && split?.savings_minor != null ? f.amount(split.savings_minor, currency) : null,
  }
})
function selectInterval(index: number) {
  selectedStart.value = intervals.value[index]?.start ?? ''
}

const energy = computed(() => {
  const by = (k: 'ac' | 'dc' | 'unknown') =>
    intervals.value.map((b) => chargerEnergy.amount(b.charges.by_type[k]))
  const series: Series[] = [
    { label: t('stats.chart.energy.ac'), data: by('ac'), color: color('chart-1') },
    { label: t('stats.chart.energy.dc'), data: by('dc'), color: color('chart-2') },
  ]
  const types = stats.value?.totals.charges.by_type
  // Reconstructed charges have no type: a third series, so that the bars add up.
  if (types?.unknown.count)
    series.push({
      label: t('stats.chart.energy.unknown'),
      data: by('unknown'),
      color: color('chart-3'),
    })
  const summary = chargerEnergy.summary(stats.value?.totals.charges)
  return { series, summary }
})

const consumption = computed(() => {
  const data = intervals.value.map((b) => b.trips.consumption_kwh_per_100km)
  const series: Series[] = [
    { label: t('stats.chart.consumption.series'), data, color: color('chart-1') },
  ]
  const known = data.filter((v): v is number => v !== null)
  const avg = stats.value?.totals.trips.consumption_kwh_per_100km ?? null
  const summary =
    avg !== null && known.length
      ? t('stats.chart.consumption.summary', {
          average: f.quantity(avg, 'kWhPer100km'),
          min: f.quantity(Math.min(...known), 'kWhPer100km'),
          max: f.quantity(Math.max(...known), 'kWhPer100km'),
        })
      : t('stats.chart.consumption.none')
  return { series, summary }
})
// parked is the state of charge lost per day while parked, an average over each
// interval: a gap where no loss is known. No list holds the parked time, so a press
// leads nowhere.
const parked = computed(() => {
  const data = intervals.value.map((b) => b.parked.soc_loss_pct_per_day)
  const series: Series[] = [
    { label: t('stats.chart.parked.series'), data, color: color('chart-1') },
  ]
  const average = stats.value?.totals.parked.soc_loss_pct_per_day ?? null
  const summary =
    average !== null
      ? t('stats.chart.parked.summary', { average: perDay(average) })
      : t('stats.chart.parked.none')
  return { series, summary }
})
function perDay(v: number | null): string {
  return v === null ? f.unknown() : t('stats.tile.perDay', { value: f.quantity(v, 'percent', 1) })
}

// cost stacks the lowest cost of each interval and its uncertainty, up to the highest:
// the bounds of the charges' times allow every amount between. An interval whose costs
// are all unknown has no bar, never a zero.
const cost = computed(() => {
  const currency = props.noCosts ? null : stats.value?.currency
  if (!currency) return null
  const d = currency.minor_digits
  const known = intervals.value.map(
    (b) => !b.charges.count || b.charges.cost_unknown < b.charges.count,
  )
  const values = (v: (c: { min_minor: number; max_minor: number }) => number) =>
    intervals.value.map((b, i) => (known[i] ? majorUnits(v(b.charges.cost), d) : null))
  const min = values((c) => c.min_minor)
  const series: Series[] = [
    { label: t('stats.chart.cost.min'), data: min, color: color('chart-1') },
    {
      label: t('stats.chart.cost.uncertainty'),
      data: values((c) => c.max_minor - c.min_minor),
      color: color('chart-1'),
      soft: true,
    },
  ]
  const tableSeries: Series[] = [
    { label: t('stats.chart.cost.minHeader'), data: min, color: color('chart-1') },
    {
      label: t('stats.chart.cost.maxHeader'),
      data: values((c) => c.max_minor),
      color: color('chart-4'),
    },
  ]
  const total = stats.value?.totals.charges
  // The interval with the highest possible cost.
  let top = -1
  intervals.value.forEach((b, i) => {
    const best = intervals.value[top]
    if (known[i] && b.charges.cost.max_minor > (best?.charges.cost.max_minor ?? 0)) top = i
  })
  const peak = intervals.value[top]
  let summary = t('stats.chart.cost.none')
  if (total && total.cost_unknown < total.count) {
    const sum = f.amounts(total.cost, currency).spoken
    summary = peak
      ? t('stats.chart.cost.summary', {
          total: sum,
          max: f.amounts(peak.charges.cost, currency).spoken,
          at: labels.value[top] ?? '',
        })
      : t('stats.chart.cost.total', { total: sum })
  }
  const format = (v: number | null) => (v === null ? f.unknown() : f.majorAmount(v, currency))
  return { series, tableSeries, summary, format, unit: f.currencySymbol(currency.code) }
})

// costPerDistance is what each 100 km cost, the trips of an interval each at the price
// of the kWh of the 30 days before it, as the tile of the period: a line of the lowest
// cost, banded up to the highest. A rate, not a sum: an interval without a trip of known
// cost and distance has none, nor has a plug-in hybrid.
const costPerDistance = computed(() => {
  const currency = props.noCosts ? null : stats.value?.currency
  if (!currency) return null
  const d = currency.minor_digits
  const ratios = intervals.value.map((b) => b.trips.cost_per_100km)
  const min = ratios.map((r) => (r ? majorUnits(r.min_minor, d) : null))
  const max = ratios.map((r) => (r ? majorUnits(r.max_minor, d) : null))
  const series: Series[] = [
    { label: t('stats.chart.costPerDistance.min'), data: min, color: color('chart-1') },
    {
      label: t('stats.chart.costPerDistance.range'),
      data: max,
      color: color('chart-4'),
      band: true,
    },
  ]
  const tableSeries: Series[] = [
    { label: t('stats.chart.cost.minHeader'), data: min, color: color('chart-1') },
    { label: t('stats.chart.cost.maxHeader'), data: max, color: color('chart-4') },
  ]
  const totals = stats.value?.totals
  const average = totals?.trips.cost_per_100km
  const summary = average
    ? t('stats.chart.costPerDistance.summary', {
        average: f.amounts(average, currency).spoken,
      })
    : t('stats.chart.costPerDistance.none')
  const format = (v: number | null) =>
    v === null
      ? f.unknown()
      : t('stats.chart.costPerDistance.value', { amount: f.majorAmount(v, currency) })
  return {
    series,
    tableSeries,
    summary,
    format,
    unit: t('stats.chart.costPerDistance.unit', { currency: f.currencySymbol(currency.code) }),
  }
})

// time stacks the hours spent driving and charging in each interval, each as its lowest
// and its uncertainty up to the highest: the bounds of the events' times allow every
// duration between. Parked time would dwarf both; it stays in the tiles.
const time = computed(() => {
  const hours = (s: number) => s / 3600
  type Part = { count: number; time: { min: number; max: number }; unknown: number }
  // An interval whose events all have an unknown duration has no bar, never a zero.
  const known = (p: Part) => !p.count || p.unknown < p.count
  const values = (parts: Part[], v: (t: { min: number; max: number }) => number) =>
    parts.map((p) => (known(p) ? hours(v(p.time)) : null))
  const driving = intervals.value.map((b) => ({
    count: b.trips.count,
    time: b.trips.driving_time_s,
    unknown: b.trips.driving_time_unknown,
  }))
  const charging = intervals.value.map((b) => ({
    count: b.charges.count,
    time: b.charges.charging_time_s,
    unknown: b.charges.charging_time_unknown,
  }))
  const series: Series[] = [
    {
      label: t('stats.chart.time.driving'),
      data: values(driving, (d) => d.min),
      color: color('chart-1'),
    },
    {
      label: t('stats.chart.time.drivingUncertainty'),
      data: values(driving, (d) => d.max - d.min),
      color: color('chart-1'),
      soft: true,
    },
    {
      label: t('stats.chart.time.charging'),
      data: values(charging, (d) => d.min),
      color: color('chart-2'),
    },
    {
      label: t('stats.chart.time.chargingUncertainty'),
      data: values(charging, (d) => d.max - d.min),
      color: color('chart-2'),
      soft: true,
    },
  ]
  const tableSeries: Series[] = [
    {
      label: t('stats.chart.time.drivingMin'),
      data: values(driving, (d) => d.min),
      color: color('chart-1'),
    },
    {
      label: t('stats.chart.time.drivingMax'),
      data: values(driving, (d) => d.max),
      color: color('chart-1'),
    },
    {
      label: t('stats.chart.time.chargingMin'),
      data: values(charging, (d) => d.min),
      color: color('chart-2'),
    },
    {
      label: t('stats.chart.time.chargingMax'),
      data: values(charging, (d) => d.max),
      color: color('chart-2'),
    },
  ]
  const totals = stats.value?.totals
  const summary =
    totals && totals.trips.count + totals.charges.count > 0
      ? t('stats.chart.time.summary', {
          driving: f.totalDuration(totals.trips.driving_time_s),
          charging: f.totalDuration(totals.charges.charging_time_s),
        })
      : t('stats.chart.time.none')
  const format = (v: number | null) =>
    v === null ? f.unknown() : f.totalDuration({ min: v * 3600, max: v * 3600 })
  return { series, tableSeries, summary, format }
})
</script>

<template>
  <div v-if="intervals.length" class="stats-charts">
    <ChartFrame
      v-if="view === 'driving'"
      class="distance"
      :hint="t('stats.chart.distance.hint')"
      kind="bar"
      :title="t('stats.chart.distance.title')"
      :summary="distance.summary"
      :labels
      :series="distance.series"
      unit="km"
      :interval-header="intervalHeader"
      :format="(v) => f.quantity(v, 'km')"
      @select="(i: number) => open('trips', i)"
    />
    <ChartFrame
      v-if="view === 'driving'"
      class="odometer"
      :hint="t('stats.chart.odometer.hint')"
      kind="line"
      :begin-at-zero="false"
      :title="t('stats.chart.odometer.title')"
      :summary="odometer.summary"
      :labels
      :series="odometer.series"
      unit="km"
      :interval-header="intervalHeader"
      :format="(v) => f.quantity(v, 'km')"
      @select="(i: number) => open('trips', i)"
    />
    <v-card v-if="view === 'charging' && stats && stats.totals.charges.count" class="period-card">
      <v-card-text>
        <ChargePeriod
          v-model="selectedStart"
          :stats
          :labels
          :interval-header="intervalHeader"
          :no-costs="!!noCosts"
        />
      </v-card-text>
    </v-card>
    <ChartFrame
      v-if="view === 'charging' && supply"
      class="supply"
      kind="bar"
      stacked
      :title="t('supply.title')"
      :summary="supply.summary"
      :labels
      :series="supply.series"
      unit="kWh"
      :interval-header="intervalHeader"
      :format="(v) => f.quantity(v, 'kWh', 3)"
      @select="selectInterval"
    >
      <dl class="coverage">
        <div v-for="item in supply.coverage" :key="item.label">
          <dt class="text-body-medium">{{ item.label }}</dt>
          <dd class="text-headline-small">{{ f.number(item.value) }}</dd>
        </div>
      </dl>
      <p v-if="selectedStart" class="supply-selection text-body-medium mb-2">
        {{ labels[intervals.findIndex((b) => b.start === selectedStart)] }} ·
        {{ t('supply.inChart') }} ·
        {{ t('supply.sessions', { n: supply.split?.sessions ?? 0, total: supply.count }) }}
      </p>
      <div role="status" class="supply-figures">
        <template v-if="supply.split">
          <span
            ><v-icon
              :icon="mdiWhiteBalanceSunny"
              color="chart-1"
              size="small"
              aria-hidden="true"
              class="me-1"
            />{{ t('supply.solar') }}
            <strong>{{ f.quantity(supply.split.solar_kwh, 'kWh', 3) }}</strong><template
              v-if="supply.share"
            >
              · {{ supply.share }}</template
            ></span
          >
          <span
            ><v-icon
              :icon="mdiTransmissionTower"
              color="chart-2"
              size="small"
              aria-hidden="true"
              class="me-1"
            />{{ t('supply.grid') }}
            <strong>{{ f.quantity(supply.split.grid_kwh, 'kWh', 3) }}</strong></span
          >
          <span v-if="supply.split.unknown_kwh > 0"
            ><v-icon
              :icon="mdiHelpCircleOutline"
              color="chart-3"
              size="small"
              aria-hidden="true"
              class="me-1"
            />{{ t('supply.unknown') }}
            <strong>{{ f.quantity(supply.split.unknown_kwh, 'kWh', 3) }}</strong></span
          >
          <span v-if="supply.savings"
            >{{ t('supply.savings') }}
            <strong :class="{ 'text-success': (supply.split.savings_minor ?? 0) > 0 }">{{
              supply.savings
            }}</strong></span
          >
        </template>
        <span v-else>{{ f.unknown() }}</span>
      </div>
    </ChartFrame>
    <ChartFrame
      v-if="view === 'charging' && deliveries"
      class="deliveries"
      kind="bar"
      :title="t('energyBalance.delivered')"
      :summary="deliveries.summary"
      :labels
      :series="deliveries.series"
      unit="kWh"
      :interval-header="intervalHeader"
      :format="(v) => f.quantity(v, 'kWh', 3)"
      @select="selectInterval"
    />
    <ChartFrame
      v-if="view === 'charging'"
      class="energy"
      :hint="t('stats.chart.energy.hint')"
      kind="bar"
      stacked
      :title="t('stats.chart.energy.title')"
      :summary="energy.summary"
      :labels
      :series="energy.series"
      unit="kWh"
      :interval-header="intervalHeader"
      :format="(v) => f.quantity(v, 'kWh', 2)"
      @select="(i: number) => open('charges', i)"
    />
    <ChartFrame
      v-if="view === 'driving'"
      class="consumption"
      :hint="t('stats.chart.consumption.hint')"
      kind="line"
      :title="t('stats.chart.consumption.title')"
      :summary="consumption.summary"
      :labels
      :series="consumption.series"
      unit="kWh/100 km"
      :interval-header="intervalHeader"
      :format="(v) => f.quantity(v, 'kWhPer100km')"
      @select="(i: number) => open('trips', i)"
    />
    <ChartFrame
      v-if="view === 'driving'"
      class="time"
      :hint="t('stats.chart.time.hint')"
      kind="bar"
      stacked
      :title="t('stats.chart.time.title')"
      :summary="time.summary"
      :labels
      :series="time.series"
      :table-series="time.tableSeries"
      unit="h"
      :interval-header="intervalHeader"
      :format="time.format"
      @select="(i: number) => open('trips', i)"
    />
    <ChartFrame
      v-if="view === 'charging'"
      class="parked"
      :hint="t('stats.chart.parked.hint')"
      kind="line"
      :title="t('stats.chart.parked.title')"
      :summary="parked.summary"
      :labels
      :series="parked.series"
      :unit="t('stats.chart.parked.unit')"
      :interval-header="intervalHeader"
      :format="perDay"
      :selectable="false"
    />
    <ChartFrame
      v-if="cost && (view === 'costs' || view === 'charging')"
      :class="view === 'costs' ? 'cost' : 'charge-spending'"
      :hint="t('stats.chart.cost.hint')"
      kind="bar"
      stacked
      :title="t('stats.chart.cost.title')"
      :summary="cost.summary"
      :labels
      :series="cost.series"
      :table-series="cost.tableSeries"
      :unit="cost.unit"
      :interval-header="intervalHeader"
      :format="cost.format"
      @select="(i: number) => open('charges', i)"
    />
    <ChartFrame
      v-if="costPerDistance && view === 'costs'"
      class="cost-per-distance"
      :hint="t('stats.chart.costPerDistance.hint')"
      kind="line"
      :title="t('stats.chart.costPerDistance.title')"
      :summary="costPerDistance.summary"
      :labels
      :series="costPerDistance.series"
      :table-series="costPerDistance.tableSeries"
      :unit="costPerDistance.unit"
      :interval-header="intervalHeader"
      :format="costPerDistance.format"
      @select="(i: number) => open('trips', i)"
    />
  </div>
</template>

<style scoped>
.coverage {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  padding: 0.875rem 0;
  background: rgb(var(--v-theme-surface-variant));
  border-radius: var(--v-control-radius);
  margin-bottom: 1rem;
}
.coverage > div {
  padding-inline: clamp(0.375rem, 1.6vw, 1.25rem);
  display: flex;
  flex-direction: column-reverse;
  justify-content: flex-end;
  text-align: center;
  overflow-wrap: anywhere;
}
.coverage > div + div {
  border-inline-start: 1px solid rgb(var(--v-theme-line));
}
.coverage dd {
  margin: 0;
  font-variant-numeric: tabular-nums;
}
.coverage dt {
  color: rgb(var(--v-theme-text-secondary));
}
.period-card,
.deliveries,
.supply {
  grid-column: 1/-1;
}
.supply-figures {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem 1.5rem;
  margin-bottom: 0.75rem;
  font-variant-numeric: tabular-nums;
}

.stats-charts {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--tile-gap);
}
@media (max-width: 959.98px) {
  .stats-charts {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
