import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import { statsKeys } from '@/entities/stats'
import { useConsumptionFactors } from '@/features/view-stats'
import factors from '@fixtures/consumption-factors.json'
import { withSetup } from '@test/utils'

const mocks = vi.hoisted(() => ({ fetchConsumptionFactors: vi.fn() }))
vi.mock('@/entities/stats', async (original) => ({
  ...(await original<typeof import('@/entities/stats')>()),
  ...mocks,
}))

beforeEach(() => {
  mocks.fetchConsumptionFactors.mockReset()
})

describe('useConsumptionFactors', () => {
  it("reads the period's factors under the vehicle's statistics, again when it changes", async () => {
    mocks.fetchConsumptionFactors.mockResolvedValue(factors)
    const to = ref<string | undefined>('2026-10-01T00:00:00.000Z')
    const { result, queryClient } = withSetup(() =>
      useConsumptionFactors('v1', '2026-09-01T00:00:00.000Z', to),
    )
    await flushPromises()
    expect(mocks.fetchConsumptionFactors).toHaveBeenCalledWith('v1', {
      from: '2026-09-01T00:00:00.000Z',
      to: '2026-10-01T00:00:00.000Z',
    })
    expect(result.factors.value).toEqual(factors)
    const key = statsKeys.factors('v1', '2026-09-01T00:00:00.000Z', to.value)
    expect(queryClient.getQueryData(key)).toEqual(factors)
    // What refreshes the vehicle's statistics refreshes them too.
    expect(key.slice(0, 2)).toEqual(statsKeys.all('v1'))
    to.value = undefined
    await flushPromises()
    expect(mocks.fetchConsumptionFactors).toHaveBeenLastCalledWith('v1', {
      from: '2026-09-01T00:00:00.000Z',
      to: undefined,
    })
  })
})
