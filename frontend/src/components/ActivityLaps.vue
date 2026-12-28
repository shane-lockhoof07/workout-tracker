<script setup>
import { computed, ref, watch } from 'vue'
import { api, errorText } from '../lib/api'
import { distance, duration } from '../lib/format'

// An activity's laps, and how they compare with the sets that were planned.
// The server matches and judges them (api-go/internal/laps.go).
const props = defineProps({ activity: { type: Object, required: true } })

const data = ref(null)
const loading = ref(false)
const error = ref('')

// The power is watched too: another trainer level changes every lap.
watch(() => [props.activity.id, props.activity.power?.level], async ([id]) => {
  data.value = null
  error.value = ''
  if (props.activity.sport === 'strength' || !props.activity.garmin_activity_id) return
  loading.value = true
  try {
    const got = await api.activityLaps(props.activity.user_id, id)
    if (props.activity.id === id) data.value = got
  } catch (e) {
    if (props.activity.id === id) error.value = errorText(e)
  } finally {
    if (props.activity.id === id) loading.value = false
  }
}, { immediate: true })

// One lap is the whole activity over again.
const laps = computed(() => data.value?.laps.length > 1 ? data.value.laps : [])
const COLORS = { 'on target': 'text-success', faster: 'text-info', above: 'text-info', slower: 'text-warning', below: 'text-warning' }
const effort = (l) => l.pace || (l.avg_power ? `${l.estimated ? '≈ ' : ''}${l.avg_power} W` : '')
</script>

<template>
  <div v-if="loading || error || laps.length || data?.sets" class="laps">
    <div v-if="loading" class="text-caption text-medium-emphasis">Reading the laps from Garmin…</div>
    <div v-else-if="error" class="text-caption text-medium-emphasis">Laps: {{ error }}</div>
    <template v-else>
      <template v-if="data.sets">
        <div class="text-caption text-medium-emphasis">Planned: {{ data.sets.planned }}</div>
        <div class="text-body-2">{{ data.sets.summary }}</div>
        <table v-if="data.sets.repeats" class="text-caption mt-1">
          <thead>
            <tr class="text-medium-emphasis">
              <th></th><th>Time</th><th>Distance</th><th>{{ data.sets.repeats.some(r => r.pace) ? 'Pace' : 'Power' }}</th><th>HR</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in data.sets.repeats" :key="r.rep">
              <td>
                <span class="font-weight-medium">{{ data.sets.repeats.length > 1 || r.rep > 1 ? `Rep ${r.rep}` : 'Main set' }}</span>
                <div class="text-medium-emphasis">{{ r.laps ? `${r.laps.includes('–') ? 'laps' : 'lap'} ${r.laps}` : `from ${duration(Math.round(r.start_s || 0))}` }}</div>
              </td>
              <td class="mono">{{ duration(Math.round(r.duration_s)) }}</td>
              <td class="mono">{{ distance(r.distance_m, activity.sport) }}</td>
              <td class="mono">{{ effort(r) }}<div v-if="r.verdict" :class="COLORS[r.verdict]">{{ r.verdict }}</div></td>
              <td class="mono">{{ r.avg_hr || '' }}</td>
            </tr>
          </tbody>
        </table>
      </template>
      <details v-if="laps.length">
        <summary class="text-body-2">{{ laps.length }} laps</summary>
        <table class="text-caption">
          <thead>
            <tr class="text-medium-emphasis">
              <th>Lap</th><th>Time</th><th>Distance</th><th>{{ laps.some(l => l.pace) ? 'Pace' : 'Power' }}</th><th>HR</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(l, i) in laps" :key="i" :class="{ rep: l.rep }">
              <td>{{ i + 1 }}<div v-if="l.rep" class="font-weight-medium">{{ l.reps ? `Reps ${l.rep}–${l.rep + l.reps - 1}` : `Rep ${l.rep}` }}</div></td>
              <td class="mono">{{ duration(Math.round(l.duration_s)) }}</td>
              <td class="mono">{{ distance(l.distance_m, activity.sport) }}</td>
              <td class="mono">{{ effort(l) }}<div v-if="l.verdict" :class="COLORS[l.verdict]">{{ l.verdict }}</div></td>
              <td class="mono">{{ l.avg_hr || '' }}</td>
            </tr>
          </tbody>
        </table>
      </details>
    </template>
  </div>
</template>

<style scoped>
summary { min-height: 44px; display: flex; align-items: center; cursor: pointer; }
summary::before { content: '▸'; margin-right: 6px; }
details[open] summary::before { content: '▾'; }
table { width: 100%; border-collapse: collapse; }
th { text-align: left; font-weight: 400; }
th, td { padding: 3px 6px 3px 0; vertical-align: top; white-space: nowrap; }
.rep { background: rgba(255, 255, 255, 0.05); }
</style>
