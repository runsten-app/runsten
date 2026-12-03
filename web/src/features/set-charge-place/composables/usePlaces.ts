import { useQuery } from '@tanstack/vue-query'
import { fetchPlaces, placeKeys } from '@/entities/place'

// usePlaces reads the account's places, to set a charge at one.
export function usePlaces() {
  const { data } = useQuery({ queryKey: placeKeys.list(), queryFn: fetchPlaces })
  return { places: data }
}
