<script setup>
import { computed } from 'vue'
import { mins, dateLabel } from '../lib/format'

// Hours trained each week in front of the hours planned. A week with no plan
// has no outline.
const props = defineProps({ weeks: { type: Array, default: () => [] } })
const most = computed(() => Math.max(60, ...props.weeks.flatMap(w => [w.planned_min, w.done_min])))
const pct = (m) => `${(m / most.value) * 100}%`
const hours = (m) => (m / 60).toFixed(1).replace(/\.0$/, '')
// "12/13": eight of anything longer don't fit across a phone.
const shortDate = (iso) => new Date(iso + 'T00:00:00').toLocaleDateString(undefined, { month: 'numeric', day: 'numeric' })
const label = (w) => `Week of ${dateLabel(w.week_start)}: ${mins(w.done_min) || '0m'} trained` +
  (w.planned_min ? ` of ${mins(w.planned_min)} planned` : ', no plan')
</script>

<template>
  <div>
    <div class="bars">
      <div v-for="w in weeks" :key="w.week_start" class="week" role="img" :aria-label="label(w)">
        <span class="text-caption mono num">{{ hours(w.done_min) }}</span>
        <div class="track">
          <div v-if="w.planned_min" class="planned" :style="{ height: pct(w.planned_min) }" />
          <div class="done" :class="{ current: w.current }" :style="{ height: pct(w.done_min) }" />
        </div>
        <span class="text-caption text-medium-emphasis date">{{ w.current ? 'Now' : shortDate(w.week_start) }}</span>
        <v-tooltip activator="parent" location="top" open-delay="80">{{ label(w) }}</v-tooltip>
      </div>
    </div>
    <div class="d-flex ga-4 text-caption text-medium-emphasis mt-2">
      <span><span class="key done" /> Hours trained</span>
      <span><span class="key planned" /> Hours planned</span>
    </div>
  </div>
</template>

<style scoped>
.bars { display: flex; gap: 6px; }
.week { flex: 1; min-width: 0; text-align: center; }
.num, .date { display: block; white-space: nowrap; overflow: hidden; font-size: 11px !important; }
.track { position: relative; height: 96px; margin: 2px 0; }
.track > div { position: absolute; bottom: 0; border-radius: 3px 3px 0 0; }
.planned { left: 0; right: 0; border: 1px dashed rgba(255, 255, 255, .45); border-bottom: none; }
.done { left: 15%; right: 15%; background: #4f9cf9; }
.done.current { opacity: .6; }
.key { display: inline-block; width: 12px; height: 10px; vertical-align: -1px; margin-right: 2px; }
.key.planned { border: 1px dashed rgba(255, 255, 255, .45); }
</style>
