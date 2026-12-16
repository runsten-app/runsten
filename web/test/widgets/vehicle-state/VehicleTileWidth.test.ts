import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { computed, defineComponent, h } from 'vue'
import { VehicleState } from '@/widgets/vehicle-state'
import health from '@fixtures/health.json'
import state from '@fixtures/state.json'
import vehicle from '@fixtures/vehicle-model.json'
import { mountWith } from '@test/utils'

// The vehicle's tile beside the map: its width by how many values it has.
const { fetchVehicle, fetchVehicleState, fetchChargeInProgress, fetchHealth, fetchTrips } =
  vi.hoisted(() => ({
    fetchVehicle: vi.fn(),
    fetchVehicleState: vi.fn(),
    fetchChargeInProgress: vi.fn(),
    fetchHealth: vi.fn(),
    fetchTrips: vi.fn(),
  }))
vi.mock('@/entities/trip', async (original) => ({
  ...(await original<typeof import('@/entities/trip')>()),
  fetchTrips,
}))
vi.mock('@/entities/health', async (original) => ({
  ...(await original<typeof import('@/entities/health')>()),
  fetchHealth,
}))
vi.mock('@/entities/charge', async (original) => ({
  ...(await original<typeof import('@/entities/charge')>()),
  fetchChargeInProgress,
}))
vi.mock('@/entities/vehicle', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle')>()),
  fetchVehicle,
  fetchVehicleState,
}))
// Maps on, drawn by a stand-in: the layout is what is tested, not Leaflet.
vi.mock('@/shared/lib', async (original) => ({
  ...(await original<typeof import('@/shared/lib')>()),
  useMapsOn: () => computed(() => true),
}))
vi.mock('@/shared/ui', async (original) => ({
  ...(await original<typeof import('@/shared/ui')>()),
  MapView: defineComponent({
    name: 'MapView',
    props: { credits: { type: Array, required: true } },
    render: () => h('div', { class: 'map-stub' }),
  }),
}))

beforeEach(() => {
  fetchVehicle.mockResolvedValue({ ...vehicle, model: { ...vehicle.model, variant: null } })
  fetchChargeInProgress.mockResolvedValue(null)
  fetchHealth.mockResolvedValue({ ...health, tyres: null })
  fetchTrips.mockResolvedValue({ items: [], next_cursor: null })
})

async function columns(body: unknown) {
  fetchVehicleState.mockResolvedValue(body)
  const { wrapper } = mountWith(VehicleState, { props: { vehicle: state.vehicle_id } })
  await flushPromises()
  const map = wrapper.find('[data-test="position"]').element.closest('.v-col')
  const tile = wrapper.findAll('.v-card').find((c) => c.find('h2').text() === 'Vehicle')
  return {
    vehicle: tile?.element.closest('.v-col')?.className ?? '',
    map: map?.className ?? '',
  }
}

describe('the vehicle tile beside the map', () => {
  it('names the position beside the map and passes the address credit to it', async () => {
    fetchVehicleState.mockResolvedValue(state)
    const { wrapper, queryClient } = mountWith(VehicleState, {
      props: { vehicle: state.vehicle_id },
    })
    await flushPromises()
    const tile = wrapper.get('[data-test="position"]')
    expect(tile.get('.position-name').text()).toBe(state.place.name)
    const source = { name: 'openaddresses', attribution: '© OpenAddresses contributors', url: null }
    fetchVehicleState.mockResolvedValue({
      ...state,
      place: null,
      address: 'Lille',
      address_source: source,
    })
    await queryClient.refetchQueries()
    await flushPromises()
    expect(tile.get('.position-name').text()).toBe('Lille')
    expect(tile.get('.coordinates').text()).toContain('45.76400')
    expect(wrapper.getComponent({ name: 'MapView' }).props('credits')).toEqual([
      { text: source.attribution, url: null },
    ])
  })

  it('takes a third of the row with the odometer alone, the map the rest', async () => {
    const { vehicle, map } = await columns({
      ...state,
      climate: { ...state.climate, outside_temp_c: null, cabin_temp_c: null },
      software: null,
      software_update: null,
    })
    expect(vehicle).toContain('v-col--cols-md-4')
    expect(map).toContain('v-col--cols-md-8')
  })

  it('takes half of it with more values', async () => {
    const at = state.odometer_km
    const { vehicle, map } = await columns({
      ...state,
      climate: {
        ...state.climate,
        outside_temp_c: { ...at, value: 12 },
        cabin_temp_c: { ...at, value: 19 },
      },
      software: { ...at, value: '2026.38.3.1' },
    })
    expect(vehicle).toContain('v-col--cols-md-6')
    expect(map).toContain('v-col--cols-md-6')
  })
})
