import { describe, expect, it } from 'vitest'
import type { Webhook } from '@/entities/webhook'
import { draftOf, hostOf, validate, webhookLimits } from '@/features/manage-webhooks'
import webhooks from '@fixtures/webhooks.json'

const stored = webhooks.items[0] as Webhook
const draft = (more: Partial<ReturnType<typeof draftOf>> = {}) => ({
  ...draftOf(null),
  url: 'https://n8n.example.com/webhook/runsten',
  ...more,
})

describe('draftOf', () => {
  it('wants every event, enabled, for a new address', () => {
    expect(draftOf(null)).toEqual({
      url: '',
      description: '',
      events: ['trip.completed', 'charge.completed'],
      enabled: true,
    })
  })

  it('takes what an address has, disabled included', () => {
    const disabled: Webhook = {
      ...stored,
      enabled: false,
      disabled_at: '2026-09-29T00:00:00Z',
      disabled_reason: 'gone',
    }
    expect(draftOf(stored)).toEqual({
      url: stored.url,
      description: 'n8n',
      events: ['charge.completed', 'trip.completed'],
      enabled: true,
    })
    expect(draftOf(disabled).enabled).toBe(false)
  })
})

describe('validate', () => {
  it('gives the body, trimmed, with the events in their order', () => {
    const { issues, body } = validate(
      draft({
        url: ' https://n8n.example.com/webhook/runsten?token=abc ',
        description: ' n8n ',
        events: ['charge.completed', 'trip.completed'],
      }),
      false,
    )
    expect(issues).toEqual([])
    expect(body).toEqual({
      url: 'https://n8n.example.com/webhook/runsten?token=abc',
      description: 'n8n',
      events: ['trip.completed', 'charge.completed'],
      enabled: true,
    })
  })

  it.each([
    ['', 'required'],
    ['n8n.example.com/hook', 'scheme'],
    ['ftp://example.com/hook', 'scheme'],
    ['https:///hook', 'host'],
    ['https://', 'host'],
    ['https://user:secret@example.com/hook', 'credentials'],
    ['https://example.com/hook#top', 'fragment'],
    ['https://example.com/hook#', 'fragment'],
    ['https://example.com:99999/hook', 'port'],
    ['https://example.com:0/hook', 'port'],
    ['https://example.com/' + 'a'.repeat(webhookLimits.url), 'tooLong'],
  ])('refuses the address %j (%s)', (url, rule) => {
    const { issues, body } = validate(draft({ url }), false)
    expect(issues.map((i) => [i.field, i.rule])).toEqual([['webhook-url', rule]])
    expect(body).toBeNull()
  })

  it('accepts http, an IPv6 host and a port, unless the instance sends over HTTPS only', () => {
    for (const url of ['http://192.168.1.10:8123/api/webhook/x', 'http://[::1]:8080/hook']) {
      expect(validate(draft({ url }), false).issues).toEqual([])
    }
    expect(validate(draft({ url: 'HTTP://example.com/hook' }), true).issues).toEqual([
      { field: 'webhook-url', rule: 'tls' },
    ])
    expect(validate(draft({ url: 'HTTPS://example.com/hook' }), true).issues).toEqual([])
  })

  it('bounds the description, and wants an event', () => {
    const { issues } = validate(
      draft({ description: '€'.repeat(webhookLimits.description + 1), events: [] }),
      false,
    )
    expect(issues).toEqual([
      {
        field: 'webhook-description',
        rule: 'tooLong',
        params: { max: webhookLimits.description },
      },
      { field: 'webhook-events', rule: 'noEvent' },
    ])
    expect(
      validate(draft({ description: '€'.repeat(webhookLimits.description) }), false).issues,
    ).toEqual([])
  })

  it('carries whether the address is enabled', () => {
    expect(validate(draft({ enabled: false }), false).body?.enabled).toBe(false)
  })
})

describe('hostOf', () => {
  it.each([
    ['https://N8N.Example.com:5678/webhook', 'n8n.example.com'],
    ['http://[::1]:8080/hook', '::1'],
    ['not a url', null],
    ['', null],
  ])('%j → %j', (url, want) => {
    expect(hostOf(url)).toBe(want)
  })
})
