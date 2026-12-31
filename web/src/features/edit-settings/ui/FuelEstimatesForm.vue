<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FuelEstimates, Settings } from '@/entities/settings'
import { isApiError } from '@/shared/api'
import { useFormat } from '@/shared/lib'
import { ErrorSummary, FuelPriceCredits } from '@/shared/ui'
import { useSetFuelEstimates } from '../composables/useSetFuelEstimates'

// FuelEstimatesForm turns the estimated costs of the refuels on or off, with the country
// of those whose own is not known, saved on request. Off until the account asks.
type Country = NonNullable<FuelEstimates['default_country']>

const props = defineProps<{ settings: Settings }>()
const { t } = useI18n()
const f = useFormat()
const { setFuelEstimates, isPending, error, reset } = useSetFuelEstimates()

const estimates = computed(() => props.settings.fuel_estimates)
const enabled = ref(estimates.value.enabled)
// Empty for none, an option of its own.
const country = ref<Country | ''>(estimates.value.default_country ?? '')
watch(estimates, (e) => {
  enabled.value = e.enabled
  country.value = e.default_country ?? ''
})
const items = computed(() => [
  { value: '', title: t('settings.fuelEstimates.none') },
  ...f.countryOptions(estimates.value.countries),
])
// An account in a currency the prices are not known in has no estimate.
const unsupported = computed(() => {
  const code = props.settings.currency?.code
  const known: readonly string[] = estimates.value.currencies
  return code && !known.includes(code) ? code : null
})
const status = ref('')

const message = computed(() => {
  const e = error.value
  if (!e) return ''
  if (isApiError(e, 'unavailable') || isApiError(e, 'network'))
    return t('settings.fuelEstimates.unavailable')
  return t('settings.fuelEstimates.error')
})

const summary = ref<InstanceType<typeof ErrorSummary> | null>(null)

// A settings refresh can clear the country after saving. Only edits dismiss feedback.
function edited() {
  status.value = ''
  reset()
}

function toggle(value: boolean | null) {
  enabled.value = value === true
  edited()
}

// The fields wait for a save: changed meanwhile, they would go back to what it gives, or
// hide its failure.
async function submit() {
  if (isPending.value) return
  status.value = ''
  try {
    await setFuelEstimates({
      enabled: enabled.value,
      // The API keeps no country while the estimates are off.
      default_country: (enabled.value && country.value) || null,
    })
    status.value = t('settings.fuelEstimates.saved')
  } catch {
    await nextTick()
    summary.value?.focus()
  }
}
</script>

<template>
  <v-form class="fuel-estimates-form" @submit.prevent="submit">
    <ErrorSummary
      v-if="message"
      ref="summary"
      :title="t('settings.fuelEstimates.summary')"
      :items="[{ text: message }]"
    />
    <p class="help text-body-medium text-medium-emphasis mb-3">
      {{ t('settings.fuelEstimates.help') }}
    </p>
    <p v-if="unsupported" class="unsupported text-body-medium mb-3">
      {{ t('settings.fuelEstimates.unsupported', { currency: f.currencyName(unsupported) }) }}
    </p>
    <v-switch
      id="settings-fuel-estimates"
      :model-value="enabled"
      :label="t('settings.fuelEstimates.enable')"
      :readonly="isPending"
      color="primary"
      hide-details
      inset
      @update:model-value="toggle"
    />
    <v-select
      v-if="enabled"
      id="settings-fuel-country"
      v-model="country"
      :items="items"
      :label="t('settings.fuelEstimates.country')"
      :hint="t('settings.fuelEstimates.countryHelp')"
      :readonly="isPending"
      persistent-hint
      class="country my-3"
      @update:model-value="edited"
    />
    <v-btn type="submit" color="primary" size="large" :loading="isPending" class="save mt-2">
      {{ t('settings.fuelEstimates.save') }}
    </v-btn>
    <p role="status" class="status text-body-medium mt-2">{{ status }}</p>
    <FuelPriceCredits />
  </v-form>
</template>

<style scoped>
.country {
  max-width: 24rem;
}
</style>
