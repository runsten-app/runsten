import type { QueryClient } from '@tanstack/vue-query'
import { batteryKeys } from '@/entities/battery'
import { chargeKeys } from '@/entities/charge'
import { placeKeys } from '@/entities/place'
import { statsKeys } from '@/entities/stats'
import { tripKeys } from '@/entities/trip'
import { vehicleKeys } from '@/entities/vehicle'

// afterChange refreshes what a change of a place touches: the list of places, the
// charges without a price, and the place and cost of the charges, in the lists, the
// details and the statistics, the battery estimates that use the place’s efficiency,
// the vehicle’s last position, the spots on trip maps, and the trips whose ends and
// purposes the places name.
export async function afterChange(queryClient: QueryClient) {
  await Promise.all(
    [
      placeKeys.list(),
      placeKeys.unpricedAll(),
      chargeKeys.all(),
      chargeKeys.details(),
      statsKeys.every(),
      batteryKeys.every(),
      tripKeys.allMaps(),
      tripKeys.all(),
      tripKeys.details(),
      vehicleKeys.states(),
    ].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
  )
}
