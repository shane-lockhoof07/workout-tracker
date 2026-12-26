<script setup>
import { ref, watch, computed } from 'vue'
import { useDisplay } from 'vuetify'
import { api, currentUser, users } from '../lib/api'
import { sport, mins, relativeDay, isoDate, duration, dateLabel, GOAL_KINDS } from '../lib/format'
import LoadChart from '../components/LoadChart.vue'
import SessionCard from '../components/SessionCard.vue'
import MissedCheck from '../components/MissedCheck.vue'
import EventCheck from '../components/EventCheck.vue'
import TestTrendChart from '../components/TestTrendChart.vue'
import InfoTip from '../components/InfoTip.vue'

const { mobile } = useDisplay()
const d = ref(null)
const loadSeries = ref([])
const fitSeries = ref([])
const fitProfile = ref(null)
const today = isoDate(new Date())

async function load() {
  const [dash, ld, fit, prof] = await Promise.all([
    api.dashboard(), api.load(120), api.fitness(120), api.fitnessProfile(),
  ])
  d.value = dash
  loadSeries.value = ld
  fitSeries.value = fit
  fitProfile.value = prof
  try { setupState.value = await api.onboardingState() } catch { /* optional */ }
}
watch(currentUser, load, { immediate: true })

const userName = computed(() =>
  users.value.find(u => u.id === currentUser.value)?.name || `User ${currentUser.value}`)
const userInitial = computed(() => (userName.value[0] || '?').toUpperCase())
// A stable colour per user, so the two dashboards are distinguishable at a
// glance rather than only by reading the name.
const userColor = computed(() => (currentUser.value === 1 ? 'primary' : 'purple'))

const VECTORS = [
  { key: 'aerobic_load', label: 'Aerobic', color: '#4f9cf9' },
  { key: 'structural_lower', label: 'Structural (lower)', color: '#f5a623' },
  { key: 'neuromuscular', label: 'Neuromuscular', color: '#a78bfa' },
  { key: 'metabolic_strain', label: 'Metabolic', color: '#f5595b' },
]

// ACWR above ~1.3 is the injury-risk threshold the envelope enforces.
function acwrColor(v) {
  if (v >= 1.3) return 'error'
  if (v >= 1.15) return 'warning'
  if (v < 0.8) return 'info'
  return 'success'
}

// How fast each discipline fades without stimulus, and what builds it — both
// worth surfacing, since a falling bar during hard training is detraining
// rather than an error.
const DECAY = {
  swim: '2 weeks', run: '6 weeks', bike: '6 weeks',
  ruck: '5 weeks', strength: '8 weeks',
}
const BUILT_BY = {
  swim: 'swimming almost exclusively — it transfers least',
  run: 'running, then rucking and cycling',
  bike: 'cycling, then running',
  ruck: 'rucking and hiking, then running',
  strength: 'lifting, with some carry-over from rucking',
}

const fitnessBars = computed(() => {
  const f = d.value?.latest_fitness || {}
  const max = Math.max(...Object.values(f), 1)
  return Object.entries(f)
    .sort((a, b) => b[1] - a[1])
    .map(([k, v]) => ({
      discipline: k, value: v, pct: (v / max) * 100,
      share: Math.round((v / max) * 100),
      decayDays: DECAY[k], builtBy: BUILT_BY[k],
    }))
})

// Every upcoming event, not only the nearest: a later A-race slipping behind
// matters more than a nearby C-race on track, and the nearest alone hid it.
const events = computed(() => d.value?.readiness || [])
// A goal tied to an event is listed under it, beside the event's readiness;
// the rest (or any whose event has no readiness entry) stand on their own.
const eventIds = computed(() => new Set(events.value.map(e => e.event.id)))
const goalsFor = (eventId) => (d.value?.goals || []).filter(g => g.event_id === eventId)
const looseGoals = computed(() =>
  (d.value?.goals || []).filter(g => !g.event_id || !eventIds.value.has(g.event_id)))

const TRAJECTORY = {
  ahead: { text: 'Ahead', color: 'success', icon: 'mdi-trending-up' },
  on_track: { text: 'On track', color: 'success', icon: 'mdi-check-circle-outline' },
  behind: { text: 'Behind', color: 'warning', icon: 'mdi-trending-down' },
  at_risk: { text: 'At risk', color: 'error', icon: 'mdi-alert-outline' },
}
const readinessColor = (e) => e.insufficient_data ? 'secondary'
  : e.overall.readiness >= 75 ? 'success'
  : e.overall.readiness >= 55 ? 'warning' : 'error'

const setupState = ref(null)
const setupIncomplete = computed(() => setupState.value && !setupState.value.complete)
const setupNext = computed(() => {
  const step = (setupState.value?.steps || []).find(s => !s.done)
  return step ? step.title.toLowerCase() : ''
})

// Averages skip missing days rather than counting them as zero — the previous
// version showed the most recent day, which is often a partial one and read as
// "0 ms" whenever the watch had not synced.
function summarise(rows, key, round = 0) {
  const vals = rows.map(r => r[key]).filter(v => v)
  if (!vals.length) {
    return { avg: null, min: null, max: null, missing: rows.length, short: 0 }
  }
  const mean = vals.reduce((a, b) => a + b, 0) / vals.length
  const f = (n) => round ? Number(n.toFixed(round)) : Math.round(n)
  return {
    avg: f(mean),
    min: f(Math.min(...vals)),
    max: f(Math.max(...vals)),
    missing: rows.length - vals.length,
    short: key === 'sleep_h' ? vals.filter(v => v < 6).length : 0,
  }
}

const recovery = computed(() => {
  const rows = d.value?.recent_metrics || []
  const hrv = summarise(rows, 'hrv_ms')
  // The last few days against the fuller window is the signal worth showing.
  const recent = rows.slice(-3).map(r => r.hrv_ms).filter(v => v)
  hrv.delta = (recent.length && hrv.avg)
    ? Math.round(recent.reduce((a, b) => a + b, 0) / recent.length) - hrv.avg
    : null
  return { hrv, sleep: summarise(rows, 'sleep_h', 1) }
})

// Bars are scaled to the observed range rather than an arbitrary ceiling, so
// small real variation stays visible.
const barPct = (v, max) => Math.max(8, (v / (max || 1)) * 100)

const dayLabel = (iso) =>
  new Date(iso + 'T00:00:00').toLocaleDateString(undefined,
    { weekday: 'short', month: 'short', day: 'numeric' })

// Only tests the user starred on the Testing page. Showing everything turns
// the dashboard into a second testing page, which is not what it is for.
const pinnedTrends = computed(() => {
  const pinned = new Set(fitProfile.value?.pinned || [])
  return (fitProfile.value?.trends || []).filter(t => pinned.has(t.kind))
})
</script>

<template>
  <div class="pa-4" v-if="d">
    <!-- Whose dashboard this is.
         The data was always scoped correctly, but nothing on the page said
         who it belonged to — the only clue was a toggle in the top bar. Two
         people sharing an app need the numbers to name their owner. -->
    <div class="d-flex align-center ga-2 mb-3">
      <v-avatar size="26" :color="userColor">
        <span class="text-caption font-weight-medium">{{ userInitial }}</span>
      </v-avatar>
      <span class="text-body-2 font-weight-medium">{{ userName }}</span>
      <span class="text-caption text-disabled">· training overview</span>
    </div>
    <!-- Setup is not in the sidebar once complete, so this is how someone
         finds their way back to an unfinished step. -->
    <v-alert
      v-if="setupIncomplete" type="info" variant="tonal"
      density="compact" class="mb-3"
    >
      <div class="d-flex align-center ga-2 flex-wrap">
        <span class="text-caption">Setup isn't finished — {{ setupNext }}</span>
        <v-spacer />
        <v-btn to="/setup" size="x-small" variant="flat" color="primary">
          Finish setup
        </v-btn>
      </div>
    </v-alert>
    <!-- Today first: what to do now is the question most visits ask, and
         without it the schedule was the only page worth opening. Finished
         sessions stay, so a done day reads as done rather than empty. -->
    <v-card flat color="surface" border class="mb-3">
      <v-card-title class="text-body-2 py-3 d-flex align-center">
        Today
        <span class="text-caption text-medium-emphasis ml-2">{{ dateLabel(today) }}</span>
        <v-spacer />
        <v-btn to="/schedule" variant="text" size="small" color="primary">Schedule →</v-btn>
      </v-card-title>
      <v-card-text class="pt-0">
        <div v-if="!d.today?.length" class="text-caption text-medium-emphasis py-1">
          Nothing scheduled today — a rest day.
        </div>
        <v-row v-else dense>
          <!-- As many columns as there are sessions, up to three, so one or
               two do not leave the rest of the card empty. -->
          <v-col
            v-for="s in d.today" :key="s.id" cols="12"
            :md="d.today.length > 1 ? 6 : 12" :lg="Math.max(4, 12 / d.today.length)"
          >
            <SessionCard :session="s" expanded />
          </v-col>
        </v-row>
      </v-card-text>
    </v-card>

    <EventCheck />
    <MissedCheck />

    <!-- Top strip: this week at a glance -->
    <v-row dense class="mb-2">
      <v-col cols="6" md="3">
        <v-card flat color="surface" border>
          <v-card-text class="py-3">
            <div class="text-caption text-medium-emphasis">This week</div>
            <div class="text-h5 mono">{{ d.week_hours }}h</div>
            <div class="text-caption text-medium-emphasis">
              {{ d.week_activities }} sessions
            </div>
          </v-card-text>
        </v-card>
      </v-col>

      <v-col v-for="v in VECTORS.slice(0, 3)" :key="v.key" cols="6" md="3">
        <v-card flat color="surface" border>
          <v-card-text class="py-3">
            <div class="text-caption text-medium-emphasis">{{ v.label }}</div>
            <div class="d-flex align-baseline ga-2">
              <span class="text-h5 mono">{{ d.latest_load[v.key]?.ctl?.toFixed(0) }}</span>
              <v-chip
                size="x-small" variant="tonal"
                :color="acwrColor(d.latest_load[v.key]?.acwr)"
              >
                ACWR {{ d.latest_load[v.key]?.acwr?.toFixed(2) }}
              </v-chip>
            </div>
            <div class="text-caption text-medium-emphasis">
              TSB {{ d.latest_load[v.key]?.tsb > 0 ? '+' : ''
              }}{{ d.latest_load[v.key]?.tsb?.toFixed(1) }}
            </div>
          </v-card-text>
        </v-card>
      </v-col>
    </v-row>

    <v-row dense>
      <!-- Training load -->
      <v-col cols="12" lg="8">
        <v-card flat color="surface" border class="mb-3">
          <v-card-title class="text-body-2 py-3 d-flex align-center">
            Training load — 120 days
            <v-spacer />
            <InfoTip title="Reading this chart" :width="420">
              <p>
                Each colour is one <strong>fatigue vector</strong> — a different
                kind of cost a session imposes. A heavy squat day and a long ruck
                both tire you, but not in the same way, so they are tracked
                separately.
              </p>
              <p>
                <strong>Solid line = chronic load (CTL)</strong>, a 42-day
                average. This is roughly "fitness" — what you have built up and
                can sustain. It moves slowly.
              </p>
              <p>
                <strong>Dashed line = acute load (ATL)</strong>, a 7-day average.
                This is "fatigue" — what you have done recently. It moves fast.
              </p>
              <p>
                <strong>The gap between them is what matters.</strong> Dashed
                above solid means you are training harder than you have adapted
                to: productive for a few weeks, risky beyond that. Dashed below
                solid means you are fresher than your fitness — where you want to
                be on race day.
              </p>
              <p>
                The <strong>ACWR</strong> chips above are the same idea as a
                ratio. Around 0.8–1.3 is the productive band; above 1.3 is where
                injury risk climbs, and the planner treats that as a ceiling.
              </p>
              <p class="text-disabled">
                Click a legend entry to hide a vector. Rising CTL with a stable
                ratio is the shape you are aiming for.
              </p>
            </InfoTip>
          </v-card-title>
          <v-card-text>
            <LoadChart :points="loadSeries" :vectors="VECTORS" />
          </v-card-text>
        </v-card>

        <v-card flat color="surface" border class="mb-3">
          <!-- The qualifier is explanatory, and on a phone it pushed the
               info button clean off the card. It drops out there; the same
               explanation is inside the tip, which does not. -->
          <v-card-title class="text-body-2 py-3 d-flex align-center">
            Fitness by discipline
            <span v-if="!mobile" class="text-caption text-medium-emphasis ml-2">
              transfer-weighted, decayed per discipline
            </span>
            <v-spacer />
            <InfoTip title="Reading these bars" :width="430">
              <p>
                This is what your training has <strong>built</strong>, split by
                discipline — as opposed to the chart above, which is what it
                <strong>cost</strong> you.
              </p>
              <p>
                <strong>Every session feeds every discipline</strong>, in
                proportion to how well it transfers. A Zone 2 run builds running
                fully, cycling about half as much, and swimming barely at all.
                The reasoning is that central adaptations — cardiac output,
                plasma volume, mitochondrial density — carry across modalities,
                while peripheral ones like gait economy and stroke technique do
                not.
              </p>
              <p>
                That is why a week of rucking still moves your run number, and
                why a six-day hunt is not a hole in your triathlon training.
              </p>
              <p>
                <strong>Each discipline fades at its own rate.</strong> Swim
                technique goes first (~2 weeks), aerobic base is slower
                (~6 weeks), maximal strength slowest (~8+ weeks). A bar falling
                while you train hard elsewhere is detraining, not an error.
              </p>
              <p>
                <strong>The numbers are relative, not absolute.</strong> They
                have no units and are only meaningful against your own history
                and against each other — the shape of the bars is the signal,
                not any single value. For a number tied to a real target, see
                <router-link to="/readiness" class="text-primary">Readiness</router-link>.
              </p>
              <p class="text-disabled">
                The transfer coefficients are opinions drawn from endurance
                literature, not measurements. They live in config and are worth
                revisiting once you have a season of your own data.
              </p>
            </InfoTip>
          </v-card-title>
          <v-card-text>
            <div
              v-for="b in fitnessBars" :key="b.discipline"
              class="d-flex align-center ga-3 mb-2 bar-row"
            >
              <v-icon :icon="sport(b.discipline).icon" :color="sport(b.discipline).color" size="16" />
              <span class="text-caption" style="width: 68px">{{ sport(b.discipline).label }}</span>
              <v-progress-linear
                :model-value="b.pct" :color="sport(b.discipline).color"
                height="8" rounded
              />
              <span class="text-caption mono text-medium-emphasis" style="width: 42px; text-align: right">
                {{ b.value.toFixed(1) }}
              </span>
              <v-tooltip activator="parent" location="top" open-delay="80" max-width="320">
                <div class="text-caption">
                  <div class="font-weight-medium mb-1">
                    {{ sport(b.discipline).label }} — {{ b.value.toFixed(1) }}
                  </div>
                  <div>{{ b.share }}% of your strongest discipline.</div>
                  <div v-if="b.decayDays" class="text-disabled mt-1">
                    Fades over ~{{ b.decayDays }} without stimulus.
                  </div>
                  <div v-if="b.builtBy" class="text-disabled mt-1">
                    Built most by: {{ b.builtBy }}
                  </div>
                </div>
              </v-tooltip>
            </div>
          </v-card-text>
        </v-card>
        <!-- Measured, as opposed to inferred from training history -->
        <v-card v-if="pinnedTrends.length" flat color="surface" border class="mb-3">
          <v-card-title class="text-body-2 py-3 d-flex align-center">
            Measured fitness
            <v-spacer />
            <v-btn to="/testing" variant="text" size="x-small" color="primary">Testing →</v-btn>
          </v-card-title>
          <v-card-text class="pt-0">
            <v-row dense>
              <v-col v-for="t in pinnedTrends" :key="t.kind" cols="12" sm="6">
                <div class="pinned-test">
                  <div class="d-flex align-center ga-2 mb-1">
                    <span class="text-caption text-medium-emphasis flex-grow-1 truncate">
                      {{ t.label }}
                    </span>
                    <v-icon
                      v-if="t.stale" icon="mdi-clock-alert-outline" size="12" color="warning"
                    ><v-tooltip activator="parent" location="top">{{ t.stale_note }}</v-tooltip></v-icon>
                  </div>
                  <div class="d-flex align-baseline ga-2">
                    <span class="text-body-1 mono">{{ t.points.at(-1).display }}</span>
                    <v-chip
                      v-if="t.points.length > 1" size="x-small" variant="tonal" density="compact"
                      :color="t.direction === 'improving' ? 'success'
                        : t.direction === 'declining' ? 'error' : 'secondary'"
                      :prepend-icon="t.direction === 'improving' ? 'mdi-trending-up'
                        : t.direction === 'declining' ? 'mdi-trending-down' : 'mdi-trending-neutral'"
                    >{{ t.change_pct > 0 ? '+' : '' }}{{ t.change_pct }}%</v-chip>
                    <span class="text-caption text-disabled">
                      {{ t.points.length }} result{{ t.points.length === 1 ? '' : 's' }}
                    </span>
                  </div>
                  <TestTrendChart v-if="t.points.length > 1" :trend="t" :height="96" />
                </div>
              </v-col>
            </v-row>
            <div v-if="(fitProfile?.due || []).length" class="d-flex align-start ga-1 mt-2">
              <v-icon icon="mdi-clipboard-alert-outline" size="12" color="warning" class="mt-1" />
              <span class="text-caption text-medium-emphasis">
                {{ fitProfile.due.length }} test(s) due —
                <router-link to="/testing" class="text-primary">run one</router-link>
              </span>
            </div>
          </v-card-text>
        </v-card>

        <v-card
          v-if="!pinnedTrends.length && fitProfile?.trends?.length"
          flat color="surface" border class="mb-3"
        >
          <v-card-text class="py-3 text-caption text-medium-emphasis">
            <v-icon icon="mdi-star-outline" size="14" class="mr-1" />
            Star a test on the
            <router-link to="/testing" class="text-primary">Testing page</router-link>
            to track it here.
          </v-card-text>
        </v-card>
      </v-col>

      <!-- Right column -->
      <v-col cols="12" lg="4">
        <!-- How each goal is trending. Event scores and trajectories are the
             readiness model's, computed in Go; goals without an event have no
             trend to compute, so they show where the athlete said they stand. -->
        <v-card flat color="surface" border class="mb-3">
          <v-card-title class="text-body-2 py-3 d-flex align-center">
            Goals
            <v-spacer />
            <v-btn to="/readiness" variant="text" size="small" color="primary">Readiness →</v-btn>
          </v-card-title>
          <v-card-text class="pt-0">
            <div
              v-if="!events.length && !looseGoals.length"
              class="text-caption text-medium-emphasis py-1"
            >
              No events or goals yet —
              <router-link to="/goals" class="text-primary">add one</router-link>
              to see how you are tracking.
            </div>
            <div v-for="e in events" :key="'e' + e.event.id" class="d-flex align-center ga-3 mb-3">
              <v-progress-circular
                :model-value="e.insufficient_data ? 0 : e.overall.readiness"
                size="44" width="4" :color="readinessColor(e)" class="flex-shrink-0"
              >
                <v-icon v-if="e.insufficient_data" icon="mdi-help" size="14" color="secondary" />
                <span v-else class="text-caption mono">{{ e.overall.readiness }}</span>
              </v-progress-circular>
              <div class="flex-grow-1" style="min-width: 0">
                <div class="d-flex align-center ga-2">
                  <span class="text-body-2 font-weight-medium truncate">{{ e.event.name }}</span>
                  <v-spacer />
                  <v-chip
                    v-if="!e.insufficient_data && TRAJECTORY[e.overall.trajectory]"
                    size="x-small" variant="tonal" class="flex-shrink-0"
                    :color="TRAJECTORY[e.overall.trajectory].color"
                    :prepend-icon="TRAJECTORY[e.overall.trajectory].icon"
                  >{{ TRAJECTORY[e.overall.trajectory].text }}</v-chip>
                </div>
                <div class="text-caption text-medium-emphasis">
                  {{ e.days_out }} days out
                  <template v-if="e.insufficient_data"> · not enough history to score yet</template>
                </div>
                <div
                  v-if="e.biggest_lever && !e.insufficient_data"
                  class="text-caption text-disabled"
                >
                  Biggest lever: {{ e.biggest_lever }}
                </div>
                <div
                  v-for="g in goalsFor(e.event.id)" :key="'eg' + g.id"
                  class="d-flex align-center ga-2 text-caption"
                >
                  <v-icon icon="mdi-target" size="12" class="text-medium-emphasis" />
                  <span class="truncate">{{ g.name }}</span>
                  <v-spacer />
                  <span v-if="g.target_value" class="mono text-medium-emphasis flex-shrink-0">
                    {{ g.current_value || 0 }} → {{ g.target_value }}{{ g.unit }}
                  </span>
                </div>
              </div>
            </div>
            <div v-for="g in looseGoals" :key="'g' + g.id" class="d-flex align-center ga-3 mb-3">
              <div class="goal-icon flex-shrink-0">
                <v-icon
                  :icon="g.discipline ? sport(g.discipline).icon
                    : (GOAL_KINDS[g.kind]?.icon || 'mdi-target')"
                  :color="g.discipline ? sport(g.discipline).color : 'primary'" size="18"
                />
              </div>
              <div class="flex-grow-1" style="min-width: 0">
                <div class="d-flex align-center ga-2">
                  <span class="text-body-2 font-weight-medium truncate">{{ g.name }}</span>
                  <v-spacer />
                  <span
                    v-if="g.target_value" class="text-caption mono text-medium-emphasis flex-shrink-0"
                  >{{ g.current_value || 0 }} → {{ g.target_value }}{{ g.unit }}</span>
                </div>
                <div class="text-caption text-medium-emphasis">
                  Priority {{ g.priority }}
                  <template v-if="g.target_date"> · by {{ dateLabel(g.target_date) }}</template>
                </div>
              </div>
            </div>
            <v-btn to="/goals" variant="text" size="small" color="primary" class="px-0">
              All goals →
            </v-btn>
          </v-card-text>
        </v-card>

        <v-card flat color="surface" border class="mb-3">
          <v-card-title class="text-body-2 py-3">Up next</v-card-title>
          <v-card-text class="pt-0">
            <div v-if="!d.upcoming?.length" class="text-caption text-medium-emphasis py-2">
              Nothing scheduled.
            </div>
            <div v-for="s in d.upcoming" :key="s.id" class="mb-2">
              <div class="text-caption text-medium-emphasis mb-1">
                {{ relativeDay(s.date, today) }}
              </div>
              <SessionCard :session="s" />
            </div>
            <v-btn to="/schedule" variant="text" size="x-small" color="primary" class="px-0">
              Full schedule →
            </v-btn>
          </v-card-text>
        </v-card>

        <v-card flat color="surface" border>
          <v-card-title class="text-body-2 py-3 d-flex align-center">
            Recovery — 14 days
            <v-spacer />
            <InfoTip title="Reading recovery" :width="400">
              <p>
                <strong>HRV</strong> is the variation between heartbeats
                overnight. Higher generally means better recovered; what matters
                is your own trend, not the absolute number — HRV varies enormously
                between people.
              </p>
              <p>
                A reading well below your baseline for several days running
                usually means accumulated fatigue, illness, or poor sleep, and is
                worth acting on before it shows up in training.
              </p>
              <p>
                <strong>Sleep</strong> bars turn red below 6 hours. Below roughly
                7, added training tends to cost more than it builds — which is
                why the planner treats a run of short nights as a reason to ease
                off rather than push.
              </p>
              <p class="text-disabled">
                Days with no bar are days the watch was not worn. Averages skip
                them rather than counting them as zero.
              </p>
            </InfoTip>
          </v-card-title>
          <v-card-text>
            <!-- HRV -->
            <div class="d-flex justify-space-between align-baseline mb-1">
              <span class="text-caption text-medium-emphasis">HRV</span>
              <span class="text-caption">
                <span class="mono text-body-2">{{ recovery.hrv.avg ?? '—' }}</span>
                <span class="text-medium-emphasis"> ms avg</span>
                <span
                  v-if="recovery.hrv.delta !== null"
                  class="mono ml-2"
                  :class="recovery.hrv.delta >= 0 ? 'text-success' : 'text-warning'"
                >{{ recovery.hrv.delta >= 0 ? '+' : '' }}{{ recovery.hrv.delta }}</span>
              </span>
            </div>
            <div class="spark mb-1">
              <div
                v-for="m in d.recent_metrics" :key="'h' + m.date"
                class="bar"
                :class="{ empty: !m.hrv_ms }"
                :style="m.hrv_ms
                  ? { height: `${barPct(m.hrv_ms, recovery.hrv.max)}%`, background: '#4f9cf9' }
                  : {}"
              >
                <v-tooltip activator="parent" location="top" open-delay="80">
                  <span class="text-caption">
                    {{ dayLabel(m.date) }} —
                    {{ m.hrv_ms ? m.hrv_ms + ' ms' : 'no reading' }}
                    <template v-if="m.hrv_ms && recovery.hrv.avg">
                      ({{ m.hrv_ms - recovery.hrv.avg >= 0 ? '+' : ''
                      }}{{ m.hrv_ms - recovery.hrv.avg }} vs avg)
                    </template>
                  </span>
                </v-tooltip>
              </div>
            </div>
            <div class="text-caption text-disabled mb-3">
              range {{ recovery.hrv.min ?? '—' }}–{{ recovery.hrv.max ?? '—' }} ms
              <span v-if="recovery.hrv.missing"> · {{ recovery.hrv.missing }} day(s) not worn</span>
            </div>

            <!-- Sleep -->
            <div class="d-flex justify-space-between align-baseline mb-1">
              <span class="text-caption text-medium-emphasis">Sleep</span>
              <span class="text-caption">
                <span class="mono text-body-2">{{ recovery.sleep.avg ?? '—' }}</span>
                <span class="text-medium-emphasis"> h avg</span>
              </span>
            </div>
            <div class="spark">
              <div
                v-for="m in d.recent_metrics" :key="'s' + m.date"
                class="bar"
                :class="{ empty: !m.sleep_h }"
                :style="m.sleep_h
                  ? { height: `${barPct(m.sleep_h, Math.max(recovery.sleep.max, 9))}%`,
                      background: m.sleep_h < 6 ? '#f5595b' : '#3ecf8e' }
                  : {}"
              >
                <v-tooltip activator="parent" location="top" open-delay="80">
                  <span class="text-caption">
                    {{ dayLabel(m.date) }} —
                    {{ m.sleep_h ? m.sleep_h + ' h' : 'no reading' }}
                    <template v-if="m.sleep_score"> · score {{ m.sleep_score }}</template>
                  </span>
                </v-tooltip>
              </div>
            </div>
            <div class="text-caption text-disabled mt-1">
              range {{ recovery.sleep.min ?? '—' }}–{{ recovery.sleep.max ?? '—' }} h
              <span v-if="recovery.sleep.short"> · {{ recovery.sleep.short }} night(s) under 6h</span>
            </div>
          </v-card-text>
        </v-card>
      </v-col>
    </v-row>
  </div>
  <v-progress-linear v-else indeterminate color="primary" />
</template>

<style scoped>
.pinned-test {
  background: rgba(255, 255, 255, 0.03);
  border-radius: 6px;
  padding: 8px 10px;
  height: 100%;
}
.goal-icon {
  width: 44px; display: flex; justify-content: center;
}
.truncate { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.bar-row { cursor: default; }
.spark { display: flex; align-items: flex-end; gap: 2px; height: 44px; }
.spark .bar {
  flex: 1; border-radius: 2px 2px 0 0; min-height: 3px;
  cursor: default; transition: opacity .12s;
}
.spark .bar:hover { opacity: .75; }
/* A day with no reading is drawn as an empty slot rather than a zero bar,
   so a missing sync does not look like a collapse. */
.spark .bar.empty {
  height: 100%;
  background: repeating-linear-gradient(
    45deg, transparent, transparent 3px,
    rgba(255,255,255,.05) 3px, rgba(255,255,255,.05) 6px);
  border-radius: 2px;
}
</style>
