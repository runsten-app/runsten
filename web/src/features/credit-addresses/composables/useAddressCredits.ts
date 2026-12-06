import { useQuery } from '@tanstack/vue-query'
import { computed, toValue, type MaybeRefOrGetter } from 'vue'
import { fetchInstance, instanceKeys } from '@/entities/instance'
import { addressCredits, type AddressSource } from '@/shared/lib'

// useAddressCredits are the credits of the addresses shown, whose sources are given: the
// instance's geocoder's own (GET /instance), then each source's once. The instance
// changes with a release only: an hour is soon enough, as for the release.
export function useAddressCredits(
  sources: MaybeRefOrGetter<readonly (AddressSource | null | undefined)[]>,
) {
  const { data } = useQuery({
    queryKey: instanceKeys.current(),
    queryFn: fetchInstance,
    staleTime: 60 * 60_000,
  })
  return computed(() => addressCredits(data.value?.geocoder_credit, toValue(sources)))
}
