import type { components } from '@/shared/api'

// Webhook is an address of the account the settled trips and charges are posted to,
// signed with its secret. The secret only comes back once, when it is issued or replaced
// (WebhookSecret).
export type Webhook = components['schemas']['Webhook']
export type WebhookList = components['schemas']['WebhookList']
export type WebhookCreate = components['schemas']['WebhookCreate']
export type WebhookUpdate = components['schemas']['WebhookUpdate']
export type WebhookSecret = components['schemas']['WebhookSecret']
export type WebhookEvent = WebhookCreate['events'][number]
export type WebhookDisabledReason = NonNullable<Webhook['disabled_reason']>
// WebhookDelivery is an event posted to an address, with the outcome of its attempts.
export type WebhookDelivery = components['schemas']['Delivery']
export type WebhookDeliveryFailure = NonNullable<WebhookDelivery['last_failure']>

// webhookEvents are the events an address may want, in the order they are offered.
export const webhookEvents: readonly WebhookEvent[] = ['trip.completed', 'charge.completed']
