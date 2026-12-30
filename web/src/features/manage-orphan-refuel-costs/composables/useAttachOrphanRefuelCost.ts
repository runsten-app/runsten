import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { attachOrphanRefuelCost } from '@/entities/refuel'
import { afterOrphanRefuelChange } from './invalidate'

// useAttachOrphanRefuelCost gives an orphaned cost to a refuel; refused (409
// refuel_has_cost) when the refuel takes another entered cost.
export function useAttachOrphanRefuelCost() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: { orphan: string; vehicle: string; refuel: string }) =>
      attachOrphanRefuelCost(p.orphan, p.vehicle, p.refuel),
    onSuccess: () => afterOrphanRefuelChange(queryClient),
  })
  return { attachOrphanRefuelCost: mutateAsync, isPending, error, reset }
}
