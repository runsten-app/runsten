import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { batteryKeys } from '@/entities/battery'
import { setCapacityWhenNew, vehicleKeys } from '@/entities/vehicle'

export function useSetCapacityWhenNew(vehicleID: () => string) {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (kwh: number | null) => setCapacityWhenNew(vehicleID(), kwh),
    onSuccess: async (vehicle) => {
      client.setQueryData(vehicleKeys.detail(vehicle.id), vehicle)
      await Promise.all(
        [vehicleKeys.list(), vehicleKeys.detail(vehicle.id), batteryKeys.all(vehicle.id)].map(
          (queryKey) => client.invalidateQueries({ queryKey }),
        ),
      )
    },
  })
}
