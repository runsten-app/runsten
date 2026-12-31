import type { QueryClient } from '@tanstack/vue-query'
import { refuelKeys } from '@/entities/refuel'
import { statsKeys } from '@/entities/stats'

// afterRefuelCountryChange refreshes what a refuel's country bears on: the lists and the
// statistics, which hold its estimate.
export async function afterRefuelCountryChange(queryClient: QueryClient) {
  await Promise.all(
    [refuelKeys.all(), statsKeys.every()].map((queryKey) =>
      queryClient.invalidateQueries({ queryKey }),
    ),
  )
}
