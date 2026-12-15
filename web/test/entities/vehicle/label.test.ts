import { describe, expect, it } from 'vitest'
import { vehicleLabel, vehicleLabels, vehicleTitle, type Vehicle } from '@/entities/vehicle'
import reauth from '@fixtures/vehicle-reauth-required.json'
import vehicles from '@fixtures/vehicles.json'

type Model = Vehicle['model']

const unknown: Model = {
  family: null,
  model_year: null,
  variant: null,
  variant_source: null,
  ac_max_kw: null,
  powertrain: null,
}
const ex30: Model = { ...unknown, family: 'EX30', model_year: 2024 }

function car(id: string, vin: string, model: Model) {
  return { id, vin, alias: null, model, sheet: null }
}

// sheet is a Volvo's, which tells no name.
const named = (vehicles.items[0] as Vehicle).sheet

describe('vehicleLabel', () => {
  it.each<[string, Model, string]>([
    ['the variant and the year', (vehicles.items[0] as Vehicle).model, 'XC40 Recharge Twin · 2021'],
    ['the family and the year', ex30, 'EX30 · 2024'],
    ['the family alone', { ...ex30, model_year: null }, 'EX30'],
    ['the VIN before the details are read', reauth.model as Model, 'YV1SMLT0000DT0002'],
  ])('names %s', (_, model, want) => {
    expect(vehicleLabel({ vin: 'YV1SMLT0000DT0002', alias: null, model, sheet: null })).toBe(want)
  })

  it('names a vehicle by the name its owner gave it, over its model', () => {
    const sheet = named && { ...named, name: 'Blixt' }
    expect(vehicleLabel({ vin: 'LRWYGCEK1MC000001', alias: null, model: ex30, sheet })).toBe(
      'Blixt',
    )
    // A sheet without a name changes nothing.
    expect(vehicleLabel({ vin: 'LRWYGCEK1MC000001', alias: null, model: ex30, sheet: named })).toBe(
      'EX30 · 2024',
    )
  })

  it('names a vehicle by the alias its user gave it, over all else', () => {
    const sheet = named && { ...named, name: 'Blixt' }
    expect(
      vehicleLabel({ vin: 'LRWYGCEK1MC000001', alias: 'Pool car 3', model: ex30, sheet }),
    ).toBe('Pool car 3')
    // An empty alias is none.
    expect(vehicleLabel({ vin: 'LRWYGCEK1MC000001', alias: '', model: ex30, sheet: null })).toBe(
      'EX30 · 2024',
    )
  })
})

describe('vehicleLabels', () => {
  it('keeps distinct labels as they are', () => {
    const labels = vehicleLabels(vehicles.items as Vehicle[])
    expect([...labels.values()]).toEqual([
      'XC40 Recharge Twin · 2021',
      'YV1SMLT0000DT0002',
      'EX30 Single Motor Extended Range · 2024', // chosen by the driver
      'YV1SMLT0000DT0005', // its market not served: never read
      'Polestar 2 Long Range Dual Motor / Performance · 2024', // a Polestar: the family of the variant chosen
    ])
  })

  it('ends two vehicles named alike with their serial number', () => {
    const sheet = named && { ...named, name: 'Blixt' }
    const labels = vehicleLabels([
      { ...car('a', 'LRWYGCEK1MC000001', ex30), sheet },
      { ...car('b', 'LRWYGCEK1MC000002', ex30), sheet },
    ])
    expect(Object.fromEntries(labels)).toEqual({ a: 'Blixt · 000001', b: 'Blixt · 000002' })
  })

  it('tells identical vehicles apart by their aliases', () => {
    const labels = vehicleLabels([
      { ...car('a', 'YV1EL3AV0R2000741', ex30), alias: 'Pool car 1' },
      { ...car('b', 'YV1EL3AV0R2000742', ex30), alias: 'Pool car 2' },
      car('c', 'YV1EL3AV0R2000743', ex30),
    ])
    expect(Object.fromEntries(labels)).toEqual({
      a: 'Pool car 1',
      b: 'Pool car 2',
      c: 'EX30 · 2024',
    })
  })

  it('ends two alike labels with their serial number', () => {
    const labels = vehicleLabels([
      car('a', 'YV12ZEL9XRS000001', ex30),
      car('b', 'YV1EL3AV0R2000742', ex30),
      car('c', 'YV1EL3AV0R2000999', { ...ex30, model_year: 2025 }),
    ])
    expect(Object.fromEntries(labels)).toEqual({
      a: 'EX30 · 2024 · 000001',
      b: 'EX30 · 2024 · 000742',
      c: 'EX30 · 2025',
    })
  })
})

describe('vehicleTitle', () => {
  const variant = {
    id: 'ps4-2024',
    name: 'Polestar 4 Long Range Dual Motor',
    gross_kwh: 100,
    net_kwh: 94,
    ac_max_kw: 11,
    ac_option_kw: null,
    dc_max_kw: 200,
  }
  const ps4: Model = { ...unknown, family: 'Polestar 4', model_year: 2024, variant }

  it('sets the family large, the variant without its words and the year under it', () => {
    expect(vehicleTitle(car('a', 'VIN1', ps4))).toEqual({
      name: 'Polestar 4',
      model: 'Long Range Dual Motor · 2024',
    })
    expect(vehicleTitle(car('a', 'VIN1', ex30))).toEqual({ name: 'EX30', model: '2024' })
  })

  it('sets a name the owner gave large, the whole model under it', () => {
    expect(vehicleTitle({ ...car('a', 'VIN1', ps4), alias: 'Ember' })).toEqual({
      name: 'Ember',
      model: 'Polestar 4 Long Range Dual Motor · 2024',
    })
  })

  it('names a vehicle not read yet by its VIN alone', () => {
    expect(vehicleTitle(car('a', 'VIN1', unknown))).toEqual({ name: 'VIN1', model: null })
  })
})
