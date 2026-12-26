import type { QueryClient } from '@tanstack/vue-query'
import { refuelKeys } from '@/entities/refuel'
import { statsKeys } from '@/entities/stats'

// afterOrphanRefuelChange refreshes what attaching or deleting an orphaned cost touches:
// the orphans, the lists (a refuel takes the cost), the candidates and the statistics.
export async function afterOrphanRefuelChange(queryClient: QueryClient) {
  await Promise.all(
    [refuelKeys.orphans(), refuelKeys.all(), refuelKeys.allCandidates(), statsKeys.every()].map(
      (queryKey) => queryClient.invalidateQueries({ queryKey }),
    ),
  )
}
