<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { changeInstallation } from '@/entities/charge'
import { ErrorSummary } from '@/shared/ui'
import { useInstallations } from '../composables/useInstallations'
import { validate } from '../model/installation'

const { t } = useI18n()
const open = ref(false)
const { places, placeError, data, error, refetch, isFetching } = useInstallations(open)
const heading = ref<HTMLElement>()
const name = ref('')
const place = ref('')
const source = ref('ha')
const code = ref('')
const busy = ref(false)
const failed = ref(false)
const copied = ref(false)
const sent = ref(false)
const disconnected = ref(false)
const summary = ref<InstanceType<typeof ErrorSummary>>()
const checked = computed(() => validate(name.value, place.value, source.value))
const fields = ['name', 'place', 'source'] as const
const messages = computed(() => ({
  name: t('installations.invalid.name'),
  place: t('installations.invalid.place'),
  source: t('installations.invalid.source'),
}))
function message(field: (typeof fields)[number]) {
  return sent.value && checked.value.issues[field] ? messages.value[field] : undefined
}
const errors = computed(() => {
  if (failed.value) return [{ text: t('installations.failed') }]
  return fields.flatMap((field) => {
    const text = message(field)
    return text ? [{ field: 'charger-' + field, text }] : []
  })
})
watch([name, place, source], () => {
  failed.value = false
  disconnected.value = false
})
async function focusErrors() {
  await nextTick()
  summary.value?.focus()
}
async function create() {
  if (busy.value) return
  failed.value = false
  sent.value = true
  if (!checked.value.body) return focusErrors()
  await change(checked.value.body)
}
function integration(id: string) {
  if (/^(ha|home[-_]?assistant)$/i.test(id)) return 'Home Assistant'
  return id.toLowerCase() === 'evcc' ? 'evcc' : t('readings.integration')
}
const newName = ref('')
const actions = ['rename', 'rotate', 'revoke', 'remove'] as const
function actionLabel(action: (typeof actions)[number]) {
  if (action === 'rename') return t('installations.rename')
  if (action === 'remove') return t('installations.remove')
  return action === 'rotate' ? t('installations.rotate') : t('installations.revoke')
}

watch(open, () => {
  code.value = ''
  failed.value = false
  sent.value = false
  disconnected.value = false
  if (open.value) void refetch()
})
watch(code, (value, _, cleanup) => {
  copied.value = false
  if (!value) return
  const timer = setTimeout(() => {
    code.value = ''
  }, 900000)
  cleanup(() => clearTimeout(timer))
})
async function change(input: Parameters<typeof changeInstallation>[0], close?: () => void) {
  if (busy.value) return
  busy.value = true
  disconnected.value = false
  sent.value = false
  failed.value = false
  if (input.action !== 'rename') code.value = ''
  try {
    const result = await changeInstallation(input)
    if (open.value && input.action !== 'rename') code.value = result.code
    disconnected.value = open.value && input.action === 'revoke'
    if (input.action === 'create') name.value = ''
    await refetch()
  } catch {
    failed.value = true
  } finally {
    busy.value = false
    close?.()
  }
  // Let the refreshed row render and the dialog finish restoring its activator.
  await nextTick()
  if (!open.value) return
  if (failed.value) return focusErrors()
  const target =
    input.action === 'rotate' || input.action === 'create'
      ? 'charger-code'
      : 'charger-new-' + input.id
  const control = document.getElementById(target) ?? heading.value
  await nextTick()
  control?.focus()
}
function closeCode() {
  code.value = ''
  void refetch()
}
async function copy() {
  try {
    await navigator.clipboard.writeText(code.value)
    copied.value = true
  } catch {
    document.getElementById('charger-code')?.focus()
  }
}
</script>
<template>
  <details @toggle="open = ($event.target as HTMLDetailsElement).open">
    <summary ref="heading" class="text-title-medium">{{ t('installations.title') }}</summary>
    <p class="text-body-small text-medium-emphasis my-2">{{ t('installations.help') }}</p>
    <v-alert v-if="error || placeError" type="error" variant="tonal">{{
      t('readings.error')
    }}</v-alert>
    <ErrorSummary
      v-if="errors.length"
      ref="summary"
      :title="t('installations.title')"
      :items="errors"
    />
    <p role="status" aria-atomic="true">
      {{ disconnected ? t('installations.disconnected') : code ? t('installations.ready') : '' }}
    </p>
    <v-progress-linear v-if="isFetching" indeterminate :aria-label="t('installations.title')" />
    <section v-for="item in data" :key="item.id" class="my-4">
      <strong>{{ item.name }}</strong> · {{ places?.find((p) => p.id === item.place)?.name }} ·
      {{ integration(item.source) }}
      ·
      {{
        item.status === 'paired'
          ? t('installations.paired')
          : item.status === 'pending'
            ? t('installations.pending')
            : t('installations.inactive')
      }}
      <p class="text-body-small text-medium-emphasis">
        {{ item.received ? t('installations.received') : t('installations.never') }}
      </p>
      <div>
        <template v-for="action in actions" :key="action">
          <v-dialog
            v-if="action !== 'revoke' || item.status !== 'inactive'"
            :persistent="busy"
            max-width="28rem"
            :aria-labelledby="`charger-${action}-${item.id}`"
            @update:model-value="
              (show) => {
                if (show) newName = item.name
              }
            "
          >
            <template #activator="{ props }">
              <v-btn
                v-bind="props"
                :id="action === 'rotate' ? 'charger-new-' + item.id : undefined"
                variant="text"
                :disabled="busy"
                >{{ actionLabel(action) }}</v-btn
              >
            </template>
            <template #default="{ isActive }">
              <v-card>
                <v-card-title :id="`charger-${action}-${item.id}`" tag="h2" class="text-wrap"
                  >{{ actionLabel(action) }} · {{ item.name }}</v-card-title
                >
                <v-card-text v-if="action === 'rename'"
                  ><v-text-field
                    v-model="newName"
                    :label="t('installations.name')"
                    maxlength="80"
                    :readonly="busy"
                /></v-card-text>
                <v-card-text v-else>{{ t('installations.warning') }}</v-card-text>
                <v-card-actions>
                  <v-btn :disabled="busy" @click="isActive.value = false">{{
                    t('chargeCost.cancel')
                  }}</v-btn>
                  <v-btn
                    variant="tonal"
                    :loading="busy"
                    :disabled="action === 'rename' && !newName.trim()"
                    @click="
                      change(
                        {
                          action,
                          id: item.id,
                          ...(action === 'rename' ? { name: newName.trim() } : {}),
                        },
                        () => (isActive.value = false),
                      )
                    "
                    >{{ actionLabel(action) }}</v-btn
                  >
                </v-card-actions>
              </v-card>
            </template>
          </v-dialog>
        </template>
      </div>
    </section>
    <div v-if="code" class="my-3">
      <p>{{ t('installations.once') }}</p>
      <textarea
        id="charger-code"
        :aria-label="t('installations.code')"
        class="w-100 pa-2"
        rows="4"
        readonly
        :value="code"
        @focus="($event.target as HTMLTextAreaElement).select()"
      />
      <v-btn variant="tonal" @click="copy">{{
        copied ? t('installations.copied') : t('installations.copy')
      }}</v-btn>
      <v-btn variant="text" @click="closeCode">{{ t('shortcuts.close') }}</v-btn>
    </div>
    <form
      v-else-if="places?.length"
      class="d-flex flex-wrap ga-2 align-start mt-4"
      novalidate
      @submit.prevent="create"
    >
      <v-text-field
        id="charger-name"
        v-model="name"
        :readonly="busy"
        :error-messages="message('name')"
        :aria-invalid="!!message('name')"
        :label="t('installations.name')"
        maxlength="80"
        required
        hide-details="auto"
      />
      <v-select
        id="charger-place"
        v-model="place"
        :readonly="busy"
        :error-messages="message('place')"
        :aria-invalid="!!message('place')"
        :items="places"
        item-title="name"
        item-value="id"
        :label="t('installations.place')"
        hide-details="auto"
      />
      <v-text-field
        id="charger-source"
        v-model="source"
        :readonly="busy"
        :error-messages="message('source')"
        :aria-invalid="!!message('source')"
        :label="t('installations.source')"
        maxlength="64"
        required
        hide-details="auto"
      />
      <v-btn type="submit" variant="tonal" :loading="busy">{{ t('installations.create') }}</v-btn>
    </form>
  </details>
</template>
<style scoped>
summary {
  cursor: pointer;
}
.v-input {
  min-width: 10rem;
}
@media (max-width: 600px) {
  form .v-input {
    flex-basis: 100%;
  }
}
section {
  overflow-wrap: anywhere;
}
textarea {
  font: inherit;
  overflow-wrap: anywhere;
  border: 1px solid currentColor;
  border-radius: 8px;
}
</style>
