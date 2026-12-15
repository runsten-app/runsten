<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { vehiclePicturePath } from '../api/vehicleApi'
import type { Vehicle } from '../model/Vehicle'
import { pictureFit, type PictureFit } from '../model/pictureFit'

// VehiclePicture shows the vehicle's picture: nothing
// for a vehicle without one, or when it fails to load, which it tells (unavailable), so
// that a view can put something else in its place. Decorative: the vehicle's label beside
// it names it. small fits a line of text (a menu), large a tile, stage half a page. The
// picture is shown whole, never cropped; on the stage, its car is framed to fill the box
// whatever margins the vendor left around it (pictureFit). eager for the one the page
// opens on; the others load as they come into view.
const props = withDefaults(
  defineProps<{
    vehicle: Pick<Vehicle, 'id' | 'sheet'>
    size?: 'small' | 'large' | 'stage'
    eager?: boolean
  }>(),
  { size: 'small' },
)
const emit = defineEmits<{ unavailable: [] }>()
const failed = ref(false)
const fit = ref<PictureFit | null>(null)
const src = computed(() =>
  vehiclePicturePath(props.vehicle.id, props.vehicle.sheet?.custom_picture),
)
watch(src, () => {
  failed.value = false
  fit.value = null
})
// The stage's box, as its CSS sets it.
const stageAspect = 2
// The picture's pixels, read small: enough to find the car's bounds. A browser that cannot
// read them (no canvas) shows the picture as it is.
function onLoad(event: Event) {
  if (props.size !== 'stage' || props.vehicle.sheet?.custom_picture) return
  const img = event.target as HTMLImageElement
  if (!img.naturalWidth || !img.naturalHeight) return
  const width = 160
  const height = Math.max(1, Math.round((width * img.naturalHeight) / img.naturalWidth))
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  try {
    const context = canvas.getContext('2d', { willReadFrequently: true })
    if (!context) return
    context.drawImage(img, 0, 0, width, height)
    fit.value = pictureFit(
      context.getImageData(0, 0, width, height).data,
      width,
      height,
      stageAspect,
    )
  } catch {
    // A picture the canvas may not read: shown as it is.
  }
}
const fitStyle = computed(() =>
  fit.value
    ? {
        transform: `translate(${fit.value.x * 100}%, ${fit.value.y * 100}%) scale(${fit.value.scale})`,
      }
    : undefined,
)
function onError() {
  failed.value = true
  emit('unavailable')
}
</script>

<template>
  <img
    v-if="vehicle.sheet?.picture && !failed"
    :key="src"
    :src="src"
    alt=""
    :loading="eager ? 'eager' : 'lazy'"
    :class="[
      'vehicle-picture',
      `vehicle-picture--${size}`,
      { custom: vehicle.sheet.custom_picture },
    ]"
    :style="fitStyle"
    @load="onLoad"
    @error="onError"
  />
</template>

<style scoped>
/* The sizes' classes are prefixed: a parent's scoped rules reach this root element, and a
   parent may well have its own .stage. */
.vehicle-picture {
  display: block;
  object-fit: contain;
}
/* The pictures are wide, the car seen from three quarters on a transparent ground. */
.vehicle-picture--small {
  block-size: 1.75rem;
  inline-size: 3rem;
}
/* Volvo's are 16:9, the car in a band across the middle: a wider frame crops the empty
   ground above and below it, never the car (half of the height at most). */
.vehicle-picture--large:not(.custom) {
  object-fit: cover;
}
.vehicle-picture--large {
  inline-size: 100%;
  max-inline-size: 20rem;
  aspect-ratio: 2.2;
}
.vehicle-picture--stage {
  inline-size: 100%;
  aspect-ratio: 2;
}
</style>
