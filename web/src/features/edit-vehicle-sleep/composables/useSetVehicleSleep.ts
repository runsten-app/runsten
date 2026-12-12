import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { setVehicleSleep, vehicleKeys, type SleepChoice } from '@/entities/vehicle'

// useSetVehicleSleep writes how long a Tesla stands parked and awake before its sleep
// window opens, refreshing the vehicle's detail and list queries.
export function useSetVehicleSleep() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: { vehicle: string; sleep: SleepChoice }) => setVehicleSleep(p.vehicle, p.sleep),
    onSuccess: async (vehicle) => {
      queryClient.setQueryData(vehicleKeys.detail(vehicle.id), vehicle)
      await Promise.all(
        [vehicleKeys.list(), vehicleKeys.detail(vehicle.id)].map((queryKey) =>
          queryClient.invalidateQueries({ queryKey }),
        ),
      )
    },
  })
  return { setVehicleSleep: mutateAsync, isPending, error, reset }
}
