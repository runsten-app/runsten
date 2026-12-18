<script setup lang="ts">
import { computed, ref, watch, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Charge, MeasurementEdit, MeasurementOption } from '@/entities/charge'
import { useFormat } from '@/shared/lib'
import { useEditMeasurement } from '../composables/useMeasurements'
import ReadingSummary from './ReadingSummary.vue'

const props = defineProps<{ charge: Charge; vehicle: string }>()
const { t } = useI18n()
const f = useFormat()
const { mutate, isPending, error, isSuccess, reset } = useEditMeasurement()
const options = computed(() => props.charge.energy.measurements)
const manual = computed(() =>
  options.value.find((r) => r.origin.method === 'manual' && !r.confirmation_required),
)
// A moved reading at these bounds must be confirmed or removed first.
const awaitingPlace = computed(() =>
  options.value.some(
    (r) =>
      r.origin.method === 'manual' &&
      r.confirmation_required &&
      r.origin.started_at === props.charge.start.after &&
      r.origin.ended_at === props.charge.end.before,
  ),
)
const root = ref<HTMLElement>()
const draft = ref('')
const invalid = ref(false)
watch(
  manual,
  (r) => {
    draft.value = r
      ? r.kwh.toFixed(Math.max(0, Math.min(3, Math.round(-Math.log10(r.origin.resolution_kwh)))))
      : ''
  },
  { immediate: true },
)
const hasAlternatives = computed(() => options.value.filter((r) => r.selectable).length > 1)
const reason = computed(() => props.charge.energy.measurement_reason)
function edit(
  action: MeasurementEdit['action'],
  id: string,
  kwh: number | null = null,
  resolution: number | null = null,
) {
  const c = props.charge
  invalid.value = false
  const focused = root.value?.contains(document.activeElement)
  mutate(
    {
      vehicle: props.vehicle,
      id: c.id,
      body: {
        action,
        id,
        kwh,
        resolution_kwh: resolution,
        started_after: c.start.after,
        ended_before: c.end.before,
        place: c.place?.id ?? '',
      },
    },
    {
      onSettled: async () => {
        await nextTick()
        if (focused && document.activeElement === document.body) {
          const section = root.value
          const group = id ? section?.querySelector(`[aria-labelledby="reading-${id}"]`) : null
          const control = group?.querySelector('button') ?? section?.querySelector('input')
          control?.focus()
        }
      },
    },
  )
}
function clearFeedback() {
  invalid.value = false
  reset()
}
function save() {
  const value = draft.value.trim().replace(',', '.')
  if (!/^\d{1,9}(\.\d{1,3})?$/.test(value)) {
    invalid.value = true
    return
  }
  edit('save', '', Number(value), 10 ** -(value.split('.')[1]?.length ?? 0))
}
function selected(r: MeasurementOption) {
  const m = props.charge.energy.measurement
  return (
    m && m.source === r.origin.source && m.instance === r.origin.instance && m.key === r.origin.key
  )
}
</script>
<template>
  <section ref="root" class="measurements mt-4">
    <v-divider class="mb-4" />
    <h3 class="text-title-small">{{ t('readings.title') }}</h3>
    <p v-if="charge.energy.measurement && charge.energy_grid_kwh !== null" class="mt-2">
      {{ t('charge.energyGrid') }} · {{ f.quantity(charge.energy_grid_kwh, 'kWh') }}
    </p>
    <p class="text-body-small text-medium-emphasis mt-1">{{ t('readings.help') }}</p>
    <v-alert v-if="reason === 'unavailable'" type="error" variant="tonal" class="mt-3">{{
      t('readings.error')
    }}</v-alert>
    <template v-else>
      <p v-if="reason === 'conflict' || reason === 'ambiguous'" class="mt-3 font-weight-medium">
        {{ reason === 'conflict' ? t('readings.conflict') : t('readings.ambiguous') }}
      </p>
      <div
        v-for="r in options"
        :key="r.id"
        class="mt-4"
        role="group"
        :aria-labelledby="'reading-' + r.id"
      >
        <ReadingSummary :id="'reading-' + r.id" :reading="r" />
        <p v-if="selected(r)" class="text-body-small text-primary">{{ t('readings.selected') }}</p>
        <p v-if="r.confirmation_required" class="text-body-small">{{ t('readings.warning') }}</p>
        <p v-if="!r.selectable" class="text-body-small">{{ t('readings.incomplete') }}</p>
        <div class="d-flex flex-wrap ga-2 mt-2">
          <v-btn
            v-if="r.chosen"
            :disabled="isPending"
            variant="tonal"
            @click="edit('undo', r.id)"
            >{{ t('readings.undo') }}</v-btn
          >
          <v-btn
            v-else-if="
              r.selectable && (hasAlternatives || r.confirmation_required || reason === 'ambiguous')
            "
            :disabled="isPending"
            color="primary"
            variant="tonal"
            @click="edit(r.confirmation_required ? 'confirm' : 'choose', r.id)"
            >{{
              r.confirmation_required || !hasAlternatives
                ? t('readings.confirm')
                : t('readings.choose')
            }}</v-btn
          >
          <v-btn
            v-if="r.origin.method === 'manual'"
            :disabled="isPending"
            variant="text"
            color="error"
            @click="edit('remove', r.id)"
            >{{ t('readings.remove') }}</v-btn
          >
        </div>
      </div>
      <form
        v-if="!awaitingPlace"
        class="mt-4 d-flex flex-wrap ga-2 align-start"
        novalidate
        @submit.prevent="save"
      >
        <v-text-field
          v-model="draft"
          :label="t('readings.field')"
          inputmode="decimal"
          density="compact"
          variant="solo"
          bg-color="surface-variant"
          flat
          hide-details="auto"
          :error-messages="invalid ? t('readings.invalid') : undefined"
          :disabled="isPending"
          @update:model-value="clearFeedback"
        />
        <v-btn type="submit" variant="tonal" color="primary" :disabled="isPending">{{
          manual ? t('readings.update') : t('readings.save')
        }}</v-btn>
      </form>
      <v-alert v-if="error" type="error" variant="tonal" class="mt-2">{{
        t('readings.error')
      }}</v-alert>
      <p role="status" class="text-body-small">
        <span v-if="isSuccess">{{ t('readings.saved') }}</span>
      </p>
    </template>
  </section>
</template>
<style scoped>
.v-text-field {
  flex: 1 1 11rem;
}
</style>
