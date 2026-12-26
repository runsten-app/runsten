import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { deleteRefuelCost } from '@/entities/refuel'
import { afterRefuelCostChange } from './invalidate'

// useDeleteRefuelCost deletes the entered cost of a refuel.
export function useDeleteRefuelCost() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: { vehicle: string; id: string }) => deleteRefuelCost(p.vehicle, p.id),
    onSuccess: () => afterRefuelCostChange(queryClient),
  })
  return { deleteRefuelCost: mutateAsync, isPending, error, reset }
}
