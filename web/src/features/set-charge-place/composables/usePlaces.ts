import { useQuery } from '@tanstack/vue-query'
import { fetchPlaces, placeKeys } from '@/entities/place'

// usePlaces reads the account's places, to set a charge at one; failed, the editor says
// so and offers to read them again.
export function usePlaces() {
  const { data, isError, refetch } = useQuery({ queryKey: placeKeys.list(), queryFn: fetchPlaces })
  return { places: data, isError, refetch }
}
