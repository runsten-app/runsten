<script setup lang="ts">
import { mdiClose, mdiContentSave } from '@mdi/js'
import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { computed, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { batteryKeys } from '@/entities/battery'
import { setCapacityWhenNew, vehicleKeys, type Vehicle } from '@/entities/vehicle'
import { ErrorSummary } from '@/shared/ui'

const props = defineProps<{ vehicle: Vehicle }>()
const { t } = useI18n()
const client = useQueryClient()
const id = computed(() => `vehicle-${props.vehicle.id}-capacity`)
const text = ref(String(props.vehicle.capacity_when_new_kwh ?? ''))
const sent = ref(false)
const summary = ref<InstanceType<typeof ErrorSummary> | null>(null)
const { mutateAsync, isPending, isSuccess, isError, reset } = useMutation({
  mutationFn: (kwh: number | null) => setCapacityWhenNew(props.vehicle.id, kwh),
  onSuccess: async (vehicle) => {
    client.setQueryData(vehicleKeys.detail(vehicle.id), vehicle)
    await Promise.all(
      [vehicleKeys.list(), vehicleKeys.detail(vehicle.id), batteryKeys.all(vehicle.id)].map(
        (queryKey) => client.invalidateQueries({ queryKey }),
      ),
    )
  },
})
const value = computed(() => {
  const input = text.value.trim().replace(',', '.')
  if (!input) return null
  return /^\d+(?:\.\d+)?$/.test(input) ? Number(input) : NaN
})
const invalid = computed(
  () => sent.value && value.value !== null && (!Number.isFinite(value.value) || value.value <= 0),
)
async function submit(clear = false) {
  if (isPending.value) return
  sent.value = !clear
  if (!invalid.value) {
    try {
      await mutateAsync(clear ? null : value.value)
      if (clear) {
        text.value = ''
        document.getElementById(id.value)?.focus()
      }
      return
    } catch {
      /* The summary reports the failed save. */
    }
  }
  await nextTick()
  summary.value?.focus()
}
</script>
<template>
  <v-card class="vehicle-capacity" tag="section" :aria-labelledby="`${id}-title`">
    <v-card-title :id="`${id}-title`" tag="h3" class="text-title-large">{{
      t('vehicleCapacity.title')
    }}</v-card-title>
    <v-card-text class="pt-0">
      <v-form novalidate @submit.prevent="submit()">
        <ErrorSummary
          v-if="invalid || isError"
          ref="summary"
          :title="t('vehicleCapacity.error')"
          :items="
            invalid
              ? [{ field: id, text: t('vehicleCapacity.invalid') }]
              : [{ text: t('vehicleCapacity.retry') }]
          "
        />
        <p :id="`${id}-hint`" class="text-body-medium mb-4">{{ t('vehicleCapacity.help') }}</p>
        <v-text-field
          :id="id"
          v-model="text"
          :readonly="isPending"
          :label="t('vehicleCapacity.field')"
          suffix="kWh"
          inputmode="decimal"
          autocomplete="off"
          :aria-describedby="`${id}-hint ${id}-messages`"
          :aria-invalid="invalid ? 'true' : undefined"
          :error-messages="invalid ? t('vehicleCapacity.invalid') : undefined"
          class="mb-2"
          @update:model-value="reset()"
        />
        <v-btn
          type="submit"
          class="save"
          color="primary"
          :prepend-icon="mdiContentSave"
          :loading="isPending"
          >{{ t('vehicleCapacity.save') }}</v-btn
        >
        <v-btn
          v-if="vehicle.capacity_when_new_kwh != null"
          class="reset ms-2"
          variant="text"
          :prepend-icon="mdiClose"
          :disabled="isPending"
          @click="submit(true)"
          >{{ t('vehicleCapacity.reset') }}</v-btn
        >
      </v-form>
      <p role="status" class="text-body-medium mt-2">
        <span v-if="isSuccess">{{ t('vehicleCapacity.saved') }}</span>
      </p>
    </v-card-text>
  </v-card>
</template>
