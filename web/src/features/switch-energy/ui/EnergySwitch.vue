<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { SubNav } from '@/shared/ui'

// EnergySwitch leads from a plug-in hybrid's charges to its refuels and back, over the
// same period. It sits on both lists, the navigation having no room for a sixth item.
// The period is the page's to give: features do not import one another.
const props = defineProps<{ vehicle: string; query: { from?: string; to?: string } }>()
const { t } = useI18n()

const items = computed(() => {
  const params = { vehicle: props.vehicle }
  const { query } = props
  return [
    { to: { name: 'charges', params, query }, label: t('energySwitch.charges') },
    { to: { name: 'refuels', params, query }, label: t('energySwitch.refuels') },
  ]
})
</script>

<template>
  <SubNav :label="t('energySwitch.label')" :items="items" row class="energy-switch mb-4" />
</template>
