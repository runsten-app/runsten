import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  createWebhook,
  deleteWebhook,
  fetchWebhookDeliveries,
  fetchWebhooks,
  rotateWebhookSecret,
  testWebhook,
  updateWebhook,
  webhookKeys,
} from '@/entities/webhook'
import webhooks from '@fixtures/webhooks.json'
import { json, stubFetch } from '@test/http'

afterEach(() => vi.unstubAllGlobals())

const id = '00000000-0000-4000-8000-000000000001'
const hook = webhooks.items[0]
const secret = { webhook: hook, secret: 'whsec_' + 'a'.repeat(32) }
const delivery = {
  id: '00000000-0000-4000-8000-0000000000d1',
  event_type: 'webhook.test',
  state: 'pending',
  created_at: '2026-09-28T06:00:00Z',
  attempts: 0,
  next_attempt_at: '2026-09-28T06:00:00Z',
  last_attempt_at: null,
  last_status: null,
  last_failure: null,
  delivered_at: null,
  abandoned_at: null,
}

describe('webhooks API', () => {
  it('lists, adds, changes, removes, replaces the secret, tests, and reads the deliveries', async () => {
    const requests = stubFetch({
      'GET /webhooks': () => json(webhooks),
      'POST /webhooks': () => json(secret, 201),
      [`PUT /webhooks/${id}`]: () => json(hook),
      [`DELETE /webhooks/${id}`]: () => new Response(null, { status: 204 }),
      [`POST /webhooks/${id}/secret`]: () => json(secret),
      [`POST /webhooks/${id}/test`]: () => json(delivery, 202),
      [`GET /webhooks/${id}/deliveries`]: () => json({ items: [delivery] }),
    })
    const create = { url: hook?.url ?? '', description: 'n8n', events: ['trip.completed' as const] }
    const update = { ...create, enabled: false }
    expect(await fetchWebhooks()).toEqual(webhooks)
    expect(await createWebhook(create)).toEqual(secret)
    expect(await updateWebhook(id, update)).toEqual(hook)
    await deleteWebhook(id)
    expect(await rotateWebhookSecret(id)).toEqual(secret)
    expect(await testWebhook(id)).toEqual(delivery)
    expect(await fetchWebhookDeliveries(id)).toEqual([delivery])
    expect(requests.map((r) => r.method)).toEqual([
      'GET',
      'POST',
      'PUT',
      'DELETE',
      'POST',
      'POST',
      'GET',
    ])
    expect(await requests[1]?.json()).toEqual(create)
    expect(await requests[2]?.json()).toEqual(update)
  })

  it('names its queries', () => {
    expect(webhookKeys.list()).toEqual(['webhooks'])
    expect(webhookKeys.deliveries(id)).toEqual(['webhooks', id, 'deliveries'])
  })
})
