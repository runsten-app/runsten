import { useQuery } from '@tanstack/vue-query'
import { computed, toValue, type MaybeRefOrGetter } from 'vue'
import { fetchConsumptionFactors, statsKeys } from '@/entities/stats'

// useConsumptionFactors reads what weighed on a vehicle's consumption over a period (RFC
// 3339 instants, either open), whatever its split: one answer for the period. Under the
// statistics' keys, so that what refreshes them (an import, a deleted trip) refreshes it.
export function useConsumptionFactors(
  vehicle: MaybeRefOrGetter<string>,
  from: MaybeRefOrGetter<string | undefined>,
  to: MaybeRefOrGetter<string | undefined>,
) {
  const q = useQuery({
    queryKey: computed(() => statsKeys.factors(toValue(vehicle), toValue(from), toValue(to))),
    queryFn: () =>
      fetchConsumptionFactors(toValue(vehicle), { from: toValue(from), to: toValue(to) }),
  })
  return { factors: q.data, isPending: q.isPending, error: q.error }
}
