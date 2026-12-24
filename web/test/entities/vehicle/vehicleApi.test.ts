import { File as NodeFile } from 'node:buffer'
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  fetchVariants,
  fetchVehicle,
  fetchVehicles,
  fetchVehicleState,
  setVehicleAlias,
  setVehicleModel,
  setVehicleSleep,
  setCapacityWhenNew,
  setVehiclePicture,
  vehicleKeys,
} from '@/entities/vehicle'
import state from '@fixtures/state.json'
import variants from '@fixtures/variants.json'
import named from '@fixtures/vehicle-alias.json'
import chosen from '@fixtures/vehicle-model.json'
import reauth from '@fixtures/vehicle-reauth-required.json'
import sleepy from '@fixtures/vehicle-sleep.json'
import vehicles from '@fixtures/vehicles.json'
import { apiError, json, stubFetch } from '@test/http'

afterEach(() => vi.unstubAllGlobals())

const id = reauth.id

describe('vehicle API', () => {
  it('lists the vehicles, reads one and its state', async () => {
    stubFetch({
      'GET /vehicles': () => json(vehicles),
      [`GET /vehicles/${id}`]: () => json(reauth),
      [`GET /vehicles/${id}/state`]: () => json(state),
    })
    expect(await fetchVehicles()).toEqual(vehicles.items)
    expect(await fetchVehicle(id)).toEqual(reauth)
    expect(await fetchVehicleState(id)).toEqual(state)
  })

  it('lists the variants a vehicle may be, and writes the choice', async () => {
    const requests = stubFetch({
      [`GET /vehicles/${chosen.id}/variants`]: () => json(variants),
      [`PUT /vehicles/${chosen.id}/model`]: () => json(chosen),
    })
    expect(await fetchVariants(chosen.id)).toEqual(variants.items)
    const choice = { variant_id: 'ex30-er-2024', ac_max_kw: 11 }
    expect(await setVehicleModel(chosen.id, choice)).toEqual(chosen)
    expect(await requests[1]?.json()).toEqual(choice)
  })

  it('sends the raw picture and removes it', async () => {
    const requests = stubFetch({
      [`PUT /vehicles/${id}/picture`]: () => json(reauth),
      [`DELETE /vehicles/${id}/picture`]: () => json(reauth),
    })
    // Vitest cannot read the bytes of a jsdom 31.3 File.
    vi.stubGlobal('File', NodeFile)
    await setVehiclePicture(id, new File(['image bytes'], 'car.png', { type: 'image/png' }))
    expect(requests[0]?.headers.get('Content-Type')).toBe('application/octet-stream')
    expect(await requests[0]?.text()).toBe('image bytes')
    expect(await setVehiclePicture(id, null)).toEqual(reauth)
  })

  it('writes the alias', async () => {
    const requests = stubFetch({ [`PUT /vehicles/${named.id}/alias`]: () => json(named) })
    expect(await setVehicleAlias(named.id, { alias: 'Fleet car 12' })).toEqual(named)
    expect(await requests[0]?.json()).toEqual({ alias: 'Fleet car 12' })
  })

  it('writes the comparison capacity for one vehicle', async () => {
    const updated = { ...chosen, capacity_when_new_kwh: 76.5 }
    const requests = stubFetch({
      [`PUT /vehicles/${chosen.id}/capacity-when-new`]: () => json(updated),
    })
    expect(await setCapacityWhenNew(chosen.id, 76.5)).toEqual(updated)
    expect(await requests[0]?.json()).toEqual({ capacity_when_new_kwh: 76.5 })
  })

  it('writes the sleep idle time', async () => {
    const requests = stubFetch({ [`PUT /vehicles/${sleepy.id}/sleep`]: () => json(sleepy) })
    expect(await setVehicleSleep(sleepy.id, { idle_before_sleep_minutes: 10 })).toEqual(sleepy)
    expect(await requests[0]?.json()).toEqual({ idle_before_sleep_minutes: 10 })
  })

  it('fails with the code of the contract', async () => {
    stubFetch({ 'GET /vehicles/nope/state': () => apiError(404, 'not_found') })
    await expect(fetchVehicleState('nope')).rejects.toMatchObject({
      status: 404,
      code: 'not_found',
    })
  })

  it('has one key per query', () => {
    expect(vehicleKeys.list()).toEqual(['vehicles'])
    expect(vehicleKeys.detail(id)).toEqual(['vehicle', id])
    expect(vehicleKeys.state(id)).toEqual(['state', id])
    expect(vehicleKeys.variants(id)).toEqual(['variants', id])
  })
})
