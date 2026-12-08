import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { computed, toValue, type MaybeRefOrGetter } from 'vue'
import { deleteImport, fetchImports, importKeys } from '@/entities/vehicle-import'
import { afterImportChange } from './invalidate'

// useImports lists a vehicle's imports, by source.
export function useImports(vehicle: MaybeRefOrGetter<string>) {
  const { data, isPending, error } = useQuery({
    queryKey: computed(() => importKeys.list(toValue(vehicle))),
    queryFn: () => fetchImports(toValue(vehicle)),
  })
  return { imports: data, isPending, error }
}

// useDeleteImport deletes one source's events of a vehicle: they leave its lists, its
// details and every statistic. The vehicle is read as the deletion starts, and that one
// is read again, whichever is shown when it ends.
export function useDeleteImport(vehicle: MaybeRefOrGetter<string>) {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: { vehicle: string; source: string }) => deleteImport(p.vehicle, p.source),
    onSuccess: (_, p) => afterImportChange(queryClient, p.vehicle),
  })
  const remove = (source: string) => mutateAsync({ vehicle: toValue(vehicle), source })
  return { deleteImport: remove, isPending, error, reset }
}
