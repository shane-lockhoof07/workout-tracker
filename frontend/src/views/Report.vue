<script setup>
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api, currentUser, errorText, me, users } from '../lib/api'
import { sport, mins, duration, dateLabel, toPounds } from '../lib/format'
import { canNotify, subscription, turnOff, turnOn } from '../lib/push'

const report = ref(null)
const error = ref('')
const load = () => api.report().then(r => { report.value = r }).catch(e => { error.value = errorText(e) })
// A notification is about whoever is signed in, not whoever was viewed last.
if ('mine' in useRoute().query) currentUser.value = me.value.id
watch(currentUser, load, { immediate: true })

const metric = computed(() => users.value.find(u => u.id === currentUser.value)?.units === 'metric')
const HEALTH = {
  hrv_ms: ['HRV', v => `${Math.round(v)} ms`],
  resting_hr: ['Resting heart rate', v => `${Math.round(v)} bpm`],
  sleep_h: ['Sleep', v => `${v.toFixed(1)} h`],
  stress_avg: ['Stress', v => Math.round(v)],
  weight_kg: ['Weight', v => metric.value ? `${v.toFixed(1)} kg` : `${toPounds(v).toFixed(1)} lb`],
}
const GOING = { ahead: 'ahead of target', on_track: 'on track', behind: 'behind target', at_risk: 'target at risk' }
function progress({ insufficient_data: unknown, overall: o }) {
  if (unknown) return 'Too little recent training to say how ready you are.'
  const going = GOING[o.trajectory]
  return `${o.readiness}% ready` + (going
    ? `, ${going}: predicted ${duration(o.predicted_time_s)}, target ${duration(o.target_time_s)}.` : '.')
}

const push = ref(null)
const on = ref(false)
const busy = ref(false)
async function loadPush() {
  push.value = await api.pushStatus().catch(() => null) // the card stays hidden
  // Someone else may have turned them on in this browser: those are not yours.
  on.value = !!push.value?.endpoints?.includes((await subscription())?.endpoint)
}
loadPush()
async function toggle() {
  busy.value = true
  error.value = ''
  try { await (on.value ? turnOff() : turnOn(push.value.public_key)) } catch (e) { error.value = errorText(e) }
  await loadPush()
  busy.value = false
}
</script>

<template>
  <v-container class="py-4" style="max-width: 760px">
    <h1 class="text-h6">Weekly report</h1>
    <template v-if="report">
      <div class="text-body-2 text-medium-emphasis">{{ dateLabel(report.week_start) }} – {{ dateLabel(report.week_end) }}</div>
      <p class="text-body-1 my-4">{{ report.summary }}</p>

      <v-card v-if="report.minutes || report.usual_minutes || report.plan" class="mb-4 pa-4" color="surface" border flat>
        <h2 class="text-subtitle-1">Training</h2>
        <div v-for="(minutes, s) in report.minutes_by_sport" :key="s" class="d-flex ga-3 py-1 text-body-2">
          <v-icon :icon="sport(s).icon" :color="sport(s).color" size="20" />
          <span class="flex-grow-1">{{ sport(s).label }}</span>
          <span class="mono">{{ mins(minutes) }}</span>
        </div>
        <div class="text-body-2 text-medium-emphasis mt-2">
          {{ report.usual_minutes ? `The four weeks before averaged ${mins(report.usual_minutes)}.` : '' }}
          {{ report.plan?.note }}
        </div>
        <div v-if="report.unrecorded" class="text-body-2 text-medium-emphasis mt-2">
          {{ report.unrecorded === 1 ? '1 planned session has' : `${report.unrecorded} planned sessions have` }}
          no workout recorded yet.
        </div>
      </v-card>

      <v-card v-if="report.health.length" class="mb-4 pa-4" color="surface" border flat>
        <h2 class="text-subtitle-1">Health</h2>
        <div v-for="h in report.health" :key="h.key" class="d-flex align-baseline ga-3 py-1 text-body-2">
          <span class="flex-grow-1">{{ HEALTH[h.key][0] }}</span>
          <span v-if="h.usual" class="text-caption text-medium-emphasis mono">usually {{ HEALTH[h.key][1](h.usual) }}</span>
          <span class="mono">{{ HEALTH[h.key][1](h.avg) }}</span>
        </div>
      </v-card>

      <v-card v-if="report.events.length" class="mb-4 pa-4" color="surface" border flat>
        <h2 class="text-subtitle-1">Your events</h2>
        <div v-for="e in report.events" :key="e.event.id" class="py-2">
          <div class="text-body-1">{{ e.event.name }}</div>
          <div class="text-caption text-medium-emphasis">{{ dateLabel(e.event.date) }} · priority {{ e.event.priority }}</div>
          <div class="text-body-2">{{ progress(e) }}</div>
        </div>
      </v-card>
    </template>

    <v-card v-if="push?.available && currentUser === me?.id" class="pa-4" color="surface" border flat>
      <h2 class="text-subtitle-1">Notification</h2>
      <p class="text-body-2 text-medium-emphasis mb-3">
        {{ canNotify ? 'Tells you on this device when your report is ready, on Sundays at 9 AM.'
          : 'This browser cannot show notifications. On an iPhone, add the app to your Home Screen and open it there.' }}
      </p>
      <v-btn v-if="canNotify" color="primary" :variant="on ? 'tonal' : 'flat'" min-height="44" :loading="busy" @click="toggle">
        {{ on ? 'Turn off' : 'Turn on' }}
      </v-btn>
    </v-card>
    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mt-3">{{ error }}</v-alert>
  </v-container>
</template>
