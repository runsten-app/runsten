import type { QueryClient } from '@tanstack/vue-query'
import { refuelKeys } from '@/entities/refuel'
import { statsKeys } from '@/entities/stats'

// afterRefuelCostChange refreshes what an entered cost touches: the lists, the statistics
// and the orphaned costs (entering a cost for a refuel replaces the one it took).
export async function afterRefuelCostChange(queryClient: QueryClient) {
  await Promise.all(
    [refuelKeys.all(), refuelKeys.orphans(), statsKeys.every()].map((queryKey) =>
      queryClient.invalidateQueries({ queryKey }),
    ),
  )
}
