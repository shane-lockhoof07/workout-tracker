<script setup>
import { computed, ref } from 'vue'
import { sport } from '../lib/format'

// Where a goal is heading: the finish time your training pointed to over the
// last weeks, then on to the day, if you follow the plan and if you carry on
// as you have been. Up is faster.
const props = defineProps({ note: { type: Object, required: true } })
const t = computed(() => props.note.trend)
const pts = computed(() => t.value.points)

const clock = (s) => {
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), sec = String(Math.round(s % 60)).padStart(2, '0')
  return h ? `${h}:${String(Math.round((s % 3600) / 60) % 60).padStart(2, '0')}` : `${m}:${sec}`
}
const time = (s) => clock(s >= 3600 ? Math.round(s / 60) * 60 : s)
const day = (iso) => new Date(iso + 'T00:00:00').toLocaleDateString(undefined, { month: 'short', day: 'numeric' })
const ms = (iso) => new Date(iso + 'T12:00:00').getTime()

const range = computed(() => {
  const all = pts.value.flatMap(p => [p.past_s, p.same_s, p.plan_s]).concat(t.value.goal_s).filter(Boolean)
  const lo = Math.min(...all), hi = Math.max(...all), pad = Math.max(60, (hi - lo) * 0.12)
  return [lo - pad, hi + pad]
})
const x = (iso) => ((ms(iso) - ms(pts.value[0].date)) / Math.max(1, ms(pts.value.at(-1).date) - ms(pts.value[0].date))) * 100
const y = (s) => ((s - range.value[0]) / (range.value[1] - range.value[0])) * 100
const line = (k) => pts.value.filter(p => p[k]).map(p => `${x(p.date)},${y(p[k])}`).join(' ')
const now = computed(() => pts.value.find(p => p.past_s && p.same_s))

const over = ref(null)
function move(e) {
  const r = e.currentTarget.getBoundingClientRect()
  const at = ((e.clientX - r.left) / r.width) * 100
  over.value = pts.value.reduce((a, b) => (Math.abs(x(b.date) - at) < Math.abs(x(a.date) - at) ? b : a))
}
const hours = (m) => (m / 60).toFixed(1).replace(/\.0$/, '')
</script>

<template>
  <div class="chart" @pointermove="move" @pointerleave="over = null">
    <svg viewBox="0 0 100 100" preserveAspectRatio="none" role="img" :aria-label="note.gap">
      <line v-if="t.goal_s" x1="0" x2="100" :y1="y(t.goal_s)" :y2="y(t.goal_s)" class="goal" />
      <polyline :points="line('past_s')" class="past" />
      <polyline :points="line('same_s')" class="same" />
      <polyline v-if="t.plan_s" :points="line('plan_s')" class="plan" />
      <line v-if="over" :x1="x(over.date)" :x2="x(over.date)" y1="0" y2="100" class="cross" />
    </svg>
    <span v-if="t.goal_s" class="tag" :style="{ top: `${y(t.goal_s)}%` }">Goal {{ time(t.goal_s) }}</span>
    <span v-if="now" class="dot" :style="{ left: `${x(now.date)}%`, top: `${y(now.past_s)}%` }" />
  </div>
  <div class="d-flex justify-space-between axis">
    <span>{{ day(pts[0].date) }}</span>
    <span v-if="now" :style="{ position: 'absolute', left: `${x(now.date)}%`, transform: 'translateX(-50%)' }">Today</span>
    <span>{{ day(pts.at(-1).date) }}</span>
  </div>
  <div class="d-flex flex-wrap keys">
    <template v-if="over">
      <span>{{ day(over.date) }}</span>
      <span v-if="over.past_s">{{ time(over.past_s) }}</span>
      <span v-if="over.plan_s && !over.past_s"><i class="k plan-k" /> {{ time(over.plan_s) }}</span>
      <span v-if="over.same_s && !over.past_s"><i class="k same-k" /> {{ time(over.same_s) }}</span>
    </template>
    <template v-else>
      <span v-if="t.plan_s"><i class="k plan-k" /> Follow the plan: {{ time(t.plan_s) }}</span>
      <span><i class="k same-k" /> Train as now: {{ time(t.same_s) }}</span>
    </template>
  </div>

  <table class="legs">
    <thead>
      <tr><th /><th>Today</th><th>On the day</th><th>Goal</th><th>Hours a week</th></tr>
    </thead>
    <tbody>
      <tr v-for="l in t.legs" :key="l.sport">
        <td><v-icon :icon="sport(l.sport).icon" :color="sport(l.sport).color" size="14" /> {{ sport(l.sport).label }}</td>
        <td>{{ time(l.today_s) }}</td>
        <td class="strong">
          {{ time(l.day_s) }}
          <v-icon v-if="l.goal_s && l.day_s <= l.goal_s * 1.01" icon="mdi-check" size="12" color="success" aria-label="reaches the goal" />
        </td>
        <td>{{ l.goal_s ? time(l.goal_s) : '–' }}</td>
        <td>{{ hours(l.now_min) }} now<template v-if="l.plan_min">, plan {{ hours(l.plan_min) }}</template></td>
      </tr>
    </tbody>
  </table>
</template>

<style scoped>
.chart { position: relative; height: 92px; margin-top: 8px; border-bottom: 1px solid rgba(255, 255, 255, .15); }
svg { width: 100%; height: 100%; display: block; overflow: visible; }
polyline, line { fill: none; vector-effect: non-scaling-stroke; stroke-linejoin: round; }
.past { stroke: #fff; stroke-width: 2; }
.plan { stroke: #3ecf8e; stroke-width: 2; stroke-dasharray: 6 4; }
.same { stroke: #9aa4b5; stroke-width: 2; stroke-dasharray: 2 4; }
.goal { stroke: #ffd54a; stroke-width: 1; }
.cross { stroke: rgba(255, 255, 255, .4); stroke-width: 1; }
.tag { position: absolute; left: 0; font-size: 11px; line-height: 14px; margin-top: 2px; color: rgba(255, 255, 255, .8); }
.dot { position: absolute; width: 9px; height: 9px; margin: -4.5px; border-radius: 50%; background: #fff; box-shadow: 0 0 0 2px #1b1e25; }
.axis { position: relative; font-size: 11px; color: rgba(255, 255, 255, .55); height: 16px; }
.keys { gap: 2px 14px; font-size: 12px; margin-top: 2px; min-height: 18px; }
.k { display: inline-block; width: 16px; vertical-align: 3px; border-top: 2px dashed; }
.plan-k { border-color: #3ecf8e; }
.same-k { border-color: #9aa4b5; border-top-style: dotted; }
.legs { width: 100%; margin-top: 8px; border-collapse: collapse; font-size: 12px; }
.legs th { font-weight: 400; font-size: 11px; color: rgba(255, 255, 255, .55); text-align: left; padding: 0 4px 2px 0; }
.legs td { padding: 2px 4px 2px 0; white-space: nowrap; color: rgba(255, 255, 255, .75); font-variant-numeric: tabular-nums; }
.legs td:first-child, .legs .strong { color: #fff; }
.legs th:last-child, .legs td:last-child { text-align: right; padding-right: 0; }
</style>
