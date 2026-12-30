<script setup>
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { api, currentUser, errorText } from '../lib/api'
import { amount, sent, today } from '../lib/diary'

// A week or a month of the food diary: what was eaten, beside the day's goals
// and what was burned.
//
// Two scales: calories on the left for the dots, grams on the right for the
// bars. They share their gridlines, and the bars keep to the lower part, so a
// bar and a dot are not taken for each other. The dots aren't joined, since a day nobody
// logged is a gap and not a point on the way to the next.
const props = defineProps({
  days: { type: Number, default: 7 },
  end: { type: String, default: '' }, // today when empty
  // On the home page: a title and its own switch, and nothing at all for
  // someone without a diary, or whose diary is private.
  home: Boolean,
})
const emit = defineEmits(['open'])

const span = ref(props.days)
watch(() => props.days, (v) => { span.value = v })

const data = ref(null)
const loading = ref(false)
const problem = ref('')
let asked = 0
async function load() {
  const n = ++asked
  loading.value = true
  try {
    const got = await api.diaryTrend(props.end || today(), span.value)
    if (n !== asked) return
    data.value = got
    picked.value = hovered.value = null
    problem.value = ''
  } catch (e) {
    if (n !== asked) return
    if (e.response) data.value = null
    problem.value = e.response ? errorText(e) : 'No signal, so this cannot be read now.'
  } finally {
    if (n === asked) loading.value = false
  }
}
const picked = ref(null)
const hovered = ref(null)
watch(currentUser, () => { data.value = null })
watch([() => props.end, span, currentUser, sent], load, { immediate: true })
const shown = computed(() => !props.home || !!data.value && (data.value.set_up || data.value.days.some(d => d.logged)))

// --- the chart. Drawn at its real width, so text and bars keep their size. A
// month doesn't fit a phone that way: it scrolls sideways, newest day first in
// view, with the scale staying where it is.
const MACROS = {
  protein: { name: 'Protein', color: '#4f9cf9' },
  carbs: { name: 'Carbs', color: '#d95926' },
  fat: { name: 'Fat', color: '#199e70' },
}
const H = 240
const AXIS = 42
const AXIS_G = 40
const PAD = { r: 6, t: 24, b: 24 }
const LEAST = 22 // px for a day
const room = ref(300)
const box = ref(null)
const seen = new ResizeObserver(([e]) => { room.value = e.contentRect.width })
watch(box, (el) => { seen.disconnect(); if (el) seen.observe(el) })
onBeforeUnmount(() => seen.disconnect())

const list = computed(() => data.value?.days || [])
const slot = computed(() => Math.max(LEAST, (room.value - PAD.r) / Math.max(1, list.value.length)))
const width = computed(() => slot.value * list.value.length + PAD.r)
const scrolls = computed(() => width.value > room.value + 1)
watch([list, scrolls, box], async () => { await nextTick(); if (box.value) box.value.scrollLeft = box.value.scrollWidth })
const gap = computed(() => slot.value > 30 ? 2 : 1)
const barW = computed(() => Math.min((slot.value * 0.8 - 2 * gap.value) / 3, 18))
const dot = computed(() => slot.value > 30 ? 5 : 4)
const over = (d) => d.logged && !d.open // only then is being off the goal known
const most = computed(() => Math.max(1000, ...list.value.map(d => d.energy.eaten), ...list.value.filter(over).map(d => d.burned.goal || 0)))
const step = computed(() => [250, 500, 1000, 2000, 5000].find(s => most.value / s <= 5) || 10000)
const top = computed(() => Math.ceil(most.value * 1.03 / step.value) * step.value)
const ticks = computed(() => Array.from({ length: Math.round(top.value / step.value) + 1 }, (_, i) => i * step.value))
const y = (v) => H - PAD.b - v / top.value * (H - PAD.t - PAD.b)
// As many steps as the calories have, the smallest that leave the bars and
// their goals in the lower 60%.
const mostG = computed(() => Math.max(50, ...list.value.flatMap(d => d.macros.map(m => m.g.eaten)),
  ...list.value.filter(over).flatMap(d => d.macros.map(m => m.g.goal || 0))))
const steps = computed(() => ticks.value.length - 1)
const stepG = computed(() => [25, 50, 100, 150, 200, 250, 300, 400, 500, 1000].find(s => mostG.value <= 0.6 * s * steps.value) || 2000)
const yG = (g) => H - PAD.b - g / (stepG.value * steps.value) * (H - PAD.t - PAD.b)
const mid = (i) => (i + 0.5) * slot.value
const barX = (i, k) => mid(i) + (k - 1) * (barW.value + gap.value) - barW.value / 2
// Rounded at the end, square on the baseline.
function bar(i, k, v) {
  const x = barX(i, k), w = barW.value, h = yG(0) - yG(v), r = Math.min(4, w / 2, h)
  return `M${x},${yG(0)}v${r - h}q0,${-r} ${r},${-r}h${w - 2 * r}q${r},0 ${r},${r}v${h - r}z`
}
const label = (d, i) => span.value === 7
  ? at(d.date).toLocaleDateString(undefined, { weekday: 'short' })
  : (list.value.length - 1 - i) % 7 === 0 ? at(d.date).toLocaleDateString(undefined, { month: 'numeric', day: 'numeric' }) : ''
const at = (date) => new Date(`${date}T12:00:00`)
const long = (date) => at(date).toLocaleDateString(undefined, { weekday: 'long', month: 'short', day: 'numeric' })

function nearest(ev) {
  const i = Math.floor((ev.clientX - ev.currentTarget.getBoundingClientRect().left) / slot.value)
  return i >= 0 && i < list.value.length ? i : null
}
function pick(ev) { const i = nearest(ev); picked.value = i === picked.value ? null : i; hovered.value = null }
function hover(ev) { if (ev.pointerType === 'mouse') hovered.value = nearest(ev) }
function keys(ev) {
  const by = { ArrowLeft: -1, ArrowRight: 1 }[ev.key]
  if (ev.key === 'Escape') picked.value = null
  if (!by) return
  ev.preventDefault()
  picked.value = Math.min(list.value.length - 1, Math.max(0, (picked.value ?? (by > 0 ? -1 : list.value.length)) + by))
  if (scrolls.value) box.value.scrollLeft = mid(picked.value) - room.value / 2
}

// --- the numbers under it: of the day pointed at, or else the average ---------
const index = computed(() => hovered.value ?? picked.value)
const day = computed(() => index.value == null ? null : list.value[index.value])
const one = computed(() => day.value ? (day.value.logged ? day.value : null) : data.value?.average)
const heading = computed(() => {
  if (day.value) return long(day.value.date) + (day.value.open && day.value.logged ? ', so far' : '')
  const n = data.value?.counted
  return n ? `Average of ${n} ${n === 1 ? 'day' : 'days'} with food logged` : ''
})
const BURNED = { garmin: 'measured by Garmin', so_far: 'from Garmin so far today', usual: 'expected, from what Garmin usually measures', estimate: 'estimated' }
const rows = computed(() => {
  const d = one.value
  if (!d) return []
  return [
    { name: 'Calories', unit: '', ...d.energy, atLeast: d.at_least },
    ...d.macros.map(m => ({ name: MACROS[m.key].name, color: MACROS[m.key].color, unit: ' g', ...m.g })),
  ]
})
const signed = (v) => v == null ? '' : `${v > 0 ? '+' : v < 0 ? '−' : '±'}${amount(Math.abs(v))}`
const table = ref(false)
</script>

<template>
  <v-card v-if="shown" flat color="surface" border class="mb-3">
    <v-card-title v-if="home" class="text-body-2 py-2 d-flex align-center">
      Nutrition<v-spacer />
      <v-btn to="/nutrition" variant="text" height="44" size="small" color="primary">Food diary →</v-btn>
    </v-card-title>
    <v-card-text :class="{ 'pt-0': home }">
      <v-btn-toggle v-if="home" v-model="span" mandatory variant="outlined" divided class="d-flex mb-3 half" aria-label="How long">
        <v-btn :value="7" height="44">Week</v-btn>
        <v-btn :value="30" height="44">Month</v-btn>
      </v-btn-toggle>
      <v-alert v-if="problem" type="info" variant="tonal" density="compact" class="mb-3">{{ problem }}</v-alert>
      <div v-if="data" :style="{ opacity: loading ? 0.5 : 1 }">
        <div class="legend text-caption">
          <span v-for="m in MACROS" :key="m.name"><i :style="{ background: m.color }" />{{ m.name }}</span>
          <span><i class="round" />Calories eaten</span>
        </div>
        <div class="d-flex">
          <svg :width="AXIS" :height="H" class="chart flex-shrink-0" aria-hidden="true">
            <text v-for="t in ticks" :key="t" :x="AXIS - 6" :y="y(t) + 4" text-anchor="end">{{ t.toLocaleString() }}</text>
            <text :x="AXIS - 6" y="10" text-anchor="end" class="unit">kcal</text>
          </svg>
          <div ref="box" class="days">
          <svg
            :width="width" :height="H" :viewBox="`0 0 ${width} ${H}`" tabindex="0" role="img" class="chart plot"
            :aria-label="`Macros and calories by day, ${long(data.from)} to ${long(data.to)}. Arrow keys go through the days; their numbers are below.`"
            @mousedown.prevent @click="pick" @pointermove="hover" @pointerleave="hovered = null" @keydown="keys"
          >
            <line v-for="t in ticks" :key="t" :x1="0" :x2="width" :y1="y(t)" :y2="y(t)" class="grid" />
            <rect v-if="index != null" :x="index * slot" :y="PAD.t" :width="slot" :height="H - PAD.t - PAD.b" fill="#fff" opacity=".07" />
            <g v-for="(d, i) in list" :key="d.date">
              <template v-if="d.logged">
                <g v-for="(m, k) in d.macros" :key="m.key" :opacity="d.open ? 0.55 : 1">
                  <path v-if="m.g.eaten > 0" :d="bar(i, k, m.g.eaten)" :fill="MACROS[m.key].color" />
                </g>
                <!-- From what was eaten to what it is held against. The dark
                     edge keeps the line visible inside its own bar. -->
                <g v-for="(m, k) in over(d) ? d.macros : []" :key="`${m.key}-goal`">
                  <g v-if="m.g.goal != null" v-for="edge in [true, false]" :key="edge" :class="edge ? 'edge' : 'off'">
                    <line :x1="barX(i, k) + barW / 2" :x2="barX(i, k) + barW / 2" :y1="yG(m.g.eaten)" :y2="yG(m.g.goal)" />
                    <line :x1="barX(i, k) + barW * .1" :x2="barX(i, k) + barW * .9" :y1="yG(m.g.goal)" :y2="yG(m.g.goal)" />
                  </g>
                </g>
                <g v-if="over(d) && d.burned.goal != null" v-for="edge in [true, false]" :key="edge" :class="edge ? 'edge' : 'off'">
                  <line :x1="mid(i)" :x2="mid(i)" :y1="y(d.energy.eaten)" :y2="y(d.burned.goal)" />
                  <line :x1="mid(i) - dot" :x2="mid(i) + dot" :y1="y(d.burned.goal)" :y2="y(d.burned.goal)" />
                </g>
                <circle :cx="mid(i)" :cy="y(d.energy.eaten)" :r="dot" class="eaten" />
              </template>
              <text v-if="label(d, i)" :x="mid(i)" :y="H - 7" text-anchor="middle">{{ label(d, i) }}</text>
            </g>
          </svg>
          </div>
          <svg :width="AXIS_G" :height="H" class="chart flex-shrink-0" aria-hidden="true">
            <text v-for="(t, n) in ticks" :key="t" x="6" :y="y(t) + 4">{{ (n * stepG).toLocaleString() }}</text>
            <text x="6" y="10" class="unit">grams</text>
          </svg>
        </div>
        <div class="text-caption text-medium-emphasis mb-3">
          Bars are grams, on the right; dots are calories, on the left. A line runs from each bar to that day's goal, and from each dot to the calories burned.{{ data.days.some(d => d.open && d.logged) ? ' Today gets its lines when it is over.' : '' }}{{ scrolls ? ' Swipe for earlier days.' : '' }}
        </div>

        <div class="numbers" aria-live="polite">
          <div class="d-flex align-center head">
            <span class="text-body-2 font-weight-medium">{{ heading }}</span>
            <v-spacer />
            <v-btn v-if="day && !home" variant="text" height="44" color="primary" class="px-1" @click="emit('open', day.date)">Open day</v-btn>
          </div>
          <template v-if="one">
            <div class="row text-caption text-medium-emphasis"><span /><span>Eaten</span><span>Goal</span><span>Off by</span></div>
            <div v-for="r in rows" :key="r.name" class="row text-body-2">
              <span><i v-if="r.color" :style="{ background: r.color }" /><i v-else class="round" />{{ r.name }}</span>
              <span class="mono">{{ r.atLeast ? '≥ ' : '' }}{{ amount(r.eaten) }}{{ r.unit }}</span>
              <span class="mono">{{ r.goal == null ? '—' : amount(r.goal) + r.unit }}</span>
              <span class="mono">{{ r.diff == null ? '—' : signed(r.diff) + r.unit }}</span>
            </div>
            <div v-if="one.burned.goal != null" class="text-body-2 mt-2">
              Burned <span class="mono">{{ amount(one.burned.goal) }}</span><span v-if="day" class="text-medium-emphasis">, {{ BURNED[day.burned_from] }}</span>:
              <template v-if="one.burned.diff">ate <span class="mono">{{ amount(Math.abs(one.burned.diff)) }}</span> {{ one.burned.diff > 0 ? 'more' : 'less' }}.</template>
              <template v-else>ate the same.</template>
            </div>
          </template>
          <div v-else class="text-body-2 text-medium-emphasis">
            {{ day ? 'Nothing logged.' : 'No finished day with food logged yet.' }}
          </div>
        </div>

        <template v-if="!home">
          <v-btn variant="text" height="44" class="px-1 mt-2" :append-icon="table ? 'mdi-chevron-up' : 'mdi-chevron-down'" :aria-expanded="table" @click="table = !table">Every day in numbers</v-btn>
          <div v-if="table" class="scroll">
            <table class="text-body-2">
              <thead><tr><th>Day</th><th>Eaten</th><th>Burned</th><th>Protein</th><th>Carbs</th><th>Fat</th></tr></thead>
              <tbody>
                <tr v-for="d in [...list].reverse()" :key="d.date">
                  <th>{{ at(d.date).toLocaleDateString(undefined, { month: 'short', day: 'numeric' }) }}</th>
                  <td class="mono">{{ d.logged ? amount(d.energy.eaten) : '—' }}</td>
                  <td class="mono">{{ d.burned.goal == null ? '—' : amount(d.burned.goal) }}</td>
                  <td v-for="m in d.macros" :key="m.key" class="mono">{{ d.logged ? `${amount(m.g.eaten)} g` : '—' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </template>
      </div>
      <v-progress-linear v-else-if="loading" indeterminate color="primary" />
    </v-card-text>
  </v-card>
</template>

<style scoped>
.half > * { flex: 1; }
.chart { display: block; }
.chart .unit { fill: rgba(255, 255, 255, .85); }
.plot { cursor: pointer; }
.days { flex: 1; min-width: 0; overflow-x: auto; overflow-y: hidden; }
.chart text { font-size: 11px; fill: rgba(255, 255, 255, .65); }
.grid { stroke: rgba(255, 255, 255, .09); }
.off line { stroke: #f2f2f2; stroke-width: 1.5; }
.edge line { stroke: #1e1e1e; stroke-width: 4; }
.eaten { fill: #fff; stroke: #1e1e1e; stroke-width: 2; paint-order: stroke; }
.legend { display: flex; flex-wrap: wrap; gap: 2px 14px; margin-bottom: 4px; }
i { display: inline-block; width: 10px; height: 10px; border-radius: 2px; margin-right: 6px; }
i.round { border-radius: 50%; background: #fff; }
.numbers { max-width: 460px; min-height: 196px; }
.head { min-height: 44px; }
.row { display: grid; grid-template-columns: 1.3fr 1fr 1fr 1fr; padding: 3px 0; }
.row > :not(:first-child) { text-align: right; }
.scroll { overflow-x: auto; }
table { border-collapse: collapse; width: 100%; max-width: 640px; }
th, td { padding: 6px 4px; text-align: right; font-weight: 400; white-space: nowrap; border-bottom: 1px solid rgba(255, 255, 255, .07); }
th:first-child { text-align: left; }
thead th { color: rgba(255, 255, 255, .65); }
</style>
