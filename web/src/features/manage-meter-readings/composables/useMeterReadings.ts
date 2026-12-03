import { useQuery } from '@tanstack/vue-query'
import { computed, toValue, type MaybeRefOrGetter } from 'vue'
import { fetchMeterReadings, placeKeys } from '@/entities/place'

// useMeterReadings reads the readings of a place's meter, the newest first.
export function useMeterReadings(place: MaybeRefOrGetter<string>) {
  const { data, isPending, error } = useQuery({
    queryKey: computed(() => placeKeys.meterReadings(toValue(place))),
    queryFn: () => fetchMeterReadings(toValue(place)),
  })
  const readings = computed(() => [...(data.value ?? [])].reverse())
  return { readings, isPending, error }
}
