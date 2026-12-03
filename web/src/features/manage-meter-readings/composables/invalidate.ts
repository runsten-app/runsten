import type { QueryClient } from '@tanstack/vue-query'
import { chargeKeys } from '@/entities/charge'
import { placeKeys } from '@/entities/place'

// afterReadingChange refreshes the place's readings and every statement, which the
// readings give the meter's energy of.
export async function afterReadingChange(queryClient: QueryClient, place: string) {
  await Promise.all(
    [placeKeys.meterReadings(place), chargeKeys.statements()].map((queryKey) =>
      queryClient.invalidateQueries({ queryKey }),
    ),
  )
}
