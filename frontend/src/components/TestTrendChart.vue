<script setup>
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { dateLabel } from '../lib/format'

// Axis dates carry the year: test history routinely spans one, and "Dec 9"
// to "Jul 2" does not say which way round.
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
function axisDate(iso) {
  const [y, m, d] = iso.split('-').map(Number)
  return `${MONTHS[m - 1]} ${d} '${String(y).slice(2)}`
}

// A test's results over time, read the way the result is measured.
//
// The sparkline it replaces on the overview had no axis at all, so a custom
// time trial plotted as a wiggle with no numbers: nothing said whether 1042
// was good, or which way was better. Here the axis speaks the test's own
// units — 17:30, 7:45 /mi, 310 W — and the chart is always oriented so that
// up means better. A falling time trial climbs, the same as rising power, so
// every card on the overview reads the same way at a glance.

const props = defineProps({
  // { points: [{date, value, display}], value_type, unit, higher_is_better, label }
  trend: { type: Object, required: true },
  height: { type: Number, default: 120 },
})

const wrap = ref(null)
const width = ref(320)
let ro = null
onMounted(() => {
  ro = new ResizeObserver(([e]) => { width.value = Math.max(160, e.contentRect.width) })
  if (wrap.value) ro.observe(wrap.value)
})
onBeforeUnmount(() => ro?.disconnect())

// ---- formatting by value type ------------------------------------------
function clock(s) {
  s = Math.round(s)
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const sec = String(s % 60).padStart(2, '0')
  return h ? `${h}:${String(m).padStart(2, '0')}:${sec}` : `${m}:${sec}`
}
const trim = (v) => (Math.abs(v) >= 100 ? Math.round(v) : Math.round(v * 10) / 10).toLocaleString()

function fmt(v) {
  const u = props.trend.unit || ''
  switch (props.trend.value_type) {
    case 'time': return clock(v)
    case 'pace': return `${clock(v)}${u ? ' ' + u : ''}`
    case 'power': return `${Math.round(v)} W`
    case 'heart_rate': return `${Math.round(v)} bpm`
    case 'reps': return `${Math.round(v)} reps`
    default: return `${trim(v)}${u ? ' ' + u : ''}`
  }
}
// Axis ticks drop the unit: the latest value above the chart carries it, and
// "7:45 /mi" three times down the side is noise.
function tickFmt(v) {
  switch (props.trend.value_type) {
    case 'time':
    case 'pace': return clock(v)
    case 'power':
    case 'heart_rate':
    case 'reps': return String(Math.round(v))
    default: return trim(v)
  }
}

// ---- geometry ------------------------------------------------------------
const PAD = { top: 10, right: 12, bottom: 20, left: 44 }
const pts = computed(() => props.trend.points || [])
const better = computed(() => props.trend.higher_is_better !== false)

const domain = computed(() => {
  const vs = pts.value.map(p => p.value)
  let lo = Math.min(...vs)
  let hi = Math.max(...vs)
  if (lo === hi) { lo -= Math.abs(lo) * 0.05 || 1; hi += Math.abs(hi) * 0.05 || 1 }
  const pad = (hi - lo) * 0.12
  return [lo - pad, hi + pad]
})

// Dates on a real time axis: a test done twice in a week and then not for
// two months should look like that.
const times = computed(() => pts.value.map(p => new Date(p.date + 'T12:00:00').getTime()))
const tMin = computed(() => Math.min(...times.value))
const tMax = computed(() => Math.max(...times.value))

const plotW = computed(() => width.value - PAD.left - PAD.right)
const plotH = computed(() => props.height - PAD.top - PAD.bottom)

function x(i) {
  const span = tMax.value - tMin.value
  return PAD.left + (span ? (times.value[i] - tMin.value) / span : 0.5) * plotW.value
}
function y(v) {
  const [lo, hi] = domain.value
  let f = (v - lo) / (hi - lo)
  if (!better.value) f = 1 - f // up is always better
  return PAD.top + (1 - f) * plotH.value
}

const path = computed(() =>
  pts.value.map((p, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)},${y(p.value).toFixed(1)}`).join(' '))
const area = computed(() => {
  if (pts.value.length < 2) return ''
  const base = (PAD.top + plotH.value).toFixed(1)
  return `${path.value} L${x(pts.value.length - 1).toFixed(1)},${base} L${x(0).toFixed(1)},${base} Z`
})

// Three ticks, but never two that read the same — swim CSS results a couple
// of seconds apart rounded to "1:46, 1:46".
const ticks = computed(() => {
  const [lo, hi] = domain.value
  const seen = new Set()
  return [0.15, 0.5, 0.85].map(f => lo + (hi - lo) * f).filter(t => {
    const label = tickFmt(t)
    if (seen.has(label)) return false
    seen.add(label)
    return true
  })
})

// ---- hover ---------------------------------------------------------------
const hover = ref(null)
function onMove(e) {
  const r = e.currentTarget.getBoundingClientRect()
  const px = ((e.clientX - r.left) / r.width) * width.value
  let best = 0
  for (let i = 1; i < pts.value.length; i++) {
    if (Math.abs(x(i) - px) < Math.abs(x(best) - px)) best = i
  }
  hover.value = best
}
const tip = computed(() => {
  if (hover.value == null) return null
  const i = hover.value
  const p = pts.value[i]
  const left = Math.min(Math.max(x(i), 70), width.value - 70)
  return { p, left, top: y(p.value) }
})
</script>

<template>
  <div ref="wrap" class="ttc">
    <svg
      v-if="pts.length" :width="width" :height="height" :viewBox="`0 0 ${width} ${height}`"
      role="img" :aria-label="`${trend.label}: ${pts.map(p => `${p.date} ${p.display || fmt(p.value)}`).join(', ')}`"
      @pointermove="onMove" @pointerleave="hover = null"
    >
      <!-- Recessive hairline grid with the test's own units on the axis -->
      <g v-for="t in ticks" :key="t">
        <line :x1="PAD.left" :x2="width - PAD.right" :y1="y(t)" :y2="y(t)" class="grid" />
        <text :x="PAD.left - 6" :y="y(t) + 3" text-anchor="end" class="tick">{{ tickFmt(t) }}</text>
      </g>
      <!-- In the axis gutter's foot, clear of the tick labels above it. -->
      <text :x="PAD.left - 6" :y="height - 4" text-anchor="end" class="tick better">↑ better</text>
      <text :x="PAD.left" :y="height - 4" class="tick">{{ axisDate(pts[0].date) }}</text>
      <text
        v-if="pts.length > 1" :x="width - PAD.right" :y="height - 4"
        text-anchor="end" class="tick"
      >{{ axisDate(pts.at(-1).date) }}</text>

      <path v-if="area" :d="area" class="wash" />
      <path v-if="pts.length > 1" :d="path" class="line" />
      <line
        v-if="tip" :x1="x(hover)" :x2="x(hover)" :y1="PAD.top" :y2="PAD.top + plotH"
        class="cross"
      />
      <circle
        v-for="(p, i) in pts" :key="i" :cx="x(i)" :cy="y(p.value)"
        :r="i === hover || i === pts.length - 1 ? 5 : 4" class="dot"
      />
    </svg>

    <div v-if="tip" class="tip" :style="{ left: `${tip.left}px`, top: `${Math.max(0, tip.top - 44)}px` }">
      <div class="text-caption text-medium-emphasis">{{ dateLabel(tip.p.date) }}</div>
      <div class="text-body-2 mono">{{ tip.p.display || fmt(tip.p.value) }}</div>
    </div>

    <!-- The same data as a table, for screen readers. -->
    <table class="sr-only">
      <caption>{{ trend.label }} results</caption>
      <tr><th>Date</th><th>Result</th></tr>
      <tr v-for="p in pts" :key="p.date + p.value"><td>{{ p.date }}</td><td>{{ p.display || fmt(p.value) }}</td></tr>
    </table>
  </div>
</template>

<style scoped>
.ttc { position: relative; width: 100%; }
svg { display: block; touch-action: pan-y; }
.grid { stroke: rgba(var(--v-theme-on-surface), 0.08); stroke-width: 1; }
.tick { fill: rgba(var(--v-theme-on-surface), 0.5); font-size: 10px; font-variant-numeric: tabular-nums; }
.better { font-size: 9px; }
.line { fill: none; stroke: rgb(var(--v-theme-primary)); stroke-width: 2; stroke-linejoin: round; stroke-linecap: round; }
.wash { fill: rgb(var(--v-theme-primary)); opacity: 0.1; }
.dot { fill: rgb(var(--v-theme-primary)); stroke: rgb(var(--v-theme-surface)); stroke-width: 2; }
.cross { stroke: rgba(var(--v-theme-on-surface), 0.25); stroke-width: 1; }
.tip {
  position: absolute; transform: translateX(-50%); pointer-events: none;
  background: rgb(var(--v-theme-surface-bright, var(--v-theme-surface)));
  border: 1px solid rgba(var(--v-theme-on-surface), 0.12);
  border-radius: 6px; padding: 4px 8px; white-space: nowrap;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.3);
}
.sr-only {
  position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px;
  overflow: hidden; clip: rect(0, 0, 0, 0); white-space: nowrap; border: 0;
}
</style>
