import { beforeEach, describe, expect, it, vi } from 'vitest'
import { vehicleKeys } from '@/entities/vehicle'
import { useSetVehicleSleep } from '@/features/edit-vehicle-sleep'
import sleepy from '@fixtures/vehicle-sleep.json'
import { withSetup } from '@test/utils'

const api = vi.hoisted(() => ({ setVehicleSleep: vi.fn() }))
vi.mock('@/entities/vehicle', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle')>()),
  ...api,
}))

beforeEach(() => {
  api.setVehicleSleep.mockReset()
})

describe('useSetVehicleSleep', () => {
  it('writes the sleep setting, caches the vehicle and refreshes the list and the detail', async () => {
    api.setVehicleSleep.mockResolvedValue(sleepy)
    const { result, queryClient } = withSetup(useSetVehicleSleep)
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const sleep = { idle_before_sleep_minutes: 10 }
    expect(await result.setVehicleSleep({ vehicle: sleepy.id, sleep })).toEqual(sleepy)
    expect(api.setVehicleSleep).toHaveBeenCalledWith(sleepy.id, sleep)
    expect(queryClient.getQueryData(vehicleKeys.detail(sleepy.id))).toEqual(sleepy)
    expect(invalidate.mock.calls.map(([f]) => (f as { queryKey?: unknown })?.queryKey)).toEqual([
      vehicleKeys.list(),
      vehicleKeys.detail(sleepy.id),
    ])
  })
})
