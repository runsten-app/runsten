import { api, unwrap } from '@/shared/api'
import type { MeterReading, Place, PlaceFields, UnpricedCharges } from '../model/Place'

export async function fetchPlaces(): Promise<Place[]> {
  return (await unwrap(api.GET('/places'))).items
}

export function fetchPlace(place: string): Promise<Place> {
  return unwrap(api.GET('/places/{place}', { params: { path: { place } } }))
}

export function createPlace(fields: PlaceFields): Promise<Place> {
  return unwrap(api.POST('/places', { body: fields }))
}

export function replacePlace(
  place: string,
  fields: PlaceFields,
  currency: string | null,
): Promise<Place> {
  return unwrap(
    api.PUT('/places/{place}', {
      params: { path: { place }, query: { expected_currency: currency ?? 'unset' } },
      body: fields,
    }),
  )
}

export async function deletePlace(place: string): Promise<void> {
  await unwrap(api.DELETE('/places/{place}', { params: { path: { place } } }))
}

export function fetchUnpricedCharges(place: string): Promise<UnpricedCharges> {
  return unwrap(api.GET('/places/{place}/unpriced', { params: { path: { place } } }))
}

export async function fetchMeterReadings(place: string): Promise<MeterReading[]> {
  return (await unwrap(api.GET('/places/{place}/meter-readings', { params: { path: { place } } })))
    .items
}

export function addMeterReading(
  place: string,
  reading: { read_at: string; index_kwh: number },
): Promise<MeterReading> {
  return unwrap(
    api.POST('/places/{place}/meter-readings', { params: { path: { place } }, body: reading }),
  )
}

export async function deleteMeterReading(place: string, reading: string): Promise<void> {
  await unwrap(
    api.DELETE('/places/{place}/meter-readings/{reading}', {
      params: { path: { place, reading } },
    }),
  )
}
