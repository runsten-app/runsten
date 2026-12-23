<script setup lang="ts">
import { mdiChevronRight, mdiEvStation, mdiMapMarkerOutline } from '@mdi/js'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Trip } from '@/entities/trip'
import { useSettings } from '@/features/edit-settings'
import { useVehicle } from '@/features/select-vehicle'
import { FeatureUnavailable, useLimits } from '@/features/view-limits'
import { useStats } from '@/features/view-stats'
import { currencyUnit, dayKey, parsePeriod, useFormat } from '@/shared/lib'
import { SpokenText, TileFigure } from '@/shared/ui'

// TripCost is what a trip's energy cost: at the average price of the kWh that went into
// the battery over the 30 days before it, the charges it rests on, and where their
// energy was charged, each part with its price. Without the account's currency, a way
// to choose one; where the account's offer leaves the costs out, said so. Each part
// leads to its charges: the list of its place, or outside every place, over the days of
// the window, where the user enters a cost or finds the place to give a tariff.
const props = defineProps<{ vehicle: string; trip: Trip }>()
const { t } = useI18n()
const f = useFormat()
const times = '×'
const { settings } = useSettings()
const { lacks } = useLimits()
const noCosts = computed(() => lacks('costs'))
const currency = computed(() => settings.value?.currency ?? null)
// A plug-in hybrid's trip costs the electricity it used, not its fuel.
const { vehicle: details } = useVehicle(() => props.vehicle)
const hybrid = computed(() => details.value?.model.powertrain === 'plugin_hybrid')

const cost = computed(() => {
  const c = props.trip.cost
  if (!c) return null
  const per100 = c.per_100km && f.estimate(c.per_100km, c.currency)
  return {
    amount: f.estimate(c, c.currency),
    per100: per100 && {
      text: t('trip.cost.per100km', { amount: per100.text }),
      spoken: t('trip.cost.per100kmSpoken', { amount: per100.spoken }),
    },
    price: f.priceRange(c.price.price_per_kwh, c.currency),
    basis: c.price,
    total: c.price.charges + c.price.left_out,
    energy: f.quantity(props.trip.energy_kwh, 'kWh', 2),
  }
})

// days are the days of the charges the price rests on, as the lists' period holds them:
// from the window's start to the trip's, both in the reader's time zone.
const days = computed(() => {
  const c = props.trip.cost
  return c ? { from: dayKey(c.price.window_start), to: dayKey(props.trip.start.after) } : {}
})

// The API rounds unit prices to five decimals. Only reconstruct a sum when
// the whole rounding interval identifies one possible amount in minor units.
const spend = computed(() => {
  const c = props.trip.cost
  if (!c) return null
  const p = c.price.price_per_kwh
  if (p.min !== p.max) return null
  const unit = currencyUnit(c.currency)
  const scale = c.price.energy_kwh * 10 ** unit.minor_digits
  // Widen both ends by a few ulps so rounding cannot exclude a boundary cent.
  const margin = 4 * Number.EPSILON * Math.max(1, Math.abs(p.min * scale))
  const low = Math.ceil((p.min - 0.000005) * scale - margin)
  const high = Math.floor((p.max + 0.000005) * scale + margin)
  return low === high ? f.amount(low, unit) : null
})

// The linked list spans whole calendar days and includes unpriced charges.
// A single stats query supplies the actual counts for all named places.
const period = computed(() => parsePeriod(days.value.from, days.value.to))
const { stats } = useStats(
  () => props.vehicle,
  () => (period.value.valid ? period.value.from : undefined),
  () => (period.value.valid ? period.value.to : undefined),
  undefined,
  undefined,
  () =>
    !noCosts.value &&
    !!currency.value &&
    !!cost.value?.basis.shares.some((s) => s.place) &&
    period.value.valid,
)

// A named place groups both types. Elsewhere, each type has its own share.
const shares = computed(() => {
  const c = props.trip.cost
  if (!c) return []
  return c.price.shares.map((s, i) => {
    const pct = (s.energy_kwh / c.price.energy_kwh) * 100
    const name =
      s.place?.name ?? (s.type === 'DC' ? t('trip.cost.elsewhereDC') : t('trip.cost.elsewhereAC'))
    const price = f.priceRange(s.price_per_kwh, c.currency)
    return {
      key: s.place?.id ?? s.type ?? String(i),
      to: {
        name: 'charges',
        params: { vehicle: props.vehicle },
        query: s.place
          ? { ...days.value, place: s.place.id }
          : { ...days.value, place: 'elsewhere', type: s.type },
      },
      name,
      count: s.place
        ? stats.value?.charges_by_place.places.find((p) => p.place.id === s.place?.id)?.count
        : undefined,
      icon: s.place ? mdiMapMarkerOutline : mdiEvStation,
      pct,
      color: `rgb(var(--v-theme-chart-${(i % 5) + 1}))`,
      text: t('trip.cost.share', { name, share: f.quantity(pct, 'percent', 0), price: price.text }),
      spoken: t('trip.cost.share', {
        name,
        share: f.quantity(pct, 'percent', 0),
        price: price.spoken,
      }),
    }
  })
})

const notes = computed(() => {
  const c = props.trip.cost
  if (!c) {
    return [props.trip.energy_kwh === null ? t('trip.cost.noEnergy') : t('trip.cost.noPrice')]
  }
  const out = []
  if (c.min_minor !== c.max_minor) out.push(t('trip.cost.rangeNote'))
  if (hybrid.value) out.push(t('trip.cost.hybrid'))
  return out
})
</script>

<template>
  <v-card v-if="settings" class="h-100 trip-cost">
    <v-card-title tag="h2" class="heading text-title-medium">
      {{ cost && !noCosts && currency ? t('trip.cost.estimated') : t('trip.cost.title') }}
      <span
        v-if="cost && !noCosts && currency && trip.distance_km != null"
        class="text-body-medium text-medium-emphasis"
        >{{ f.distance(trip.distance_km) }}</span
      >
    </v-card-title>
    <v-card-text>
      <FeatureUnavailable v-if="noCosts" feature="tripCosts" />
      <template v-else-if="!currency">
        <p class="no-currency text-body-medium">{{ t('charge.cost.noCurrency') }}</p>
        <v-btn
          :to="{ name: 'settings' }"
          variant="tonal"
          color="primary"
          class="choose-currency mt-3"
        >
          {{ t('charge.cost.chooseCurrency') }}
        </v-btn>
      </template>
      <template v-else>
        <div class="amount">
          <TileFigure
            :text="cost ? cost.amount.text : f.unknown()"
            :spoken="cost?.amount.spoken"
            :unknown="!cost"
            size="large"
          />
          {{ ' ' }}
          <SpokenText
            v-if="cost?.per100"
            class="per-100km d-block text-body-medium text-medium-emphasis mt-1"
            :text="cost.per100.text"
            :spoken="cost.per100.spoken"
          />
        </div>
        <template v-if="cost">
          <div v-if="trip.energy_kwh !== null && trip.energy_kwh >= 0" class="formula mt-4">
            <div>
              <span class="text-body-small text-medium-emphasis">{{ t('trip.cost.energy') }}</span>
              <strong>{{ cost.energy }}</strong>
            </div>
            <span class="text-medium-emphasis">{{ times }}</span>
            <div class="price">
              <span class="text-body-small text-medium-emphasis">{{ t('trip.cost.price') }}</span>
              <strong class="value"
                ><SpokenText :text="cost.price.text" :spoken="cost.price.spoken"
              /></strong>
            </div>
          </div>
          <div class="basis mt-4">
            <strong class="value">{{
              t(
                'trip.cost.coverage',
                { used: cost.basis.charges, total: cost.total },
                cost.basis.charges,
              )
            }}</strong>
            <span class="text-body-small text-medium-emphasis">{{ t('trip.cost.window') }}</span>
          </div>
          <div class="coverage mt-2" aria-hidden="true">
            <template v-if="cost.total <= 60">
              <i v-for="i in cost.total" :key="i" :class="{ omitted: i > cost.basis.charges }" />
            </template>
            <template v-else>
              <i :style="{ flexGrow: cost.basis.charges }" />
              <i
                v-if="cost.basis.left_out"
                class="omitted"
                :style="{ flexGrow: cost.basis.left_out }"
              />
            </template>
          </div>
          <p v-if="cost.basis.left_out" class="note text-body-small text-medium-emphasis mt-2">
            {{ t('trip.cost.leftOut', cost.basis.left_out) }}
          </p>
          <details :key="trip.id" class="explanation mt-4">
            <summary>{{ t('trip.cost.how') }}</summary>
            <p v-if="spend" class="calculation mb-2">
              <strong>{{
                spend +
                ' ÷ ' +
                f.quantity(cost.basis.energy_kwh, 'kWh', 2) +
                ' ≈ ' +
                cost.price.text
              }}</strong>
            </p>
            <p class="text-body-medium mb-3">{{ t('trip.cost.note') }}</p>
          </details>
          <div v-if="shares.length > 1" class="bar mt-4" aria-hidden="true">
            <span
              v-for="s in shares"
              :key="s.key"
              :style="{ width: s.pct + '%', background: s.color }"
            />
          </div>
          <ul class="legend mt-2" :aria-label="t('trip.cost.split')">
            <li v-for="s in shares" :key="s.key">
              <router-link :to="s.to" class="share">
                <span
                  v-if="shares.length > 1"
                  class="swatch"
                  :style="{ background: s.color }"
                  aria-hidden="true"
                />
                <v-icon v-else :icon="s.icon" size="small" aria-hidden="true" />
                <span class="location">
                  <SpokenText v-if="shares.length > 1" :text="s.text" :spoken="s.spoken" />
                  <template v-else
                    ><strong>{{ s.name }}</strong
                    ><small class="d-block text-body-small text-medium-emphasis">{{
                      t('trip.cost.single')
                    }}</small></template
                  >
                </span>
                <span class="link text-primary"
                  >{{ s.count ? t('trip.cost.viewCount', s.count) : t('trip.cost.view')
                  }}<v-icon :icon="mdiChevronRight" size="small" aria-hidden="true"
                /></span>
              </router-link>
            </li>
          </ul>
        </template>
        <p v-for="n in notes" :key="n" class="note text-body-small text-medium-emphasis mt-3">
          {{ n }}
        </p>
      </template>
    </v-card-text>
  </v-card>
</template>

<style scoped>
.trip-cost {
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
  container-type: inline-size;
}
.heading,
.amount,
.basis,
.share {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 6px 12px;
  white-space: normal;
}
.formula {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto minmax(0, 1.3fr);
  align-items: center;
  gap: 12px;
  background: rgb(var(--v-theme-surface-variant));
  padding: 14px;
  border-radius: 12px;
}
.formula strong {
  display: block;
  font-size: 1.125rem;
  line-height: 1.45;
}
.coverage,
.bar {
  display: flex;
  height: 10px;
  overflow: hidden;
  border-radius: 4px;
}
.coverage {
  gap: 2px;
}
.coverage i {
  flex: 1;
  background: rgb(var(--v-theme-chart-1));
  border-radius: 2px;
}
.coverage .omitted {
  background: repeating-linear-gradient(
    130deg,
    rgba(var(--v-theme-on-surface), 0.13) 0 3px,
    rgba(var(--v-theme-on-surface), 0.48) 3px 4px
  );
}
.explanation {
  border-block: 1px solid rgba(var(--v-theme-on-surface), 0.15);
}
summary {
  cursor: pointer;
  font-weight: 500;
  padding-block: 14px;
}
.legend {
  padding: 0;
  list-style: none;
}
.share {
  color: inherit;
  text-decoration: none;
  padding-block: 8px;
  gap: 6px;
}
.location {
  flex: 1 1 9rem;
}
.link {
  margin-inline-start: auto;
  font-size: 0.875rem;
  font-weight: 500;
}
.share:hover .link {
  text-decoration: underline;
}
.swatch {
  width: 10px;
  height: 10px;
  border-radius: 3px;
}
@container (width < 380px) {
  .formula {
    padding: 10px;
    gap: 7px;
  }
  .formula strong {
    font-size: 1rem;
  }
  .location {
    flex-basis: 75%;
  }
}
</style>
