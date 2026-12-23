<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ChargeInProgress } from '@/entities/charge'
import { kilowatts, useFormat } from '@/shared/lib'
import { FactItem, StatusPill } from '@/shared/ui'

const props = defineProps<{
  charge: ChargeInProgress
  now: number
  visible: boolean
  paused: boolean
  stale: boolean
}>()
const { t } = useI18n()
const f = useFormat()
// Only the existing minute refresh reads the vehicle. The local clock expires
// each path independently, including on return from a throttled background tab.
const readings = computed(() => {
  const c = props.charge
  const paths = [
    {
      key: 'vehicle',
      label: t('chargeInProgress.vehiclePower'),
      at: c.power_at,
      watts: c.power_w,
      ttl: 180000,
    },
  ]
  if (c.charger_power)
    paths.unshift({
      key: 'charger',
      label: t('chargeInProgress.chargerPower'),
      at: c.charger_power.sampled_at,
      watts: c.charger_power.power_w,
      ttl: 90000,
    })
  return paths.map((path) => {
    const age = path.at ? props.now - Date.parse(path.at) : Infinity
    const fresh = age >= 0 && age < path.ttl
    const active = fresh && !props.paused && !props.stale && path.watts !== null && path.watts > 0
    return { ...path, fresh, active }
  })
})

const level = computed(() =>
  props.charge.soc_pct === null ? null : Math.max(0, Math.min(100, props.charge.soc_pct)),
)
const hasTip = computed(() => level.value !== null && level.value > 0 && level.value < 100)
// A split can expire before its parent sample. Never infer zero from an absent source.
const supply = computed(() => {
  const power = props.charge.charger_power
  const split = power?.supply
  if (!power || !split || !readings.value.find((reading) => reading.key === 'charger')?.active)
    return null
  const age = props.now - Date.parse(split.sampled_at)
  if (!(age >= 0 && age < 90000 && split.solar_w >= 0 && split.solar_w <= power.power_w))
    return null
  return {
    at: split.sampled_at,
    sources: [
      { key: 'solar', label: t('supply.solar'), watts: split.solar_w },
      { key: 'grid', label: t('supply.grid'), watts: power.power_w - split.solar_w },
    ],
  }
})
</script>
<template>
  <v-card class="charging-flow">
    <div class="d-flex align-center justify-space-between flex-wrap ga-1 px-4 py-3">
      <v-card-title tag="h2" class="d-sr-only">{{ t('chargeInProgress.heading') }}</v-card-title>
      <StatusPill :tone="stale ? 'warning' : paused ? 'neutral' : 'success'" class="state">
        {{
          stale
            ? t('chargeInProgress.stopped')
            : paused
              ? t('chargeInProgress.paused')
              : t('chargeInProgress.label')
        }}
      </StatusPill>

      <span v-if="supply" class="text-body-small text-medium-emphasis">
        {{ t('supply.estimated') }} ·
        <time :datetime="supply.at">{{ f.dateTime(supply.at, now) }}</time>
      </span>
    </div>
    <v-card-text class="diagram">
      <div class="layout" :class="{ split: supply }">
        <dl v-if="supply" class="sources" :aria-label="t('supply.estimated')">
          <FactItem
            v-for="source in supply.sources"
            :key="source.key"
            :class="[
              source.key,
              { flowing: source.watts > 0, travel: visible && source.watts > 0 },
            ]"
            :label="source.label"
            :value="f.quantity(kilowatts(source.watts), 'kW')"
          >
            <svg
              class="source"
              viewBox="-28 -29 56 56"
              aria-hidden="true"
              fill="none"
              stroke="currentColor"
              stroke-width="2.2"
              stroke-linecap="round"
              stroke-linejoin="round"
            >
              <g v-if="source.key === 'solar'">
                <circle cy="-12" r="7" />
                <path
                  d="M0 -23V-27M-11 -12H-15M11 -12H15M8 -20L11 -23M-8 -20L-11 -23M-18 0H18L23 18H-23ZM-20 9H20M-6 0L-8 18M6 0L8 18M0 19V23M-8 23H8"
                />
              </g>
              <path
                v-else
                d="M-15 24L0 -24L15 24M-18 -9H18L0 -20L-18 -9ZM-22 4H22L0 -6L-22 4ZM-13 22L8 5M13 22L-8 5M-18 -9V-5M18 -9V-5M-22 4V8M22 4V8"
              />
            </svg>
            <svg
              class="branch"
              viewBox="0 0 100 60"
              preserveAspectRatio="none"
              fill="none"
              aria-hidden="true"
            >
              <path d="M0 0 C50 0 50 60 100 60" />
              <path v-if="source.watts > 0" class="stream" d="M0 0 C50 0 50 60 100 60" />
            </svg>
          </FactItem>
        </dl>
        <dl class="nodes" :class="{ solo: readings.length === 1 }">
          <FactItem
            v-for="reading in readings"
            :key="reading.key"
            :class="'power-' + reading.key"
            :label="reading.label"
            :value="f.quantity(reading.watts === null ? null : kilowatts(reading.watts), 'kW')"
          >
            <div
              class="symbol"
              aria-hidden="true"
              :class="{ moving: reading.active && visible, live: reading.active }"
            >
              <template v-if="reading.key === 'charger'">
                <div class="cable"></div>
                <svg
                  class="charger"
                  viewBox="-26 -37 52 74"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2.5"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                >
                  <rect x="-24" y="-35" width="48" height="70" rx="13" />
                  <path class="lamp" d="M-9 -24H9" stroke-width="3.5" />
                  <path
                    class="lamp"
                    d="M3 -12L-9 5H-1L-3 17L10 0H2Z"
                    fill="currentColor"
                    stroke-width="1.5"
                  />
                </svg>
              </template>
              <template v-else-if="!charge.charger_power">
                <svg
                  class="plug"
                  viewBox="0 0 48 48"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2.6"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                >
                  <path d="M2 16H15M2 32H15M15 7V41M15 10H24A14 14 0 0 1 24 38H15M38 24H48" />
                </svg>
                <div class="cable"></div>
              </template>
              <svg
                v-if="reading.key === 'vehicle'"
                class="vehicle"
                viewBox="-60 -60 120 120"
                fill="none"
                stroke="currentColor"
              >
                <circle class="track" r="57" stroke-width="5" />
                <g v-if="level !== null" transform="rotate(-90)">
                  <circle
                    v-if="level > 0"
                    class="level"
                    pathLength="100"
                    r="57"
                    stroke-width="5"
                    stroke-linecap="round"
                    :stroke-dasharray="level + ' 100'"
                  />
                  <path
                    v-if="charge.target_soc_pct !== null"
                    class="target"
                    :transform="'rotate(' + charge.target_soc_pct * 3.6 + ')'"
                    d="M47 0H51"
                    stroke-width="3"
                    stroke-linecap="round"
                  />
                  <circle
                    v-if="reading.active && hasTip"
                    class="tip"
                    :transform="'rotate(' + level * 3.6 + ')'"
                    cx="57"
                    r="5"
                    stroke="none"
                  />
                </g>
                <path
                  :transform="level === null ? 'scale(1.25)' : 'translate(0 -14)'"
                  stroke-width="2.8"
                  stroke-linejoin="round"
                  stroke-linecap="round"
                  d="M-26 8V-1Q-26 -5 -21 -8L-16 -19Q-15 -22 -10 -22H10Q15 -22 16 -19L21 -8Q26 -5 26 -1V8Q26 12 22 12H-22Q-26 12 -26 8ZM-21 -8H21M-26 -10L-21 -8M26 -10L21 -8M-19 0L-12 2M19 0L12 2M-7 6H7M-22 12V16H-16V12M22 12V16H16V12"
                />
                <text
                  v-if="level !== null"
                  text-anchor="middle"
                  y="34"
                  fill="currentColor"
                  stroke="none"
                >
                  {{ f.quantity(level, 'percent') }}
                </text>
              </svg>
            </div>
            <div
              v-if="reading.key === 'vehicle' && charge.target_soc_pct !== null"
              class="goal text-body-small"
            >
              {{ t('charge.target') }} · {{ f.quantity(charge.target_soc_pct, 'percent') }}
            </div>
            <div v-if="reading.at" class="sample text-body-small text-medium-emphasis">
              <time :datetime="reading.at">{{ f.dateTime(reading.at, now) }}</time>
              <span v-if="!reading.fresh"> · {{ t('chargeInProgress.lastSample') }}</span>
              <span v-else-if="reading.active" class="text-primary">
                · {{ t('chargeInProgress.livePower') }}</span
              >
            </div>
          </FactItem>
        </dl>
      </div>
    </v-card-text>
  </v-card>
</template>
<style scoped>
.diagram {
  container-type: inline-size;
}
.layout {
  --ring: 5.625rem;
  --station: 2.4375rem;
  text-align: center;
}
.nodes {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  max-width: 42rem;
  margin: 0 auto;
  text-align: center;
}
.nodes .fact {
  position: relative;
  padding: calc(var(--ring) + 0.75rem) 0.25rem 0;
  overflow-wrap: anywhere;
}
.symbol {
  position: absolute;
  inset: 0 0 auto;
  height: var(--ring);
  display: grid;
  place-items: center;
}
.vehicle {
  overflow: visible;
  width: var(--ring);
}
.vehicle text {
  font: 600 23px var(--v-font-body);
  font-variant-numeric: tabular-nums;
}
.charger {
  width: var(--station);
}
.track {
  stroke: rgb(var(--v-theme-track));
}
.level,
.live .lamp {
  color: rgb(var(--v-theme-success));
}
.tip {
  fill: rgb(var(--v-theme-success));
}
.cable {
  position: absolute;
  left: calc(50% + var(--station) / 2);
  right: calc(-50% + var(--ring) / 2);
  height: 3px;
  background: rgb(var(--v-theme-track));
}
.live .cable {
  background: rgba(var(--v-theme-primary), 0.22);
}
.live .cable::after {
  content: '';
  display: block;
  height: 100%;
  background: repeating-linear-gradient(
    to right,
    rgb(var(--v-theme-primary)) 0 6px,
    transparent 6px 24px
  );
}
.solo {
  --wire: clamp(4rem, 16cqi, 11rem);
  --diagram: calc(var(--station) + var(--wire) + var(--ring));
  display: block;
  width: fit-content;
  max-width: 100%;
  text-align: start;
}
.solo .fact {
  padding: 0 0 0 calc(var(--diagram) + 1.25rem);
  min-height: var(--ring);
  display: grid;
  align-content: center;
}
.solo .symbol {
  width: var(--diagram);
  display: flex;
  justify-content: center;
}
.plug {
  width: var(--station);
}
.solo .cable {
  position: static;
  width: var(--wire);
}
@container (max-width: 29rem) {
  .solo .fact {
    padding: calc(var(--ring) + 0.75rem) 0 0;
    min-width: var(--diagram);
    text-align: center;
  }
  .solo .symbol {
    margin: auto;
  }
}
.sample {
  margin-top: 0.25rem;
}
.split {
  display: grid;
  grid-template-columns: 1fr 2fr;
  max-width: 52rem;
  margin: auto;
  align-items: start;
}
.split .nodes {
  margin: 1.25rem 0 0;
  max-width: none;
}
.sources {
  display: grid;
  grid-template-rows: 1fr 1fr;
  gap: 1.25rem;
}
.sources .fact {
  position: relative;
  padding-top: 2.8rem;
  width: 66.6667%;
  overflow-wrap: anywhere;
}
.solar {
  --source: var(--v-theme-warning);
}
.grid {
  --source: var(--v-theme-info);
}
.source {
  width: 2.6rem;
  position: absolute;
  top: 0;
  left: 50%;
  transform: translateX(-50%);
  color: rgb(var(--source));
}
.branch {
  position: absolute;
  overflow: visible;
  left: calc(50% + 1.65rem);
  width: calc(175% - 1.65rem - var(--station) / 2);
  height: 2.2rem;
  top: 1.35rem;
  stroke: rgb(var(--source));
}
.grid .branch {
  transform: scaleY(-1);
  height: calc(100% - 1.95rem);
  top: calc(3.3rem - 100%);
}
.branch path {
  vector-effect: non-scaling-stroke;
  stroke-width: 3;
  opacity: 0.24;
}
.branch .stream {
  stroke-dasharray: 3 21;
  stroke-linecap: round;
  opacity: 1;
}
@container (max-width: 37rem) {
  .split {
    display: block;
  }
  .split .nodes {
    margin: 0;
  }
  .sources {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    grid-template-rows: auto;
    gap: 0;
    margin-bottom: 3rem;
  }
  .sources .fact {
    width: 100%;
  }

  .solar .branch {
    display: none;
  }
  .solar::after {
    content: '';
    position: absolute;
    left: calc(50% - 1.5px);
    top: calc(100% + 0.25rem);
    height: 3.8rem;
    width: 3px;
    background: rgba(var(--source), 0.24);
  }
  .sources .grid .branch {
    top: calc(100% + 0.25rem);
    left: calc(-50% + 6px);
    width: calc(100% - 6px);
    height: 3.8rem;
    transform: scaleX(-1);
  }

  .solar.flowing::after {
    background-image: repeating-linear-gradient(
      to bottom,
      rgb(var(--source)) 0 5px,
      transparent 5px 24px
    );
  }
}
@media (prefers-reduced-motion: no-preference) {
  .travel .stream {
    animation: feed 1.6s linear infinite;
  }
  .solar.travel::after {
    animation: down 1.6s linear infinite;
  }
  .moving .cable::after {
    animation: deliver 1.15s linear infinite;
  }
  .moving .tip {
    animation: signal 2s ease-in-out infinite;
  }
}
@keyframes feed {
  to {
    stroke-dashoffset: -48;
  }
}
@keyframes down {
  to {
    background-position: 0 48px;
  }
}
@keyframes deliver {
  to {
    background-position: 48px 0;
  }
}
@keyframes signal {
  50% {
    opacity: 0.45;
    r: 3px;
  }
}
@media (max-width: 600px) {
  .nodes {
    --ring: 5rem;
    --station: 2.125rem;
  }
}
</style>
