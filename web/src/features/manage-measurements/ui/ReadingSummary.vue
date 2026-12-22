<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { MeasurementOption } from '@/entities/charge'
import { useFormat } from '@/shared/lib'
defineProps<{ reading: MeasurementOption }>()
const { t } = useI18n()
const f = useFormat()
// Integration identifiers are opaque and may contain private information.
function device(id: string) {
  switch (id.toLowerCase()) {
    case 'wallbox':
      return 'Wallbox'
    case 'zappi':
      return 'Zappi'
    default:
      return t('readings.device')
  }
}
function integration(id: string) {
  if (/^(ha|home[-_]?assistant)$/i.test(id)) return 'Home Assistant'
  return id.toLowerCase() === 'evcc' ? 'evcc' : t('readings.integration')
}
</script>
<template>
  <div class="reading">
    <strong>{{ f.quantity(reading.kwh, 'kWh', 3) }}</strong>
    <span class="ms-2">{{
      reading.origin.method === 'manual'
        ? t('readings.manual')
        : (reading.origin.installation_name || device(reading.origin.charger)) +
          ' → ' +
          integration(reading.origin.source) +
          ' → Runsten'
    }}</span>
    <p class="text-body-small text-medium-emphasis">
      {{
        t('readings.window', {
          start: f.time(reading.origin.started_at),
          end: f.time(reading.origin.ended_at),
        })
      }}
      {{
        reading.origin.coverage === 'complete'
          ? t('readings.complete')
          : reading.origin.coverage === 'partial'
            ? t('readings.partial')
            : t('readings.unknown')
      }}
    </p>
  </div>
</template>
<style scoped>
.reading {
  overflow-wrap: anywhere;
}
</style>
