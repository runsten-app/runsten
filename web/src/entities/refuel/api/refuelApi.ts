import { api, unwrap } from '@/shared/api'
import type { EnteredRefuelCost, OrphanRefuelCost, Refuel, RefuelPage } from '../model/Refuel'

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

// setRefuelCountry corrects the country whose average price a refuel's estimate takes.
export function setRefuelCountry(vehicle: string, id: string, country: string): Promise<Refuel> {
  return unwrap(
    api.PUT('/vehicles/{vehicle}/refuels/{id}/country', {
      params: { path: { vehicle, id } },
      body: { country },
    }),
  )
}

// deleteRefuelCountry gives a refuel back its own country: its address's, else the
// account's default.
export async function deleteRefuelCountry(vehicle: string, id: string): Promise<void> {
  await unwrap(
    api.DELETE('/vehicles/{vehicle}/refuels/{id}/country', { params: { path: { vehicle, id } } }),
  )
}

// fetchOrphanRefuelCosts lists the entered costs no refuel takes any more, newest first.
export async function fetchOrphanRefuelCosts(): Promise<OrphanRefuelCost[]> {
  return (await unwrap(api.GET('/refuel-costs/orphans'))).items
}

export function attachOrphanRefuelCost(
  id: string,
  vehicle: string,
  refuel: string,
): Promise<Refuel> {
  return unwrap(
    api.PUT('/refuel-costs/orphans/{id}/refuel', {
      params: { path: { id } },
      body: { vehicle, refuel },
    }),
  )
}

export async function deleteOrphanRefuelCost(id: string): Promise<void> {
  await unwrap(api.DELETE('/refuel-costs/orphans/{id}', { params: { path: { id } } }))
}
