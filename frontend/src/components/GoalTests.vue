<script setup>
import { computed } from 'vue'
import { sport } from '../lib/format'

// Each sport's test results on the way to what the goal needs: results so far,
// where a usual rate of gain leads, and the result to reach by the day.
// Up is always better.
const props = defineProps({ note: { type: Object, required: true } })

const day = (iso) => new Date(iso + 'T00:00:00').toLocaleDateString(undefined, { month: 'short', day: 'numeric' })
const ms = (iso) => new Date(iso + 'T12:00:00').getTime()
const hours = (m) => (m / 60).toFixed(1).replace(/\.0$/, '')

const rows = computed(() => (props.note.tests || []).map(t => {
  const last = t.results.at(-1)
  const row = { ...t, last, leg: props.note.trend?.legs.find(l => l.sport === t.sport) }
  if (!last || t.met) return row
  const pts = [...t.results, t.likely, t.need, t.next].filter(Boolean)
  const from = ms(t.results[0].date), to = ms(t.need.date)
  const values = pts.map(p => p.value), lo = Math.min(...values), hi = Math.max(...values)
  const spot = (p) => {
    const up = (p.value - lo) / Math.max(1e-9, hi - lo)
    return { ...p, x: ((ms(p.date) - from) / Math.max(1, to - from)) * 100, y: 100 * (t.higher_is_better ? 1 - up : up) }
  }
  const results = t.results.map(spot)
  return { ...row, chart: { results, need: spot(t.need), likely: t.likely && spot(t.likely), next: t.next && spot(t.next) } }
}))
const line = (pts) => pts.map(p => `${p.x},${p.y}`).join(' ')
const charted = computed(() => rows.value.some(r => r.chart))
</script>

<template>
  <div v-for="r in rows" :key="r.sport" class="test">
    <div class="d-flex align-center ga-2">
      <v-icon :icon="sport(r.sport).icon" :color="sport(r.sport).color" size="16" />
      <span class="name">{{ r.label }}</span>
      <v-spacer />
      <span class="value">{{ r.last ? r.last.display : 'No result' }}</span>
      <span class="need">
        <v-icon v-if="r.met" icon="mdi-check" size="12" color="success" aria-label="fast enough" />
        needs {{ r.need.display }}
      </span>
    </div>
    <template v-if="r.chart">
      <div class="chart">
        <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
          <polyline :points="line([r.chart.results.at(-1), r.chart.need])" class="path" />
          <polyline v-if="r.chart.likely" :points="line([r.chart.results.at(-1), r.chart.likely])" class="likely" />
          <polyline :points="line(r.chart.results)" class="past" />
        </svg>
        <span
          v-for="p in r.chart.results" :key="p.date" class="dot" :title="`${day(p.date)}: ${p.display}`"
          :style="{ left: `${p.x}%`, top: `${p.y}%` }"
        />
        <span
          v-if="r.chart.next" class="dot next" :title="`Aim for ${r.chart.next.display} by ${day(r.chart.next.date)}`"
          :style="{ left: `${r.chart.next.x}%`, top: `${r.chart.next.y}%` }"
        />
        <span
          class="dot goal" :title="`Needed by ${day(r.need.date)}: ${r.need.display}`"
          :style="{ left: `${r.chart.need.x}%`, top: `${r.chart.need.y}%` }"
        />
      </div>
      <div class="d-flex justify-space-between axis">
        <span>{{ day(r.results[0].date) }}</span><span>{{ day(r.need.date) }}</span>
      </div>
    </template>
    <div class="note">
      {{ r.note }}
      <template v-if="r.leg">
        {{ hours(r.leg.now_min) }} h a week now<template v-if="r.leg.plan_min">, and the plan builds to {{ hours(r.leg.plan_min) }}</template>.
      </template>
    </div>
  </div>
  <div v-if="charted" class="d-flex flex-wrap keys">
    <span><i class="k past-k" /> Your tests</span>
    <span><i class="k likely-k" /> Usual gain</span>
    <span><i class="k path-k" /> What the goal needs</span>
  </div>
  <div v-if="note.estimate" class="note mt-2">{{ note.estimate }}</div>
</template>

<style scoped>
.test { padding: 8px 0 2px; }
.name { font-size: 13px; }
.value { font-size: 14px; font-weight: 500; font-variant-numeric: tabular-nums; }
.need { font-size: 12px; color: rgba(255, 255, 255, .7); font-variant-numeric: tabular-nums; white-space: nowrap; }
.chart { position: relative; height: 44px; margin: 8px 6px 4px; }
svg { width: 100%; height: 100%; display: block; overflow: visible; }
polyline { fill: none; vector-effect: non-scaling-stroke; stroke-width: 2; }
.past { stroke: #fff; }
.likely { stroke: #3ecf8e; stroke-dasharray: 6 4; }
.path { stroke: #ffd54a; stroke-width: 1; }
.dot { position: absolute; width: 9px; height: 9px; margin: -4.5px; border-radius: 50%; background: #fff; box-shadow: 0 0 0 2px #1b1e25; }
.dot.goal { background: #ffd54a; }
.dot.next { background: #1b1e25; border: 2px solid #ffd54a; }
.axis { font-size: 11px; color: rgba(255, 255, 255, .55); }
.note { font-size: 12px; line-height: 16px; color: rgba(255, 255, 255, .7); }
.keys { gap: 2px 14px; font-size: 12px; margin-top: 6px; }
.k { display: inline-block; width: 16px; vertical-align: 3px; border-top: 2px solid #fff; }
.likely-k { border-color: #3ecf8e; border-top-style: dashed; }
.path-k { border-top: 1px solid #ffd54a; }
</style>
