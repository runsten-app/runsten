import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { deleteMeterReading } from '@/entities/place'
import { afterReadingChange } from './invalidate'

// useDeleteMeterReading deletes a reading of a place's meter.
export function useDeleteMeterReading() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: { place: string; reading: string }) => deleteMeterReading(p.place, p.reading),
    onSuccess: (_, p) => afterReadingChange(queryClient, p.place),
  })
  return { deleteReading: mutateAsync, isPending, error, reset }
}
