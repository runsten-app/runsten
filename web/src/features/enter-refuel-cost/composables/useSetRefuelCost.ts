import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { setRefuelCost, type EnteredRefuelCost } from '@/entities/refuel'
import { afterRefuelCostChange } from './invalidate'

// useSetRefuelCost enters what was paid for a refuel, or enters it again.
export function useSetRefuelCost() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: { vehicle: string; id: string; cost: EnteredRefuelCost }) =>
      setRefuelCost(p.vehicle, p.id, p.cost),
    onSuccess: () => afterRefuelCostChange(queryClient),
  })
  return { setRefuelCost: mutateAsync, isPending, error, reset }
}
