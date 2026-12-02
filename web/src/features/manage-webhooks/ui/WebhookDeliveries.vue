<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { WebhookDelivery, WebhookDeliveryFailure } from '@/entities/webhook'
import { useFormat, useNow } from '@/shared/lib'
import { useWebhookDeliveries } from '../composables/useWebhooks'

// WebhookDeliveries lists the latest deliveries of an address, newest first: the event,
// when it was queued, the attempts and where it stands. It reads them again every few
// seconds while one is pending, so that a test shows its outcome.
const props = defineProps<{ id: string; headingId: string }>()
const { t } = useI18n()
const f = useFormat()
const now = useNow()
const { deliveries, isPending, error } = useWebhookDeliveries(() => props.id)

const events: Record<WebhookDelivery['event_type'], () => string> = {
  'trip.completed': () => t('webhooks.deliveries.event.tripCompleted'),
  'charge.completed': () => t('webhooks.deliveries.event.chargeCompleted'),
  'webhook.test': () => t('webhooks.deliveries.event.test'),
}
const failures: Record<WebhookDeliveryFailure, (d: WebhookDelivery) => string> = {
  unreachable: () => t('webhooks.deliveries.failure.unreachable'),
  refused_address: () => t('webhooks.deliveries.failure.refusedAddress'),
  tls: () => t('webhooks.deliveries.failure.tls'),
  timeout: () => t('webhooks.deliveries.failure.timeout'),
  redirect: () => t('webhooks.deliveries.failure.redirect'),
  http_status: (d) => t('webhooks.deliveries.failure.httpStatus', { status: d.last_status ?? 0 }),
}

// reason is what the latest attempt got: its failure, or the status a delivery got.
function reason(d: WebhookDelivery): string {
  if (d.last_failure) return failures[d.last_failure](d)
  if (d.last_status) return t('webhooks.deliveries.status', { status: d.last_status })
  return ''
}

// outcome tells where a delivery stands, with what its latest attempt got.
function outcome(d: WebhookDelivery): string {
  const r = reason(d)
  const last = r ? t('webhooks.deliveries.lastAttempt', { reason: r }) : ''
  const next = d.next_attempt_at ? f.dateTime(d.next_attempt_at, now.value) : ''
  const lines = {
    delivered: [t('webhooks.deliveries.delivered', { at: when(d.delivered_at, d) }), r],
    abandoned: [t('webhooks.deliveries.abandoned', { at: when(d.abandoned_at, d) }), last],
    pending: [
      !next
        ? t('webhooks.deliveries.pending')
        : d.attempts
          ? t('webhooks.deliveries.retry', { at: next })
          : t('webhooks.deliveries.queued', { at: next }),
      last,
    ],
  }[d.state]
  return lines.filter(Boolean).join(' \u00b7 ')
}
const when = (iso: string | null, d: WebhookDelivery) => f.dateTime(iso ?? d.created_at, now.value)
</script>

<template>
  <div class="deliveries">
    <v-alert v-if="error" type="error" variant="tonal">
      {{ t('webhooks.deliveries.error') }}
    </v-alert>
    <v-progress-linear
      v-else-if="isPending"
      indeterminate
      :aria-label="t('webhooks.deliveries.loading')"
    />
    <p v-else-if="!deliveries?.length" class="none text-body-medium">
      {{ t('webhooks.deliveries.none') }}
    </p>
    <ul v-else :aria-labelledby="headingId" class="delivery-list">
      <li
        v-for="d in deliveries"
        :key="d.id"
        class="delivery text-body-medium"
        :data-state="d.state"
      >
        <span class="text-title-small">{{ events[d.event_type]() }}</span>
        <span class="text-medium-emphasis">
          · {{ f.dateTime(d.created_at, now) }} ·
          {{ t('webhooks.deliveries.attempts', d.attempts) }}
        </span>
        <p class="outcome">{{ outcome(d) }}</p>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.delivery-list {
  list-style: none;
  padding: 0;
  margin: 0;
  display: grid;
  gap: 12px;
}
.outcome {
  overflow-wrap: anywhere;
}
</style>
