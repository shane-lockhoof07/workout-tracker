<script setup>
import { ref, computed, watch } from 'vue'
import { api, currentUser, errorText } from '../lib/api'
import { sport, elevation, mins, dateLabel, toMiles, toYards, toPounds } from '../lib/format'

// A year of training on a page. The API works out every number, walks apart
// from workouts; this only converts units and says which way a change went.
const data = ref(null)
const year = ref(null) // null lets the API pick the year to open on
const loading = ref(false)
const error = ref('')

async function load() {
  const user = currentUser.value
  const asked = year.value
  loading.value = true
  error.value = ''
  try {
    const d = await api.wrapped(asked || undefined)
    // A slower answer for another year or person must not replace this one's.
    if (user === currentUser.value && asked === year.value) data.value = d
  } catch (e) {
    if (user === currentUser.value && asked === year.value) {
      data.value = null
      error.value = errorText(e, 'Could not load your year')
    }
  } finally { loading.value = false }
}
watch(currentUser, () => { year.value = null; data.value = null; load() }, { immediate: true })
function pickYear(y) { year.value = y; load() }

const totals = computed(() => data.value.totals)
const empty = computed(() => !totals.value.workouts && !totals.value.walks)

const num = (n) => n.toLocaleString(undefined, { maximumFractionDigits: 1 })
// A year's distance runs to thousands, which format.js's distance() writes
// without separators.
const far = (m, s) => (s === 'swim' ? `${num(Math.round(toYards(m)))} yd` : `${num(toMiles(m))} mi`)
const count = (n, one) => `${num(n)} ${one}${n === 1 ? '' : 's'}`
const signed = (n) => (n > 0 ? `+${num(n)}` : n < 0 ? `−${num(-n)}` : 'no change')

const heroes = computed(() => {
  const t = totals.value
  const p = data.value.previous
  const when = p && (data.value.in_progress ? `this time in ${p.year}` : p.year)
  const versus = (diff) => (diff ? `${signed(diff)} on ${when}` : `Same as ${when}`)
  return [
    { value: t.workouts, label: t.workouts === 1 ? 'workout' : 'workouts', walks: count(t.walks, 'walk'), versus: p && versus(p.workouts_diff) },
    { value: t.hours, label: `${t.hours === 1 ? 'hour' : 'hours'} working out`, walks: `${num(t.walk_hours)} walking`, versus: p && versus(p.hours_diff) },
  ]
})

const lifted = computed(() => {
  const lb = toPounds(data.value.lifting.volume_kg)
  return lb >= 1e6 ? `${(lb / 1e6).toFixed(2)}M lb` : `${Math.round(lb).toLocaleString()} lb`
})

const tiles = computed(() => {
  const d = data.value
  const t = totals.value
  return [
    { label: 'Days with a workout', value: num(t.active_days) },
    { label: 'Weeks in a row', value: num(d.week_streak), note: 'longest run with a workout' },
    t.distance_m && { label: 'Distance', value: far(t.distance_m), note: t.walk_distance_m ? `+ ${far(t.walk_distance_m)} walking` : '' },
    t.elevation_gain_m && { label: 'Climbed', value: elevation(t.elevation_gain_m) },
    d.lifting.volume_kg && { label: 'Weight lifted', value: lifted.value, note: `${count(d.lifting.sets, 'set')}, ${count(d.lifting.reps, 'rep')}` },
    d.best_week && { label: 'Biggest week', value: `${num(d.best_week.hours)} h`, note: `${count(d.best_week.workouts, 'workout')}, week of ${dateLabel(d.best_week.week_start)}` },
    d.longest && { label: 'Longest workout', value: mins(Math.round(d.longest.duration_s / 60)), note: `${d.longest.name || sport(d.longest.sport).label}, ${dateLabel(d.longest.date)}` },
  ].filter(Boolean)
})

const monthName = (m, style) => new Date(`${m}-01T00:00:00`).toLocaleDateString(undefined, { month: style })
const topMonth = computed(() => Math.max(...data.value.months.map(m => m.hours), 1))
const topSport = computed(() => Math.max(...data.value.sports.map(s => s.hours), 0.1))
const monthTip = (m) => `${count(m.workouts, 'workout')}, ${num(m.hours)} h` +
  (m.walks ? ` + ${count(m.walks, 'walk')}, ${num(m.walk_hours)} h` : '')

const HEALTH = {
  resting_hr: { label: 'Resting heart rate', unit: 'bpm', icon: 'mdi-heart-pulse' },
  hrv_ms: { label: 'HRV', unit: 'ms', icon: 'mdi-sine-wave' },
  sleep_h: { label: 'Sleep', unit: 'h', icon: 'mdi-sleep' },
  sleep_score: { label: 'Sleep score', unit: '', icon: 'mdi-star-outline' },
  stress_avg: { label: 'Stress', unit: '', icon: 'mdi-head-flash-outline' },
  body_battery_high: { label: 'Body Battery high', unit: '', icon: 'mdi-battery-heart-variant' },
  weight_kg: { label: 'Weight', unit: 'lb', icon: 'mdi-scale-bathroom', convert: toPounds },
  body_fat_pct: { label: 'Body fat', unit: '%', icon: 'mdi-percent-outline' },
}
const VERDICT = { better: 'success', worse: 'warning' }
const health = computed(() => data.value.health.map(h => {
  const m = HEALTH[h.key]
  const show = m.convert || (v => v)
  return {
    ...m, key: h.key, color: VERDICT[h.verdict] || 'secondary', verdict: h.verdict,
    from: num(show(h.from)), to: num(show(h.to)),
    change: signed(Math.round(show(h.change) * 10) / 10),
  }
}))
</script>

<template>
  <div class="pa-4 page">
    <div class="d-flex align-center ga-3 mb-4">
      <div class="flex-grow-1">
        <div class="text-h6">{{ data ? `Your ${data.year}, wrapped` : 'Your year, wrapped' }}</div>
        <div v-if="data?.in_progress" class="text-caption text-medium-emphasis">
          So far, through {{ dateLabel(data.through) }}
        </div>
      </div>
      <v-select
        v-if="data?.years.length" :model-value="data.year" :items="data.years" label="Year"
        variant="outlined" hide-details class="flex-grow-0 year" @update:model-value="pickYear"
      />
    </div>

    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3">{{ error }}</v-alert>
    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-3" />

    <template v-if="data">
      <v-alert v-if="empty" type="info" variant="tonal" density="compact" class="mb-3">
        No workouts recorded in {{ data.year }}.
      </v-alert>

      <template v-else>
        <v-row dense>
          <v-col v-for="h in heroes" :key="h.label" cols="12" sm="6">
            <v-card flat color="surface" border class="pa-4 h-100">
              <div class="hero">{{ num(h.value) }}</div>
              <div class="text-body-1">{{ h.label }} <span class="text-medium-emphasis">+ {{ h.walks }}</span></div>
              <div v-if="h.versus" class="text-caption text-medium-emphasis mt-1">{{ h.versus }}</div>
            </v-card>
          </v-col>
          <v-col v-for="t in tiles" :key="t.label" cols="6" sm="4" md="3">
            <v-card flat color="surface" border class="pa-3 h-100">
              <div class="text-caption text-medium-emphasis">{{ t.label }}</div>
              <div class="text-h6">{{ t.value }}</div>
              <div v-if="t.note" class="text-caption text-medium-emphasis">{{ t.note }}</div>
            </v-card>
          </v-col>
        </v-row>

        <v-row dense>
          <v-col cols="12" md="6">
            <v-card flat color="surface" border class="pa-4 h-100">
              <div class="text-body-2 font-weight-medium mb-3">Hours by month, without walks</div>
              <div class="months" role="list">
                <div
                  v-for="m in data.months" :key="m.month" class="month" role="listitem" tabindex="0"
                  :aria-label="`${monthName(m.month, 'long')}: ${monthTip(m)}`"
                >
                  <div class="plot">
                    <span v-if="m.hours" class="value">{{ Math.round(m.hours) || '<1' }}</span>
                    <div v-if="m.hours" class="bar" :style="{ height: `${(m.hours / topMonth) * 100}%` }" />
                  </div>
                  <span class="text-caption text-medium-emphasis">{{ monthName(m.month, 'narrow') }}</span>
                  <v-tooltip activator="parent" location="top">
                    {{ monthName(m.month, 'long') }}: {{ monthTip(m) }}
                  </v-tooltip>
                </div>
              </div>
            </v-card>
          </v-col>

          <v-col v-if="data.sports.length" cols="12" md="6">
            <v-card flat color="surface" border class="pa-4 h-100">
              <div class="text-body-2 font-weight-medium mb-3">What you did</div>
              <div v-for="s in data.sports" :key="s.sport" class="mb-3">
                <div class="d-flex align-center ga-2 text-body-2">
                  <v-icon :icon="sport(s.sport).icon" :color="sport(s.sport).color" size="16" />
                  <span>{{ sport(s.sport).label }}</span>
                  <v-spacer />
                  <span class="mono text-right">
                    {{ num(s.hours) }} h
                    <span class="text-medium-emphasis">
                      · {{ num(s.workouts) }}×<template v-if="s.distance_m"> · {{ far(s.distance_m, s.sport) }}</template>
                    </span>
                  </span>
                </div>
                <div
                  class="sport-bar mt-1"
                  :style="{ width: `${(s.hours / topSport) * 100}%`, background: sport(s.sport).color }"
                />
              </div>
            </v-card>
          </v-col>
        </v-row>

      </template>

      <v-card v-if="health.length" flat color="surface" border class="pa-4 mt-2">
        <div class="text-body-2 font-weight-medium">How your health changed</div>
        <div class="text-caption text-medium-emphasis mb-2">Average of the first 30 days of readings → the last 30</div>
        <div v-for="h in health" :key="h.key" class="d-flex align-center ga-3 py-1">
          <v-icon :icon="h.icon" size="18" color="secondary" />
          <div class="flex-grow-1 text-body-2">{{ h.label }}</div>
          <div class="text-right">
            <div class="text-body-2 mono">{{ h.from }} → {{ h.to }} {{ h.unit }}</div>
            <v-chip size="x-small" variant="tonal" :color="h.color">
              {{ h.change }}<template v-if="h.verdict">, {{ h.verdict }}</template>
            </v-chip>
          </div>
        </div>
      </v-card>
    </template>
  </div>
</template>

<style scoped>
.page { max-width: 1100px; }
.year { width: 120px; }
.hero { font-size: 3.25rem; line-height: 1.1; font-weight: 600; }
.months { display: flex; gap: 2px; }
.month { flex: 1; min-width: 0; text-align: center; }
/* The value sits above its bar, so the tallest needs room left for it. */
.plot {
  height: 150px; padding-top: 18px; display: flex; flex-direction: column; justify-content: flex-end;
  border-bottom: 1px solid #2a3140;
}
.value { font-size: 11px; color: rgba(255, 255, 255, .7); }
.bar {
  flex-shrink: 0; width: 70%; max-width: 24px; min-height: 2px; margin: 0 auto;
  border-radius: 4px 4px 0 0; background: rgb(var(--v-theme-primary));
}
.sport-bar { height: 6px; min-width: 2px; border-radius: 0 4px 4px 0; }
</style>
