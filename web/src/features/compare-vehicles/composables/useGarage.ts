import { useQueries } from '@tanstack/vue-query'
import { computed, ref, toValue, watch, type MaybeRefOrGetter } from 'vue'
import { batteryKeys, getBattery, type Battery } from '@/entities/battery'
import { fetchStats, statsKeys, type Stats, type StatsQuery } from '@/entities/stats'
import { fetchVehicleState, vehicleKeys, type State } from '@/entities/vehicle'
import { isApiError } from '@/shared/api'
import { browserTimeZone, dayKey, useNow } from '@/shared/lib'
import {
  compareViews,
  intervalDistance,
  chargeSplit,
  shares,
  perHundred,
  type CompareView,
  instants,
  periodDays,
  type GaragePeriod,
} from '../model/garage'

// The collector reads no more often than once a minute while driving or charging.
const stateRefetchInterval = 60_000

// GarageVehicle is what the Garage knows of one vehicle: its state now, its statistics
// over the period, over the last 12 months by month, and its battery, each undefined
// until read (or when not asked for).
export type GarageVehicle = {
  id: string
  state?: State
  period?: Stats
  months?: Stats
  monthsFailed?: boolean
  battery?: Battery
}

// useGarage reads every vehicle of the account side by side, in parallel: its state, its
// statistics over the period and over the last 12 months (the same query for
// the yearly view), and its battery when needed. monthly: false leaves the split unread, where the account's limits
// refuse it. The bounds follow the reader's day: a page left open past midnight moves on.
export function useGarage(
  vehicles: MaybeRefOrGetter<string[]>,
  period: MaybeRefOrGetter<GaragePeriod>,
  options: {
    hidden: MaybeRefOrGetter<string[]>
    monthly: MaybeRefOrGetter<boolean>
    preferred: MaybeRefOrGetter<CompareView>
    explicit: MaybeRefOrGetter<CompareView | undefined>
  },
) {
  const tz = browserTimeZone()
  const now = useNow(60_000)
  // A new object only when the day changes: the queries' keys stay put within a day.
  const day = computed(() => dayKey(new Date(now.value).toISOString()))
  const today = computed(() => {
    const [y = 0, m = 1, d = 1] = day.value.split('-').map(Number)
    return new Date(y, m - 1, d)
  })
  const months = computed<StatsQuery>(() => ({
    ...instants(periodDays('12m', today.value)),
    tz,
    bucket: 'month',
  }))
  const over = computed<StatsQuery>(() => ({
    ...instants(periodDays(toValue(period), today.value)),
    bucket: monthlyOn.value ? (toValue(period) === '30d' ? 'day' : 'month') : undefined,
    tz,
  }))
  const ids = computed(() => toValue(vehicles))
  const refused = ref(false)
  const monthlyOn = computed(() => toValue(options.monthly) && !refused.value)

  const states = useQueries({
    queries: computed(() =>
      ids.value.map((id) => ({
        queryKey: vehicleKeys.state(id),
        queryFn: () => fetchVehicleState(id),
        refetchInterval: stateRefetchInterval,
      })),
    ),
  })
  const periods = useQueries({
    queries: computed(() =>
      ids.value.map((id) => ({
        queryKey: statsKeys.period(id, over.value),
        queryFn: () => fetchStats(id, over.value),
      })),
    ),
  })
  const monthly = useQueries({
    queries: computed(() =>
      ids.value.map((id) => ({
        queryKey: statsKeys.period(id, months.value),
        queryFn: () => fetchStats(id, months.value),
        enabled: monthlyOn.value,
      })),
    ),
  })
  // The session may still allow intervals after the server has withdrawn them.
  // Switch to the totals-only query key for this visit, even for the yearly view
  // where the period and monthly requests share a key.
  watch(
    () =>
      monthlyOn.value &&
      [...periods.value, ...monthly.value].some((q) => isApiError(q.error, 'feature_unavailable')),
    (denied) => {
      if (denied) refused.value = true
    },
    { immediate: true },
  )
  // Wait for every vehicle before ruling out a view. One known value is enough,
  // including a zero. Keep the battery request lazy unless all other views are empty.
  const preferred = computed(() => toValue(options.preferred))
  const included = (i: number) => !toValue(options.hidden).includes(ids.value[i] ?? '')
  const available = computed(() => {
    const views = new Set<CompareView>()
    for (const [i, { data: s }] of periods.value.entries()) {
      if (!included(i) || !s) continue
      if (s.trips_by_temperature.bands.some((b) => b.consumption_kwh_per_100km !== null))
        views.add('consumption')
      if (monthlyOn.value && s.buckets.some((b) => intervalDistance(b) !== null))
        views.add('distance')
      if (shares(chargeSplit(s))) views.add('charging')
      if (s.totals.parked.soc_loss_pct_per_day !== null) views.add('battery')
    }
    if (
      monthlyOn.value &&
      monthly.value.some(
        ({ data: s }, i) =>
          included(i) && s?.currency && s.buckets.some((b) => perHundred(b.trips)),
      )
    )
      views.add('cost')
    return views
  })
  const waiting = computed(
    () =>
      periods.value.some((q) => q.isPending) ||
      (monthlyOn.value && monthly.value.some((q) => q.isPending)),
  )
  const candidate = computed(() => {
    if (
      toValue(options.explicit) ||
      waiting.value ||
      !ids.value.some((_, i) => included(i)) ||
      available.value.has(preferred.value)
    )
      return preferred.value
    return compareViews.find((v) => available.value.has(v))
  })
  const batteryOn = computed(
    () => !candidate.value || candidate.value === 'battery' || preferred.value === 'battery',
  )
  const batteries = useQueries({
    queries: computed(() =>
      ids.value.map((id) => ({
        queryKey: batteryKeys.trend(id, { tz }),
        queryFn: () => getBattery(id, { tz }),
        enabled: batteryOn.value,
      })),
    ),
  })

  const choosing = computed(
    () =>
      !toValue(options.explicit) &&
      (waiting.value || (batteryOn.value && batteries.value.some((q) => q.isPending))),
  )
  const view = computed(() => {
    if (toValue(options.explicit) || choosing.value) return preferred.value
    if (batteryOn.value && batteries.value.some((q, i) => included(i) && q.data?.change))
      return 'battery'
    return candidate.value ?? preferred.value
  })

  const garage = computed<GarageVehicle[]>(() =>
    ids.value.map((id, i) => ({
      id,
      state: states.value[i]?.data,
      period: periods.value[i]?.data,
      months: monthly.value[i]?.data,
      monthsFailed: monthly.value[i]?.isError,
      battery: batteries.value[i]?.data,
    })),
  )
  // Pending: a figure of the period not read yet for some vehicle.
  const isPending = computed(() => periods.value.some((q) => q.isPending))
  // Any read that failed: a tile without its state, or a comparison without its data,
  // would otherwise pass for one without data.
  const error = computed(
    () =>
      [
        ...states.value,
        ...periods.value,
        ...(monthlyOn.value ? monthly.value : []),
        ...(batteryOn.value ? batteries.value : []),
      ].find((q) => q.error)?.error ?? null,
  )
  return { garage, isPending, error, view, choosing, monthlyOn }
}
