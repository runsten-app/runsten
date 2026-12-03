import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { chargeKeys, setChargePlace } from '@/entities/charge'
import { afterPlaceChange } from './invalidate'

// useSetChargePlace sets the place of a charge by hand: a place's ID, or null for outside
// every place.
export function useSetChargePlace() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: { vehicle: string; id: string; place: string | null }) =>
      setChargePlace(p.vehicle, p.id, p.place),
    onSuccess: async (charge, p) => {
      queryClient.setQueryData(chargeKeys.detail(p.vehicle, p.id), charge)
      await afterPlaceChange(queryClient)
    },
  })
  return { setChargePlace: mutateAsync, isPending, error, reset }
}
