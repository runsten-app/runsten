import { describe, expect, it } from 'vitest'
import {
  formatDistance,
  formatQuantity,
  formatQuantityRange,
  formatSignedPercent,
  formatSignedQuantity,
  kilowatts,
  type Unit,
} from '@/shared/lib'

// Intl writes no-break spaces (U+00A0, U+202F) in some locales and plain ones in others:
// the tables compare them as plain spaces.
const plain = (s: string | null) => s?.replace(/\s/g, ' ') ?? null

describe('formatQuantity', () => {
  it.each<[number | null, Unit, string, string | null]>([
    [64, 'percent', 'en-GB', '64%'],
    [64, 'percent', 'fr-FR', '64 %'],
    [64, 'percent', 'sv-SE', '64 %'],
    [12473, 'km', 'en-GB', '12,473 km'],
    [12473, 'km', 'fr-FR', '12 473 km'],
    [12473, 'km', 'sv-SE', '12 473 km'],
    // Germany groups thousands with a point, Switzerland with an apostrophe.
    [12473, 'km', 'de-DE', '12.473 km'],
    [12473, 'km', 'de-CH', "12'473 km"],
    // Spain groups thousands from five digits only; Mexico, as English, from four.
    [12473, 'km', 'es-ES', '12.473 km'],
    [1234, 'km', 'es-ES', '1234 km'],
    [1234, 'km', 'es-MX', '1,234 km'],
    [255.6, 'km', 'en-GB', '256 km'],
    [7.4, 'kW', 'en-GB', '7.4 kW'],
    [7.4, 'kW', 'fr-FR', '7,4 kW'],
    [7.4, 'kW', 'sv-SE', '7,4 kW'],
    [80, 'kWh', 'en-GB', '80 kWh'],
    [0, 'kW', 'en-GB', '0 kW'],
    [18.1, 'kWhPer100km', 'en-GB', '18.1 kWh/100 km'],
    [96.4, 'kmh', 'en-GB', '96 km/h'],
    [96.4, 'kmh', 'fr-FR', '96 km/h'],
    [96.4, 'kmh', 'sv-SE', '96 km/h'],
    [18.1, 'kWhPer100km', 'fr-FR', '18,1 kWh/100 km'],
    [2.48, 'bar', 'en-GB', '2.48 bar'],
    [2.8, 'bar', 'fr-FR', '2,8 bar'],
    [-3.5, 'celsius', 'en-GB', '-3.5°C'],
    [19.25, 'celsius', 'fr-FR', '19,3 °C'],
    [16, 'celsius', 'sv-SE', '16 °C'],
    [10.66, 'ampere', 'fr-FR', '10,7 A'],
    [229.4, 'volt', 'en-GB', '229 V'],
    [null, 'km', 'en-GB', null],
    [null, 'percent', 'fr-FR', null],
  ])('%s %s in %s → %s', (value, unit, locale, want) => {
    expect(plain(formatQuantity(value, unit, locale))).toBe(want)
  })
})

describe('formatDistance', () => {
  it.each<[number | null, string, string | null]>([
    [0.498, 'en-GB', '0.5 km'],
    [0.498, 'de-DE', '0,5 km'],
    [0, 'en-GB', '0 km'],
    [1, 'en-GB', '1 km'],
    [2.3, 'en-GB', '2.3 km'],
    [2.3, 'de-DE', '2,3 km'],
    [9.9, 'en-GB', '9.9 km'],
    [10, 'en-GB', '10 km'],
    [10.4, 'en-GB', '10 km'],
    [12.6, 'en-GB', '13 km'],
    [null, 'en-GB', null],
  ])('%s km in %s → %s', (value, locale, want) => {
    expect(plain(formatDistance(value, locale))).toBe(want)
  })
})

describe('formatQuantity with digits', () => {
  it('keeps as many decimals as asked', () => {
    expect(plain(formatQuantity(32.2, 'km', 'en-GB'))).toBe('32 km')
    expect(plain(formatQuantity(32.2, 'km', 'en-GB', 1))).toBe('32.2 km')
  })
})

describe('formatQuantityRange', () => {
  it.each<[number, number, Unit, string, string]>([
    [38.2, 41.6, 'kmh', 'en-GB', '38–42 km/h'],
    [38.2, 41.6, 'kmh', 'fr-FR', '38–42 km/h'],
    [38.2, 41.6, 'kmh', 'sv-SE', '38–42 km/h'],
    // Bounds that round alike are one value, never Intl's "~".
    [41.6, 42.1, 'kmh', 'en-GB', '42 km/h'],
    [17.1, 18.25, 'kWhPer100km', 'en-GB', '17.1–18.3 kWh/100 km'],
  ])('formats %s to %s %s in %s as %s', (min, max, unit, locale, want) => {
    expect(formatQuantityRange(min, max, unit, locale).replace(/[\u00a0\u202f]/g, ' ')).toBe(
      want.replace(/[\u00a0\u202f]/g, ' '),
    )
  })
})

describe('kilowatts', () => {
  it('converts the API watts', () => expect(kilowatts(7400)).toBe(7.4))
})

describe('formatSignedPercent', () => {
  it.each<[number, string, string]>([
    [3, 'en-GB', '+3%'],
    [-3, 'en-GB', '-3%'],
    [0, 'en-GB', '+0%'],
    [-3, 'sv-SE', '−3 %'],
  ])('%s in %s → %s', (value, locale, want) => {
    expect(plain(formatSignedPercent(value, locale))).toBe(want)
  })
})

describe('formatSignedQuantity', () => {
  it.each<[number, Unit, string, string]>([
    [3.132, 'kWhPer100km', 'en-GB', '+3.1 kWh/100 km'],
    [-0.31, 'kWhPer100km', 'en-GB', '-0.3 kWh/100 km'],
    // Rounded to zero: neither a cost nor a gain, and the unit's decimal kept.
    [-0.014, 'kWhPer100km', 'en-GB', '0.0 kWh/100 km'],
    [0.134, 'kWhPer100km', 'fr-FR', '+0,1 kWh/100 km'],
    [-2, 'kWhPer100km', 'sv-SE', '−2,0 kWh/100 km'],
    [-1.5, 'celsius', 'en-GB', '-1.5°C'],
  ])('%s %s in %s → %s', (value, unit, locale, want) => {
    expect(plain(formatSignedQuantity(value, unit, locale))).toBe(want)
  })

  it('leaves the unit out, for the low end of a range', () => {
    expect(formatSignedQuantity(-0.31, 'kWhPer100km', 'en-GB', false)).toBe('-0.3')
    expect(formatSignedQuantity(2.958, 'celsius', 'fr-FR', false)).toBe('+3,0')
  })
})
