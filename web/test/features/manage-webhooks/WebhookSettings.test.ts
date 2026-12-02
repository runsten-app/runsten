import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Webhook, WebhookDelivery, WebhookList, WebhookSecret } from '@/entities/webhook'
import { WebhookSettings } from '@/features/manage-webhooks'
import { ApiError } from '@/shared/api'
import { i18n } from '@/shared/i18n'
import fixture from '@fixtures/webhooks.json'
import { mountWith } from '@test/utils'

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

const n8n = fixture.items[0] as Webhook
const secret = 'whsec_' + 'a'.repeat(32)
const gone: Webhook = {
  ...n8n,
  id: '00000000-0000-4000-8000-000000000002',
  url: 'http://192.168.1.20:8123/api/webhook/runsten',
  description: '',
  events: ['trip.completed'],
  enabled: false,
  disabled_at: '2026-09-29T10:00:00Z',
  disabled_reason: 'gone',
}
const rotated: Webhook = { ...n8n, previous_secret_until: '2026-09-29T05:00:00Z' }
const list = (items: Webhook[], publicOnly = false): WebhookList => ({
  items,
  public_only: publicOnly,
})
const delivery = (more: Partial<WebhookDelivery>): WebhookDelivery => ({
  id: '00000000-0000-4000-8000-0000000000d1',
  event_type: 'trip.completed',
  state: 'delivered',
  created_at: '2026-09-28T06:00:00Z',
  attempts: 1,
  next_attempt_at: null,
  last_attempt_at: '2026-09-28T06:00:01Z',
  last_status: 200,
  last_failure: null,
  delivered_at: '2026-09-28T06:00:01Z',
  abandoned_at: null,
  ...more,
})

let wrapper: VueWrapper | undefined

beforeEach(() => {
  for (const f of Object.values(api)) f.mockReset()
  i18n.global.locale.value = 'en'
  api.fetchWebhookDeliveries.mockResolvedValue([])
  vi.useFakeTimers({ now: Date.parse('2026-09-28T07:05:00Z'), toFake: ['Date'] })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.useRealTimers()
})

async function mounted(items: Webhook[] = [n8n], locked = false, publicOnly = false) {
  api.fetchWebhooks.mockResolvedValue(list(items, publicOnly))
  wrapper = mountWith(WebhookSettings, { props: { locked }, attachTo: document.body }).wrapper
  await flushPromises()
  return wrapper
}
const w = () => {
  if (!wrapper) throw new Error('not mounted')
  return wrapper
}
const status = () => w().find('[role="status"]').text()
const summary = () =>
  w()
    .findAll('.error-summary li')
    .map((li) => li.text())
async function submit() {
  await w().find('form').trigger('submit')
  await flushPromises()
}
const dialog = () => document.body.querySelector('.v-overlay--active') as HTMLElement | null
const confirm = () => document.body.querySelector<HTMLButtonElement>('.confirm')?.click()
const cancelDialog = () =>
  [...(dialog()?.querySelectorAll('button') ?? [])]
    .find((b) => b.textContent?.trim() === 'Cancel')
    ?.click()

describe('WebhookSettings', () => {
  it('lists the addresses, the host first, with their events and state', async () => {
    await mounted([n8n, gone])
    const items = w().findAll('.hook')
    expect(items).toHaveLength(2)
    expect(items[0]?.find('.host').text()).toBe('n8n.example.com')
    expect(items[0]?.find('.description').text()).toBe('n8n')
    expect(items[0]?.find('.url').text()).toBe('https://n8n.example.com/webhook/runsten?token=abc')
    expect(items[0]?.find('.events').text()).toBe('Trip completed, Charge completed')
    expect(items[0]?.find('.state').text()).toBe('Active')
    expect(items[1]?.find('.host').text()).toBe('192.168.1.20')
    expect(items[1]?.find('.description').exists()).toBe(false)
    expect(items[1]?.find('.state').text()).toContain('the address answered 410 Gone')
    expect(items[1]?.find('.state').classes()).toContain('text-error')
    // A paused address cannot be tested: the API refuses it.
    expect(items[1]?.find('.test').exists()).toBe(false)
    expect(items[0]?.find('.test').exists()).toBe(true)
  })

  it.each([
    ['user', 'Paused by you', false],
    ['failing', 'every delivery to it failed for five days', true],
  ] as const)('tells an address disabled as %s', async (reason, text, error) => {
    await mounted([{ ...gone, disabled_reason: reason }])
    const state = w().find('.state')
    expect(state.text()).toContain(text)
    expect(state.classes().includes('text-error')).toBe(error)
  })

  it('tells that the previous secret still signs, for a day after a rotation', async () => {
    await mounted([rotated])
    expect(w().find('.overlap').text()).toContain('still signs the deliveries until')
    w().unmount()
    await mounted([{ ...rotated, previous_secret_until: '2026-09-27T05:00:00Z' }])
    expect(w().find('.overlap').exists()).toBe(false)
  })

  it('says when there is none, or when they cannot be loaded', async () => {
    await mounted([])
    expect(w().find('.none').text()).toBe('No webhook yet.')
    w().unmount()
    api.fetchWebhooks.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    wrapper = mountWith(WebhookSettings, { props: { locked: false } }).wrapper
    await flushPromises()
    expect(w().text()).toContain('The webhooks could not be loaded.')
    expect(w().find('.new').exists()).toBe(false)
  })

  it('adds an address, shows its secret once, and copies it', async () => {
    await mounted([])
    await w().find('.new').trigger('click')
    expect(document.activeElement?.id).toBe('webhook-url')
    expect(w().text()).toContain('http:// or https://')
    await w().find('#webhook-url').setValue('  https://hooks.example.com/runsten ')
    await w().find('#webhook-description').setValue('Home Assistant')
    const created: WebhookSecret = {
      webhook: { ...n8n, url: 'https://hooks.example.com/runsten', description: 'Home Assistant' },
      secret,
    }
    api.createWebhook.mockResolvedValue(created)
    await submit()
    expect(api.createWebhook).toHaveBeenCalledWith({
      url: 'https://hooks.example.com/runsten',
      description: 'Home Assistant',
      events: ['trip.completed', 'charge.completed'],
    })
    expect(w().find('form').exists()).toBe(false)
    expect(w().find('.created').text()).toContain('Webhook Home Assistant added')
    expect(w().find('.created').text()).toContain('webhook-signature')
    expect(w().find('.guide').attributes('href')).toBe('https://runsten.app/docs/guide/webhooks')
    expect(w().find<HTMLInputElement>('#webhook-secret').element.value).toBe(secret)
    expect(document.activeElement?.id).toBe('webhook-secret')
    // While the secret is shown, no second button leads to another form.
    expect(w().find('.new').exists()).toBe(false)

    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    await w().find('.copy').trigger('click')
    await flushPromises()
    expect(writeText).toHaveBeenCalledWith(secret)
    expect(status()).toBe('Secret copied.')

    await w().find('.done').trigger('click')
    await flushPromises()
    expect(w().find('.created').exists()).toBe(false)
    expect(w().text()).not.toContain(secret)
    expect(document.activeElement?.id).toBe('webhook-new')
  })

  it('says how to copy by hand without the clipboard', async () => {
    await mounted([])
    await w().find('.new').trigger('click')
    await w().find('#webhook-url').setValue('https://hooks.example.com/runsten')
    api.createWebhook.mockResolvedValue({ webhook: n8n, secret })
    await submit()
    const writeText = vi.fn().mockRejectedValue(new Error('denied'))
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    await w().find('.copy').trigger('click')
    await flushPromises()
    expect(status()).toContain('copy it by hand')
  })

  it('tells what is wrong before sending, each line leading to its field', async () => {
    await mounted([])
    await w().find('.new').trigger('click')
    await w().find('#webhook-url').setValue('hooks.example.com')
    await w().find('#webhook-description').setValue('x'.repeat(201))
    for (const box of w().findAll<HTMLInputElement>('.event input')) await box.setValue(false)
    await submit()
    expect(api.createWebhook).not.toHaveBeenCalled()
    expect(summary()).toEqual([
      'Address: The address starts with http:// or https://.',
      'Description: 200 characters at most.',
      'Events: Choose at least one event.',
    ])
    expect(document.activeElement).toBe(w().find('.error-summary').element)
    expect(w().find('#webhook-url').attributes('aria-invalid')).toBe('true')
    expect(w().find('fieldset').attributes('aria-describedby')).toBe('webhook-events-error')

    // Each error goes as it is fixed.
    await w().find('#webhook-url').setValue('https://hooks.example.com/runsten')
    expect(summary()).toHaveLength(2)
  })

  it('asks for HTTPS only where the instance sends to the Internet only', async () => {
    await mounted([], false, true)
    await w().find('.new').trigger('click')
    expect(w().text()).toContain('https://, on the Internet')
    await w().find('#webhook-url').setValue('http://hooks.example.com/runsten')
    await submit()
    expect(summary()).toEqual([
      'Address: This instance sends over HTTPS only: start the address with https://.',
    ])
  })

  it.each([
    [
      new ApiError(400, 'webhook_refused', 'x'),
      'does not send to an address on a local network',
      true,
    ],
    [new ApiError(400, 'invalid_body', 'x'), 'This address is not accepted', true],
    [new ApiError(409, 'too_many_webhooks', 'x'), 'at most 10 webhooks', false],
    [new ApiError(403, 'feature_unavailable', 'x'), 'does not include webhooks', false],
    [new ApiError(502, 'unavailable', 'x'), 'Runsten is unreachable', false],
    [new ApiError(0, 'network', 'x'), 'Runsten is unreachable', false],
    [new ApiError(500, 'internal', 'x'), 'could not be saved', false],
  ])("tells the API's refusal %#", async (e, text, atField) => {
    await mounted([])
    await w().find('.new').trigger('click')
    await w().find('#webhook-url').setValue('https://192.168.1.20/runsten')
    api.createWebhook.mockRejectedValue(e)
    await submit()
    expect(w().find('.error-summary').text()).toContain(text)
    expect(w().find('form').exists()).toBe(true)
    expect(w().find('#webhook-url').attributes('aria-invalid')).toBe(atField ? 'true' : undefined)
    expect(document.activeElement).toBe(w().find('.error-summary').element)
  })

  it('tells a failed save even when the form is edited while it runs', async () => {
    await mounted([])
    await w().find('.new').trigger('click')
    await w().find('#webhook-url').setValue('https://hooks.example.com/runsten')
    let fail: (e: unknown) => void = () => {}
    api.createWebhook.mockReturnValue(new Promise((_, reject) => (fail = reject)))
    await w().find('form').trigger('submit')
    await flushPromises()
    await w().find('#webhook-description').setValue('typed meanwhile')
    fail(new ApiError(500, 'internal', 'boom'))
    await flushPromises()
    expect(summary()).toContain('The webhook could not be saved. Try again.')
  })

  it('cancels the form, the focus back on its button', async () => {
    await mounted([])
    await w().find('.new').trigger('click')
    await w().find('.cancel').trigger('click')
    await flushPromises()
    expect(w().find('form').exists()).toBe(false)
    expect(document.activeElement?.id).toBe('webhook-new')
  })

  it('offers no more address at the limit', async () => {
    const many = Array.from({ length: 10 }, (_, i) => ({
      ...n8n,
      id: `00000000-0000-4000-8000-00000000010${i}`,
    }))
    await mounted(many)
    expect(w().find('.new').exists()).toBe(false)
    expect(w().find('.limit').text()).toContain('limit of 10 webhooks')
  })

  it('changes an address, every field sent, and enables it again', async () => {
    await mounted([gone])
    await w().find('.edit').trigger('click')
    expect(document.activeElement?.id).toBe('webhook-url')
    expect(w().find<HTMLInputElement>('#webhook-url').element.value).toBe(gone.url)
    expect(w().find('.enabled').text()).toContain('the address answered 410 Gone')
    const box = w().find<HTMLInputElement>('.enabled input')
    expect(box.element.checked).toBe(false)
    await box.setValue(true)
    await w().find('#webhook-description').setValue('Home Assistant')
    api.updateWebhook.mockResolvedValue({ ...gone, enabled: true })
    await submit()
    expect(api.updateWebhook).toHaveBeenCalledWith(gone.id, {
      url: gone.url,
      description: 'Home Assistant',
      events: ['trip.completed'],
      enabled: true,
    })
    expect(w().find('form').exists()).toBe(false)
    expect(status()).toBe('Webhook saved.')
    expect(document.activeElement?.id).toBe(`webhook-edit-${gone.id}`)
  })

  it('sends a test, and shows the deliveries', async () => {
    await mounted([n8n])
    expect(w().find('.toggle-deliveries').attributes('aria-expanded')).toBe('false')
    api.testWebhook.mockResolvedValue(delivery({ event_type: 'webhook.test', state: 'pending' }))
    api.fetchWebhookDeliveries.mockResolvedValue([
      delivery({
        event_type: 'webhook.test',
        state: 'pending',
        attempts: 0,
        next_attempt_at: '2026-09-28T07:05:00Z',
        last_status: null,
        delivered_at: null,
      }),
    ])
    await w().find('.test').trigger('click')
    await flushPromises()
    expect(api.testWebhook).toHaveBeenCalledWith(n8n.id)
    expect(status()).toContain('Test event queued for n8n')
    expect(w().find('.toggle-deliveries').attributes('aria-expanded')).toBe('true')
    expect(w().find('.delivery').text()).toContain('Test')
    expect(w().find('.delivery').text()).toContain('not attempted yet')
    expect(w().find('.delivery').text()).toContain('Waiting to be sent, due')
  })

  it.each([
    [new ApiError(409, 'webhook_disabled', 'x'), 'This address is paused'],
    [new ApiError(403, 'feature_unavailable', 'x'), 'does not include webhooks'],
    [new ApiError(404, 'not_found', 'x'), 'no longer exists'],
    [new ApiError(502, 'unavailable', 'x'), 'Runsten is unreachable'],
    [new ApiError(500, 'internal', 'x'), 'test event could not be queued'],
  ])('tells why a test was refused %#', async (e, text) => {
    await mounted([n8n])
    api.testWebhook.mockRejectedValue(e)
    await w().find('.test').trigger('click')
    await flushPromises()
    expect(w().find('.problem').text()).toContain(text)
    expect(w().find('.toggle-deliveries').attributes('aria-expanded')).toBe('false')
  })

  it('folds the deliveries, and tells where each one stands', async () => {
    await mounted([n8n])
    api.fetchWebhookDeliveries.mockResolvedValue([
      delivery({ id: 'a' }),
      delivery({
        id: 'b',
        event_type: 'charge.completed',
        state: 'pending',
        attempts: 2,
        next_attempt_at: '2026-09-28T07:30:00Z',
        last_status: 502,
        last_failure: 'http_status',
        delivered_at: null,
      }),
      delivery({
        id: 'c',
        state: 'abandoned',
        attempts: 8,
        last_status: null,
        last_failure: 'timeout',
        delivered_at: null,
        abandoned_at: '2026-09-28T06:50:00Z',
      }),
      delivery({
        id: 'd',
        state: 'abandoned',
        last_status: null,
        last_failure: 'refused_address',
        delivered_at: null,
        abandoned_at: '2026-09-28T06:50:00Z',
      }),
    ])
    await w().find('.toggle-deliveries').trigger('click')
    await flushPromises()
    expect(w().find('.toggle-deliveries').attributes('aria-expanded')).toBe('true')
    const rows = w().findAll('.delivery')
    expect(rows.map((r) => r.attributes('data-state'))).toEqual([
      'delivered',
      'pending',
      'abandoned',
      'abandoned',
    ])
    expect(rows[0]?.text()).toContain('Trip completed')
    expect(rows[0]?.text()).toContain('1 attempt')
    expect(rows[0]?.text()).toContain('Delivered')
    expect(rows[0]?.text()).toContain('HTTP 200')
    expect(rows[1]?.text()).toContain('Charge completed')
    expect(rows[1]?.text()).toContain('2 attempts')
    expect(rows[1]?.text()).toContain('Failed, next attempt')
    expect(rows[1]?.text()).toContain('last attempt: answered with HTTP 502')
    expect(rows[2]?.text()).toContain('Abandoned')
    expect(rows[2]?.text()).toContain('last attempt: no answer within 10 seconds')
    expect(rows[3]?.text()).toContain('does not send to this host')

    await w().find('.toggle-deliveries').trigger('click')
    expect(w().find('.delivery').exists()).toBe(false)
  })

  it.each([
    ['unreachable', 'no connection to the host'],
    ['tls', 'the TLS handshake failed'],
    ['redirect', 'a redirection, which is not followed'],
  ] as const)('tells a delivery that failed as %s', async (failure, text) => {
    await mounted([n8n])
    api.fetchWebhookDeliveries.mockResolvedValue([
      delivery({
        state: 'pending',
        next_attempt_at: '2026-09-28T07:30:00Z',
        last_status: null,
        last_failure: failure,
        delivered_at: null,
      }),
    ])
    await w().find('.toggle-deliveries').trigger('click')
    await flushPromises()
    expect(w().find('.delivery').text()).toContain(text)
  })

  it('says when there is no delivery, or when they cannot be loaded', async () => {
    await mounted([n8n])
    await w().find('.toggle-deliveries').trigger('click')
    await flushPromises()
    expect(w().find('.deliveries .none').text()).toBe('No delivery yet.')
    await w().find('.toggle-deliveries').trigger('click')
    api.fetchWebhookDeliveries.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    // Another address: another query, not kept.
    w().unmount()
    await mounted([{ ...n8n, id: '00000000-0000-4000-8000-000000000009' }])
    await w().find('.toggle-deliveries').trigger('click')
    await flushPromises()
    expect(w().find('.deliveries').text()).toContain('could not be loaded')
  })

  it('removes an address after a confirmation', async () => {
    await mounted([n8n])
    await w().find('.delete').trigger('click')
    await flushPromises()
    expect(dialog()?.textContent).toContain('Remove n8n?')
    api.deleteWebhook.mockRejectedValueOnce(new ApiError(500, 'internal', 'boom'))
    confirm()
    await flushPromises()
    expect(document.body.textContent).toContain('The webhook could not be removed.')

    api.deleteWebhook.mockResolvedValue(undefined)
    api.fetchWebhooks.mockResolvedValue(list([]))
    confirm()
    await flushPromises()
    expect(api.deleteWebhook).toHaveBeenCalledWith(n8n.id)
    expect(w().find('.hook').exists()).toBe(false)
    expect(status()).toBe('Webhook n8n removed.')
    expect(document.activeElement?.id).toBe('webhook-new')
  })

  it('replaces the secret after a confirmation, and shows the new one once', async () => {
    await mounted([n8n])
    await w().find('.rotate').trigger('click')
    await flushPromises()
    expect(dialog()?.textContent).toContain('Replace the secret of n8n?')
    expect(dialog()?.textContent).toContain('24 hours')
    api.rotateWebhookSecret.mockRejectedValueOnce(new ApiError(500, 'internal', 'boom'))
    confirm()
    await flushPromises()
    expect(document.body.textContent).toContain('The secret could not be replaced.')

    api.rotateWebhookSecret.mockResolvedValue({ webhook: rotated, secret })
    api.fetchWebhooks.mockResolvedValue(list([rotated]))
    confirm()
    await flushPromises()
    expect(api.rotateWebhookSecret).toHaveBeenCalledWith(n8n.id)
    expect(w().find('.created').text()).toContain('New secret for n8n')
    expect(w().find<HTMLInputElement>('#webhook-secret').element.value).toBe(secret)
    expect(document.activeElement?.id).toBe('webhook-secret')
    expect(w().find('.overlap').exists()).toBe(true)
  })

  it('keeps a secret shown until Done, a confirmation cancelled meanwhile', async () => {
    await mounted([n8n])
    api.rotateWebhookSecret.mockResolvedValue({ webhook: rotated, secret })
    api.fetchWebhooks.mockResolvedValue(list([rotated]))
    await w().find('.rotate').trigger('click')
    await flushPromises()
    confirm()
    await flushPromises()
    await w().find('.delete').trigger('click')
    await flushPromises()
    cancelDialog()
    await flushPromises()
    expect(api.deleteWebhook).not.toHaveBeenCalled()
    expect(w().find<HTMLInputElement>('#webhook-secret').element.value).toBe(secret)
    // No other secret can replace it before Done.
    expect(w().find('.rotate').exists()).toBe(false)
  })

  it('keeps a newer confirmation open when an earlier request ends', async () => {
    await mounted([n8n])
    let finish = () => {}
    api.deleteWebhook.mockReturnValue(new Promise<void>((r) => (finish = r)))
    await w().find('.delete').trigger('click')
    await flushPromises()
    confirm()
    await flushPromises()
    // Closed while it runs, then another confirmation opened.
    cancelDialog()
    await flushPromises()
    await w().find('.rotate').trigger('click')
    await flushPromises()
    finish()
    await flushPromises()
    expect(dialog()?.textContent).toContain('Replace the secret of n8n?')
  })

  it('issues no second secret while one is being issued', async () => {
    await mounted([n8n, gone])
    api.rotateWebhookSecret.mockReturnValue(new Promise(() => {}))
    await w().findAll('.rotate')[0]?.trigger('click')
    await flushPromises()
    confirm()
    await flushPromises()
    cancelDialog()
    await flushPromises()
    expect(w().find('.rotate').exists()).toBe(false)
  })

  it('shows each secret of overlapping requests in turn', async () => {
    await mounted([n8n])
    let rotated2: (r: WebhookSecret) => void = () => {}
    api.rotateWebhookSecret.mockReturnValue(new Promise<WebhookSecret>((r) => (rotated2 = r)))
    await w().find('.rotate').trigger('click')
    await flushPromises()
    confirm()
    await flushPromises()
    cancelDialog()
    await flushPromises()
    // An address added while the rotation runs.
    await w().find('.new').trigger('click')
    await w().find('#webhook-url').setValue('https://hooks.example.com/runsten')
    const other = 'whsec_' + 'b'.repeat(32)
    api.createWebhook.mockResolvedValue({
      webhook: { ...n8n, description: 'Other' },
      secret: other,
    })
    await submit()
    expect(w().find<HTMLInputElement>('#webhook-secret').element.value).toBe(other)
    rotated2({ webhook: rotated, secret })
    await flushPromises()
    expect(w().find<HTMLInputElement>('#webhook-secret').element.value).toBe(other)
    await w().find('.done').trigger('click')
    await flushPromises()
    expect(w().find<HTMLInputElement>('#webhook-secret').element.value).toBe(secret)
    await w().find('.done').trigger('click')
    await flushPromises()
    expect(w().find('.created').exists()).toBe(false)
  })

  it('moves the focus to the section when no button to add one is left', async () => {
    await mounted([n8n], true)
    api.deleteWebhook.mockResolvedValue(undefined)
    api.fetchWebhooks.mockResolvedValue(list([], false))
    await w().find('.delete').trigger('click')
    await flushPromises()
    confirm()
    await flushPromises()
    expect(document.activeElement?.classList.contains('webhooks')).toBe(true)
  })

  it("locks what the account's offer leaves out: the addresses stay, and may be removed", async () => {
    await mounted([n8n], true)
    expect(w().find('.hook').exists()).toBe(true)
    for (const c of ['.new', '.edit', '.test', '.rotate', 'form']) {
      expect(w().find(c).exists(), c).toBe(false)
    }
    expect(w().find('.delete').exists()).toBe(true)
    expect(w().find('.toggle-deliveries').exists()).toBe(true)
    expect(w().find('.limit').exists()).toBe(false)
  })
})
