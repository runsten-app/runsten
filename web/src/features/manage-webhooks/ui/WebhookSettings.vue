<script setup lang="ts">
import {
  mdiCheck,
  mdiChevronDown,
  mdiChevronUp,
  mdiContentCopy,
  mdiDelete,
  mdiKeyChange,
  mdiOpenInNew,
  mdiPencil,
  mdiSend,
  mdiWebhook,
} from '@mdi/js'
import { computed, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  webhookEvents,
  type Webhook,
  type WebhookEvent,
  type WebhookSecret,
} from '@/entities/webhook'
import { isApiError } from '@/shared/api'
import { useFormat, useNow } from '@/shared/lib'
import {
  useDeleteWebhook,
  useRotateWebhookSecret,
  useTestWebhook,
  useWebhooks,
} from '../composables/useWebhooks'
import { hostOf, webhookLimits } from '../model/validate'
import WebhookDeliveries from './WebhookDeliveries.vue'
import WebhookForm from './WebhookForm.vue'

// Webhooks lists the addresses the account's settled trips and charges are posted to,
// adds, changes and removes them, replaces their secrets, sends a test event, and
// shows each one's latest deliveries, folded until asked. A secret is shown once, right
// after it is issued, with a button to copy it, and never again.
// locked: the account's offer leaves webhooks out: the addresses set before are shown,
// their deliveries too, and they may be removed; nothing else is offered.
defineProps<{ locked: boolean }>()
const { t } = useI18n()
const f = useFormat()
const now = useNow()
const { webhooks, isPending, error } = useWebhooks()

const items = computed(() => webhooks.value?.items ?? [])
const publicOnly = computed(() => webhooks.value?.public_only ?? false)
const full = computed(() => items.value.length >= webhookLimits.webhooks)

const newId = 'webhook-new'
const secretId = 'webhook-secret'
// form: 'new', the ID of the address being changed, or none.
const form = ref<string | null>(null)
const status = ref('')
const problem = ref('')
const revealed = ref<{ title: string; secret: string } | null>(null)
// Secrets issued while another is shown (two requests overlapping): each waits its turn,
// none is lost before its Done.
const queued: { title: string; secret: string }[] = []
const copied = ref(false)

async function reveal(title: string, secret: string) {
  if (revealed.value) {
    queued.push({ title, secret })
    return
  }
  copied.value = false
  revealed.value = { title, secret }
  await nextTick()
  document.getElementById(secretId)?.focus()
}
const expanded = ref<Set<string>>(new Set())

const label = (w: Webhook) => w.description || hostOf(w.url) || w.url
const guide = new URL('https://runsten.app/docs/guide/webhooks')

const eventNames: Record<WebhookEvent, () => string> = {
  'trip.completed': () => t('webhooks.events.tripCompleted'),
  'charge.completed': () => t('webhooks.events.chargeCompleted'),
}
// The API sorts an address's events by name: they are told in the order they are offered.
const eventsOf = (w: Webhook) =>
  webhookEvents
    .filter((e) => w.events.includes(e))
    .map((e) => eventNames[e]())
    .join(', ')

// state tells whether an address gets events, and why not.
function state(w: Webhook): string {
  if (w.disabled_at === null) return t('webhooks.state.active')
  const at = f.dateTime(w.disabled_at, now.value)
  if (w.disabled_reason === 'gone') return t('webhooks.state.gone', { at })
  if (w.disabled_reason === 'failing') return t('webhooks.state.failing', { at })
  return t('webhooks.state.user', { at })
}
// The previous secret still signs, beside the new one, for a day after a rotation.
const overlap = (w: Webhook) =>
  w.previous_secret_until !== null && Date.parse(w.previous_secret_until) > now.value
    ? t('webhooks.previousSecret', { at: f.dateTime(w.previous_secret_until, now.value) })
    : ''

// clear forgets the last outcome told; a secret shown stays until Done.
function clear() {
  status.value = ''
  problem.value = ''
}

// focusSection moves the focus after what had it is gone: the button that adds an
// address, else an address's deliveries, else the section itself (at ten addresses, or
// locked, there is no button to add one).
function focusSection() {
  const target =
    document.getElementById(newId) ??
    document.querySelector<HTMLElement>('.webhooks .toggle-deliveries') ??
    document.querySelector<HTMLElement>('.webhooks')
  target?.focus()
}

async function openNew() {
  clear()
  form.value = 'new'
}
function openEdit(w: Webhook) {
  clear()
  form.value = w.id
}
async function closeForm(focus: string) {
  form.value = null
  await nextTick()
  document.getElementById(focus)?.focus()
}

async function saved(w: Webhook | null, secret: WebhookSecret | null) {
  if (secret) {
    form.value = null
    await reveal(t('webhooks.created.title', { name: label(secret.webhook) }), secret.secret)
    return
  }
  await closeForm(w ? `webhook-edit-${w.id}` : newId)
  status.value = t('webhooks.saved')
}

async function copy() {
  if (!revealed.value) return
  try {
    await navigator.clipboard.writeText(revealed.value.secret)
    copied.value = true
    status.value = t('webhooks.created.copied')
  } catch {
    // Without the clipboard (a page over plain http), the field stays to copy by hand.
    status.value = t('webhooks.created.copyFailed')
  }
}

async function done() {
  revealed.value = null
  const next = queued.shift()
  if (next) return reveal(next.title, next.secret)
  await nextTick()
  focusSection()
}

function toggleDeliveries(id: string) {
  const next = new Set(expanded.value)
  if (!next.delete(id)) next.add(id)
  expanded.value = next
}

const { testWebhook } = useTestWebhook()
async function test(w: Webhook) {
  clear()
  try {
    await testWebhook(w.id)
    expanded.value = new Set(expanded.value).add(w.id)
    status.value = t('webhooks.test.queued', { name: label(w) })
  } catch (e) {
    if (isApiError(e, 'webhook_disabled')) problem.value = t('webhooks.test.disabled')
    else if (isApiError(e, 'feature_unavailable'))
      problem.value = t('webhooks.error.featureUnavailable')
    else if (isApiError(e, 'not_found')) problem.value = t('webhooks.error.gone')
    else if (isApiError(e, 'unavailable') || isApiError(e, 'network'))
      problem.value = t('webhooks.error.unavailable')
    else problem.value = t('webhooks.test.error')
  }
}

// The two confirmations, deleting and replacing a secret.
const asked = ref<{ kind: 'delete' | 'rotate'; webhook: Webhook } | null>(null)
const confirming = computed({
  get: () => asked.value !== null,
  set: (v) => {
    if (!v) asked.value = null
  },
})
const {
  deleteWebhook,
  isPending: deleting,
  error: deleteError,
  reset: resetDelete,
} = useDeleteWebhook()
const {
  rotateWebhookSecret,
  isPending: rotating,
  error: rotateError,
  reset: resetRotate,
} = useRotateWebhookSecret()
// What each confirmation says, written key by key: the i18n lint sees every key.
const words = computed(() => {
  const a = asked.value
  if (!a) return null
  const name = label(a.webhook)
  return a.kind === 'delete'
    ? {
        title: t('webhooks.delete.title', { name }),
        text: t('webhooks.delete.text'),
        error: t('webhooks.delete.error'),
        confirm: t('webhooks.delete.confirm'),
      }
    : {
        title: t('webhooks.rotate.confirmTitle', { name }),
        text: t('webhooks.rotate.text'),
        error: t('webhooks.rotate.error'),
        confirm: t('webhooks.rotate.confirm'),
      }
})
const askedError = computed(() =>
  asked.value?.kind === 'delete' ? deleteError.value : rotateError.value,
)
const asking = computed(() => (asked.value?.kind === 'delete' ? deleting.value : rotating.value))

function ask(kind: 'delete' | 'rotate', webhook: Webhook) {
  clear()
  resetDelete()
  resetRotate()
  asked.value = { kind, webhook }
}

async function confirmAsked() {
  const a = asked.value
  if (!a) return
  try {
    if (a.kind === 'delete') {
      await deleteWebhook(a.webhook.id)
      if (asked.value === a) asked.value = null
      await nextTick()
      focusSection()
      status.value = t('webhooks.delete.done', { name: label(a.webhook) })
    } else {
      const r = await rotateWebhookSecret(a.webhook.id)
      if (asked.value === a) asked.value = null
      await reveal(t('webhooks.rotate.title', { name: label(r.webhook) }), r.secret)
    }
  } catch {
    // Shown from the error, in the dialog.
  }
}
</script>

<template>
  <div class="webhooks" tabindex="-1">
    <p class="text-body-medium mb-4">{{ t('webhooks.help') }}</p>

    <v-alert v-if="error" type="error" variant="tonal" class="mb-4">
      {{ t('webhooks.loadError') }}
    </v-alert>
    <v-progress-linear
      v-else-if="isPending"
      indeterminate
      :aria-label="t('webhooks.loading')"
      class="mb-4"
    />
    <template v-else>
      <v-alert v-if="problem" type="error" variant="tonal" class="problem mb-4">
        {{ problem }}
      </v-alert>
      <p v-if="!items.length" class="none text-body-medium mb-4">{{ t('webhooks.none') }}</p>
      <v-list v-else class="tile-list hooks py-0 mb-4">
        <div v-for="(w, i) in items" :key="w.id" role="listitem" class="hook">
          <v-divider v-if="i > 0" />
          <div class="px-4 py-3">
            <WebhookForm
              v-if="form === w.id"
              :webhook="w"
              :public-only="publicOnly"
              @saved="saved(w, null)"
              @cancel="closeForm(`webhook-edit-${w.id}`)"
            />
            <template v-else>
              <div class="d-flex flex-wrap align-center ga-2">
                <div class="flex-grow-1 info">
                  <p class="host text-title-medium text-wrap">{{ hostOf(w.url) ?? w.url }}</p>
                  <p v-if="w.description" class="description text-body-medium text-wrap">
                    {{ w.description }}
                  </p>
                  <p class="url text-body-small text-medium-emphasis">{{ w.url }}</p>
                  <p class="events text-body-medium text-medium-emphasis">{{ eventsOf(w) }}</p>
                  <p
                    class="state text-body-medium"
                    :class="{ 'text-error': w.disabled_reason && w.disabled_reason !== 'user' }"
                  >
                    {{ state(w) }}
                  </p>
                  <p v-if="overlap(w)" class="overlap text-body-medium text-medium-emphasis">
                    {{ overlap(w) }}
                  </p>
                </div>
              </div>
              <div class="d-flex flex-wrap ga-2 mt-2">
                <v-btn
                  v-if="!locked"
                  :id="`webhook-edit-${w.id}`"
                  :prepend-icon="mdiPencil"
                  variant="text"
                  class="edit"
                  :aria-label="t('webhooks.edit.label', { name: label(w) })"
                  @click="openEdit(w)"
                >
                  {{ t('webhooks.edit.button') }}
                </v-btn>
                <v-btn
                  v-if="!locked && w.disabled_at === null"
                  :prepend-icon="mdiSend"
                  variant="text"
                  class="test"
                  :aria-label="t('webhooks.test.label', { name: label(w) })"
                  @click="test(w)"
                >
                  {{ t('webhooks.test.button') }}
                </v-btn>
                <!-- Not while a secret is shown or being issued: a new one would hide it
                     before Done. -->
                <v-btn
                  v-if="!locked && !revealed && !rotating"
                  :prepend-icon="mdiKeyChange"
                  variant="text"
                  class="rotate"
                  :aria-label="t('webhooks.rotate.label', { name: label(w) })"
                  @click="ask('rotate', w)"
                >
                  {{ t('webhooks.rotate.button') }}
                </v-btn>
                <v-btn
                  :prepend-icon="mdiDelete"
                  variant="text"
                  color="error"
                  class="delete"
                  :aria-label="t('webhooks.delete.label', { name: label(w) })"
                  @click="ask('delete', w)"
                >
                  {{ t('webhooks.delete.button') }}
                </v-btn>
                <v-btn
                  :append-icon="expanded.has(w.id) ? mdiChevronUp : mdiChevronDown"
                  variant="text"
                  class="toggle-deliveries"
                  :aria-expanded="expanded.has(w.id) ? 'true' : 'false'"
                  :aria-controls="`webhook-deliveries-${w.id}`"
                  @click="toggleDeliveries(w.id)"
                >
                  {{ t('webhooks.deliveries.title') }}
                </v-btn>
              </div>
              <div v-if="expanded.has(w.id)" :id="`webhook-deliveries-${w.id}`" class="mt-3">
                <h4 :id="`webhook-deliveries-title-${w.id}`" class="d-sr-only">
                  {{ t('webhooks.deliveries.label', { name: label(w) }) }}
                </h4>
                <WebhookDeliveries :id="w.id" :heading-id="`webhook-deliveries-title-${w.id}`" />
              </div>
            </template>
          </div>
        </div>
      </v-list>
    </template>

    <v-alert
      v-if="revealed"
      type="success"
      variant="tonal"
      :title="revealed.title"
      class="created mb-4"
    >
      <p class="text-body-medium mb-3">{{ t('webhooks.created.once') }}</p>
      <div class="d-flex flex-wrap align-center ga-2">
        <v-text-field
          :id="secretId"
          :model-value="revealed.secret"
          :label="t('webhooks.created.label')"
          readonly
          hide-details
          class="secret"
          @focus="($event.target as HTMLInputElement).select()"
        />
        <v-btn
          :prepend-icon="copied ? mdiCheck : mdiContentCopy"
          variant="tonal"
          class="copy"
          @click="copy"
        >
          {{ t('webhooks.created.copy') }}
        </v-btn>
      </div>
      <p class="text-body-medium mt-3">
        {{ t('webhooks.created.verify') }}
        <a :href="guide.href" target="_blank" rel="noreferrer" class="guide">
          {{ t('webhooks.created.guide')
          }}<v-icon :icon="mdiOpenInNew" size="x-small" class="ms-1" />
          <span class="d-sr-only">{{ t('webhooks.created.newTab') }}</span>
        </a>
      </p>
      <v-btn variant="text" class="done mt-2" @click="done">
        {{ t('webhooks.created.done') }}
      </v-btn>
    </v-alert>

    <template v-if="!isPending && !error">
      <WebhookForm
        v-if="form === 'new'"
        :webhook="null"
        :public-only="publicOnly"
        @saved="(secret) => saved(null, secret)"
        @cancel="closeForm(newId)"
      />
      <p v-else-if="!locked && full" class="limit text-body-medium">
        {{ t('webhooks.limit', { max: webhookLimits.webhooks }) }}
      </p>
      <v-btn
        v-else-if="!locked && !revealed"
        :id="newId"
        :prepend-icon="mdiWebhook"
        variant="tonal"
        class="new"
        @click="openNew"
      >
        {{ t('webhooks.new') }}
      </v-btn>
    </template>

    <v-dialog v-model="confirming" max-width="28rem" aria-labelledby="webhook-confirm-title">
      <v-card v-if="asked && words">
        <v-card-title id="webhook-confirm-title" tag="h2" class="text-title-large text-wrap">
          {{ words.title }}
        </v-card-title>
        <v-card-text>
          <p class="text-body-medium">{{ words.text }}</p>
          <v-alert v-if="askedError" type="error" variant="tonal" class="mt-4">
            {{ words.error }}
          </v-alert>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="confirming = false">{{ t('webhooks.cancel') }}</v-btn>
          <v-btn
            :color="asked.kind === 'delete' ? 'error' : 'primary'"
            variant="flat"
            :loading="asking"
            class="confirm"
            @click="confirmAsked"
          >
            {{ words.confirm }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
    <p role="status" class="status text-body-medium mt-2">{{ status }}</p>
  </div>
</template>

<style scoped>
.info {
  min-width: 0;
}
.url {
  overflow-wrap: anywhere;
}
.secret {
  max-width: 32rem;
  min-width: min(100%, 20rem);
}
</style>
