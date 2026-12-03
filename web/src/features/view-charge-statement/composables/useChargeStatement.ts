import { useQuery } from '@tanstack/vue-query'
import { computed, toValue, type MaybeRefOrGetter } from 'vue'
import { chargeKeys, fetchChargeStatement } from '@/entities/charge'
import { statementBounds, type StatementPeriod } from '../model/statementPeriod'

// useChargeStatement reads the statement of the vehicle's charges at a place over a
// month or a quarter, in the reader's time zone.
export function useChargeStatement(
  vehicle: MaybeRefOrGetter<string>,
  place: MaybeRefOrGetter<string>,
  period: MaybeRefOrGetter<StatementPeriod>,
) {
  const bounds = computed(() => statementBounds(toValue(period)))
  const { data, isPending, error } = useQuery({
    queryKey: computed(() =>
      chargeKeys.statement(toValue(vehicle), toValue(place), bounds.value.from, bounds.value.to),
    ),
    queryFn: () =>
      fetchChargeStatement(toValue(vehicle), {
        place: toValue(place),
        from: bounds.value.from,
        to: bounds.value.to,
      }),
  })
  return { statement: data, isPending, error }
}
