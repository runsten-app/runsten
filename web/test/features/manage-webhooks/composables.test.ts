import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { webhookKeys } from '@/entities/webhook'
import {
  useCreateWebhook,
  useDeleteWebhook,
  useRotateWebhookSecret,
  useTestWebhook,
  useUpdateWebhook,
  useWebhookDeliveries,
  useWebhooks,
  waiting,
} from '@/features/manage-webhooks'
import webhooks from '@fixtures/webhooks.json'
import { withSetup } from '@test/utils'

const api = vi.hoisted(() => ({
  fetchWebhooks: vi.fn(),
  createWebhook: vi.fn(),
  updateWebhook: vi.fn(),
  deleteWebhook: vi.fn(),
  rotateWebhookSecret: vi.fn(),
  testWebhook: vi.fn(),
  fetchWebhookDeliveries: vi.fn(),
}))
vi.mock('@/entities/webhook', async (original) => ({
  ...(await original<typeof import('@/entities/webhook')>()),
  ...api,
}))

beforeEach(() => {
  for (const f of Object.values(api)) f.mockReset()
})

const id = '00000000-0000-4000-8000-000000000001'
const body = {
  url: 'https://n8n.example.com/hook',
  description: '',
  events: ['trip.completed' as const],
}
const delivery = (state: 'pending' | 'delivered' | 'abandoned') => ({
  id: 'd1',
  event_type: 'webhook.test' as const,
  state,
  created_at: '2026-09-28T06:00:00Z',
  attempts: 0,
  next_attempt_at: null,
  last_attempt_at: null,
  last_status: null,
  last_failure: null,
  delivered_at: null,
  abandoned_at: null,
})

describe('useWebhooks', () => {
  it('reads the addresses', async () => {
    api.fetchWebhooks.mockResolvedValue(webhooks)
    const { result } = withSetup(useWebhooks)
    await flushPromises()
    expect(result.webhooks.value).toEqual(webhooks)
  })
})

describe('the mutations', () => {
  it.each([
    [
      'creates',
      useCreateWebhook,
      'createWebhook',
      (r: ReturnType<typeof useCreateWebhook>) => r.createWebhook(body),
    ],
    [
      'updates',
      useUpdateWebhook,
      'updateWebhook',
      (r: ReturnType<typeof useUpdateWebhook>) =>
        r.updateWebhook({ id, body: { ...body, enabled: true } }),
    ],
    [
      'replaces the secret of',
      useRotateWebhookSecret,
      'rotateWebhookSecret',
      (r: ReturnType<typeof useRotateWebhookSecret>) => r.rotateWebhookSecret(id),
    ],
  ] as const)('%s an address and reads the list again', async (_, composable, call, run) => {
    api[call].mockResolvedValue({})
    const { result, queryClient } = withSetup(composable as () => never)
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    await (run as (r: never) => Promise<unknown>)(result)
    expect(api[call]).toHaveBeenCalled()
    expect(invalidate).toHaveBeenCalledWith({ queryKey: webhookKeys.list() })
  })

  it('removes an address, its deliveries with it', async () => {
    api.deleteWebhook.mockResolvedValue(undefined)
    const { result, queryClient } = withSetup(useDeleteWebhook)
    queryClient.setQueryData(webhookKeys.deliveries(id), [])
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    await result.deleteWebhook(id)
    expect(api.deleteWebhook).toHaveBeenCalledWith(id)
    expect(invalidate).toHaveBeenCalledWith({ queryKey: webhookKeys.list() })
    expect(queryClient.getQueryData(webhookKeys.deliveries(id))).toBeUndefined()
  })

  it('queues a test and reads the deliveries again', async () => {
    api.testWebhook.mockResolvedValue(delivery('pending'))
    const { result, queryClient } = withSetup(useTestWebhook)
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    await result.testWebhook(id)
    expect(api.testWebhook).toHaveBeenCalledWith(id)
    expect(invalidate).toHaveBeenCalledWith({ queryKey: webhookKeys.deliveries(id) })
  })
})

describe('useWebhookDeliveries', () => {
  it('reads the deliveries of an address', async () => {
    api.fetchWebhookDeliveries.mockResolvedValue([delivery('delivered')])
    const { result } = withSetup(() => useWebhookDeliveries(id))
    await flushPromises()
    expect(api.fetchWebhookDeliveries).toHaveBeenCalledWith(id)
    expect(result.deliveries.value).toHaveLength(1)
  })

  it('reads them again every few seconds while one is pending, not otherwise', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'setTimeout', 'clearTimeout', 'clearInterval'] })
    try {
      api.fetchWebhooks.mockResolvedValue(webhooks)
      api.fetchWebhookDeliveries.mockResolvedValue([delivery('pending')])
      withSetup(() => {
        useWebhooks()
        return useWebhookDeliveries(id)
      })
      await vi.advanceTimersByTimeAsync(0)
      expect(api.fetchWebhookDeliveries).toHaveBeenCalledTimes(1)
      expect(api.fetchWebhooks).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(5_000)
      expect(api.fetchWebhookDeliveries).toHaveBeenCalledTimes(2)

      api.fetchWebhookDeliveries.mockResolvedValue([delivery('delivered')])
      await vi.advanceTimersByTimeAsync(5_000)
      expect(api.fetchWebhookDeliveries).toHaveBeenCalledTimes(3)
      // None pending any more: the addresses are read again (a 410 disables its address).
      expect(api.fetchWebhooks).toHaveBeenCalledTimes(2)
      await vi.advanceTimersByTimeAsync(30_000)
      expect(api.fetchWebhookDeliveries).toHaveBeenCalledTimes(3)
    } finally {
      vi.useRealTimers()
    }
  })

  it('reads the addresses again when a test is read already ended', async () => {
    api.fetchWebhooks.mockResolvedValue(webhooks)
    api.fetchWebhookDeliveries.mockResolvedValue([])
    api.testWebhook.mockResolvedValue(undefined)
    const {
      result: { testWebhook },
    } = withSetup(() => {
      useWebhooks()
      useWebhookDeliveries(id)
      return useTestWebhook()
    })
    await flushPromises()
    expect(api.fetchWebhooks).toHaveBeenCalledTimes(1)
    // The collector posted it, and got a 410, before it was first read.
    api.fetchWebhookDeliveries.mockResolvedValue([
      { ...delivery('abandoned'), id: 'msg_test', last_status: 410 },
    ])
    await testWebhook(id)
    await flushPromises()
    expect(api.fetchWebhooks).toHaveBeenCalledTimes(2)
  })

  it('waits while a delivery is pending', () => {
    expect(waiting(undefined)).toBe(false)
    expect(waiting([delivery('delivered')])).toBe(false)
    expect(waiting([delivery('delivered'), delivery('pending')])).toBe(true)
  })
})
