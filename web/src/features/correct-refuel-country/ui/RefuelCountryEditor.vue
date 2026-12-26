<script setup lang="ts">
import { mdiContentSave, mdiMapMarkerRadius } from '@mdi/js'
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Refuel } from '@/entities/refuel'
import type { FuelEstimates } from '@/entities/settings'
import { isApiError } from '@/shared/api'
import { useFormat } from '@/shared/lib'
import { ErrorSummary } from '@/shared/ui'
import { useDeleteRefuelCountry } from '../composables/useDeleteRefuelCountry'
import { useSetRefuelCountry } from '../composables/useSetRefuelCountry'

// RefuelCountryEditor corrects, in a refuel's row, the country whose average price its
// estimate takes, as RefuelCostEditor enters its cost: every ID holds the refuel's, and
// the button is described by when it happened (refuel-when-<id>, the row's).
const props = defineProps<{
  vehicle: string
  refuel: Refuel
  // Those whose average prices are known, from the settings.
  countries: FuelEstimates['countries']
}>()
const { t } = useI18n()
const f = useFormat()
const set = useSetRefuelCountry()
const back = useDeleteRefuelCountry()

// Europe's other countries: chosen, they say the refuel was not in one with a price.
const others = 'AD AL BA CH GB IS LI MC MD ME MK NO RS SM TR UA'.split(' ')
const items = computed(() => {
  const current = props.refuel.country?.code
  const known: readonly string[] = props.countries
  // An address may be anywhere: its country is offered too.
  const rest = current && !known.includes(current) && !others.includes(current) ? [current] : []
  return [
    { type: 'subheader', title: t('refuelCountry.withPrice') },
    ...f.countryOptions(known),
    { type: 'subheader', title: t('refuelCountry.noPrice') },
    ...f.countryOptions([...others, ...rest]),
  ]
})

const open = ref(false)
const chosen = ref<string | null>(null)
const status = ref('')

function resetErrors() {
  set.reset()
  back.reset()
}
const serverError = computed(() => {
  const e = set.error.value ?? back.error.value
  if (!e) return null
  if (isApiError(e, 'not_found')) return t('refuelCost.notFound')
  if (isApiError(e, 'unavailable') || isApiError(e, 'network'))
    return t('chargeCost.error.unavailable')
  return t('chargeCost.error.internal')
})
const summaryRef = ref<InstanceType<typeof ErrorSummary> | null>(null)
async function focusSummary() {
  await nextTick()
  summaryRef.value?.focus()
}

const toggleId = computed(() => `refuel-country-toggle-${props.refuel.id}`)
const formId = computed(() => `refuel-country-form-${props.refuel.id}`)
const selectId = computed(() => `refuel-country-${props.refuel.id}`)
const whenId = computed(() => `refuel-when-${props.refuel.id}`)

async function openForm() {
  chosen.value = props.refuel.country?.code ?? null
  resetErrors()
  status.value = ''
  open.value = true
  await nextTick()
  document.getElementById(selectId.value)?.focus()
}

async function close(said = '') {
  open.value = false
  await nextTick()
  document.getElementById(toggleId.value)?.focus()
  status.value = said
}

watch(chosen, resetErrors)

async function submit() {
  if (!chosen.value) return
  resetErrors()
  try {
    await set.setRefuelCountry({
      vehicle: props.vehicle,
      id: props.refuel.id,
      country: chosen.value,
    })
    await close(t('refuelCountry.saved'))
  } catch {
    await focusSummary()
  }
}

async function useOwn() {
  resetErrors()
  try {
    await back.deleteRefuelCountry({ vehicle: props.vehicle, id: props.refuel.id })
    await close(t('refuelCountry.restored'))
  } catch {
    await focusSummary()
  }
}
</script>

<template>
  <div class="refuel-country-editor mt-2">
    <v-btn
      :id="toggleId"
      :prepend-icon="mdiMapMarkerRadius"
      :aria-expanded="open ? 'true' : 'false'"
      :aria-controls="open ? formId : undefined"
      :aria-describedby="whenId"
      variant="text"
      color="primary"
      class="toggle"
      @click="open ? close() : openForm()"
    >
      {{ refuel.country ? t('refuelCountry.change') : t('refuelCountry.choose') }}
    </v-btn>

    <v-form v-if="open" :id="formId" class="refuel-country-form mt-4" @submit.prevent="submit">
      <ErrorSummary
        v-if="serverError"
        ref="summaryRef"
        :title="t('refuelCountry.notSaved')"
        :items="[{ text: serverError }]"
      />
      <v-select
        :id="selectId"
        v-model="chosen"
        :items="items"
        :label="t('refuelCountry.label')"
        class="country mb-2"
      />
      <div class="d-flex flex-wrap ga-3">
        <v-btn
          type="submit"
          color="primary"
          :prepend-icon="mdiContentSave"
          :disabled="!chosen"
          :loading="set.isPending.value"
          class="save"
        >
          {{ t('refuelCountry.save') }}
        </v-btn>
        <v-btn variant="text" class="cancel" @click="close()">{{ t('chargeCost.cancel') }}</v-btn>
        <v-btn
          v-if="refuel.country?.source === 'entered'"
          variant="text"
          class="own"
          :loading="back.isPending.value"
          @click="useOwn"
        >
          {{ t('refuelCountry.own') }}
        </v-btn>
      </div>
    </v-form>
    <p role="status" class="status text-body-medium">{{ status }}</p>
  </div>
</template>

<style scoped>
.country {
  max-width: 20rem;
}
</style>
