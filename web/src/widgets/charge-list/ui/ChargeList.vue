<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { chargeAt, ChargeInProgressSummary, ChargeSummary } from '@/entities/charge'
import { collectorStoppedAfter } from '@/entities/vehicle'
import { useChargeInProgress, useCharges } from '@/features/browse-charges'
import { useAddressCredits } from '@/features/credit-addresses'
import { periodQuery } from '@/features/filter-period'
import { placeQuery } from '@/features/filter-place'
import { isApiError } from '@/shared/api'
import { groupByDay, openedEvent, openEvent, useFormat, useNow } from '@/shared/lib'
import { AddressCredits, TileSkeleton } from '@/shared/ui'

// ChargeList is Urd's list of charges: newest first, by day, a page at a time. The charge
// in progress, no event of the list, comes first, while the period reaches the present,
// and at the list's place when it has one: its place is computed as a charge's.
const props = defineProps<{
  vehicle: string
  from?: string
  to?: string
  place?: string
  chargeType?: 'AC' | 'DC'
}>()
const { t } = useI18n()
const f = useFormat()
const route = useRoute()
const now = useNow()
const { charges, isPending, error, hasMore, loadMore, isLoadingMore, loadMoreFailed } = useCharges(
  () => props.vehicle,
  () => props.from,
  () => props.to,
  () => props.place,
  () => props.chargeType,
)
const { charge: open } = useChargeInProgress(() => props.vehicle)
const live = computed(() => {
  const c = open.value
  if (!c || (props.to && Date.parse(props.to) <= Date.parse(c.start.after))) return null
  if (props.chargeType && (c.type ?? 'AC') !== props.chargeType) return null
  return !props.place || chargeAt(c, props.place) ? c : null
})
const stale = computed(
  () => !!live.value && now.value - Date.parse(live.value.read_at) > collectorStoppedAfter,
)

// A charge that resumes is still listed as it ended until the collector derives it
// again: the one in progress stands for it.
const groups = computed(() => groupByDay(charges.value.filter((c) => c.id !== live.value?.id)))
// One line under the list credits the addresses it shows, not one per row.
const credits = useAddressCredits(() => [
  live.value?.address_source,
  ...groups.value.flatMap((g) => g.items.map((c) => c.address_source)),
])
// The details keep the period and the place, for the way back.
const query = computed(() => ({ ...periodQuery(route.query), ...placeQuery(route.query) }))
const filtered = computed(() => !!(props.from || props.to))

const errorMessage = computed(() => {
  if (isApiError(error.value, 'not_found')) return t('vehicle.notFound')
  if (isApiError(error.value, 'invalid_parameter')) return t('period.error.rejected')
  return t('charges.error')
})
</script>

<template>
  <section v-if="live" class="in-progress mb-4">
    <h2 class="text-title-small text-medium-emphasis mb-1">{{ t('chargeInProgress.heading') }}</h2>
    <v-list class="tile-list py-0">
      <div
        role="listitem"
        :class="{ 'vt-event': openedEvent === live.id }"
        @click="openEvent(live.id)"
      >
        <ChargeInProgressSummary
          :charge="live"
          :stale
          :now
          :to="{ name: 'charge', params: { vehicle, id: live.id }, query }"
        />
      </div>
    </v-list>
  </section>
  <v-alert v-if="error && !charges.length" type="error" variant="tonal">{{ errorMessage }}</v-alert>
  <TileSkeleton v-else-if="isPending" layout="rows" :label="t('charges.loading')" />
  <p v-else-if="!groups.length && !live" class="empty text-body-large text-medium-emphasis py-6">
    {{ place ? t('charges.emptyPlace') : filtered ? t('charges.emptyPeriod') : t('charges.empty') }}
  </p>
  <div v-else-if="groups.length" class="charge-list">
    <section v-for="g in groups" :key="g.day" class="day mb-4">
      <h2 class="text-title-small text-medium-emphasis mb-1">{{ f.day(g.at) }}</h2>
      <!-- A list of links: each one in a listitem, which a list requires (its items
           have the link role); the divider inside it, where a separator is allowed. -->
      <v-list class="tile-list py-0">
        <div v-for="(charge, i) in g.items" :key="charge.id" role="listitem">
          <v-divider v-if="i > 0" />
          <ChargeSummary
            :class="{ 'vt-event': openedEvent === charge.id }"
            :charge
            :day="g.day"
            :to="{ name: 'charge', params: { vehicle, id: charge.id }, query }"
            @click="openEvent(charge.id)"
          />
        </div>
      </v-list>
    </section>
    <v-alert v-if="loadMoreFailed" type="warning" variant="tonal" density="compact" class="mb-3">
      {{ t('charges.moreFailed') }}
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
        {{ t('charges.loadMore') }}
      </v-btn>
      <p v-else class="end text-body-medium text-medium-emphasis">{{ t('charges.end') }}</p>
    </div>
  </div>
  <AddressCredits :credits class="text-center" />
</template>
