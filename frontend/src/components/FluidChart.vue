<script setup>
import { computed, ref } from 'vue'
import { ML_PER_OZ, volume } from '../lib/format'

// Water and caffeine over time, as paired bars per day.
//
// Inline SVG, matching LoadChart: the shape is simple and it keeps the bundle
// small enough to serve happily off a Pi.
//
// Two scales, because the units are unrelated — water runs to a couple of
// thousand millilitres and caffeine to a few hundred milligrams. Sharing one axis would flatten
// caffeine into the baseline. Each series is therefore scaled to its own max,
// and the axis labels say which is which, since two independently scaled
// series on one chart are otherwise easy to misread as comparable.
const props = defineProps({
  series: { type: Array, default: () => [] },
  height: { type: Number, default: 200 },
  // Daily water goal, drawn as a reference line when set.
  goalML: { type: Number, default: 0 },
  // How water reads, 'ml' or 'oz'. The series is always in ml.
  unit: { type: String, default: 'ml' },
})

// A fixed viewBox width scales to the container, which means the rendered
// height shrinks with it: 200 units looked fine at desktop width and became
// an unreadable strip on a phone. Taller box on narrow screens compensates.
const W = 900
const PAD = { l: 42, r: 42, t: 12, b: 22 }

const hoverIdx = ref(null)

const WATER = '#4f9cf9'
const CAFFEINE = '#f5a623'

const maxWater = computed(() => {
  const m = Math.max(...props.series.map(d => d.water_ml || 0), props.goalML, 0)
  // Round up to a clean number so the axis label is readable.
  const step = props.unit === 'oz' ? 10 * ML_PER_OZ : 250
  return Math.ceil(m / step) * step || step * 2
})
// Caffeine's axis has a floor of 400mg — roughly a day's worth, and the
// figure most guidance treats as a ceiling.
//
// Without the floor the axis tracks whatever the window happens to contain,
// so a single 96mg coffee rendered as a near-full-height bar next to a stub
// of water. Both were scaled correctly to their own axes and the chart still
// said, at a glance, "mostly caffeine". A fixed reference makes the bar
// heights mean something across days.
const CAFFEINE_REFERENCE_MG = 400
const maxCaff = computed(() => {
  const m = Math.max(...props.series.map(d => d.caffeine_mg || 0), 0)
  return Math.max(Math.ceil(m / 50) * 50, CAFFEINE_REFERENCE_MG)
})

const n = computed(() => Math.max(props.series.length, 1))
const slot = computed(() => (W - PAD.l - PAD.r) / n.value)
// Two bars per day, with a gap. Cap the width so a 7-day view does not render
// two fat slabs per day.
const barW = computed(() => Math.min(slot.value * 0.34, 14))

function slotX(i) { return PAD.l + i * slot.value + slot.value / 2 }
function yWater(v) {
  return props.height - PAD.b - (v / maxWater.value) * (props.height - PAD.t - PAD.b)
}
function yCaff(v) {
  return props.height - PAD.b - (v / maxCaff.value) * (props.height - PAD.t - PAD.b)
}

const goalY = computed(() => props.goalML ? yWater(props.goalML) : null)

const hovered = computed(() =>
  hoverIdx.value === null ? null : props.series[hoverIdx.value] || null)

function onMove(ev) {
  const rect = ev.currentTarget.getBoundingClientRect()
  const px = ((ev.clientX - rect.left) / rect.width) * W
  const i = Math.floor((px - PAD.l) / slot.value)
  hoverIdx.value = i >= 0 && i < props.series.length ? i : null
}

const shortDate = (iso) =>
  new Date(iso + 'T00:00:00').toLocaleDateString(undefined, { month: 'short', day: 'numeric' })
const longDate = (iso) =>
  new Date(iso + 'T00:00:00').toLocaleDateString(undefined,
    { weekday: 'short', month: 'short', day: 'numeric' })

// Roughly six labels, whatever the window length.
const tickEvery = computed(() => Math.max(1, Math.ceil(props.series.length / 6)))
</script>

<template>
  <div class="chart-wrap">
    <svg
      :viewBox="`0 0 ${W} ${height}`"
      style="width: 100%; height: auto"
      @mousemove="onMove"
      @mouseleave="hoverIdx = null"
    >
      <!-- Axis labels: which side belongs to which series. -->
      <text :x="4" :y="PAD.t + 4" class="axis" :fill="WATER">{{ volume(maxWater, unit).replace(' ', '') }}</text>
      <text :x="W - 4" :y="PAD.t + 4" class="axis" :fill="CAFFEINE" text-anchor="end">
        {{ maxCaff }}mg
      </text>

      <!-- Baseline. -->
      <line :x1="PAD.l" :y1="height - PAD.b" :x2="W - PAD.r" :y2="height - PAD.b"
            stroke="rgba(255,255,255,0.12)" stroke-width="1" />

      <!-- Water goal, when one is set. -->
      <template v-if="goalY !== null">
        <line :x1="PAD.l" :y1="goalY" :x2="W - PAD.r" :y2="goalY"
              :stroke="WATER" stroke-width="1" stroke-dasharray="4 4" opacity="0.45" />
        <text :x="PAD.l + 4" :y="goalY - 4" class="axis" :fill="WATER" opacity="0.7">goal</text>
      </template>

      <!-- Hover column, behind the bars. -->
      <rect
        v-if="hoverIdx !== null"
        :x="PAD.l + hoverIdx * slot" :y="PAD.t"
        :width="slot" :height="height - PAD.t - PAD.b"
        fill="#ffffff" opacity="0.04"
      />

      <g v-for="(d, i) in series" :key="d.date">
        <rect
          v-if="d.water_ml"
          :x="slotX(i) - barW - 1" :y="yWater(d.water_ml)"
          :width="barW" :height="Math.max(height - PAD.b - yWater(d.water_ml), 1)"
          :fill="WATER" rx="1"
        />
        <rect
          v-if="d.caffeine_mg"
          :x="slotX(i) + 1" :y="yCaff(d.caffeine_mg)"
          :width="barW" :height="Math.max(height - PAD.b - yCaff(d.caffeine_mg), 1)"
          :fill="CAFFEINE" rx="1"
        />
        <text
          v-if="i % tickEvery === 0"
          :x="slotX(i)" :y="height - 6" class="axis" text-anchor="middle"
        >{{ shortDate(d.date) }}</text>
      </g>
    </svg>

    <div v-if="hovered" class="tip">
      <div class="tip-date">{{ longDate(hovered.date) }}</div>
      <div><span class="dot" :style="{ background: WATER }" />{{ volume(hovered.water_ml, unit) }} water</div>
      <div><span class="dot" :style="{ background: CAFFEINE }" />{{ Math.round(hovered.caffeine_mg) }} mg caffeine</div>
      <div class="tip-sub">{{ hovered.drinks }} drink(s)</div>
    </div>
  </div>
</template>

<style scoped>
.chart-wrap { position: relative; }
/* Sized in viewBox units, which scale down with the container — so the
   label has to grow as the chart narrows to stay readable on a phone. */
.axis { font-size: 10px; fill: #8b95a7; }
@media (max-width: 600px) {
  .axis { font-size: 20px; }
}
.tip {
  position: absolute; top: 4px; right: 4px;
  background: var(--glass-dialog);
  border: 1px solid var(--glass-edge); border-radius: 6px;
  padding: 6px 9px; font-size: 12px; pointer-events: none;
}
.tip-date { color: #8b95a7; margin-bottom: 3px; }
.tip-sub { color: #8b95a7; margin-top: 3px; }
.dot {
  display: inline-block; width: 8px; height: 8px;
  border-radius: 2px; margin-right: 6px;
}
</style>
