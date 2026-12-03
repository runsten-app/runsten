import { api, unwrap } from '@/shared/api'
import type {
  WebhookCreate,
  WebhookDelivery,
  WebhookList,
  WebhookSecret,
  WebhookUpdate,
  Webhook,
} from '../model/Webhook'

export function fetchWebhooks(): Promise<WebhookList> {
  return unwrap(api.GET('/webhooks'))
}

// createWebhook returns the webhook with its secret, which nothing returns again.
export function createWebhook(body: WebhookCreate): Promise<WebhookSecret> {
  return unwrap(api.POST('/webhooks', { body }))
}

// updateWebhook replaces what the user sets of an address: every field is sent.
export function updateWebhook(id: string, body: WebhookUpdate): Promise<Webhook> {
  return unwrap(api.PUT('/webhooks/{id}', { params: { path: { id } }, body }))
}

export async function deleteWebhook(id: string): Promise<void> {
  await unwrap(api.DELETE('/webhooks/{id}', { params: { path: { id } } }))
}

// rotateWebhookSecret issues a new secret; the previous one still signs for 24 hours.
export function rotateWebhookSecret(id: string): Promise<WebhookSecret> {
  return unwrap(api.POST('/webhooks/{id}/secret', { params: { path: { id } } }))
}

// testWebhook queues a webhook.test: its delivery is pending until the collector posts it.
export function testWebhook(id: string): Promise<WebhookDelivery> {
  return unwrap(api.POST('/webhooks/{id}/test', { params: { path: { id } } }))
}

// fetchWebhookDeliveries are the address's latest deliveries, newest first.
export async function fetchWebhookDeliveries(id: string): Promise<WebhookDelivery[]> {
  return (await unwrap(api.GET('/webhooks/{id}/deliveries', { params: { path: { id } } }))).items
}
