import { useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/vue-query'
import { computed, type Ref } from 'vue'
import {
  chargeKeys,
  editMeasurement,
  fetchUnassigned,
  type MeasurementEdit,
} from '@/entities/charge'

export function useEditMeasurement() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ vehicle, id, body }: { vehicle: string; id: string; body: MeasurementEdit }) =>
      editMeasurement(vehicle, id, body),
    // A session without a vehicle can disappear from another car's candidates.
    onSuccess: () =>
      Promise.all(
        [chargeKeys.all(), chargeKeys.details()].map((queryKey) =>
          client.invalidateQueries({ queryKey }),
        ),
      ),
  })
}

export function useUnassigned(enabled: Ref<boolean>) {
  const query = useInfiniteQuery({
    enabled,
    queryKey: chargeKeys.unassigned(),
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) => fetchUnassigned(pageParam),
    getNextPageParam: (last) => last.next || undefined,
  })
  const items = computed(() => query.data.value?.pages.flatMap((p) => p.items) ?? [])
  return { ...query, items }
}
