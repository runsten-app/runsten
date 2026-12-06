import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { chargeKeys } from '@/entities/charge'
import { setAddresses, settingsKeys } from '@/entities/settings'
import { tripKeys } from '@/entities/trip'
import { vehicleKeys } from '@/entities/vehicle'

export function useSetAddresses() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (enabled: boolean) => setAddresses(enabled),
    onSuccess: async (settings) => {
      // A read of the settings sent before the change would answer the old choice.
      await queryClient.cancelQueries({ queryKey: settingsKeys.current() })
      queryClient.setQueryData(settingsKeys.current(), settings)
      // The trips, the charges and the vehicles' positions show their addresses: off,
      // they show none any more; back on, they ask for them again.
      await Promise.all(
        [
          tripKeys.all(),
          tripKeys.details(),
          tripKeys.allMaps(),
          chargeKeys.all(),
          chargeKeys.details(),
          chargeKeys.allInProgress(),
          chargeKeys.allCandidates(),
          vehicleKeys.states(),
        ].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
      )
    },
  })
  return { setAddresses: mutateAsync, isPending, error, reset }
}
