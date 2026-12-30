import { useQuery } from '@tanstack/vue-query'
import { fetchOrphanRefuelCosts, refuelKeys } from '@/entities/refuel'

// useOrphanRefuelCosts lists the entered costs no refuel takes any more.
export function useOrphanRefuelCosts() {
  const { data, isPending, error } = useQuery({
    queryKey: refuelKeys.orphans(),
    queryFn: fetchOrphanRefuelCosts,
  })
  return { orphans: data, isPending, error }
}
