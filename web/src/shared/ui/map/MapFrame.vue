<script setup lang="ts">
import 'leaflet/dist/leaflet.css'
import L from 'leaflet'
import { leafletLayer } from 'protomaps-leaflet'
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useTheme } from 'vuetify'
import type { Credit, MapTiles, Position } from '@/shared/lib'
import type { MapCircle, MapLink, MapMarker, MapSpot } from './types'

// MapFrame is a Leaflet map of the instance's tiles: markers, a route between them or
// the line of a track, a place's circle, and the position pressed when pickable; or the
// spots and links of many trips, each drawn by its weight.
// Leaflet styles its elements through the CSSOM, which the CSP allows; its markers here
// are SVG, never images.
// Vector tiles (a PMTiles file) are drawn by protomaps-leaflet on canvases, in the
// theme's light or dark flavor and with names in the reader's language.
// Its corner credits the tiles, then the addresses shown with it (credits): one line,
// "© OpenStreetMap contributors · Addresses: Powered by Geoapify · © OpenAddresses
// contributors", a source the tiles' attribution names already left out.
const props = defineProps<{
  tiles: MapTiles
  label: string
  markers?: MapMarker[]
  circle?: MapCircle | null
  route?: boolean
  // line is a track, drawn instead of the route: the path driven, not a straight one.
  line?: Position[]
  pickable?: boolean
  spots?: MapSpot[]
  links?: MapLink[]
  tall?: boolean
  credits?: readonly Credit[]
}>()
const emit = defineEmits<{ pick: [position: Position] }>()
const theme = useTheme()
const { locale, t } = useI18n()
const el = ref<HTMLElement>()
let map: L.Map | undefined
let vectorTiles: L.Layer | undefined
let layers: L.LayerGroup | undefined
let corner: L.Control.Attribution | undefined
let attribution = ''
let viewed = false

const escape = (s: string) => s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`)
// The theme's colors, which Leaflet takes as values, not as CSS variables.
const color = (host: HTMLElement, name: string) =>
  `rgb(${getComputedStyle(host).getPropertyValue(`--v-theme-${name}`).trim() || '0,0,0'})`
// attributionHtml is the corner's line, escaped: the tiles' attribution, then the
// addresses' credits, linked, but those the tiles' attribution names already (whatever
// the case).
function attributionHtml() {
  const tiles = escape(props.tiles.attribution)
  const named = props.tiles.attribution.toLowerCase()
  const credits = (props.credits ?? []).filter((c) => !named.includes(c.text.toLowerCase()))
  if (!credits.length) return tiles
  const linked = credits.map((c) =>
    c.url
      ? `<a href="${escape(c.url)}" target="_blank" rel="noopener noreferrer">${escape(c.text)}</a>`
      : escape(c.text),
  )
  const addresses = `${escape(t('addresses.credits'))} ${linked.join(' · ')}`
  return tiles ? `${tiles} · ${addresses}` : addresses
}
function credit() {
  if (!corner) return
  if (attribution) corner.removeAttribution(attribution)
  attribution = attributionHtml()
  if (attribution) corner.addAttribution(attribution)
}
const latLng = (p: Position): L.LatLngTuple => [p.lat, p.lon]
// Five decimals, as the coordinates are shown: about a meter.
const rounded = (n: number) => Math.round(n * 1e5) / 1e5

function draw() {
  if (!map || !layers || !el.value) return
  layers.clearLayers()
  const accent = color(el.value, 'primary')
  const ring = color(el.value, 'surface')
  const bounds = L.latLngBounds([])
  const points = (props.markers ?? []).map((m) => latLng(m.position))
  if (props.circle) {
    const center = L.latLng(latLng(props.circle.center))
    L.circle(center, {
      radius: props.circle.radiusM,
      color: accent,
      weight: 2,
      fillOpacity: 0.15,
      interactive: false,
    }).addTo(layers)
    // Its square, computed without the map's view, which it may not have yet.
    bounds.extend(center.toBounds(props.circle.radiusM * 2))
  }
  const line = (props.line ?? []).map(latLng)
  if (line.length > 1) {
    L.polyline(line, { color: accent, weight: 4, interactive: false }).addTo(layers)
    bounds.extend(line)
  } else if (props.route && points.length > 1)
    L.polyline(points, { color: accent, weight: 3, dashArray: '6 6', interactive: false }).addTo(
      layers,
    )
  // The links under the spots, the light ones first: the most driven on top.
  for (const l of [...(props.links ?? [])].sort((a, b) => a.weight - b.weight)) {
    L.polyline([latLng(l.from), latLng(l.to)], {
      color: accent,
      weight: 2 + 6 * l.weight,
      opacity: 0.3 + 0.6 * l.weight,
      lineCap: 'round',
    })
      .bindTooltip(escape(l.label), { sticky: true })
      .addTo(layers)
  }
  for (const s of props.spots ?? []) {
    L.circleMarker(latLng(s.position), {
      radius: 4 + 8 * s.weight,
      color: ring,
      weight: 1.5,
      fillColor: accent,
      fillOpacity: 0.5 + 0.5 * s.weight,
    })
      .bindTooltip(escape(s.label), { direction: 'top' })
      .addTo(layers)
    bounds.extend(latLng(s.position))
  }
  for (const m of props.markers ?? []) {
    L.circleMarker(latLng(m.position), {
      radius: 7,
      color: ring,
      weight: 2,
      fillColor: accent,
      fillOpacity: 1,
    })
      .bindTooltip(escape(m.label), { permanent: true, direction: 'top', offset: [0, -8] })
      .addTo(layers)
    bounds.extend(latLng(m.position))
  }
  if (bounds.isValid()) map.fitBounds(bounds, { padding: [32, 32], maxZoom: 16 })
  // Nothing to show yet (a place without a position): the world, to press it.
  else if (!viewed) map.fitWorld()
  viewed = true
}

onMounted(() => {
  if (!el.value) return
  map = L.map(el.value, { attributionControl: false })
  corner = L.control.attribution({ prefix: false }).addTo(map)
  credit()
  if (!props.tiles.vector)
    L.tileLayer(props.tiles.url, {
      maxZoom: 19,
      // Providers ask to know which site uses them: the origin, never the page.
      referrerPolicy: 'strict-origin',
    }).addTo(map)
  else drawVector()
  layers = L.layerGroup().addTo(map)
  map.on('click', (e: L.LeafletMouseEvent) => {
    if (props.pickable) emit('pick', { lat: rounded(e.latlng.lat), lon: rounded(e.latlng.lng) })
  })
  draw()
})
// drawVector lays the vector tiles, again when the theme or the language changes: their
// colors and names are drawn into the tiles. They stay under the markers, in Leaflet's
// tile pane.
function drawVector() {
  if (!map) return
  vectorTiles?.remove()
  vectorTiles = leafletLayer({
    url: props.tiles.url,
    flavor: theme.current.value.dark ? 'dark' : 'light',
    lang: locale.value,
    // The corner's line is the control's own (credit), not protomaps' default.
    attribution: '',
    maxZoom: 19,
    // A GridLayer of Leaflet's, which its types leave out.
  }) as unknown as L.GridLayer
  vectorTiles.addTo(map)
}

watch(
  () => [props.markers, props.circle, props.route, props.line, props.spots, props.links],
  draw,
  {
    deep: true,
  },
)
watch(() => [props.credits, locale.value], credit, { deep: true })
watch(
  () => [theme.current.value.dark, locale.value],
  () => props.tiles.vector && drawVector(),
)
// The overlays take the theme's colors as values: drawn again once the new theme applies.
watch(
  () => theme.current.value.dark,
  () => nextTick(draw),
)
onBeforeUnmount(() => map?.remove())
</script>

<template>
  <div
    ref="el"
    role="region"
    :aria-label="label"
    class="map-frame"
    :class="{ dark: theme.current.value.dark && !tiles.vector, pickable, tall }"
  />
</template>

<style scoped>
.map-frame {
  height: 16rem;
  border-radius: var(--v-control-radius);
  overflow: hidden;
  /* Leaflet's panes and controls stack within the map, under the app's bars and dialogs. */
  isolation: isolate;
  background: rgb(var(--v-theme-surface-variant));
}
.pickable {
  cursor: crosshair;
}
.tall {
  height: 26rem;
}
@media (max-width: 600px) {
  .tall {
    height: 20rem;
  }
}
/* Raster tiles are drawn light: dark, they are turned, keeping their hues. */
.dark :deep(.leaflet-tile-pane) {
  filter: invert(1) hue-rotate(180deg) brightness(0.9) contrast(0.9);
}
</style>
