import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { deleteOrphanRefuelCost } from '@/entities/refuel'
import { afterOrphanRefuelChange } from './invalidate'

export function useDeleteOrphanRefuelCost() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (orphan: string) => deleteOrphanRefuelCost(orphan),
    onSuccess: () => afterOrphanRefuelChange(queryClient),
  })
  return { deleteOrphanRefuelCost: mutateAsync, isPending, error, reset }
}
