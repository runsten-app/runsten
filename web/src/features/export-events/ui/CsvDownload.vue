<script setup lang="ts">
import { mdiDownload } from '@mdi/js'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { chargesCsvPath } from '@/entities/charge'
import { tripsCsvPath, type PurposeFilter } from '@/entities/trip'

// CsvDownload downloads the trips or charges of the list's period, and the charges of
// its place, the trips of their purpose, as a CSV file, for a spreadsheet: a link, not a fetch, so that the browser
// saves the file as it comes.
const props = defineProps<{
  menu?: boolean
  kind: 'trips' | 'charges'
  vehicle: string
  from?: string
  to?: string
  place?: string
  chargeType?: 'AC' | 'DC'
  purpose?: PurposeFilter
}>()
const { t } = useI18n()
const href = computed(() => {
  const query = { from: props.from, to: props.to }
  return props.kind === 'trips'
    ? tripsCsvPath(props.vehicle, { ...query, purpose: props.purpose })
    : chargesCsvPath(props.vehicle, { ...query, place: props.place, type: props.chargeType })
})
const label = computed(() => (props.kind === 'trips' ? t('trips.csv') : t('charges.csv')))
</script>

<template>
  <div v-if="menu" role="listitem">
    <v-list-item :href="href" download :prepend-icon="mdiDownload" class="csv-download">
      {{ label }}
    </v-list-item>
  </div>
  <v-btn
    v-else
    :href="href"
    download
    :prepend-icon="mdiDownload"
    variant="tonal"
    class="csv-download"
  >
    {{ label }}
  </v-btn>
</template>
