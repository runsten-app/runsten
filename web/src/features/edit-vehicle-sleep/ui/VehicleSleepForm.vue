<script setup lang="ts">
import { mdiClose, mdiContentSave } from '@mdi/js'
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { SleepChoice, Vehicle } from '@/entities/vehicle'
import { isApiError } from '@/shared/api'
import { ErrorSummary } from '@/shared/ui'
import { useSetVehicleSleep } from '../composables/useSetVehicleSleep'
import {
  defaultIdleBeforeSleep,
  maxIdleBeforeSleep,
  minIdleBeforeSleep,
  sleepField,
  validate,
  type SleepIssue,
} from '../model/sleep'

// VehicleSleepForm is the idle time before a Tesla's sleep window opens, on its settings
// page: whole minutes from 3 to 30, empty or reset for the default (3 minutes). Saved on
// request; the save keeps the focus where it is and says so in a status region.
const props = defineProps<{ vehicle: Vehicle }>()
const { t } = useI18n()
const { setVehicleSleep, isPending, error, reset } = useSetVehicleSleep()

const id = computed(() => sleepField(props.vehicle.id))
const titleId = computed(() => `vehicle-${props.vehicle.id}-sleep-title`)
const hintId = computed(() => `vehicle-${props.vehicle.id}-sleep-hint`)

const text = ref(
  props.vehicle.idle_before_sleep_minutes === null
    ? ''
    : String(props.vehicle.idle_before_sleep_minutes),
)
const status = ref('')
// A change clears what the last save said. A save still running is left to finish, so
// that its failure is told: reset() would stop observing it.
watch(text, () => {
  status.value = ''
  if (!isPending.value) reset()
})

// Errors show once the form was sent, then follow the changes.
const sent = ref(false)
const checked = computed(() => validate(text.value))
const messages: Record<SleepIssue, () => string> = {
  invalid: () => t('vehicleSleep.error.invalid'),
  outOfRange: () =>
    t('vehicleSleep.error.outOfRange', { min: minIdleBeforeSleep, max: maxIdleBeforeSleep }),
}
const issue = computed(() => (sent.value && checked.value.issue ? checked.value.issue : null))
const fieldError = computed(() => (issue.value ? messages[issue.value]() : undefined))
const serverError = computed(() => {
  const e = error.value
  if (!e) return null
  if (isApiError(e, 'invalid_body'))
    return { text: t('vehicleSleep.error.invalidBody', { message: e.message }) }
  if (isApiError(e, 'not_found')) return { text: t('vehicleSleep.error.notFound') }
  if (isApiError(e, 'unavailable') || isApiError(e, 'network'))
    return { text: t('vehicleSleep.error.unavailable') }
  return { text: t('vehicleSleep.error.internal') }
})
const summary = computed(() => [
  ...(fieldError.value ? [{ field: id.value, text: fieldError.value }] : []),
  ...(serverError.value ? [serverError.value] : []),
])
const summaryRef = ref<InstanceType<typeof ErrorSummary> | null>(null)
async function focusSummary() {
  await nextTick()
  summaryRef.value?.focus()
}

async function send(body: SleepChoice) {
  const draft = text.value
  try {
    await setVehicleSleep({ vehicle: props.vehicle.id, sleep: body })
    // The field takes the saved value, unless it was edited meanwhile.
    if (text.value === draft) {
      text.value =
        body.idle_before_sleep_minutes === null ? '' : String(body.idle_before_sleep_minutes)
    }
    // Said after the field's own watcher has cleared the previous status.
    await nextTick()
    status.value =
      body.idle_before_sleep_minutes === null
        ? t('vehicleSleep.resetDone')
        : t('vehicleSleep.saved')
    return true
  } catch {
    await focusSummary()
    return false
  }
}

async function submit() {
  if (isPending.value) return
  sent.value = true
  const body = checked.value.body
  if (!body) return focusSummary()
  await send(body)
}

// Resetting takes its button away: the focus goes to the field.
async function resetToDefault() {
  if (isPending.value) return
  sent.value = false
  if (await send({ idle_before_sleep_minutes: null })) document.getElementById(id.value)?.focus()
}
</script>

<template>
  <!-- A tile of a Tesla's settings, under its area's heading. -->
  <v-card tag="section" class="vehicle-sleep" :aria-labelledby="titleId">
    <v-card-title :id="titleId" tag="h3" class="text-title-large">
      {{ t('vehicleSleep.title') }}
    </v-card-title>
    <v-card-text class="pt-0">
      <v-form novalidate @submit.prevent="submit">
        <ErrorSummary
          v-if="summary.length"
          ref="summaryRef"
          :title="t('vehicleSleep.error.summary')"
          :items="summary"
        />
        <p :id="hintId" class="text-body-medium mb-4">
          {{
            t('vehicleSleep.help', {
              min: minIdleBeforeSleep,
              max: maxIdleBeforeSleep,
              defaultMinutes: defaultIdleBeforeSleep,
            })
          }}
        </p>
        <v-text-field
          :id="id"
          v-model="text"
          :label="t('vehicleSleep.field')"
          :placeholder="String(defaultIdleBeforeSleep)"
          :suffix="t('vehicleSleep.unit')"
          inputmode="numeric"
          :error-messages="fieldError"
          :aria-invalid="fieldError ? 'true' : undefined"
          :aria-describedby="`${hintId} ${id}-messages`"
          autocomplete="off"
          class="sleep-idle mb-2"
        />
        <v-btn
          type="submit"
          color="primary"
          :prepend-icon="mdiContentSave"
          :loading="isPending"
          class="save"
        >
          {{ t('vehicleSleep.save') }}
        </v-btn>
        <v-btn
          v-if="vehicle.idle_before_sleep_minutes !== null"
          variant="text"
          :prepend-icon="mdiClose"
          class="reset ms-2"
          @click="resetToDefault"
        >
          {{ t('vehicleSleep.reset') }}
        </v-btn>
      </v-form>
      <p role="status" class="status text-body-medium mt-2">{{ status }}</p>
    </v-card-text>
  </v-card>
</template>

<style scoped>
.sleep-idle {
  max-width: 14rem;
}
</style>
