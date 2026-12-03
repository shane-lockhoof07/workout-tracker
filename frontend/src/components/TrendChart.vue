<script setup>
import { computed } from 'vue'

// A small sparkline for a test-result series. Colour follows whether the
// series is improving, which depends on the metric — pace falling is progress,
// power rising is progress.
const props = defineProps({
  points: { type: Array, default: () => [] },
  higherIsBetter: { type: Boolean, default: true },
  height: { type: Number, default: 46 },
})

const W = 320
const PAD = 4

const vals = computed(() => props.points.map(p => p.value))
const min = computed(() => Math.min(...vals.value))
const max = computed(() => Math.max(...vals.value))

function x(i) {
  const n = props.points.length
  return n <= 1 ? W / 2 : PAD + (i / (n - 1)) * (W - PAD * 2)
}
function y(v) {
  const range = max.value - min.value || 1
  return props.height - PAD - ((v - min.value) / range) * (props.height - PAD * 2)
}

const path = computed(() =>
  props.points.map((p, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)},${y(p.value).toFixed(1)}`).join(' ')
)

const improving = computed(() => {
  if (props.points.length < 2) return null
  const first = props.points[0].value
  const last = props.points.at(-1).value
  if (first === last) return null
  return props.higherIsBetter ? last > first : last < first
})

const color = computed(() =>
  improving.value === null ? '#8b95a7' : improving.value ? '#3ecf8e' : '#f5595b'
)
</script>

<template>
  <svg v-if="points.length" :viewBox="`0 0 ${W} ${height}`" style="width: 100%; height: auto">
    <path :d="path" fill="none" :stroke="color" stroke-width="1.6" />
    <circle
      v-for="(p, i) in points" :key="i"
      :cx="x(i)" :cy="y(p.value)" r="2.4" :fill="color"
    >
      <title>{{ p.date }}: {{ p.display }}</title>
    </circle>
  </svg>
</template>
