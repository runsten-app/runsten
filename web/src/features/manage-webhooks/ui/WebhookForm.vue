<script setup lang="ts">
import { mdiContentSave } from '@mdi/js'
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  webhookEvents,
  type Webhook,
  type WebhookEvent,
  type WebhookSecret,
} from '@/entities/webhook'
import { isApiError } from '@/shared/api'
import { useFormat, useNow } from '@/shared/lib'
import { ErrorSummary } from '@/shared/ui'
import { useCreateWebhook, useUpdateWebhook } from '../composables/useWebhooks'
import { draftOf, field, validate, webhookLimits, type Issue, type Rule } from '../model/validate'

// WebhookForm adds an address, or changes one (webhook): its URL, a note, the events it
// wants, and, for an address already there, whether it is enabled: an address disabled by
// the user, or by the collector after a 410 or days of failures, is enabled again here.
// It checks what the API checks, and tells the rest from the API's refusals.
const props = defineProps<{ webhook: Webhook | null; publicOnly: boolean }>()
const emit = defineEmits<{ saved: [secret: WebhookSecret | null]; cancel: [] }>()
const { t } = useI18n()
const f = useFormat()
const now = useNow()
const {
  createWebhook,
  isPending: creating,
  error: createError,
  reset: resetCreate,
} = useCreateWebhook()
const {
  updateWebhook,
  isPending: updating,
  error: updateError,
  reset: resetUpdate,
} = useUpdateWebhook()

const draft = ref(draftOf(props.webhook))
const sent = ref(false)
const pending = computed(() => creating.value || updating.value)
const error = computed(() => createError.value ?? updateError.value)

watch(
  draft,
  () => {
    // Not while a save runs: its failure would no longer be told.
    if (pending.value) return
    resetCreate()
    resetUpdate()
  },
  { deep: true },
)

const checked = computed(() => validate(draft.value, props.publicOnly))
const issues = computed(() => (sent.value ? checked.value.issues : []))
const messages: Record<Rule, (p: Record<string, number>) => string> = {
  required: () => t('webhooks.error.required'),
  tooLong: (p) => t('webhooks.error.tooLong', { max: p.max ?? 0 }),
  scheme: () => t('webhooks.error.scheme'),
  tls: () => t('webhooks.error.tls'),
  host: () => t('webhooks.error.host'),
  credentials: () => t('webhooks.error.credentials'),
  fragment: () => t('webhooks.error.fragment'),
  port: () => t('webhooks.error.port'),
  noEvent: () => t('webhooks.error.noEvent'),
}
const labels = computed<Record<string, string>>(() => ({
  [field.url]: t('webhooks.url'),
  [field.description]: t('webhooks.description'),
  [field.events]: t('webhooks.events.label'),
}))
const message = (i: Issue) => messages[i.rule](i.params ?? {})
const serverError = computed(() => {
  const e = error.value
  if (!e) return null
  if (isApiError(e, 'webhook_refused'))
    return { field: field.url, text: t('webhooks.error.refused') }
  if (isApiError(e, 'invalid_body'))
    return { field: field.url, text: t('webhooks.error.invalidBody') }
  if (isApiError(e, 'too_many_webhooks'))
    return { text: t('webhooks.error.tooMany', { max: webhookLimits.webhooks }) }
  if (isApiError(e, 'feature_unavailable')) return { text: t('webhooks.error.featureUnavailable') }
  if (isApiError(e, 'unavailable') || isApiError(e, 'network'))
    return { text: t('webhooks.error.unavailable') }
  return { text: t('webhooks.error.internal') }
})
const errorOf = (id: string) => {
  const i = issues.value.find((i) => i.field === id)
  if (i) return message(i)
  return serverError.value && 'field' in serverError.value && serverError.value.field === id
    ? serverError.value.text
    : undefined
}
const summary = computed(() => [
  ...issues.value.map((i) => ({
    field: i.field,
    text: t('webhooks.error.item', { field: labels.value[i.field] ?? '', message: message(i) }),
  })),
  ...(serverError.value ? [serverError.value] : []),
])
const summaryTitle = computed(() =>
  props.webhook ? t('webhooks.error.summaryEdit') : t('webhooks.error.summaryNew'),
)
const summaryRef = ref<InstanceType<typeof ErrorSummary> | null>(null)

// The events an address may want, named one by one: the i18n lint sees every key.
const eventLabels: Record<WebhookEvent, () => string> = {
  'trip.completed': () => t('webhooks.events.tripCompleted'),
  'charge.completed': () => t('webhooks.events.chargeCompleted'),
}
const eventHints: Record<WebhookEvent, () => string> = {
  'trip.completed': () => t('webhooks.events.tripCompletedHelp'),
  'charge.completed': () => t('webhooks.events.chargeCompletedHelp'),
}

// Why an address is disabled, told beside the box that enables it again.
const disabledWhy = computed(() => {
  const w = props.webhook
  if (!w || w.disabled_at === null) return ''
  const at = f.dateTime(w.disabled_at, now.value)
  if (w.disabled_reason === 'gone') return t('webhooks.state.gone', { at })
  if (w.disabled_reason === 'failing') return t('webhooks.state.failing', { at })
  return t('webhooks.state.user', { at })
})

async function submit() {
  sent.value = true
  const body = checked.value.body
  if (!body) {
    await nextTick()
    return summaryRef.value?.focus()
  }
  try {
    if (props.webhook) {
      await updateWebhook({ id: props.webhook.id, body })
      emit('saved', null)
    } else {
      emit(
        'saved',
        await createWebhook({ url: body.url, description: body.description, events: body.events }),
      )
    }
  } catch {
    await nextTick()
    summaryRef.value?.focus()
  }
}

// Shown on request, the form focuses its first field once mounted: no autofocus
// (Vuetify's takes the focus back 50 ms later).
onMounted(() => document.getElementById(field.url)?.focus())
</script>

<template>
  <v-form novalidate class="webhook-form" @submit.prevent="submit">
    <ErrorSummary v-if="summary.length" ref="summaryRef" :title="summaryTitle" :items="summary" />
    <v-text-field
      :id="field.url"
      v-model="draft.url"
      :label="t('webhooks.url')"
      :error-messages="errorOf(field.url)"
      :aria-invalid="errorOf(field.url) ? 'true' : undefined"
      :hint="publicOnly ? t('webhooks.urlHelpPublic') : t('webhooks.urlHelp')"
      persistent-hint
      inputmode="url"
      autocomplete="off"
      spellcheck="false"
      autocapitalize="none"
      class="wide mb-2"
    />
    <v-text-field
      :id="field.description"
      v-model="draft.description"
      :label="t('webhooks.description')"
      :error-messages="errorOf(field.description)"
      :aria-invalid="errorOf(field.description) ? 'true' : undefined"
      :hint="t('webhooks.descriptionHelp')"
      persistent-hint
      :counter="webhookLimits.description"
      autocomplete="off"
      class="wide mb-2"
    />
    <fieldset
      :id="field.events"
      tabindex="-1"
      :aria-describedby="errorOf(field.events) ? `${field.events}-error` : undefined"
      class="events mb-2"
    >
      <legend class="text-title-small mb-1">{{ t('webhooks.events.label') }}</legend>
      <v-checkbox
        v-for="e in webhookEvents"
        :key="e"
        v-model="draft.events"
        :value="e"
        :label="eventLabels[e]()"
        :hint="eventHints[e]()"
        persistent-hint
        class="event mb-1"
      />
      <p
        v-if="errorOf(field.events)"
        :id="`${field.events}-error`"
        class="text-body-small text-error"
      >
        {{ errorOf(field.events) }}
      </p>
    </fieldset>
    <v-checkbox
      v-if="webhook"
      v-model="draft.enabled"
      :label="t('webhooks.enabled')"
      :hint="disabledWhy || t('webhooks.enabledHelp')"
      persistent-hint
      class="enabled mb-2"
    />
    <div class="d-flex flex-wrap ga-3 mt-2">
      <v-btn
        type="submit"
        color="primary"
        :prepend-icon="mdiContentSave"
        :loading="pending"
        class="save"
      >
        {{ webhook ? t('webhooks.save') : t('webhooks.create') }}
      </v-btn>
      <v-btn variant="text" class="cancel" @click="emit('cancel')">
        {{ t('webhooks.cancel') }}
      </v-btn>
    </div>
  </v-form>
</template>

<style scoped>
.wide {
  max-width: 32rem;
}
.events {
  border: 0;
  padding: 0;
  margin-inline: 0;
}
</style>
