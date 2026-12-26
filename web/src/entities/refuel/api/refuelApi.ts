import { api, unwrap } from '@/shared/api'
import type { EnteredRefuelCost, Refuel, RefuelPage } from '../model/Refuel'

export type PageQuery = {
  from?: string
  to?: string
  cursor?: string
  limit?: number
}

export function fetchRefuels(vehicle: string, query: PageQuery = {}): Promise<RefuelPage> {
  return unwrap(api.GET('/vehicles/{vehicle}/refuels', { params: { path: { vehicle }, query } }))
}

// setRefuelCost enters what was paid for a refuel, or enters it again.
export function setRefuelCost(
  vehicle: string,
  id: string,
  cost: EnteredRefuelCost,
): Promise<Refuel> {
  return unwrap(
    api.PUT('/vehicles/{vehicle}/refuels/{id}/cost', {
      params: { path: { vehicle, id } },
      body: cost,
    }),
  )
}

export async function deleteRefuelCost(vehicle: string, id: string): Promise<void> {
  await unwrap(
    api.DELETE('/vehicles/{vehicle}/refuels/{id}/cost', { params: { path: { vehicle, id } } }),
  )
}
