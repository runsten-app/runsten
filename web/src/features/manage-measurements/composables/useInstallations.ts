import { useQuery } from '@tanstack/vue-query'
import type { Ref } from 'vue'
import { chargeKeys, fetchInstallations } from '@/entities/charge'
import { fetchPlaces, placeKeys } from '@/entities/place'

export function useInstallations(open: Ref<boolean>) {
  const { data: places, error: placeError } = useQuery({
    enabled: open,
    queryKey: placeKeys.list(),
    queryFn: fetchPlaces,
  })
  const { data, error, refetch, isFetching } = useQuery({
    enabled: open,
    queryKey: chargeKeys.installations(),
    queryFn: fetchInstallations,
    refetchOnMount: 'always',
  })
  return { places, placeError, data, error, refetch, isFetching }
}
