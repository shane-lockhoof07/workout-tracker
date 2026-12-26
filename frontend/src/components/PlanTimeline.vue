<script setup>
import { computed } from 'vue'
import { mins, dateLabel } from '../lib/format'

// The whole plan on one line: a bar for each week's hours, coloured by phase,
// with the events it builds to and where this week is.
const props = defineProps({ plan: { type: Object, required: true } })

const PHASES = {
  base: { name: 'Base', color: '#4f9cf9' },
  build: { name: 'Build', color: '#f5a623' },
  peak: { name: 'Peak', color: '#ec4899' },
  taper: { name: 'Taper', color: '#a78bfa' },
  recovery: { name: 'Recovery', color: '#3ecf8e' },
}
const phase = (p) => PHASES[p] || { name: p || 'Before this plan', color: '#5b6475' }
const day = (iso) => new Date(iso + 'T00:00:00').toLocaleDateString(undefined, { month: 'short', day: 'numeric' })
const weeks = computed(() => props.plan.weeks)
const most = computed(() => Math.max(60, ...weeks.value.flatMap(w => [w.planned_min, w.done_min])))
const pct = (m) => `${(m / most.value) * 100}%`

const spans = computed(() => {
  const out = []
  for (const w of weeks.value) {
    const last = out.at(-1)
    if (last && last.phase === w.phase && last.toward === w.toward) last.weeks++
    else out.push({ phase: w.phase, toward: w.toward, weeks: 1, from: w.week_start })
  }
  return out
})

// Each event sits over its day. Names that would run into each other go on
// separate lines; one past the end of the plan is listed below instead.
const along = (iso) => {
  const days = (new Date(iso + 'T12:00:00') - new Date(weeks.value[0].week_start + 'T00:00:00')) / 86400000
  return (days / (weeks.value.length * 7)) * 100
}
const marks = computed(() => {
  const ends = []
  return props.plan.events.filter(e => along(e.date) <= 100).map(e => {
    const at = along(e.date)
    const width = (e.name.length + 8) * 0.72
    const left = at + width > 100 // the name goes before the flag near the end
    const from = left ? at - width : at
    let row = ends.findIndex(end => end <= from)
    if (row < 0) row = ends.length
    ends[row] = left ? at + 1 : at + width
    return { ...e, at, left, row }
  })
})
const rows = computed(() => Math.max(0, ...marks.value.map(m => m.row + 1)))
const later = computed(() => props.plan.events.filter(e => along(e.date) > 100))

const months = computed(() => weeks.value.map((w, i) => {
  const d = new Date(w.week_start + 'T00:00:00')
  const before = i ? new Date(weeks.value[i - 1].week_start + 'T00:00:00').getMonth() : -1
  return d.getMonth() !== before && !w.current && !weeks.value[i - 1]?.current && !weeks.value[i + 1]?.current
    ? d.toLocaleDateString(undefined, { month: 'short' }) : ''
}))
const tip = (w) => `${phase(w.phase).name}${w.recovery && w.phase !== 'recovery' ? ', lighter week' : ''}` +
  (w.focus ? `: ${w.focus}` : '')
</script>

<template>
  <div class="d-flex flex-wrap" style="gap: 16px">
  <div class="scroll">
    <div class="line">
      <div class="marks" :style="{ height: `${rows * 20 + 4}px` }">
        <div
          v-for="m in marks" :key="m.name + m.date" class="mark" :class="{ left: m.left, a: m.priority === 'A' }"
          :style="{ left: `${m.at}%`, top: `${m.row * 20}px` }"
        >
          <v-icon icon="mdi-flag-variant" size="13" />
          <span>{{ m.name }} <span class="text-medium-emphasis">{{ day(m.date) }}</span></span>
        </div>
      </div>
      <div class="bars">
        <div v-for="m in marks" :key="'s' + m.name + m.date" class="stem" :style="{ left: `${m.at}%` }" />
        <div
          v-for="w in weeks" :key="w.week_start" class="week" :class="{ now: w.current }"
          role="img" :aria-label="`Week of ${dateLabel(w.week_start)}: ${tip(w)}`"
        >
          <div class="track">
            <div v-if="w.planned_min" class="planned" :style="{ height: pct(w.planned_min), background: phase(w.phase).color }" />
            <div v-if="w.done_min" class="did" :style="{ height: pct(w.done_min), background: phase(w.phase).color }" />
          </div>
          <v-tooltip activator="parent" location="top" open-delay="60">
            <div class="text-caption">
              <div class="font-weight-medium">Week of {{ dateLabel(w.week_start) }}</div>
              <div>{{ tip(w) }}</div>
              <div v-if="w.planned_min">{{ mins(w.planned_min) }} planned</div>
              <div v-if="w.done_min">{{ mins(w.done_min) }} trained</div>
            </div>
          </v-tooltip>
        </div>
      </div>
      <div class="d-flex phases">
        <div
          v-for="(s, i) in spans" :key="i" class="phase" :style="{ flex: `${s.weeks} 1 0`, background: phase(s.phase).color }"
        >
          <span v-if="s.weeks > 1">{{ s.phase ? phase(s.phase).name : 'Before' }}</span>
          <v-tooltip activator="parent" location="bottom">
            {{ phase(s.phase).name }}, {{ s.weeks }} week{{ s.weeks > 1 ? 's' : '' }} from {{ day(s.from) }}<template v-if="s.toward">, toward {{ s.toward }}</template>
          </v-tooltip>
        </div>
      </div>
      <div class="d-flex months">
        <span v-for="(w, i) in weeks" :key="'m' + i" :class="{ here: w.current }">{{ w.current ? 'You are here' : months[i] }}</span>
      </div>
    </div>
  </div>
  <!-- Events past the last planned week have no place on the bars, but they
       are still where all this is going. -->
  <div v-if="later.length" class="later">
    <div class="text-caption text-medium-emphasis mb-1">After this plan ends</div>
    <div v-for="e in later" :key="e.name + e.date" class="flag" :class="{ a: e.priority === 'A' }">
      <v-icon icon="mdi-flag-variant" size="14" />
      <span class="name">{{ e.name }}</span>
      <span class="text-medium-emphasis">{{ day(e.date) }}</span>
    </div>
  </div>
  </div>
  <div class="d-flex flex-wrap text-caption text-medium-emphasis mt-1" style="column-gap: 16px">
    <span><span class="key" /> Hours trained</span>
    <span><span class="key faint" /> Hours planned</span>
    <span v-if="plan.events.length"><v-icon icon="mdi-flag-variant" size="13" color="#ffd54a" /> A-priority event</span>
  </div>
</template>

<style scoped>
.scroll { overflow-x: auto; flex: 1 1 560px; min-width: 0; }
.later { flex: 0 1 230px; min-width: 200px; padding-left: 14px; border-left: 1px dashed rgba(255, 255, 255, .25); }
.flag { display: flex; align-items: center; gap: 4px; padding: 2px 0; font-size: 12px; white-space: nowrap; }
.flag .name { flex: 1 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; }
.flag.a { font-weight: 500; }
.flag.a .v-icon, .mark.a .v-icon { color: #ffd54a; }
.line { min-width: 640px; }
.marks { position: relative; }
.mark {
  position: absolute; display: flex; align-items: center; gap: 2px; white-space: nowrap;
  font-size: 12px; margin-left: -3px; color: rgba(255, 255, 255, .75);
}
.mark.a { color: #fff; font-weight: 500; }
.mark.left { transform: translateX(-100%); flex-direction: row-reverse; margin-left: 9px; }
.bars { position: relative; display: flex; gap: 2px; height: 84px; }
.stem { position: absolute; top: 0; bottom: 0; z-index: 1; border-left: 2px dashed rgba(255, 255, 255, .6); }
.week { flex: 1 1 0; min-width: 0; border-radius: 3px; }
.week:hover { background: rgba(255, 255, 255, .06); }
.week.now { background: rgba(255, 255, 255, .13); outline: 1px solid rgba(255, 255, 255, .6); }
.track { position: relative; height: 100%; }
.track > div { position: absolute; left: 0; right: 0; bottom: 0; border-radius: 3px 3px 0 0; }
.planned { opacity: .32; }
.did { opacity: .95; left: 22% !important; right: 22% !important; }
.phases { gap: 2px; margin-top: 3px; }
.phase {
  min-width: 0; height: 18px; border-radius: 3px; overflow: hidden; text-align: center;
  font-size: 11px; font-weight: 600; line-height: 18px; color: #0d0f14; white-space: nowrap;
}
.months { gap: 2px; height: 18px; font-size: 11px; color: rgba(255, 255, 255, .55); }
.months span { flex: 1 1 0; min-width: 0; white-space: nowrap; overflow: visible; }
.months .here { display: flex; justify-content: center; color: #fff; font-weight: 600; }
.key { display: inline-block; width: 10px; height: 10px; border-radius: 2px; background: #4f9cf9; vertical-align: -1px; }
.key.faint { opacity: .32; }
</style>
