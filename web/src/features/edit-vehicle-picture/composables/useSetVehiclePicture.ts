import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { setVehiclePicture, vehicleKeys } from '@/entities/vehicle'

export function useSetVehiclePicture() {
  const client = useQueryClient()
  const { mutateAsync, isPending } = useMutation({
    mutationFn: ({ id, file }: { id: string; file: File | null }) => setVehiclePicture(id, file),
    onSuccess: async (vehicle) => {
      client.setQueryData(vehicleKeys.detail(vehicle.id), vehicle)
      await Promise.all(
        [vehicleKeys.list(), vehicleKeys.detail(vehicle.id)].map((queryKey) =>
          client.invalidateQueries({ queryKey }),
        ),
      )
    },
  })

  return { setVehiclePicture: mutateAsync, isPending }
}
