import type { QueryClient } from '@tanstack/vue-query'
import { batteryKeys } from '@/entities/battery'
import { chargeKeys } from '@/entities/charge'
import { placeKeys } from '@/entities/place'
import { statsKeys } from '@/entities/stats'
import { tripKeys } from '@/entities/trip'

// afterPlaceChange refreshes what a charge's place touches: the charges, in the lists
// (filtered by place) and the details, their costs with them, the statistics by place,
// the charges a place's tariff gives no price to, and the trips, priced from the charges
// before them.
export async function afterPlaceChange(queryClient: QueryClient) {
  await Promise.all(
    [
      batteryKeys.every(),
      chargeKeys.all(),
      chargeKeys.details(),
      placeKeys.unpricedAll(),
      statsKeys.every(),
      tripKeys.all(),
      tripKeys.details(),
    ].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
  )
}
