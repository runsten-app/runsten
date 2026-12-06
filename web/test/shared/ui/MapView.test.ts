import { flushPromises } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { showMaps } from '@/shared/lib'
import { MapView } from '@/shared/ui'
import { withMapTiles, withoutMapTiles } from '@test/mapMeta'
import { mountWith } from '@test/utils'

const mountedViews: { unmount: () => void }[] = []

afterEach(() => {
  mountedViews.splice(0).forEach((w) => w.unmount())
  document.body.innerHTML = ''
  withoutMapTiles()
  vi.unstubAllGlobals()
  showMaps(true)
  localStorage.clear()
})

const lyon = { lat: 45.764, lon: 4.8357 }
const villeurbanne = { lat: 45.7797, lon: 4.927 }

async function mounted(props: Record<string, unknown> = {}) {
  const { wrapper } = mountWith(MapView, {
    props: {
      label: 'Map of the trip',
      markers: [
        { position: lyon, label: 'Home <sweet>' },
        { position: villeurbanne, label: 'End' },
      ],
      route: true,
      ...props,
    },
    attachTo: document.body.appendChild(document.createElement('div')),
  })
  mountedViews.push(wrapper)
  await flushPromises()
  return wrapper
}

const credits = [
  { text: 'Powered by Geoapify', url: 'https://www.geoapify.com/' },
  { text: '© OpenStreetMap contributors', url: null },
  { text: '© OpenAddresses contributors', url: null },
]

describe('MapView', () => {
  it('is nothing where the instance has no tiles: nothing leaves for a third party', async () => {
    const w = await mounted()
    expect(w.find('.map-frame').exists()).toBe(false)
    expect(document.querySelector('img')).toBeNull()
  })

  it('is nothing when the reader hid the maps', async () => {
    withMapTiles()
    showMaps(false)
    const w = await mounted()
    expect(w.find('.map-frame').exists()).toBe(false)
  })

  it('shows the markers, named, over the tiles, with their attribution as text', async () => {
    withMapTiles()
    const w = await mounted({ hint: 'Press the map' })
    await vi.waitFor(() => expect(document.querySelector('.leaflet-tile')).not.toBeNull())
    const map = w.find('.map-frame')
    expect(map.attributes('role')).toBe('region')
    expect(map.attributes('aria-label')).toBe('Map of the trip')
    const tooltips = [...document.querySelectorAll('.leaflet-tooltip')].map((t) => t.textContent)
    expect(tooltips).toEqual(['Home <sweet>', 'End'])
    expect(document.querySelector('.leaflet-control-attribution')?.textContent).toBe(
      '© <OpenStreetMap> contributors',
    )
    const tile = document.querySelector<HTMLImageElement>('.leaflet-tile')
    expect(tile?.src).toMatch(/^https:\/\/tiles\.example\/\d+\/\d+\/\d+\.png$/)
    expect(tile?.referrerPolicy).toBe('strict-origin')
    expect(w.text()).toContain('Press the map')
  })

  it('draws a track as a plain line, in place of the dashed route', async () => {
    withMapTiles()
    await mounted()
    await vi.waitFor(() =>
      expect(document.querySelector('.leaflet-overlay-pane path')).not.toBeNull(),
    )
    const dashes = () =>
      [...document.querySelectorAll('.leaflet-overlay-pane path[fill="none"]')].map((p) =>
        p.getAttribute('stroke-dasharray'),
      )
    expect(dashes()).toEqual(['6 6'])
    mountedViews.splice(0).forEach((w) => w.unmount())
    await mounted({ line: [lyon, { lat: 45.7563, lon: 4.8421 }, villeurbanne] })
    await vi.waitFor(() =>
      expect(document.querySelector('.leaflet-overlay-pane path')).not.toBeNull(),
    )
    expect(dashes()).toEqual([null])
  })

  it('draws vector tiles on canvases, without images nor inverting them', async () => {
    withMapTiles('https://maps.example/europe.pmtiles')
    // The file is read by range requests, here never answered.
    const fetch = vi.fn<typeof globalThis.fetch>(() => new Promise(() => {}))
    vi.stubGlobal('fetch', fetch)
    const w = await mounted()
    await vi.waitFor(() => expect(document.querySelector('canvas.leaflet-tile')).not.toBeNull())
    expect(String(fetch.mock.calls[0]?.[0])).toBe('https://maps.example/europe.pmtiles')
    expect(document.querySelector('img')).toBeNull()
    expect(w.find('.map-frame').classes()).not.toContain('dark')
    expect(document.querySelector('.leaflet-control-attribution')?.textContent).toBe(
      '© <OpenStreetMap> contributors',
    )
  })

  it("credits the addresses in the tiles' corner, a source the tiles name already left out", async () => {
    withMapTiles()
    await mounted({ credits })
    await vi.waitFor(() => expect(document.querySelector('.leaflet-tile')).not.toBeNull())
    const corner = document.querySelector('.leaflet-control-attribution')
    expect(corner?.textContent).toBe(
      '© <OpenStreetMap> contributors · Addresses: Powered by Geoapify · © OpenStreetMap contributors · © OpenAddresses contributors',
    )
    const link = corner?.querySelector('a')
    expect(link?.getAttribute('href')).toBe('https://www.geoapify.com/')
    expect(link?.getAttribute('rel')).toBe('noopener noreferrer')
    // A source the tiles' attribution names already is not repeated.
    withoutMapTiles()
    const m = document.createElement('meta')
    m.name = 'map-tiles'
    m.content = 'https://tiles.example/{z}/{x}/{y}.png'
    const a = document.createElement('meta')
    a.name = 'map-attribution'
    a.content = 'Protomaps © OpenStreetMap contributors'
    document.head.append(m, a)
    mountedViews.splice(0).forEach((w) => w.unmount())
    await mounted({ credits })
    await vi.waitFor(() => expect(document.querySelector('.leaflet-tile')).not.toBeNull())
    expect(document.querySelector('.leaflet-control-attribution')?.textContent).toBe(
      'Protomaps © OpenStreetMap contributors · Addresses: Powered by Geoapify · © OpenAddresses contributors',
    )
  })

  it('credits the addresses in a line where no map is drawn, and says nothing without credits', async () => {
    const w = await mounted({ credits })
    expect(w.find('.map-frame').exists()).toBe(false)
    expect(w.find('.address-credits').text()).toBe(
      'Addresses: Powered by Geoapify · © OpenStreetMap contributors · © OpenAddresses contributors',
    )
    expect(w.find('.address-credits a').attributes('href')).toBe('https://www.geoapify.com/')
    mountedViews.splice(0).forEach((v) => v.unmount())
    const none = await mounted({ credits: [] })
    expect(none.find('.address-credits').exists()).toBe(false)
  })
})
