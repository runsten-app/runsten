import {
  webhookEvents,
  type Webhook,
  type WebhookEvent,
  type WebhookUpdate,
} from '@/entities/webhook'

// The API's bounds of a webhook (POST and PUT /webhooks): change them with it.
export const webhookLimits = { url: 2048, description: 200, webhooks: 10 }

// field names the elements that show each issue: the error summary leads there.
export const field = {
  url: 'webhook-url',
  description: 'webhook-description',
  events: 'webhook-events',
} as const

// Draft is the form as typed.
export type Draft = {
  url: string
  description: string
  events: WebhookEvent[]
  enabled: boolean
}

export type Rule =
  | 'required'
  | 'tooLong'
  | 'scheme'
  | 'tls'
  | 'host'
  | 'credentials'
  | 'fragment'
  | 'port'
  | 'noEvent'
export type Issue = { field: string; rule: Rule; params?: Record<string, number> }
export type Checked = { issues: Issue[]; body: WebhookUpdate | null }

// draftOf is the form for an address, or for a new one: it wants every event, enabled.
export function draftOf(w: Webhook | null): Draft {
  return {
    url: w?.url ?? '',
    description: w?.description ?? '',
    events: w ? [...w.events] : [...webhookEvents],
    enabled: w ? w.disabled_at === null : true,
  }
}

// hostOf is the host of an address, as it is shown first: lowercase, without brackets or
// port. Null: not an URL.
export function hostOf(url: string): string | null {
  try {
    const u = new URL(url)
    return u.hostname ? u.hostname.toLowerCase().replace(/^\[|\]$/g, '') : null
  } catch {
    return null
  }
}

const length = (s: string) => [...s].length

function checkURL(url: string, publicOnly: boolean): Issue | null {
  const at = (rule: Rule, params?: Record<string, number>): Issue => ({
    field: field.url,
    rule,
    ...(params && { params }),
  })
  if (!url) return at('required')
  if (length(url) > webhookLimits.url) return at('tooLong', { max: webhookLimits.url })
  const scheme = /^([a-z][a-z0-9+.-]*):/i.exec(url)?.[1]?.toLowerCase()
  if (scheme !== 'http' && scheme !== 'https') return at('scheme')
  // A host follows "//" at once: the API refuses "https:///path".
  if (!/^[a-z]+:\/\/[^/?#]/i.test(url)) return at('host')
  let u: URL
  try {
    u = new URL(url)
  } catch {
    // An invalid port is the most common cause, as https://host:99999.
    return /:\d+(\/|$)/.test(url) ? at('port') : at('host')
  }
  if (!u.hostname) return at('host')
  if (u.username || u.password) return at('credentials')
  if (u.hash || url.endsWith('#')) return at('fragment')
  if (u.port === '0') return at('port')
  if (publicOnly && scheme !== 'https') return at('tls')
  return null
}

// validate checks the form with the API's rules, and gives the body to send. Whether the
// address is on a local network, the API alone tells (it may resolve names).
export function validate(d: Draft, publicOnly: boolean): Checked {
  const url = d.url.trim()
  const description = d.description.trim()
  const issues: Issue[] = []
  const urlIssue = checkURL(url, publicOnly)
  if (urlIssue) issues.push(urlIssue)
  if (length(description) > webhookLimits.description)
    issues.push({
      field: field.description,
      rule: 'tooLong',
      params: { max: webhookLimits.description },
    })
  if (!d.events.length) issues.push({ field: field.events, rule: 'noEvent' })
  if (issues.length) return { issues, body: null }
  return {
    issues,
    // In the order the events are offered, each once.
    body: {
      url,
      description,
      events: webhookEvents.filter((e) => d.events.includes(e)),
      enabled: d.enabled,
    },
  }
}
