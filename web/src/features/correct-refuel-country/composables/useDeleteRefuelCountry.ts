import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { deleteRefuelCountry } from '@/entities/refuel'
import { afterRefuelCountryChange } from './invalidate'

// useDeleteRefuelCountry gives a refuel back its own country.
export function useDeleteRefuelCountry() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: { vehicle: string; id: string }) => deleteRefuelCountry(p.vehicle, p.id),
    onSuccess: () => afterRefuelCountryChange(queryClient),
  })
  return { deleteRefuelCountry: mutateAsync, isPending, error, reset }
}
