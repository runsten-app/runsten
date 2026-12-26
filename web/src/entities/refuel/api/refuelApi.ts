import { api, unwrap } from '@/shared/api'
import type { RefuelPage } from '../model/Refuel'

export type PageQuery = {
  from?: string
  to?: string
  cursor?: string
  limit?: number
}

export function fetchRefuels(vehicle: string, query: PageQuery = {}): Promise<RefuelPage> {
  return unwrap(api.GET('/vehicles/{vehicle}/refuels', { params: { path: { vehicle }, query } }))
}
