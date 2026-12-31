import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { setRefuelCountry } from '@/entities/refuel'
import { afterRefuelCountryChange } from './invalidate'

// useSetRefuelCountry corrects the country of a refuel.
export function useSetRefuelCountry() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: { vehicle: string; id: string; country: string }) =>
      setRefuelCountry(p.vehicle, p.id, p.country),
    onSuccess: () => afterRefuelCountryChange(queryClient),
  })
  return { setRefuelCountry: mutateAsync, isPending, error, reset }
}
