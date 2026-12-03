import { useQuery } from '@tanstack/vue-query'
import { fetchPlaces, placeKeys } from '@/entities/place'

// useStatementPlaces reads the account's places, one of which a statement is of.
export function useStatementPlaces() {
  const { data, isPending } = useQuery({ queryKey: placeKeys.list(), queryFn: fetchPlaces })
  return { places: data, isPending }
}
