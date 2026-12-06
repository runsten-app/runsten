<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Addresses } from '@/entities/settings'
import { isApiError } from '@/shared/api'
import { useSetAddresses } from '../composables/useSetAddresses'

// AddressesForm turns the addresses of the account's positions on or off, saved at once:
// it says what is sent to the reverse geocoder and to whom, as the instance names it.
// Off, the server deletes the addresses known; back on, it asks for them again.
const props = defineProps<{ addresses: Addresses }>()
const { t } = useI18n()
const { setAddresses, isPending, error, reset } = useSetAddresses()
const status = ref('')

const message = computed(() => {
  const e = error.value
  if (!e) return ''
  if (isApiError(e, 'unavailable') || isApiError(e, 'network'))
    return t('settings.addresses.unavailable')
  return t('settings.addresses.error')
})

async function toggle(enabled: boolean) {
  status.value = ''
  reset()
  try {
    await setAddresses(enabled)
    status.value = enabled ? t('settings.addresses.savedOn') : t('settings.addresses.savedOff')
  } catch {
    // Shown from error.
  }
}
</script>

<template>
  <div class="addresses-form">
    <p class="text-body-medium text-medium-emphasis mb-2">
      {{
        t('settings.addresses.help', {
          name: props.addresses.geocoder.name,
          host: props.addresses.geocoder.host,
        })
      }}
    </p>
    <!-- A switch: its state shows by itself, its label stays the same. -->
    <v-switch
      id="settings-addresses"
      :model-value="props.addresses.enabled"
      :label="t('settings.addresses.label')"
      :loading="isPending"
      :disabled="isPending"
      color="primary"
      inset
      hide-details
      @update:model-value="toggle(!!$event)"
    />
    <v-alert v-if="message" type="error" variant="tonal" class="mt-4">{{ message }}</v-alert>
    <p role="status" class="status text-body-medium mt-2">{{ status }}</p>
  </div>
</template>

<style scoped>
/* Off, an inset switch's track is the surface-variant, which the page's background hides:
   the on-surface, faded, shows it in either theme. */
.addresses-form :deep(.v-selection-control:not(.v-selection-control--dirty) .v-switch__track) {
  background-color: rgba(var(--v-theme-on-surface), 0.28);
}
</style>
