import { api, unwrap } from '@/shared/api'
import type { Charge } from '../model/Charge'

// setChargePlace sets the place of a charge by hand, whatever its position: one of the
// account's places, or null, outside every place.
export function setChargePlace(vehicle: string, id: string, place: string | null): Promise<Charge> {
  return unwrap(
    api.PUT('/vehicles/{vehicle}/charges/{id}/place', {
      params: { path: { vehicle, id } },
      body: { place },
    }),
  )
}

// deleteChargePlace removes the place set by hand: the charge's position decides again.
export async function deleteChargePlace(vehicle: string, id: string): Promise<void> {
  await unwrap(
    api.DELETE('/vehicles/{vehicle}/charges/{id}/place', { params: { path: { vehicle, id } } }),
  )
}
