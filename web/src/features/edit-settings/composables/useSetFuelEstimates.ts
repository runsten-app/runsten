import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { refuelKeys } from '@/entities/refuel'
import { setFuelEstimates, settingsKeys, type FuelEstimatesUpdate } from '@/entities/settings'
import { statsKeys } from '@/entities/stats'

export function useSetFuelEstimates() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (update: FuelEstimatesUpdate) => setFuelEstimates(update),
    onSuccess: async (settings) => {
      queryClient.setQueryData(settingsKeys.current(), settings)
      // The refuels and their statistics hold the estimates.
      await Promise.all(
        [refuelKeys.all(), statsKeys.every()].map((queryKey) =>
          queryClient.invalidateQueries({ queryKey }),
        ),
      )
    },
  })
  return { setFuelEstimates: mutateAsync, isPending, error, reset }
}
