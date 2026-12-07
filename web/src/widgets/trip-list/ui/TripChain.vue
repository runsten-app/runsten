<script setup lang="ts">
import { mdiChevronDown, mdiChevronUp } from '@mdi/js'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { LocationQueryRaw } from 'vue-router'
import { TripSummary } from '@/entities/trip'
import { PurposeMenu } from '@/features/mark-trip-purpose'
import { openedEvent, openEvent, useFormat } from '@/shared/lib'
import { EventWhen, SpokenText } from '@/shared/ui'
import { chainCost, chainDistanceKm, chainDuration, type TripChain } from '../model/groupStops'

// TripChain shows consecutive legs separated by short stops (<= 15 min) collapsed under
// one summary row, expandable to inspect or mark each individual leg.
const props = defineProps<{
  chain: TripChain
  vehicle: string
  day?: string
  costs?: boolean
  selecting?: boolean
  selected: string[]
  query: LocationQueryRaw
  open: boolean
}>()

const emit = defineEmits<{
  toggle: []
  toggleSelect: [id: string, on: boolean | null]
}>()

const { t } = useI18n()
const f = useFormat()

const isOpen = computed(() => props.open || !!props.selecting)
// Keep legs mounted once opened so an in-flight PurposeMenu error snackbar stays visible
// if the user collapses the chain before the request fails.
const everOpened = ref(isOpen.value)
watch(isOpen, (open) => {
  if (open) everOpened.value = true
})
const first = computed(() => props.chain.legs[0])
const last = computed(() => props.chain.legs.at(-1))
const allReconstructed = computed(() => props.chain.legs.every((l) => l.reconstructed))

const route = computed(() => {
  const a = first.value
  const b = last.value
  if (!a || !b) return null
  const from = a.start_place?.name ?? a.start_address
  const to = b.end_place?.name ?? b.end_address
  if (!from && !to) return null
  const names = { from: from ?? t('trip.elsewhere'), to: to ?? t('trip.elsewhere') }
  return { text: t('trip.route', names), spoken: t('trip.routeSpoken', names) }
})

const distKm = computed(() => chainDistanceKm(props.chain.legs))
const figures = computed(() => {
  const out = [distKm.value === null ? t('trip.distanceUnknown') : f.distance(distKm.value)]
  const dur = chainDuration(props.chain.legs)
  if (dur !== null) out.push(f.durationSpan(dur))
  const a = first.value
  const b = last.value
  if (a && b && (a.start_soc_pct !== null || b.end_soc_pct !== null))
    out.push(f.change(a.start_soc_pct, b.end_soc_pct, 'percent'))
  out.push(t('trip.stops', props.chain.legs.length - 1))
  return out.join(' · ')
})

const cost = computed(() => {
  const c = chainCost(props.chain.legs)
  if (!c) return null
  const amount = f.estimate(c, c.currency)
  const per100 = c.per_100km && f.estimate(c.per_100km, c.currency)
  return {
    amount,
    per100: per100 && {
      text: t('trip.cost.per100km', { amount: per100.text }),
      spoken: t('trip.cost.per100kmSpoken', { amount: per100.spoken }),
    },
  }
})
</script>

<template>
  <div class="trip-chain">
    <v-list-item
      tag="button"
      type="button"
      :lines="route ? 'three' : 'two'"
      class="trip-chain-header w-100 text-start"
      :aria-expanded="isOpen"
      @click="emit('toggle')"
    >
      <v-list-item-title class="text-title-medium">
        <EventWhen :start="chain.start" :end="chain.end" :reconstructed="allReconstructed" :day />
      </v-list-item-title>
      <v-list-item-subtitle v-if="route" class="route">
        <SpokenText :text="route.text" :spoken="route.spoken" />
      </v-list-item-subtitle>
      <v-list-item-subtitle class="figures">{{ figures }}</v-list-item-subtitle>
      <template #append>
        <div class="d-flex align-center ga-3">
          <div v-if="costs" class="trip-cost text-end">
            <template v-if="cost">
              <SpokenText
                class="amount d-block text-body-large"
                :text="cost.amount.text"
                :spoken="cost.amount.spoken"
              />
              {{ ' ' }}
              <SpokenText
                v-if="cost.per100"
                class="per-100km d-block text-body-small text-medium-emphasis"
                :text="cost.per100.text"
                :spoken="cost.per100.spoken"
              />
            </template>
            <span v-else class="unknown text-body-medium text-medium-emphasis">{{
              t('trip.cost.unknown')
            }}</span>
          </div>
          <v-icon :icon="isOpen ? mdiChevronUp : mdiChevronDown" aria-hidden="true" />
        </div>
      </template>
    </v-list-item>
    <div v-if="everOpened" v-show="isOpen" class="trip-chain-legs">
      <template v-for="(leg, i) in chain.legs" :key="leg.id">
        <v-divider v-if="i > 0" />
        <div
          class="trip-row d-flex align-center"
          :class="{ 'vt-event': openedEvent === leg.id }"
          @click="openEvent(leg.id)"
        >
          <v-checkbox-btn
            v-if="selecting"
            :model-value="selected.includes(leg.id)"
            :aria-label="t('purpose.selectTrip', { day: f.day(leg.start.before) })"
            class="select-trip flex-grow-0 ms-2"
            @update:model-value="emit('toggleSelect', leg.id, $event)"
          />
          <TripSummary
            :trip="leg"
            :day
            :costs
            :to="{ name: 'trip', params: { vehicle, id: leg.id }, query }"
            class="flex-grow-1"
          />
          <PurposeMenu :vehicle :trip="leg" class="flex-shrink-0 me-2" />
        </div>
      </template>
    </div>
  </div>
</template>

<style scoped>
.trip-chain-header :deep(.v-list-item__append) {
  align-self: center;
  padding-top: 0;
}
.trip-cost {
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.trip-chain-legs {
  margin: 4px 20px 20px;
  border-radius: var(--v-tile-radius-phone);
  background: rgb(var(--v-theme-surface-variant));
  overflow: hidden;
}
.trip-chain-legs :deep(.v-list-item) {
  padding-inline: 16px;
}
.trip-chain-legs :deep(.v-divider) {
  border-color: rgba(var(--v-theme-on-surface), 0.08) !important;
}
.trip-chain-legs :deep(.v-chip) {
  background: rgb(var(--v-theme-surface)) !important;
}
@media (max-width: 599.98px) {
  .trip-chain-legs {
    margin: 4px 16px 16px;
    border-radius: var(--v-control-radius);
  }
  .trip-chain-legs :deep(.v-list-item) {
    padding-inline: 12px;
  }
}
</style>
