<script setup lang="ts">
import { mdiCashEdit, mdiContentSave, mdiDelete } from '@mdi/js'
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Refuel } from '@/entities/refuel'
import type { EnteredCostLimits } from '@/entities/settings'
import { isApiError } from '@/shared/api'
import { useFormat, type CurrencyUnit } from '@/shared/lib'
import { ConfirmDialog, ErrorSummary } from '@/shared/ui'
import { useDeleteRefuelCost } from '../composables/useDeleteRefuelCost'
import { useSetRefuelCost } from '../composables/useSetRefuelCost'
import { draftOf, fields, validate, type CostDraft, type Issue, type Rule } from '../model/validate'

// RefuelCostEditor is ChargeCostEditor's sibling, in a refuel's row of the list: the same
// form under its button, its checks, focus and confirmation. Many rows are on one page,
// so every ID holds the refuel's, and the buttons are described by when it happened
// (refuel-when-<id>, the row's).
const props = defineProps<{
  vehicle: string
  refuel: Refuel
  currency: CurrencyUnit
  // The API's, from the settings.
  limits: EnteredCostLimits
}>()
const { t } = useI18n()
const f = useFormat()
const { setRefuelCost, isPending, error, reset } = useSetRefuelCost()

const digits = computed(() => props.currency.minor_digits)
const entered = computed(() => !!props.refuel.cost)
const field = computed(() => fields(props.refuel.id))
const open = ref(false)
const draft = ref<CostDraft>(draftOf(null, 0))
const status = ref('')
const sent = ref(false)

watch(
  draft,
  () => {
    status.value = ''
    reset()
  },
  { deep: true },
)

const checked = computed(() => validate(draft.value, digits.value, props.limits, props.refuel.id))
const issues = computed(() => (sent.value ? checked.value.issues : []))
const messages: Record<Rule, (p: Record<string, number>) => string> = {
  required: () => t('chargeCost.error.required'),
  notNumber: () => t('chargeCost.error.notNumber'),
  range: (p) =>
    t('chargeCost.error.range', {
      min: f.amount(0, props.currency),
      max: f.majorAmount(p.max ?? 0, props.currency),
    }),
  decimals: (p) => t('chargeCost.error.decimals', p.max ?? 0),
  aboveZero: (p) => t('refuelCost.aboveZero', { max: f.number(p.max ?? 0) }),
  tooLong: (p) => t('chargeCost.error.tooLong', { max: p.max ?? 0 }),
}
const message = (i: Issue) => messages[i.rule](i.params ?? {})
const errorOf = (id: string) => {
  const i = issues.value.find((i) => i.field === id)
  return i ? message(i) : undefined
}
const labels = computed<Record<string, string>>(() => ({
  [field.value.amount]: t('chargeCost.amount'),
  [field.value.litres]: t('refuelCost.litres'),
  [field.value.note]: t('chargeCost.note'),
}))

const serverError = computed(() => {
  const e = error.value
  if (!e) return null
  if (isApiError(e, 'invalid_body'))
    return { text: t('chargeCost.error.invalidBody', { message: e.message }) }
  if (isApiError(e, 'not_found')) return { text: t('refuelCost.notFound') }
  if (isApiError(e, 'unavailable') || isApiError(e, 'network'))
    return { text: t('chargeCost.error.unavailable') }
  return { text: t('chargeCost.error.internal') }
})
const summary = computed(() => [
  ...issues.value.map((i) => ({
    field: i.field,
    text: t('chargeCost.error.item', { field: labels.value[i.field] ?? '', message: message(i) }),
  })),
  ...(serverError.value ? [serverError.value] : []),
])
const summaryRef = ref<InstanceType<typeof ErrorSummary> | null>(null)
async function focusSummary() {
  await nextTick()
  summaryRef.value?.focus()
}

const toggleId = computed(() => `refuel-cost-toggle-${props.refuel.id}`)
const formId = computed(() => `refuel-cost-form-${props.refuel.id}`)
const whenId = computed(() => `refuel-when-${props.refuel.id}`)
async function focusToggle() {
  await nextTick()
  document.getElementById(toggleId.value)?.focus()
}

// The form starts from the entered cost, if any, and focuses its first field once shown:
// no autofocus (Vuetify's takes the focus back 50 ms later).
async function openForm() {
  draft.value = draftOf(props.refuel.cost, digits.value)
  sent.value = false
  open.value = true
  await nextTick()
  reset()
  status.value = ''
  document.getElementById(field.value.amount)?.focus()
}

async function close(said = '') {
  open.value = false
  await focusToggle()
  status.value = said
}

async function submit() {
  sent.value = true
  const cost = checked.value.cost
  if (!cost) return focusSummary()
  try {
    await setRefuelCost({ vehicle: props.vehicle, id: props.refuel.id, cost })
    await close(t('chargeCost.saved'))
  } catch {
    await focusSummary()
  }
}

const {
  deleteRefuelCost,
  isPending: deletePending,
  error: deleteError,
  reset: resetDelete,
} = useDeleteRefuelCost()
const confirming = ref(false)
const deletedNow = ref(false)
const deleteId = computed(() => `refuel-cost-delete-${props.refuel.id}`)

function askDelete() {
  status.value = ''
  resetDelete()
  confirming.value = true
}

async function confirmDelete() {
  try {
    await deleteRefuelCost({ vehicle: props.vehicle, id: props.refuel.id })
    deletedNow.value = true
    confirming.value = false
  } catch {
    // Shown from the error, in the dialog.
  }
}

// Once the dialog closes, the focus goes back to its button; to the form's once the cost
// is deleted (its own button is gone with it). The dialog has no activator to go back to.
watch(confirming, async (v) => {
  if (v) return
  await nextTick()
  if (!deletedNow.value) {
    document.getElementById(deleteId.value)?.focus()
    return
  }
  deletedNow.value = false
  document.getElementById(toggleId.value)?.focus()
  status.value = t('chargeCost.deleted')
})

const suffix = computed(() => f.currencySymbol(props.currency.code))
</script>

<template>
  <div class="refuel-cost-editor mt-2">
    <div class="d-flex flex-wrap ga-2">
      <v-btn
        :id="toggleId"
        :prepend-icon="mdiCashEdit"
        :aria-expanded="open ? 'true' : 'false'"
        :aria-controls="open ? formId : undefined"
        :aria-describedby="whenId"
        variant="tonal"
        color="primary"
        class="toggle"
        @click="open ? close() : openForm()"
      >
        {{ entered ? t('chargeCost.change') : t('chargeCost.enter') }}
      </v-btn>
      <v-btn
        v-if="entered && !open"
        :id="deleteId"
        :prepend-icon="mdiDelete"
        :aria-describedby="whenId"
        variant="text"
        color="error"
        class="delete-cost"
        @click="askDelete"
      >
        {{ t('chargeCost.delete.button') }}
      </v-btn>
    </div>

    <ConfirmDialog
      v-model="confirming"
      :title-id="`delete-refuel-cost-title-${refuel.id}`"
      :title="t('chargeCost.delete.title')"
      :text="t('refuelCost.deleteText')"
      :error="deleteError ? t('chargeCost.delete.error') : undefined"
      :loading="deletePending"
      :cancel="t('chargeCost.delete.cancel')"
      :confirm="t('chargeCost.delete.confirm')"
      @confirm="confirmDelete"
    />

    <v-form
      v-if="open"
      :id="formId"
      class="refuel-cost-form mt-4"
      novalidate
      @submit.prevent="submit"
    >
      <ErrorSummary
        v-if="summary.length"
        ref="summaryRef"
        :title="t('chargeCost.error.summary')"
        :items="summary"
      />
      <p class="text-body-medium mb-3">{{ t('refuelCost.help') }}</p>
      <v-text-field
        :id="field.amount"
        v-model="draft.amount"
        :label="t('chargeCost.amount')"
        :error-messages="errorOf(field.amount)"
        :aria-invalid="errorOf(field.amount) ? 'true' : undefined"
        :hint="t('refuelCost.amountHelp')"
        persistent-hint
        :suffix
        inputmode="decimal"
        autocomplete="off"
        class="number mb-2"
      />
      <v-text-field
        :id="field.litres"
        v-model="draft.litres"
        :label="t('refuelCost.litres')"
        :error-messages="errorOf(field.litres)"
        :aria-invalid="errorOf(field.litres) ? 'true' : undefined"
        :hint="t('refuelCost.litresHelp')"
        persistent-hint
        suffix="l"
        inputmode="decimal"
        autocomplete="off"
        class="number mb-2"
      />
      <v-textarea
        :id="field.note"
        v-model="draft.note"
        :label="t('chargeCost.note')"
        :error-messages="errorOf(field.note)"
        :aria-invalid="errorOf(field.note) ? 'true' : undefined"
        :hint="t('refuelCost.noteHelp')"
        persistent-hint
        :counter="limits.note_chars"
        rows="2"
        auto-grow
        class="note mb-2"
      />
      <div class="d-flex flex-wrap ga-3">
        <v-btn
          type="submit"
          color="primary"
          :prepend-icon="mdiContentSave"
          :loading="isPending"
          class="save"
        >
          {{ t('chargeCost.save') }}
        </v-btn>
        <v-btn variant="text" class="cancel" @click="close()">{{ t('chargeCost.cancel') }}</v-btn>
      </div>
    </v-form>
    <p role="status" class="status text-body-medium mt-2">{{ status }}</p>
  </div>
</template>

<style scoped>
.number {
  max-width: 20rem;
}
.note {
  max-width: 32rem;
}
</style>
