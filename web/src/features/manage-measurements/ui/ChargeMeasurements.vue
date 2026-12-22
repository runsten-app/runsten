<script setup lang="ts">
import { mdiChevronUp, mdiChevronDown } from '@mdi/js'
import { computed, ref, watch, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Charge, MeasurementEdit, MeasurementOption } from '@/entities/charge'
import { ErrorSummary } from '@/shared/ui'
import { useFormat } from '@/shared/lib'
import { useEditMeasurement } from '../composables/useMeasurements'
import { measurementEdit, validate } from '../model/validate'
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
const sent = ref(false)
const reading = computed(() => validate(props.charge, draft.value))
const invalid = computed(() => sent.value && !reading.value)
const summary = ref<InstanceType<typeof ErrorSummary>>()
const issues = computed(() => [
  ...(invalid.value ? [{ field: 'charger-total', text: t('readings.invalid') }] : []),
  ...(error.value ? [{ text: t('readings.error') }] : []),
])
async function focusSummary() {
  await nextTick()
  summary.value?.focus()
}
watch(error, (failure) => {
  if (failure) void focusSummary()
})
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
function edit(action: MeasurementEdit['action'], id: string) {
  send(measurementEdit(props.charge, action, id))
}
function send(body: MeasurementEdit) {
  if (isPending.value) return
  const { id } = body
  const c = props.charge
  sent.value = false
  const focused = root.value?.contains(document.activeElement)
  mutate(
    {
      vehicle: props.vehicle,
      id: c.id,
      body,
    },
    {
      onSuccess: async () => {
        await nextTick()
        if (focused && document.activeElement === document.body) {
          const section = root.value
          const group = id ? section?.querySelector(`[aria-labelledby="reading-${id}"]`) : null
          const control =
            group instanceof HTMLElement && group.style.display === 'none'
              ? section?.querySelector<HTMLButtonElement>('button[aria-expanded]')
              : (group?.querySelector('button') ?? section?.querySelector('input'))
          control?.focus()
        }
      },
    },
  )
}
function save() {
  if (isPending.value) return
  reset()
  sent.value = true
  if (!reading.value) return focusSummary()
  send(reading.value)
}
function selected(r: MeasurementOption) {
  const m = props.charge.energy.measurement
  return (
    m && m.source === r.origin.source && m.instance === r.origin.instance && m.key === r.origin.key
  )
}
const conflict = computed(() => reason.value === 'conflict')
const expanded = ref(false)
const alternatives = computed(() => options.value.filter((r) => !selected(r)))
const battery = computed(() => props.charge.energy.battery)
</script>
<template>
  <section ref="root" class="measurements mt-4">
    <v-divider v-if="!conflict" class="mb-4" />
    <h3 class="text-title-small">{{ t('readings.title') }}</h3>
    <p v-if="battery && !conflict" class="mt-2">
      {{
        battery.source === 'counter'
          ? t('charge.energyMeasured')
          : battery.source === 'soc'
            ? t('charge.energySoc')
            : battery.source === 'import'
              ? t('readings.imported')
              : t('charge.energyPower')
      }}
      · {{ f.quantity(battery.kwh, 'kWh', 3) }}
    </p>
    <p
      v-if="!conflict && !charge.energy.measurement && charge.energy.charger?.source !== 'external'"
      class="mt-2"
    >
      {{
        reason === 'incomplete'
          ? t('readings.incomplete')
          : reason === 'confirmation'
            ? t('readings.warning')
            : reason === 'none'
              ? t('readings.missing')
              : ''
      }}
      {{
        charge.energy.charger?.source === 'manufacturer'
          ? t('readings.maker')
          : charge.cost?.efficiency != null
            ? t('readings.estimate')
            : t('readings.noTotal')
      }}
    </p>

    <v-alert v-if="reason === 'unavailable'" type="error" variant="tonal" class="mt-3">{{
      t('readings.error')
    }}</v-alert>
    <template v-else>
      <ErrorSummary
        v-if="issues.length"
        ref="summary"
        class="mt-3"
        :title="t('readings.title')"
        :items="issues"
      />
      <p v-if="reason === 'ambiguous'" class="mt-3 font-weight-medium">
        {{ t('readings.ambiguous') }}
      </p>
      <v-btn
        v-if="
          !conflict &&
          (alternatives.length || (charge.energy.measurement && charge.energy_grid_kwh !== null))
        "
        variant="text"
        class="mt-2"
        :append-icon="expanded ? mdiChevronUp : mdiChevronDown"
        color="primary"
        :aria-expanded="expanded"
        @click="expanded = !expanded"
        >{{ t('readings.alternatives') }}</v-btn
      >
      <p v-if="expanded && charge.energy.measurement && charge.energy_grid_kwh !== null">
        {{ t('charge.energyGrid') }} · {{ f.quantity(charge.energy_grid_kwh, 'kWh') }}
      </p>
      <div
        v-for="r in options"
        v-show="conflict || selected(r) || expanded"
        :key="r.id"
        :class="{ candidate: conflict }"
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
            :aria-disabled="isPending"
            variant="tonal"
            @click="edit('undo', r.id)"
            >{{ t('readings.undo') }}</v-btn
          >
          <v-btn
            v-if="
              (!r.chosen || r.confirmation_required) &&
              r.selectable &&
              (!selected(r) || expanded) &&
              (hasAlternatives || r.confirmation_required || reason === 'ambiguous')
            "
            :aria-disabled="isPending"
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
            :aria-disabled="isPending"
            variant="text"
            color="error"
            @click="edit('remove', r.id)"
            >{{ t('readings.remove') }}</v-btn
          >
        </div>
      </div>
      <p class="text-body-small text-medium-emphasis mt-4">{{ t('readings.help') }}</p>
      <form
        v-if="!awaitingPlace"
        class="mt-4 d-flex flex-wrap ga-2 align-start"
        novalidate
        @submit.prevent="save"
      >
        <v-text-field
          id="charger-total"
          v-model="draft"
          :aria-invalid="invalid ? 'true' : undefined"
          :label="t('readings.field')"
          inputmode="decimal"
          density="compact"
          variant="solo"
          bg-color="surface-variant"
          flat
          hide-details="auto"
          :error-messages="invalid ? t('readings.invalid') : undefined"
          :readonly="isPending"
          @update:model-value="reset()"
        />
        <v-btn type="submit" variant="tonal" color="primary" :aria-disabled="isPending">{{
          manual ? t('readings.update') : t('readings.save')
        }}</v-btn>
      </form>
      <p role="status" class="text-body-small">
        <span v-if="isSuccess">{{ t('readings.saved') }}</span>
      </p>
    </template>
  </section>
</template>
<style scoped>
.candidate {
  padding: 1rem;
  background: rgb(var(--v-theme-surface-variant));
  border-radius: var(--v-control-radius);
}
.candidate :deep(.reading strong) {
  display: block;
  font-size: 1.25rem;
  font-variant-numeric: tabular-nums;
}
.candidate :deep(.reading span) {
  margin-inline-start: 0 !important;
}

.v-text-field {
  flex: 1 1 11rem;
}
</style>
