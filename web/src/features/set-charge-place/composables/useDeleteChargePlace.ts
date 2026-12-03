import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { deleteChargePlace } from '@/entities/charge'
import { afterPlaceChange } from './invalidate'

// useDeleteChargePlace removes the place set by hand: the charge's position decides again.
export function useDeleteChargePlace() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: { vehicle: string; id: string }) => deleteChargePlace(p.vehicle, p.id),
    onSuccess: () => afterPlaceChange(queryClient),
  })
  return { deleteChargePlace: mutateAsync, isPending, error, reset }
}
