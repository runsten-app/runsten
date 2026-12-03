<script setup lang="ts">
import { mdiDeleteOutline, mdiPlus } from '@mdi/js'
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { MeterReading } from '@/entities/place'
import { isApiError } from '@/shared/api'
import { dayKey, useFormat } from '@/shared/lib'
import { ErrorSummary } from '@/shared/ui'
import { useAddMeterReading } from '../composables/useAddMeterReading'
import { useDeleteMeterReading } from '../composables/useDeleteMeterReading'
import { useMeterReadings } from '../composables/useMeterReadings'
import { parseIndex, readAtOf } from '../model/reading'

// MeterReadings enters the readings of a place's meter, most often a MID-certified one,
// for an employer who refunds the charging at home on its readings: the statement then
// gives the energy the meter counted between the readings closest to its period's
// bounds. It is on the place's page, to enter a reading whenever the meter is read, and
// on the statement's: there days are the period's first and last day, which the hint
// names. It sits on a tile: its fields take the inset color, as on a card.
const props = defineProps<{ place: string; days?: { from: string; to: string } }>()
const { t } = useI18n()
const f = useFormat()
const { readings, isPending: loading, error: loadError } = useMeterReadings(() => props.place)
const { addReading, isPending: adding, error: addError, reset } = useAddMeterReading()
const { deleteReading, error: deleteError, reset: resetDelete } = useDeleteMeterReading()

const day = ref('')
const time = ref('')
const index = ref('')
const sent = ref(false)
const status = ref('')
watch([day, time, index], () => {
  status.value = ''
  reset()
  resetDelete()
})
watch(
  () => props.place,
  () => {
    day.value = ''
    time.value = ''
    index.value = ''
    sent.value = false
  },
)

const readAt = computed(() => readAtOf(day.value, time.value))
const indexKWh = computed(() => parseIndex(index.value))
const dayError = computed(() =>
  sent.value && readAt.value === undefined ? t('meter.error.day') : undefined,
)
const indexError = computed(() =>
  sent.value && indexKWh.value === undefined ? t('meter.error.index') : undefined,
)

const serverError = computed(() => {
  const e = addError.value ?? deleteError.value
  if (!e) return null
  if (isApiError(e, 'reading_taken')) return t('meter.error.taken')
  if (isApiError(e, 'too_many_readings')) return t('meter.error.tooMany')
  if (isApiError(e, 'not_found')) return t('meter.error.notFound')
  if (isApiError(e, 'unavailable') || isApiError(e, 'network')) return t('meter.error.unavailable')
  return t('meter.error.internal')
})

// What stops a reading, at the form's top: its fields', then the API's refusal.
const summary = computed(() => [
  ...(dayError.value ? [{ field: 'meter-day', text: dayError.value }] : []),
  ...(indexError.value ? [{ field: 'meter-index', text: indexError.value }] : []),
  ...(serverError.value ? [{ text: serverError.value }] : []),
])
const summaryRef = ref<InstanceType<typeof ErrorSummary> | null>(null)
const root = ref<HTMLElement | null>(null)

const when = (r: MeterReading) =>
  `${f.calendarDay(dayKey(r.read_at))} ${f.time(r.read_at, dayKey(r.read_at))}`
const kwh = (v: number) => f.quantity(v, 'kWh', 3)

async function focusSummary() {
  await nextTick()
  summaryRef.value?.focus()
}

async function add() {
  sent.value = true
  resetDelete()
  const at = readAt.value
  const value = indexKWh.value
  if (at === undefined || value === undefined) return focusSummary()
  // The draft sent: a field typed again while it is on its way keeps what was typed.
  const draft = { day: day.value, time: time.value, index: index.value }
  try {
    await addReading({ place: props.place, readAt: at, indexKWh: value })
  } catch {
    return focusSummary() // told by serverError, in the summary
  }
  if (day.value === draft.day) day.value = ''
  if (time.value === draft.time) time.value = ''
  if (index.value === draft.index) index.value = ''
  sent.value = false
  await nextTick() // after the fields' watcher, which clears the status
  status.value = t('meter.added')
}

async function remove(r: MeterReading) {
  reset()
  const at = readings.value.findIndex((x) => x.id === r.id)
  try {
    await deleteReading({ place: props.place, reading: r.id })
  } catch {
    return focusSummary() // told by serverError, in the summary
  }
  status.value = t('meter.deleted', { date: when(r) })
  // The button pressed went with its row: the focus goes to the row now in its place,
  // else the one before, else the form's first field.
  await nextTick()
  const buttons = root.value?.querySelectorAll<HTMLElement>('.delete') ?? []
  const next = buttons[Math.min(at, buttons.length - 1)]
  if (next) next.focus()
  else document.getElementById('meter-day')?.focus()
}
</script>

<template>
  <section ref="root" class="meter-readings" aria-labelledby="meter-readings-title">
    <h2 id="meter-readings-title" class="text-title-medium mb-1">{{ t('meter.title') }}</h2>
    <p class="intro text-body-medium text-medium-emphasis mb-3">
      {{
        days
          ? t('meter.intro', { from: f.calendarDay(days.from), to: f.calendarDay(days.to) })
          : t('meter.introPlace')
      }}
    </p>
    <v-progress-linear v-if="loading" indeterminate :aria-label="t('meter.loading')" />
    <v-alert v-else-if="loadError" type="error" variant="tonal" class="mb-3">
      {{ t('meter.error.load') }}
    </v-alert>
    <v-table v-else-if="readings.length" density="compact" class="readings mb-3">
      <thead>
        <tr>
          <th scope="col">{{ t('meter.readAt') }}</th>
          <th scope="col" class="text-end">{{ t('meter.index') }}</th>
          <th scope="col">
            <span class="d-sr-only">{{ t('meter.actions') }}</span>
          </th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="r in readings" :key="r.id">
          <td>{{ when(r) }}</td>
          <td class="text-end">{{ kwh(r.index_kwh) }}</td>
          <td class="text-end">
            <v-btn
              :icon="mdiDeleteOutline"
              :aria-label="t('meter.delete', { date: when(r) })"
              variant="text"
              size="small"
              class="delete"
              @click="remove(r)"
            />
          </td>
        </tr>
      </tbody>
    </v-table>
    <p v-else class="none text-body-medium text-medium-emphasis mb-3">{{ t('meter.none') }}</p>
    <ErrorSummary
      v-if="summary.length"
      ref="summaryRef"
      :title="deleteError ? t('meter.error.deleteSummary') : t('meter.error.summary')"
      :items="summary"
    />
    <form class="add d-flex flex-wrap align-start ga-3" novalidate @submit.prevent="add">
      <v-text-field
        id="meter-day"
        v-model="day"
        :label="t('meter.day')"
        :error-messages="dayError"
        :aria-invalid="dayError ? 'true' : undefined"
        type="date"
        variant="solo"
        bg-color="surface-variant"
        density="compact"
        flat
        class="day"
      />
      <v-text-field
        v-model="time"
        :label="t('meter.time')"
        :hint="t('meter.timeHint')"
        type="time"
        variant="solo"
        bg-color="surface-variant"
        density="compact"
        flat
        class="time"
      />
      <v-text-field
        id="meter-index"
        v-model="index"
        :label="t('meter.index')"
        :error-messages="indexError"
        :aria-invalid="indexError ? 'true' : undefined"
        suffix="kWh"
        inputmode="decimal"
        variant="solo"
        bg-color="surface-variant"
        density="compact"
        flat
        class="index"
      />
      <v-btn
        type="submit"
        :prepend-icon="mdiPlus"
        :loading="adding"
        color="primary"
        height="40"
        class="submit"
      >
        {{ t('meter.add') }}
      </v-btn>
    </form>
    <p class="d-sr-only" role="status">{{ status }}</p>
  </section>
</template>

<style scoped>
.day,
.time {
  min-inline-size: 10rem;
  max-inline-size: 12rem;
}
.index {
  min-inline-size: 10rem;
  max-inline-size: 14rem;
}
/* A native date or time input is two pixels taller than a text one: as tall as the index
   and the button beside them. */
.day :deep(input),
.time :deep(input) {
  block-size: 40px;
}
</style>
