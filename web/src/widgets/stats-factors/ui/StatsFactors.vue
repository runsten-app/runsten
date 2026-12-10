<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ConsumptionFactor, ConsumptionFactors } from '@/entities/stats'
import { useConsumptionFactors } from '@/features/view-stats'
import { useFormat } from '@/shared/lib'
import { LevelBar } from '@/shared/ui'

// StatsFactors tells what weighed on the period's consumption, against the vehicle's
// usual conditions: from its usual consumption, each factor's cost or gain with its 90 %
// interval, then the rest, down to the period's consumption, which they add up to. A
// factor the vehicle does not tell, or whose trips do not vary enough, says so: it stays
// in the rest. Trip length and speed move together (short trips are slow): when they
// offset each other, they are one line, with their joint interval. Below the trips the
// fit or the period needs, it says how many it has. A plug-in hybrid has no
// consumption, and no card. It follows the period, whatever its split.
const props = defineProps<{ vehicle: string; from?: string; to?: string }>()
const { t } = useI18n()
const f = useFormat()
const { factors, error } = useConsumptionFactors(
  () => props.vehicle,
  () => props.from,
  () => props.to,
)
const guide = new URL('https://runsten.app/docs/guide/statistics#what-weighed-on-the-consumption')

type Effect = { effect: number; low: number; high: number; significant: boolean }
// A line of the explanation: a factor, two together, or the rest (no interval).
type Line = {
  key: string
  label: string
  notes: string[]
  effect?: Effect
  // A factor without an effect says why instead.
  why?: string
}
// Shown, a line with an effect has its figure, its interval, and its bar: a cost, a gain,
// or none to see (its interval holds zero).
type ShownLine = Line & {
  figure?: string
  interval?: string
  tone?: 'cost' | 'gain' | 'none'
  // The interval holds zero: no visible effect, said.
  noEffect?: boolean
  bar?: { insetInlineStart: string; inlineSize: string }
  whisker?: { insetInlineStart: string; inlineSize: string }
}

const kwh = (v: number) => f.signedQuantity(v, 'kWhPer100km')
// zero is what reads 0.0: neither a cost nor a gain, whatever its sign underneath.
const zero = (v: number) => kwh(v) === kwh(0)
// trips counts usable trips, the number written in the reader's language.
const trips = (n: number) => t('stats.factors.usedTrips', { n: f.number(n) }, n)
const effectOf = (x: {
  effect_kwh_per_100km: number | null
  low_kwh_per_100km: number | null
  high_kwh_per_100km: number | null
  significant: boolean
}): Effect | undefined =>
  x.effect_kwh_per_100km === null || x.low_kwh_per_100km === null || x.high_kwh_per_100km === null
    ? undefined
    : {
        effect: x.effect_kwh_per_100km,
        low: x.low_kwh_per_100km,
        high: x.high_kwh_per_100km,
        significant: x.significant,
      }

function label(factor: ConsumptionFactor['factor']): string {
  switch (factor) {
    case 'cold':
      return t('stats.factors.cold')
    case 'heat':
      return t('stats.factors.heat')
    case 'trip_length':
      return t('stats.factors.tripLength')
    case 'speed':
      return t('stats.factors.speed')
  }
}

// condition is the period's mean of the factor against the usual one, in its unit.
function condition(x: ConsumptionFactor): string | undefined {
  if (x.period_mean === null || x.usual_mean === null) return undefined
  if (x.unit === 'km')
    return t('stats.factors.meanTripLength', {
      period: f.quantity(x.period_mean, 'km'),
      usual: f.quantity(x.usual_mean, 'km'),
    })
  if (x.unit === 'celsius')
    return t('stats.factors.meanTemperature', {
      period: f.quantity(x.period_mean, 'celsius'),
      usual: f.quantity(x.usual_mean, 'celsius'),
    })
  return t('stats.factors.meanSpeed', {
    period: f.quantity(x.period_mean, 'kmh'),
    usual: f.quantity(x.usual_mean, 'kmh'),
  })
}

function variety(factor: ConsumptionFactor['factor']): string {
  switch (factor) {
    case 'cold':
      return t('stats.factors.variety.cold')
    case 'heat':
      return t('stats.factors.variety.heat')
    case 'trip_length':
      return t('stats.factors.variety.tripLength')
    case 'speed':
      return t('stats.factors.variety.speed')
  }
}

function factorLine(x: ConsumptionFactor): Line {
  const c = condition(x)
  const effect = x.status === 'ok' ? effectOf(x) : undefined
  return {
    key: x.factor,
    label: label(x.factor),
    notes: c && effect ? [c] : [],
    effect,
    why:
      x.status === 'not_told'
        ? t('stats.factors.notToldOne')
        : x.status === 'not_enough_variety'
          ? variety(x.factor)
          : undefined,
  }
}

function linesOf(r: ConsumptionFactors): Line[] {
  const by = Object.fromEntries(r.factors.map((x) => [x.factor, x])) as Partial<
    Record<ConsumptionFactor['factor'], ConsumptionFactor>
  >
  const lines: Line[] = []
  // The outside temperature untold: one line for both, not the same sentence twice.
  if (by.cold?.status === 'not_told' && by.heat?.status === 'not_told') {
    lines.push({
      key: 'temperature',
      label: t('stats.factors.temperature'),
      notes: [],
      why: t('stats.factors.notTold'),
    })
  } else {
    const cold = by.cold && factorLine(by.cold)
    const heat = by.heat && factorLine(by.heat)
    // Both rest on the mean outside temperature: told once, under the cold.
    if (cold?.notes.length && heat) heat.notes = []
    for (const l of [cold, heat]) if (l) lines.push(l)
  }
  const both = r.trip_length_and_speed
  const length = by.trip_length
  const speed = by.speed
  if (both?.offset && length && speed) {
    const notes = [
      condition(length),
      condition(speed),
      // Offsetting each other, as shown: neither reads 0.0.
      zero(length.effect_kwh_per_100km ?? 0) || zero(speed.effect_kwh_per_100km ?? 0)
        ? t('stats.factors.apart', {
            tripLength: kwh(length.effect_kwh_per_100km ?? 0),
            speed: kwh(speed.effect_kwh_per_100km ?? 0),
          })
        : t('stats.factors.offset', {
            tripLength: kwh(length.effect_kwh_per_100km ?? 0),
            speed: kwh(speed.effect_kwh_per_100km ?? 0),
          }),
    ].filter((n): n is string => !!n)
    lines.push({
      key: 'trip-length-and-speed',
      label: t('stats.factors.tripLengthAndSpeed'),
      notes,
      effect: effectOf(both),
    })
  } else {
    for (const x of [length, speed]) if (x) lines.push(factorLine(x))
  }
  if (r.rest_kwh_per_100km !== null)
    lines.push({
      key: 'rest',
      label: t('stats.factors.rest'),
      notes: [t('stats.factors.restNote')],
      effect: {
        effect: r.rest_kwh_per_100km,
        low: r.rest_kwh_per_100km,
        high: r.rest_kwh_per_100km,
        significant: true,
      },
    })
  return lines
}

// history tells the day the fit's window starts, when the history the account sees
// starts it later than 24 months before the period's end: the fit reads nothing earlier.
function history(r: ConsumptionFactors): string | undefined {
  const window = new Date(r.fit.to)
  window.setUTCMonth(window.getUTCMonth() - 24)
  if (Date.parse(r.fit.from) <= window.getTime()) return undefined
  return t('stats.factors.history', { day: f.day(r.fit.from) })
}

const view = computed(() => {
  const r = factors.value
  if (!r || r.status === 'no_consumption') return null
  if (r.status === 'not_enough_trips')
    return {
      status: r.status,
      text: t('stats.factors.notEnoughTrips', {
        have: f.number(r.fit.trips),
        need: f.number(r.fit.min_trips),
      }),
      level: r.fit.min_trips ? (r.fit.trips / r.fit.min_trips) * 100 : 0,
      history: history(r),
    }
  if (r.status === 'not_enough_trips_in_period')
    return {
      status: r.status,
      text: t('stats.factors.notEnoughTripsInPeriod', {
        trips: trips(r.period.trips),
        distance: f.distance(r.period.distance_km),
        needTrips: trips(r.period.min_trips),
        needDistance: f.quantity(r.period.min_km, 'km'),
      }),
    }
  const lines = linesOf(r)
  // One scale for every bar, zero in the middle: the widest interval reaches an end.
  const scale = Math.max(
    ...lines.flatMap((l) => (l.effect ? [Math.abs(l.effect.low), Math.abs(l.effect.high)] : [])),
    Number.EPSILON,
  )
  const at = (v: number) => 50 + (v / scale) * 50
  const used = trips(r.period.trips)
  const fit = t('stats.factors.fitTrips', { n: f.number(r.fit.trips) }, r.fit.trips)
  return {
    status: r.status,
    usual: f.quantity(r.usual_kwh_per_100km, 'kWhPer100km'),
    actual: f.quantity(r.actual_kwh_per_100km, 'kWhPer100km'),
    lines: lines.map((l): ShownLine => {
      const e = l.effect
      if (!e) return l
      return {
        ...l,
        figure: kwh(e.effect),
        // One value said once: an interval whose ends read alike tells nothing more.
        interval:
          kwh(e.low) === kwh(e.high)
            ? undefined
            : t('stats.factors.interval', {
                low: f.signedQuantity(e.low, 'kWhPer100km', false),
                high: kwh(e.high),
              }),
        tone: !e.significant || zero(e.effect) ? 'none' : e.effect > 0 ? 'cost' : 'gain',
        noEffect: !e.significant,
        bar: {
          insetInlineStart: `${Math.min(at(0), at(e.effect))}%`,
          inlineSize: `${Math.abs(at(e.effect) - at(0))}%`,
        },
        whisker:
          e.low === e.high
            ? undefined
            : { insetInlineStart: `${at(e.low)}%`, inlineSize: `${at(e.high) - at(e.low)}%` },
      }
    }),
    history: history(r),
    basis:
      r.period.trips === r.period.trips_total
        ? t('stats.factors.basisAll', { used, fit })
        : t('stats.factors.basis', { used, total: f.number(r.period.trips_total), fit }),
  }
})
</script>

<template>
  <v-alert v-if="error" type="error" variant="tonal" class="stats-factors-error mt-3">
    {{ t('stats.factors.error') }}
  </v-alert>
  <v-card v-else-if="view" class="stats-factors mt-3">
    <v-card-title tag="h2">{{ t('stats.factors.title') }}</v-card-title>
    <v-card-text>
      <!-- Not a v-card-subtitle: it cuts a long line short on a phone. -->
      <p class="hint text-body-small text-medium-emphasis mb-3">
        {{ t('stats.factors.hint') }}
        <a :href="guide.href" target="_blank" rel="noreferrer" class="guide text-primary">{{
          t('stats.factors.how')
        }}</a>
      </p>
      <template v-if="view.status === 'not_enough_trips'">
        <p class="not-enough text-body-medium mb-2">{{ view.text }}</p>
        <LevelBar :value="view.level ?? 0" :label="t('stats.factors.notEnoughTripsLabel')" />
        <p class="usable text-body-small text-medium-emphasis mt-2 mb-0">
          {{ t('stats.factors.usable') }}
        </p>
        <p v-if="view.history" class="history text-body-small text-medium-emphasis mt-2 mb-0">
          {{ view.history }}
        </p>
      </template>
      <p
        v-else-if="view.status === 'not_enough_trips_in_period'"
        class="not-enough text-body-medium mb-0"
      >
        {{ view.text }}
      </p>
      <template v-else>
        <ul class="lines">
          <li class="line total usual">
            <span class="label">{{ t('stats.factors.usual') }}</span>{{ ' ' }}
            <span class="figure">{{ view.usual }}</span>
          </li>
          <li v-for="l in view.lines" :key="l.key" :class="['line', l.key, l.tone]">
            <span class="label">
              <span class="name">{{ l.label }}</span>
              <span v-for="n in l.notes" :key="n" class="note d-block">{{ n }}</span>
              <span v-if="l.why" class="note why d-block">{{ l.why }}</span>
            </span>
            <!-- The bar draws the figure beside it, which says it. -->
            <span v-if="l.bar" class="bar" aria-hidden="true">
              <span class="zero" />
              <span class="effect" :style="l.bar" />
              <span v-if="l.whisker" class="whisker" :style="l.whisker" />
            </span>
            <span v-if="l.figure" class="figure">
              <span class="value">{{ l.figure }}</span>
              <span v-if="l.noEffect" class="note d-block">{{ t('stats.factors.noEffect') }}</span>
              <span v-if="l.interval" class="note d-block">{{ l.interval }}</span>
            </span>
          </li>
          <li class="line total actual">
            <span class="label">{{ t('stats.factors.actual') }}</span>{{ ' ' }}
            <span class="figure">{{ view.actual }}</span>
          </li>
        </ul>
        <p class="basis text-body-small text-medium-emphasis mt-3 mb-0">{{ view.basis }}</p>
        <p v-if="view.history" class="history text-body-small text-medium-emphasis mt-2 mb-0">
          {{ view.history }}
        </p>
      </template>
    </v-card-text>
  </v-card>
</template>

<style scoped>
.lines {
  display: grid;
  gap: 0;
  padding: 0;
  list-style: none;
}
.line {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(0, 2fr) minmax(0, 1.5fr);
  grid-template-areas: 'label bar figure';
  gap: 4px 16px;
  align-items: center;
  padding-block: 10px;
  border-block-start: 1px solid rgb(var(--v-theme-line));
}
.line:first-child {
  border-block-start: 0;
}
.label {
  grid-area: label;
}
.bar {
  grid-area: bar;
  position: relative;
  block-size: 14px;
}
.figure {
  grid-area: figure;
  text-align: end;
  font-variant-numeric: tabular-nums;
}
.total .label,
.total .figure {
  font-weight: 600;
}
.note {
  margin-top: 2px;
  font-size: 0.75rem;
  font-weight: 400;
  line-height: 1.4;
  color: rgb(var(--v-theme-text-secondary));
}
.zero {
  position: absolute;
  inset-block: -4px;
  inset-inline-start: calc(50% - 0.5px);
  inline-size: 1px;
  background: rgb(var(--v-theme-boundary));
}
.effect {
  position: absolute;
  inset-block: 0;
  /* An effect too small to draw is a stub, never nothing. */
  min-inline-size: 2px;
  background: rgb(var(--v-theme-chart-3));
}
.cost .effect {
  background: rgb(var(--v-theme-chart-1));
}
.gain .effect {
  background: rgb(var(--v-theme-chart-2));
}
/* The 90 % interval: a thin line over the bar, its ends marked. */
.whisker {
  position: absolute;
  inset-block-start: calc(50% - 1px);
  block-size: 2px;
  background: rgb(var(--v-theme-on-surface));
}
.whisker::before,
.whisker::after {
  content: '';
  position: absolute;
  inset-block: -4px;
  inline-size: 2px;
  background: rgb(var(--v-theme-on-surface));
}
.whisker::before {
  inset-inline-start: 0;
}
.whisker::after {
  inset-inline-end: 0;
}
/* On a phone, the bar under the label, the figure beside it. */
@media (max-width: 599.98px) {
  .line {
    grid-template-columns: minmax(0, 3fr) minmax(0, 2fr);
    grid-template-areas: 'label figure' 'bar bar';
  }
}
</style>
