<script setup>
import { computed, ref } from 'vue'

// Inline SVG rather than a charting library: the shape is simple, and it keeps
// the bundle small enough to serve happily off a Pi.
const props = defineProps({
  points: { type: Array, default: () => [] },
  vectors: { type: Array, required: true },
  height: { type: Number, default: 200 },
})

const W = 900
const H = computed(() => props.height)
const PAD = { l: 34, r: 10, t: 10, b: 20 }

const hidden = ref(new Set())
// Index of the hovered day, or null. Hovering a whole column rather than a
// point: reading one vector against the others on the same day is the reason
// to hover at all.
const hoverIdx = ref(null)
function toggle(key) {
  const s = new Set(hidden.value)
  s.has(key) ? s.delete(key) : s.add(key)
  hidden.value = s
}

const series = computed(() => {
  const byVector = {}
  for (const p of props.points) (byVector[p.vector] ||= []).push(p)
  return props.vectors.map(v => ({
    ...v,
    data: (byVector[v.key] || []).sort((a, b) => a.date.localeCompare(b.date)),
  }))
})

const maxY = computed(() => {
  let m = 0
  for (const s of series.value) {
    if (hidden.value.has(s.key)) continue
    for (const p of s.data) m = Math.max(m, p.ctl, p.atl)
  }
  return Math.ceil(m / 10) * 10 || 10
})

const len = computed(() => Math.max(...series.value.map(s => s.data.length), 1))

function x(i) {
  return PAD.l + (i / Math.max(len.value - 1, 1)) * (W - PAD.l - PAD.r)
}
function y(v) {
  return H.value - PAD.b - (v / maxY.value) * (H.value - PAD.t - PAD.b)
}

function path(data, field) {
  return data.map((p, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)},${y(p[field]).toFixed(1)}`).join(' ')
}

const longDate = (iso) =>
  new Date(iso + 'T00:00:00').toLocaleDateString(undefined,
    { weekday: 'short', month: 'short', day: 'numeric' })

// Above ~1.3 is the injury-risk threshold the planner treats as a ceiling.
const acwrClass = (v) => {
  if (!v) return 'text-disabled'
  if (v >= 1.3) return 'text-error'
  if (v >= 1.15) return 'text-warning'
  if (v < 0.8) return 'text-info'
  return 'text-success'
}

const gridLines = computed(() => {
  const n = 4
  return Array.from({ length: n + 1 }, (_, i) => {
    const val = (maxY.value / n) * i
    return { y: y(val), label: Math.round(val) }
  })
})

// The hovered day's values across every visible vector.
const hovered = computed(() => {
  if (hoverIdx.value === null) return null
  const i = hoverIdx.value
  const rows = []
  let date = ''
  for (const s of series.value) {
    if (hidden.value.has(s.key) || !s.data[i]) continue
    const p = s.data[i]
    date = p.date
    rows.push({
      label: s.label, color: s.color,
      ctl: p.ctl, atl: p.atl, tsb: p.tsb, acwr: p.acwr,
    })
  }
  return rows.length ? { date, rows } : null
})

function onMove(ev) {
  const svg = ev.currentTarget
  const rect = svg.getBoundingClientRect()
  const frac = (ev.clientX - rect.left) / rect.width
  const px = frac * W
  if (px < PAD.l || px > W - PAD.r) { hoverIdx.value = null; return }
  const span = W - PAD.l - PAD.r
  const i = Math.round(((px - PAD.l) / span) * (len.value - 1))
  hoverIdx.value = Math.max(0, Math.min(len.value - 1, i))
}

const xLabels = computed(() => {
  const s = series.value.find(s => s.data.length)
  if (!s) return []
  const step = Math.max(1, Math.floor(s.data.length / 6))
  const out = []
  for (let i = 0; i < s.data.length; i += step) {
    out.push({ x: x(i), label: s.data[i].date.slice(5) })
  }
  return out
})
</script>

<template>
  <div>
    <div class="chart-wrap">
    <svg
      :viewBox="`0 0 ${W} ${H}`" style="width: 100%; height: auto; display: block"
      @mousemove="onMove" @mouseleave="hoverIdx = null"
    >
      <line
        v-for="g in gridLines" :key="g.label"
        :x1="PAD.l" :x2="W - PAD.r" :y1="g.y" :y2="g.y"
        stroke="rgba(255,255,255,0.06)" stroke-width="1"
      />
      <text
        v-for="g in gridLines" :key="'t' + g.label"
        :x="PAD.l - 6" :y="g.y + 3" fill="rgba(255,255,255,0.35)"
        font-size="9" text-anchor="end"
      >{{ g.label }}</text>

      <text
        v-for="l in xLabels" :key="l.label"
        :x="l.x" :y="H - 5" fill="rgba(255,255,255,0.35)"
        font-size="9" text-anchor="middle"
      >{{ l.label }}</text>

      <!-- Hover guide -->
      <line
        v-if="hoverIdx !== null"
        :x1="x(hoverIdx)" :x2="x(hoverIdx)" :y1="PAD.t" :y2="H - PAD.b"
        stroke="rgba(255,255,255,.25)" stroke-width="1"
      />

      <template v-for="s in series" :key="s.key">
        <template v-if="!hidden.has(s.key) && s.data.length">
          <!-- ATL (acute) sits under CTL as a lighter dashed line: the gap
               between them is TSB, which is the thing worth seeing. -->
          <path
            :d="path(s.data, 'atl')" fill="none" :stroke="s.color"
            stroke-width="1" stroke-dasharray="3 3" opacity="0.45"
          />
          <path :d="path(s.data, 'ctl')" fill="none" :stroke="s.color" stroke-width="2" />
          <circle
            v-if="hoverIdx !== null && s.data[hoverIdx]"
            :cx="x(hoverIdx)" :cy="y(s.data[hoverIdx].ctl)" r="3"
            :fill="s.color" stroke="rgb(var(--v-theme-surface))" stroke-width="1.5"
          />
        </template>
      </template>
    </svg>

    <!-- Values for the hovered day. ACWR is included because it is the number
         that decides whether a given day's load was sensible. -->
    <div v-if="hovered" class="tip">
      <div class="text-caption font-weight-medium mb-1">{{ longDate(hovered.date) }}</div>
      <table>
        <thead>
          <tr class="text-disabled">
            <th></th><th>CTL</th><th>ATL</th><th>TSB</th><th>ACWR</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in hovered.rows" :key="r.label">
            <td>
              <span class="sw" :style="{ background: r.color }" />
              {{ r.label }}
            </td>
            <td class="mono">{{ r.ctl.toFixed(0) }}</td>
            <td class="mono text-disabled">{{ r.atl.toFixed(0) }}</td>
            <td class="mono" :class="r.tsb >= 0 ? 'text-success' : 'text-warning'">
              {{ r.tsb > 0 ? '+' : '' }}{{ r.tsb.toFixed(0) }}
            </td>
            <td class="mono" :class="acwrClass(r.acwr)">
              {{ r.acwr ? r.acwr.toFixed(2) : '—' }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>

    <div class="d-flex flex-wrap ga-3 mt-1">
      <div
        v-for="s in series" :key="s.key"
        class="legend d-flex align-center ga-1"
        :class="{ off: hidden.has(s.key) }"
        @click="toggle(s.key)"
      >
        <span class="swatch" :style="{ background: s.color }" />
        <span class="text-caption">{{ s.label }}</span>
      </div>
      <span class="text-caption text-disabled ml-auto">
        solid = chronic (CTL) · dashed = acute (ATL)
      </span>
    </div>
  </div>
</template>

<style scoped>
.chart-wrap { position: relative; }
.tip {
  position: absolute; top: 6px; right: 6px;
  background: rgba(12, 15, 20, .94);
  border: 1px solid rgba(255, 255, 255, .12);
  border-radius: 6px; padding: 7px 9px;
  pointer-events: none;
}
.tip table { border-collapse: collapse; font-size: 11px; }
.tip th, .tip td { padding: 1px 6px 1px 0; text-align: right; }
.tip th:first-child, .tip td:first-child { text-align: left; }
.sw {
  display: inline-block; width: 8px; height: 3px;
  border-radius: 2px; margin-right: 5px; vertical-align: middle;
}
.legend { cursor: pointer; user-select: none; }
.legend.off { opacity: 0.35; }
.swatch { width: 10px; height: 3px; border-radius: 2px; display: inline-block; }
</style>
