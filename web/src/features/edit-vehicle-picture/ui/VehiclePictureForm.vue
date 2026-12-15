<script setup lang="ts">
import { mdiImagePlusOutline, mdiRestore } from '@mdi/js'
import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { nextTick, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { setVehiclePicture, vehicleKeys, type Vehicle } from '@/entities/vehicle'
import { isApiError } from '@/shared/api'

const props = defineProps<{ vehicle: Vehicle }>()
const { t } = useI18n()
const client = useQueryClient()
const picker = ref<HTMLInputElement>()
const actions = ref<HTMLElement>()
const hint = useId()
const message = ref('')
const problem = ref('')
const { mutateAsync, isPending } = useMutation({
  mutationFn: ({ id, file }: { id: string; file: File | null }) => setVehiclePicture(id, file),
  onSuccess: async (vehicle) => {
    client.setQueryData(vehicleKeys.detail(vehicle.id), vehicle)
    await Promise.all(
      [vehicleKeys.list(), vehicleKeys.detail(vehicle.id)].map((queryKey) =>
        client.invalidateQueries({ queryKey }),
      ),
    )
  },
})

async function save(file: File | null) {
  message.value = ''
  problem.value = ''
  if (file && (!file.size || file.size > 10 * 1024 * 1024)) {
    problem.value = t('vehiclePicture.invalid')
    return
  }
  try {
    await mutateAsync({ id: props.vehicle.id, file })
    message.value = file ? t('vehiclePicture.saved') : t('vehiclePicture.removed')
  } catch (error) {
    problem.value = isApiError(error, 'invalid_body')
      ? t('vehiclePicture.invalid')
      : t('vehiclePicture.error')
  }
  await nextTick()
  actions.value?.querySelector('button')?.focus()
}

function choose(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (file) void save(file)
}
</script>

<template>
  <div class="mb-4">
    <p :id="hint" class="text-body-medium text-medium-emphasis mb-2">
      {{ t('vehiclePicture.hint') }}
    </p>
    <input
      ref="picker"
      hidden
      type="file"
      accept="image/png,image/jpeg,image/webp"
      @change="choose"
    />
    <div ref="actions" class="d-flex flex-wrap ga-2">
      <v-btn
        :prepend-icon="mdiImagePlusOutline"
        variant="tonal"
        :aria-describedby="hint"
        :loading="isPending"
        :disabled="isPending"
        @click="picker?.click()"
        >{{ t('vehiclePicture.choose') }}</v-btn
      >
      <v-btn
        v-if="vehicle.sheet?.custom_picture"
        :prepend-icon="mdiRestore"
        variant="text"
        :disabled="isPending"
        @click="save(null)"
        >{{ t('vehiclePicture.reset') }}</v-btn
      >
    </div>
    <p role="status" class="text-body-medium">{{ message }}</p>
    <v-alert v-if="problem" type="error" variant="tonal" class="mt-2">{{ problem }}</v-alert>
  </div>
</template>
