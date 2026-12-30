<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useTheme } from 'vuetify'
import type {
  CapacityEstimate,
  CapacityMonth,
  CapacityQuartiles,
  RangeAtFull,
} from '@/entities/battery'
import { AxisToggle, useBattery, useCapacityAxis } from '@/features/view-battery'
import { useFormat } from '@/shared/lib'
import { ChartFrame, type Point, type Series } from '@/shared/ui/chart'

// Monthly medians follow the same basis as the gauge. Individual estimates stay
// available separately, including those outside the current calculation.
const props = defineProps<{ vehicle: string }>()
const { t } = useI18n()
const f = useFormat()
const theme = useTheme()
const router = useRouter()
const { battery } = useBattery(() => props.vehicle)
const { axis } = useCapacityAxis()
// A bookmarked mileage view opens the details. Switching back to date keeps focus in them.
const expanded = ref(axis.value === 'odometer')
watch(axis, (value) => {
  if (value === 'odometer') expanded.value = true
})
function toggleDetails(event: Event) {
  if (event.target instanceof HTMLDetailsElement) expanded.value = event.target.open
}

// The theme's colors are hex strings once computed.
function color(name: string): string {
  const c = theme.current.value.colors[name]
  return typeof c === 'string' ? c : '#000'
}

const months = computed(() => battery.value?.months ?? [])
// A month is named by its start, as the statistics name their intervals.
const labels = computed(() => months.value.map((m) => f.bucket(m.start, 'month')))
const monthX = (start: string) => Date.parse(start)
const withCapacity = (m: CapacityMonth): m is CapacityMonth & { capacity: CapacityQuartiles } =>
  !!m.capacity
const withRange = (m: CapacityMonth): m is CapacityMonth & { range_at_full: RangeAtFull } =>
  !!m.range_at_full

const withHealth = (m: CapacityMonth): m is CapacityMonth & { vendor_health_pct: number } =>
  m.vendor_health_pct !== null

// yBounds follows what the chart draws, the reference included, with 5 % of margin,
// rounded to the axis's step and outwards: a level near 75 on an axis from zero reads
// flat, and the fall of the estimate is the point of the page (the statistics' sums
// keep their zero). The holes count for nothing.
function yBounds(
  values: (number | null)[],
  step: number,
): { min: number; max: number } | undefined {
  const known = values.filter((v): v is number => v !== null)
  if (!known.length) return undefined
  const lo = Math.min(...known)
  const hi = Math.max(...known)
  const margin = (hi - lo || hi) * 0.05
  return {
    min: Math.floor((lo - margin) / step) * step,
    max: Math.ceil((hi + margin) / step) * step,
  }
}

// The x axis never leaves the history: from the first month's start to the last one's
// end, never a "nice" number beyond them, and never the years around nothing.
const monthExtent = computed(() => {
  const ms = months.value
  const first = ms[0]
  const last = ms.at(-1)
  if (!first || !last) return undefined
  return { min: monthX(first.start), max: monthX(last.end) }
})

// One label per month at most: a linear axis would graduate anywhere in a month, and
// the same month twice. More months than fit: one in N.
const monthTicks = computed(() => {
  const ms = months.value
  if (!ms.length) return undefined
  const every = Math.max(1, Math.ceil(ms.length / 8))
  return ms.filter((_, i) => i % every === 0).map((m) => monthX(m.start))
})

// plotted is the estimate behind each point of a source's series, in draw order: a
// press's index leads to the charge of the point. By mileage, an estimate without an
// odometer cannot sit on the axis: it is left out, and the summary says so.
function plotted(source: CapacityEstimate['source']) {
  const b = battery.value
  if (!b) return { estimates: [] as CapacityEstimate[], points: [] as Point[] }
  const keep = b.estimates.filter(
    (e) => e.source === source && (axis.value === 'date' || e.odometer_km !== null),
  )
  return {
    estimates: keep,
    points: keep.map((e) => ({
      x: axis.value === 'odometer' ? (e.odometer_km ?? 0) : Date.parse(e.at),
      y: e.capacity_kwh,
    })),
  }
}

const referenceLabel = computed(() => {
  const ref = battery.value?.reference
  return ref ? [t('battery.tile.reference'), f.quantity(ref.capacity_kwh, 'kWh')].join(' · ') : ''
})

const trend = computed(() => {
  const ms = months.value
  const ref = battery.value?.reference?.capacity_kwh
  const values = ms.map(({ capacity }) =>
    capacity ? (ref ? (capacity.capacity_kwh / ref) * 100 : capacity.capacity_kwh) : null,
  )
  const format = (v: number | null) => (ref ? f.quantity(v, 'percent', 1) : f.quantity(v, 'kWh'))
  const series: Series[] = [
    {
      label: ref ? t('battery.tile.remaining') : t('battery.chart.capacity.median'),
      data: values,
      markers: true,
      color: color('chart-1'),
    },
  ]
  if (ref)
    series.push({
      label: referenceLabel.value,
      data: ms.map(() => 100),
      color: color('chart-3'),
      dashed: true,
    })
  const last = values.findLastIndex((v) => v !== null)
  const tableSeries: Series[] = [
    ...series.slice(0, 1),
    ...(ref
      ? [
          {
            label: t('battery.tile.capacity'),
            data: ms.map((m) => m.capacity?.capacity_kwh ?? null),
            color: color('chart-1'),
            format: (v: number | null) => f.quantity(v, 'kWh'),
          },
        ]
      : []),
    {
      label: t('battery.chart.header.estimates'),
      data: ms.map((m) => m.capacity?.estimates ?? 0),
      color: color('chart-3'),
      format: (v: number | null) => (v === null ? f.unknown() : f.number(v)),
    },
  ]
  const readout = ms.map(({ capacity: c }, i) => {
    return {
      month: labels.value[i],
      value: format(values[i] ?? null),
      extra: c
        ? [
            ...(ref ? [f.quantity(c.capacity_kwh, 'kWh')] : []),
            t('battery.chart.capacity.count', { n: c.estimates }, c.estimates),
          ].join(' · ')
        : '',
    }
  })
  return {
    series,
    format,
    tableSeries,
    readout,
    unit: ref ? '%' : 'kWh',
    y: yBounds(ref ? [...values, 100] : values, 1),
    last,
  }
})

const sourceLabels = computed(() => ({
  power: t('battery.chart.capacity.fromPower'),
  billed: t('battery.chart.capacity.fromBilled'),
  rated: t('battery.chart.capacity.fromRated'),
}))

// The list also reaches charges without a mileage. Only render the full history on demand.
const listId = useId()
const showEstimates = ref(false)
function toggleEstimates(event: Event) {
  if (event.target instanceof HTMLDetailsElement) showEstimates.value = event.target.open
}
const estimates = computed(() => battery.value?.estimates.toReversed() ?? [])
function status(estimate: CapacityEstimate) {
  return estimate.in_current ? t('battery.session.current') : t('battery.session.kept')
}
function chargeRoute(estimate: CapacityEstimate) {
  return { name: 'charge', params: { vehicle: props.vehicle, id: estimate.charge } }
}

const capacity = computed(() => {
  const b = battery.value
  if (!b) return null
  const byDate = axis.value === 'date'
  const power = plotted('power')
  const billed = plotted('billed')
  const rated = plotted('rated')
  // The points the median rests on take its color: the rated ones once they are the
  // basis, the power ones otherwise.
  const ratedBasis = b.basis === 'rated'
  const sources = [
    {
      ...power,
      label: sourceLabels.value.power,
      color: color(ratedBasis ? 'chart-5' : 'chart-1'),
    },
    { ...billed, label: sourceLabels.value.billed, color: color('chart-2') },
    {
      ...rated,
      label: sourceLabels.value.rated,
      color: color(ratedBasis ? 'chart-1' : 'chart-5'),
    },
  ].filter((source) => source.points.length)
  const series: Series[] = sources.map(({ label, color, points, estimates }) => ({
    label,
    color,
    scatter: true,
    data: points.map((point, i) => ({
      ...point,
      tip: [
        byDate ? f.day(new Date(point.x).toISOString()) : f.quantity(point.x, 'km'),
        f.quantity(point.y, 'kWh'),
        label,
        ...(estimates[i] ? [status(estimates[i])] : []),
      ],
    })),
  }))
  // The reference spans what is drawn, on either axis: what the estimates are compared
  // with, dashed because it is not data of its own.
  const points = [...power.points, ...billed.points, ...rated.points]
  const xs = points.map((p) => p.x)
  if (b.reference && xs.length) {
    series.push({
      label: referenceLabel.value,
      data: [
        { x: Math.min(...xs), y: b.reference.capacity_kwh },
        { x: Math.max(...xs), y: b.reference.capacity_kwh },
      ],
      color: color('chart-3'),
      dashed: true,
    })
  }
  // The table gives the months, not the points one by one: the figures behind the chart.
  const tableSeries: Series[] = [
    {
      label: t('battery.chart.header.median'),
      data: b.months.map((m) => m.capacity?.capacity_kwh ?? null),
      color: color('chart-1'),
    },
    {
      label: t('battery.chart.header.q1'),
      data: b.months.map((m) => m.capacity?.q1_kwh ?? null),
      color: color('chart-4'),
    },
    {
      label: t('battery.chart.header.q3'),
      data: b.months.map((m) => m.capacity?.q3_kwh ?? null),
      color: color('chart-4'),
    },
    {
      label: t('battery.chart.header.estimates'),
      data: b.months.map((m) => m.capacity?.estimates ?? 0),
      color: color('chart-3'),
      format: (v) => (v === null ? f.unknown() : f.number(v)),
    },
  ]
  const summary = byDate ? capacitySummary(b.months) : odometerSummary(b, [power, billed, rated])
  // The y axis follows the estimates and the reference, never zero, which
  // would flatten the very fall the page exists to show.
  const drawn = points.length > 0
  const values = points.map((p) => p.y)
  if (b.reference && xs.length) values.push(b.reference.capacity_kwh)
  return {
    series,
    tableSeries,
    summary,
    sources,
    drawn,
    y: yBounds(values, 1),
  }
})

// capacitySummary is the medians of the first and last month with one, for a screen
// reader: the trend at a glance.
function capacitySummary(ms: CapacityMonth[]): string {
  const drawn = ms.filter(withCapacity)
  const first = drawn[0]
  const last = drawn.at(-1)
  if (first && last && first !== last) {
    return t('battery.chart.capacity.summary', {
      first: f.quantity(first.capacity.capacity_kwh, 'kWh'),
      firstAt: f.bucket(first.start, 'month'),
      last: f.quantity(last.capacity.capacity_kwh, 'kWh'),
      lastAt: f.bucket(last.start, 'month'),
    })
  }
  if (first) {
    return t('battery.chart.capacity.one', {
      value: f.quantity(first.capacity.capacity_kwh, 'kWh'),
      at: f.bucket(first.start, 'month'),
    })
  }
  return t('battery.chart.capacity.none')
}

function odometerSummary(
  b: NonNullable<typeof battery.value>,
  sources: { estimates: CapacityEstimate[] }[],
): string {
  // Left to right on the axis: the billed estimate of one charge may sit before the
  // later power ones, whatever the order the API lists them in.
  const drawn = sources
    .flatMap((s) => s.estimates)
    .sort((a, e) => (a.odometer_km ?? 0) - (e.odometer_km ?? 0))
  const first = drawn[0]
  const last = drawn.at(-1)
  if (!first) return t('battery.chart.capacity.noOdometer')
  const at = (e: CapacityEstimate) => ({
    value: f.quantity(e.capacity_kwh, 'kWh'),
    km: f.quantity(e.odometer_km, 'km'),
  })
  const firstAt = at(first)
  let summary =
    first === last
      ? t('battery.chart.capacity.odometerOne', firstAt)
      : t('battery.chart.capacity.odometerSummary', {
          first: firstAt.value,
          firstKm: firstAt.km,
          last: at(last ?? first).value,
          lastKm: at(last ?? first).km,
        })
  // The estimates the axis cannot place are left out, never guessed at zero.
  const hidden = b.estimates.length - drawn.length
  if (hidden > 0) summary = `${summary} ${t('battery.chart.capacity.hidden', hidden)}`
  return summary
}

// The vendor's own state of health, per month: its own figure, shown apart from the
// estimates and never mixed with them. The y axis is the percentage it is told in, capped
// at 100.
const health = computed(() => {
  const b = battery.value
  if (!b) return null
  const drawn = b.months.filter(withHealth)
  if (!drawn.length) return null
  const series: Series[] = [
    {
      label: t('battery.chart.health.series'),
      data: b.months.map((m) => ({ x: monthX(m.start), y: m.vendor_health_pct })),
      color: color('chart-1'),
    },
  ]
  const tableSeries: Series[] = [
    {
      label: t('battery.chart.health.series'),
      data: b.months.map((m) => m.vendor_health_pct),
      color: color('chart-1'),
    },
  ]
  const first = drawn[0]
  const last = drawn.at(-1)
  const at = (m: CapacityMonth) => f.bucket(m.start, 'month')
  const pct = (v: number) => f.quantity(v, 'percent', 1)
  let summary = t('battery.chart.health.none')
  if (first && last && first !== last) {
    summary = t('battery.chart.health.summary', {
      first: pct(first.vendor_health_pct),
      firstAt: at(first),
      last: pct(last.vendor_health_pct),
      lastAt: at(last),
    })
  } else if (first) {
    summary = t('battery.chart.health.one', { value: pct(first.vendor_health_pct), at: at(first) })
  }
  const y = yBounds(
    drawn.map((m) => m.vendor_health_pct),
    1,
  )
  return { series, tableSeries, summary, y: y && { min: y.min, max: Math.min(y.max, 100) } }
})

// tellsRated is whether the vehicle tells a rated range: its range at a full charge is
// then a conversion of its usable charge, which follows the battery, not the season.
const tellsRated = computed(() => {
  const b = battery.value
  if (!b) return false
  return (
    b.rated_efficiency !== null ||
    b.excluded.no_efficiency + b.excluded.low_soc > 0 ||
    b.estimates.some((e) => e.source === 'rated')
  )
})

const rangeAtFull = computed(() => {
  const b = battery.value
  if (!b) return null
  const series: Series[] = [
    {
      label: t('battery.chart.range.series'),
      data: b.months.map((m) => ({ x: monthX(m.start), y: m.range_at_full?.median_km ?? null })),
      color: color('chart-1'),
    },
  ]
  const tableSeries: Series[] = [
    {
      label: t('battery.chart.header.median'),
      data: b.months.map((m) => m.range_at_full?.median_km ?? null),
      color: color('chart-1'),
    },
    {
      label: t('battery.chart.header.trips'),
      data: b.months.map((m) => m.range_at_full?.readings ?? 0),
      color: color('chart-3'),
      format: (v) => (v === null ? f.unknown() : f.number(v)),
    },
  ]
  const drawn = b.months.filter(withRange)
  const first = drawn[0]
  const last = drawn.at(-1)
  let summary = t('battery.chart.range.none')
  if (first && last && first !== last) {
    summary = t('battery.chart.range.summary', {
      first: f.quantity(first.range_at_full.median_km, 'km'),
      firstAt: f.bucket(first.start, 'month'),
      last: f.quantity(last.range_at_full.median_km, 'km'),
      lastAt: f.bucket(last.start, 'month'),
    })
  } else if (first) {
    summary = t('battery.chart.range.one', {
      value: f.quantity(first.range_at_full.median_km, 'km'),
      at: f.bucket(first.start, 'month'),
    })
  }
  return {
    series,
    tableSeries,
    summary,
    drawn: drawn.length > 0,
    y: yBounds(
      drawn.map((m) => m.range_at_full.median_km),
      10,
    ),
  }
})

// The x axis is linear: milliseconds for the dates, kilometers for the mileage. The
// ticks are Intl's, as the rest of the interface: no date adapter, no dependency.
const monthAt = (v: number) => f.bucket(new Date(v).toISOString(), 'month')
const formatX = computed(() =>
  axis.value === 'odometer' ? (v: number) => f.quantity(v, 'km') : monthAt,
)

// A press on a point of the capacity leads to its charge; the lines are not points, and
// the mileage axis leaves out what has no odometer.
function openCharge(dataset: number, index: number) {
  const c = capacity.value
  if (!c) return
  const estimate = c.sources[dataset]?.estimates[index]
  if (!estimate) return
  return router.push(chargeRoute(estimate))
}
</script>

<template>
  <div v-if="months.length" class="battery-charts d-flex flex-column ga-3">
    <ChartFrame
      v-if="capacity"
      class="trend"
      kind="line"
      :title="t('battery.chart.capacity.trend')"
      :summary="capacitySummary(months)"
      :labels
      :series="trend.series"
      :unit="trend.unit"
      :interval-header="t('battery.chart.header.month')"
      :format="trend.format"
      :table-series="trend.tableSeries"
      :y-min="trend.y?.min"
      :y-max="trend.y?.max"
      :begin-at-zero="false"
      :selectable="false"
      :empty="trend.last >= 0 ? undefined : capacitySummary(months)"
    >
      <template #readout="{ index }">
        <div class="readout mb-3 d-flex align-center flex-wrap ga-2">
          <span
            >{{ t('battery.chart.capacity.median') }} ·
            {{ trend.readout[index ?? trend.last]?.month }}</span
          >
          <strong class="text-primary">{{ trend.readout[index ?? trend.last]?.value }}</strong>
          <span class="text-medium-emphasis">{{ trend.readout[index ?? trend.last]?.extra }}</span>
        </div>
      </template>
    </ChartFrame>
    <details
      v-if="battery?.estimates.length"
      :key="vehicle"
      :open="expanded"
      @toggle="toggleDetails"
    >
      <summary>{{ t('battery.chart.capacity.calculation') }}</summary>
      <div class="px-5 text-body-medium text-medium-emphasis">
        <p v-if="battery.current && battery.reference" class="text-high-emphasis mb-2">
          {{
            t('battery.chart.capacity.formula', {
              value: f.quantity(battery.current.capacity_kwh, 'kWh'),
              ref: f.quantity(battery.reference.capacity_kwh, 'kWh'),
              pct: f.quantity(
                Math.round((battery.current.capacity_kwh / battery.reference.capacity_kwh) * 100),
                'percent',
              ),
            })
          }}
        </p>
        <p v-if="battery.current">
          {{ t('battery.tile.window', { n: battery.current.estimates }) }} ·
          {{ f.quantity(battery.current.capacity_kwh, 'kWh') }} ({{
            t('battery.tile.between', {
              q1: f.quantity(battery.current.q1_kwh, 'kWh'),
              q3: f.quantity(battery.current.q3_kwh, 'kWh'),
            })
          }})
        </p>
        <p v-if="battery.basis === 'rated'">{{ t('battery.tile.ratedBasis') }}</p>
        <p v-if="battery.rated_efficiency">
          {{
            t('battery.tile.efficiency', {
              value: f.quantity(battery.rated_efficiency.kwh_per_km * 100, 'kWhPer100km'),
              n: battery.rated_efficiency.charges,
            })
          }}
        </p>
      </div>
      <ChartFrame
        v-if="capacity"
        class="capacity"
        kind="line"
        :hint="t('battery.chart.capacity.hint')"
        :title="t('battery.chart.capacity.charges')"
        :summary="capacity.summary"
        :labels
        :series="capacity.series"
        :table-series="capacity.tableSeries"
        unit="kWh"
        :interval-header="t('battery.chart.header.month')"
        :format="(v: number | null) => f.quantity(v, 'kWh')"
        :format-x="formatX"
        :x-min="axis === 'date' ? monthExtent?.min : undefined"
        :x-max="axis === 'date' ? monthExtent?.max : undefined"
        :x-ticks="axis === 'date' ? monthTicks : undefined"
        :y-min="capacity.y?.min"
        :y-max="capacity.y?.max"
        :begin-at-zero="false"
        :empty="capacity.drawn ? undefined : capacity.summary"
        nearest
        @select="(index: number, dataset: number) => openCharge(dataset, index)"
      >
        <template #actions><AxisToggle /></template>
      </ChartFrame>
      <details class="estimates" @toggle="toggleEstimates">
        <summary>
          {{ t('battery.chart.capacity.allEstimates') }} · {{ f.number(battery.estimates.length) }}
        </summary>
        <ul v-if="showEstimates" class="px-5 pb-3">
          <li v-for="(e, i) in estimates" :key="e.charge + e.source" class="py-3">
            <RouterLink :to="chargeRoute(e)" :aria-describedby="listId + i" class="text-primary">
              <time :datetime="e.at">{{ f.time(e.at) }}</time> ·
              {{ f.quantity(e.capacity_kwh, 'kWh') }}
            </RouterLink>
            <div :id="listId + i" class="text-body-small">
              {{ sourceLabels[e.source] }} · {{ status(e) }}
              <span v-if="e.odometer_km !== null"> · {{ f.quantity(e.odometer_km, 'km') }}</span>
            </div>
          </li>
        </ul>
      </details>
    </details>
    <!-- The maker's own state of health, for a vehicle that reports it: apart from the
         estimates, which it neither confirms nor corrects. -->
    <ChartFrame
      v-if="health"
      class="health"
      kind="line"
      :hint="t('battery.chart.health.hint')"
      :title="t('battery.chart.health.title')"
      :summary="health.summary"
      :labels
      :series="health.series"
      :table-series="health.tableSeries"
      unit="%"
      :interval-header="t('battery.chart.header.month')"
      :format="(v: number | null) => f.quantity(v, 'percent', 1)"
      :format-x="monthAt"
      :x-min="monthExtent?.min"
      :x-max="monthExtent?.max"
      :x-ticks="monthTicks"
      :y-min="health.y?.min"
      :y-max="health.y?.max"
      :begin-at-zero="false"
      :selectable="false"
    />
    <!-- The vehicle's own forecast, which follows the season and the driving: shown
         apart, never a measure of the battery. A rated range is a conversion of the
         usable charge, which the hint says. -->
    <ChartFrame
      v-if="rangeAtFull"
      class="range"
      kind="line"
      :hint="tellsRated ? t('battery.chart.range.hintRated') : t('battery.chart.range.hint')"
      :title="t('battery.chart.range.title')"
      :summary="rangeAtFull.summary"
      :labels
      :series="rangeAtFull.series"
      :table-series="rangeAtFull.tableSeries"
      unit="km"
      :interval-header="t('battery.chart.header.month')"
      :format="(v: number | null) => f.quantity(v, 'km')"
      :format-x="monthAt"
      :x-min="monthExtent?.min"
      :x-max="monthExtent?.max"
      :x-ticks="monthTicks"
      :y-min="rangeAtFull.y?.min"
      :y-max="rangeAtFull.y?.max"
      :begin-at-zero="false"
      :empty="rangeAtFull.drawn ? undefined : rangeAtFull.summary"
      :selectable="false"
    />
  </div>
</template>

<style scoped>
details {
  background: rgb(var(--v-theme-surface));
  border-radius: var(--v-tile-radius);
}
summary {
  padding: 18px 20px;
  cursor: pointer;
  font-weight: 500;
}
.estimates ul {
  list-style: none;
}
.estimates li {
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.readout strong {
  font-size: 1.2rem;
}
summary::marker {
  color: rgb(var(--v-theme-primary));
}
</style>
