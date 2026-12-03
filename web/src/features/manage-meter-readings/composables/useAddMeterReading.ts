import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { addMeterReading } from '@/entities/place'
import { afterReadingChange } from './invalidate'

// useAddMeterReading adds a reading of a place's meter.
export function useAddMeterReading() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: { place: string; readAt: string; indexKWh: number }) =>
      addMeterReading(p.place, { read_at: p.readAt, index_kwh: p.indexKWh }),
    onSuccess: (_, p) => afterReadingChange(queryClient, p.place),
  })
  return { addReading: mutateAsync, isPending, error, reset }
}
