<script setup lang="ts">
import { computed } from 'vue'
import { figureParts } from '@/shared/lib'
import RollingText from './RollingText.vue'
import SpokenText from './SpokenText.vue'

// TileFigure is a value as a tile shows it: light and large, its unit smaller and secondary
// on the same baseline. The text is already formatted, unknown included (then secondary
// as a whole); the two parts together read as the text did. Words used as values
// ("Stopped", "Connected") take the same size. Its digits roll to a new value
// (RollingText).
const props = withDefaults(
  defineProps<{
    text: string
    spoken?: string
    size?: 'hero' | 'large' | 'kpi' | 'small'
    unknown?: boolean
  }>(),
  { spoken: undefined, size: 'large', unknown: false },
)
const parts = computed(() =>
  props.unknown || (props.spoken && props.spoken !== props.text) ? null : figureParts(props.text),
)
</script>

<template>
  <span class="figure" :class="[`figure--${size}`, { 'figure--unknown': unknown }]"
    ><template v-if="parts"
      ><RollingText class="figure-value" :text="parts.value" /><span class="figure-unit">{{
        parts.unit
      }}</span></template
    ><SpokenText v-else class="figure-value" :text :spoken
  /></span>
</template>

<style scoped>
.figure {
  display: inline-block;
  white-space: nowrap;
  /* The display face, widened: the figures read as an instrument's. */
  font-family: var(--v-font-display);
  font-stretch: 112%;
  font-weight: 300;
  font-variant-numeric: tabular-nums;
  line-height: 1.05;
  letter-spacing: -0.02em;
}
.figure-unit {
  /* The unit in the text's face, as a label is. */
  font-family: var(--v-font-body);
  font-stretch: normal;
  font-weight: 400;
  letter-spacing: 0;
  color: rgb(var(--v-theme-text-secondary));
}
.figure--unknown {
  color: rgb(var(--v-theme-text-secondary));
}
.figure--hero {
  font-size: 112px;
  font-weight: 250;
  line-height: 0.9;
  letter-spacing: -0.03em;
}
.figure--hero .figure-unit {
  font-size: 22px;
  margin-inline-start: 4px;
}
.figure--large {
  font-size: 38px;
}
.figure--large .figure-unit {
  font-size: 14px;
}
.figure--kpi {
  font-size: 36px;
}
.figure--kpi .figure-unit {
  font-size: 13px;
}
.figure--small {
  font-size: 22px;
}
.figure--small .figure-unit {
  font-size: 14px;
}
/* A word, unknown included, wraps rather than overflow its tile; one longer than the
   tile (a VIN on a phone) breaks where it must. */
.figure--unknown,
.figure:not(:has(.figure-unit)) {
  white-space: normal;
  overflow-wrap: anywhere;
}
@media (max-width: 599.98px) {
  .figure--hero {
    font-size: 80px;
  }
  .figure--hero .figure-unit {
    font-size: 24px;
  }
  /* An unknown hero is a word, not a figure: at 80px "Onbekend" or "Unbekannt" would break
     inside the word on a phone. */
  .figure--hero.figure--unknown {
    font-size: 56px;
  }
  .figure--large,
  .figure--kpi {
    font-size: 28px;
  }
}
</style>
