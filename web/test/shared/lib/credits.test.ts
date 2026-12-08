import { describe, expect, it } from 'vitest'
import { addressCredits } from '@/shared/lib'

const geoapify = { text: 'Powered by Geoapify', url: 'https://www.geoapify.com/' }
const osm = {
  attribution: '© OpenStreetMap contributors',
  url: 'https://www.openstreetmap.org/copyright',
}
const oa = { attribution: '© OpenAddresses contributors', url: null }

describe('addressCredits', () => {
  it('credits the geocoder, then each source of the addresses shown once, in their order', () => {
    expect(addressCredits(geoapify, [oa, null, osm, undefined, oa])).toEqual([
      geoapify,
      { text: '© OpenAddresses contributors', url: null },
      { text: '© OpenStreetMap contributors', url: 'https://www.openstreetmap.org/copyright' },
    ])
  })

  it('credits nothing without an address from the geocoder, its own credit included', () => {
    expect(addressCredits(geoapify, [])).toEqual([])
    expect(addressCredits(geoapify, [null, undefined])).toEqual([])
  })

  it('credits the sources alone for a geocoder without a credit of its own (Nominatim)', () => {
    expect(addressCredits(null, [osm])).toEqual([
      { text: '© OpenStreetMap contributors', url: 'https://www.openstreetmap.org/copyright' },
    ])
  })

  it('links to http(s) pages only', () => {
    expect(addressCredits(null, [{ attribution: '© X', url: 'javascript:alert(1)' }])).toEqual([
      { text: '© X', url: null },
    ])
  })
})
