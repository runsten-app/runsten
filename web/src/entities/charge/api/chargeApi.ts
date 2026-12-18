import { api, downloadPath, unwrap } from '@/shared/api'
import type { Charge, ChargeInProgress, ChargePage, ChargeStatement } from '../model/Charge'

// place keeps the charges of one group of the statistics' charges by place.
export type PageQuery = {
  from?: string
  to?: string
  cursor?: string
  place?: string
  type?: 'AC' | 'DC'
}

export function fetchCharges(vehicle: string, query: PageQuery = {}): Promise<ChargePage> {
  return unwrap(api.GET('/vehicles/{vehicle}/charges', { params: { path: { vehicle }, query } }))
}

export function fetchCharge(vehicle: string, id: string): Promise<Charge> {
  return unwrap(api.GET('/vehicles/{vehicle}/charges/{id}', { params: { path: { vehicle, id } } }))
}

// fetchChargeInProgress reads the charge open at the vehicle's latest reading; null when
// none is.
export function fetchChargeInProgress(vehicle: string): Promise<ChargeInProgress | null> {
  return unwrap(api.GET('/vehicles/{vehicle}/charging', { params: { path: { vehicle } } })).then(
    (r) => r.charge,
  )
}

// chargesCsvPath is where the browser downloads the charges of a period, of a place
// when given, as a CSV file.
export function chargesCsvPath(
  vehicle: string,
  query: { from?: string; to?: string; place?: string; type?: 'AC' | 'DC' } = {},
): string {
  return downloadPath(`/vehicles/${encodeURIComponent(vehicle)}/charges.csv`, query)
}

// fetchChargeStatement reads the statement of the charges at a place over a period: each
// with the energy drawn from the grid, and their total.
export function fetchChargeStatement(
  vehicle: string,
  query: { place: string; from: string; to: string },
): Promise<ChargeStatement> {
  return unwrap(
    api.GET('/vehicles/{vehicle}/charge-statement', { params: { path: { vehicle }, query } }),
  )
}
