<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefuelSummary } from '@/entities/refuel'
import { useRefuels } from '@/features/browse-refuels'
import { useAddressCredits } from '@/features/credit-addresses'
import { isApiError } from '@/shared/api'
import { groupByDay, useFormat } from '@/shared/lib'
import { AddressCredits, TileSkeleton } from '@/shared/ui'

// RefuelList is a plug-in hybrid's refuels: newest first, by day, a page at a time.
const props = defineProps<{ vehicle: string; from?: string; to?: string }>()
const { t } = useI18n()
const f = useFormat()
const { refuels, isPending, error, hasMore, loadMore, isLoadingMore, loadMoreFailed } = useRefuels(
  () => props.vehicle,
  () => props.from,
  () => props.to,
)

// A refuel is dated by when the tank was filled, as an event by its start.
const groups = computed(() =>
  groupByDay(refuels.value.map((refuel) => ({ start: refuel.filled, refuel }))),
)
// One line under the list credits the addresses it shows, not one per row.
const credits = useAddressCredits(() => refuels.value.map((r) => r.address_source))
const filtered = computed(() => !!(props.from || props.to))

const errorMessage = computed(() => {
  if (isApiError(error.value, 'not_found')) return t('vehicle.notFound')
  if (isApiError(error.value, 'invalid_parameter')) return t('period.error.rejected')
  return t('refuels.error')
})
</script>

<template>
  <v-alert v-if="error && !refuels.length" type="error" variant="tonal">{{ errorMessage }}</v-alert>
  <TileSkeleton v-else-if="isPending" layout="rows" :label="t('refuels.loading')" />
  <p v-else-if="!groups.length" class="empty text-body-large text-medium-emphasis py-6">
    {{ filtered ? t('refuels.emptyPeriod') : t('refuels.empty') }}
  </p>
  <div v-else class="refuel-list">
    <section v-for="g in groups" :key="g.day" class="day mb-4">
      <h2 class="text-title-small text-medium-emphasis mb-1">{{ f.day(g.at) }}</h2>
      <v-card>
        <ul>
          <li v-for="({ refuel }, i) in g.items" :key="refuel.id">
            <v-divider v-if="i > 0" />
            <RefuelSummary :refuel :day="g.day" class="row" />
          </li>
        </ul>
      </v-card>
    </section>
    <v-alert v-if="loadMoreFailed" type="warning" variant="tonal" density="compact" class="mb-3">
      {{ t('refuels.moreFailed') }}
    </v-alert>
    <div class="d-flex justify-center py-2">
      <v-btn
        v-if="hasMore"
        :loading="isLoadingMore"
        variant="tonal"
        color="primary"
        class="load-more"
        @click="loadMore"
      >
        {{ t('refuels.loadMore') }}
      </v-btn>
      <p v-else class="end text-body-medium text-medium-emphasis">{{ t('refuels.end') }}</p>
    </div>
  </div>
  <AddressCredits :credits class="text-center" />
</template>

<style scoped>
ul {
  margin: 0;
  padding: 0;
  list-style: none;
}
.row {
  padding: 16px 20px;
}
@media (max-width: 599.98px) {
  .row {
    padding: 12px 16px;
  }
}
</style>
