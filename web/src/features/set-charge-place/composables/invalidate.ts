import type { QueryClient } from '@tanstack/vue-query'
import { chargeKeys } from '@/entities/charge'
import { placeKeys } from '@/entities/place'
import { statsKeys } from '@/entities/stats'

// afterPlaceChange refreshes what a charge's place touches: the charges, in the lists
// (filtered by place) and the details, their costs with them, the statistics by place,
// and the charges a place's tariff gives no price to.
export async function afterPlaceChange(queryClient: QueryClient) {
  await Promise.all(
    [chargeKeys.all(), chargeKeys.details(), placeKeys.unpricedAll(), statsKeys.every()].map(
      (queryKey) => queryClient.invalidateQueries({ queryKey }),
    ),
  )
}
