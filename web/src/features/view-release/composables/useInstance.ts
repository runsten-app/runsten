import { useQuery } from '@tanstack/vue-query'
import { toValue, type MaybeRefOrGetter } from 'vue'
import { fetchInstance, instanceKeys } from '@/entities/instance'

// useInstance is the release the instance runs, and a newer one: the instance reads it
// once a day at most, an hour is soon enough. enabled false: nothing is read.
export function useInstance(enabled: MaybeRefOrGetter<boolean> = true) {
  const { data, isPending, error } = useQuery({
    queryKey: instanceKeys.current(),
    queryFn: fetchInstance,
    staleTime: 60 * 60_000,
    enabled: () => toValue(enabled),
  })
  return { instance: data, isPending, error }
}
