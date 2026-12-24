<script setup>
import { ref, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { api, currentUser, waitForJob } from '../lib/api'
import { sport, duration, dateLabel, weight } from '../lib/format'
import EventEditor from '../components/EventEditor.vue'
import LinkReview from '../components/LinkReview.vue'
import PlanCheck from '../components/PlanCheck.vue'
import GoalsTabs from '../components/GoalsTabs.vue'

const { mobile } = useDisplay()
const events = ref([])
const rawEvents = ref([])
const assessments = ref([])
// The weekly decision about whether the remaining weeks should change.
const revision = ref(null)
// Changes the weekly revision proposed to a plan whose peak you set, held
// for a yes rather than applied. Lives on the block, so it survives restarts.
const pending = ref(null)
const deciding = ref(false)
const decideError = ref('')

async function approvePending() {
  deciding.value = true
  decideError.value = ''
  try {
    const job = await api.startApproveRevision()
    await waitForJob(job.id, { user: job.user_id })
    await load()
  } catch (e) {
    decideError.value = e.response?.data?.error || 'Could not apply the proposal.'
  } finally { deciding.value = false }
}

async function dismissPending() {
  deciding.value = true
  decideError.value = ''
  try {
    await api.dismissRevision()
    await load()
  } catch (e) {
    decideError.value = e.response?.data?.error || 'Could not dismiss the proposal.'
  } finally { deciding.value = false }
}
const compliance = ref([])
const loading = ref(false)
const running = ref(false)
const editing = ref(null)
const showEditor = ref(false)
const showLinks = ref(false)
const planCheck = ref(null)

async function load() {
  loading.value = true
  try {
    const [r, e, a, c, rev] = await Promise.all([
      api.readiness(), api.events(), api.assessments(), api.compliance(4),
      api.planRevision().catch(() => null),
    ])
    events.value = r
    rawEvents.value = e
    assessments.value = a
    compliance.value = c
    revision.value = rev && !rev.never_run ? rev : null
    pending.value = rev?.pending_approval || null
  } finally { loading.value = false }
}

// The weekly job, also runnable on demand. It reconciles first — an assessment
// built on unlinked activities would be reasoning about compliance data that
// does not exist.
//
// It runs on the server as a job — several model calls, minutes of work — so
// leaving the page does not lose it, and coming back to an assessment still
// running picks it up instead of starting (and paying for) another.
const jobError = ref('')
let waiting = null

async function followJob(job) {
  running.value = true
  jobError.value = ''
  waiting?.abort()
  const ctl = new AbortController()
  waiting = ctl
  try {
    await waitForJob(job.id, { user: job.user_id, signal: ctl.signal })
    await load()
    planCheck.value?.load()
  } catch (e) {
    if (e.name !== 'AbortError') jobError.value = e.response?.data?.error || 'The assessment did not finish.'
  } finally {
    if (waiting === ctl) running.value = false
  }
}

async function runJob() {
  running.value = true
  try {
    await followJob(await api.startAssessment())
  } catch (e) {
    jobError.value = e.response?.data?.error || 'Could not start the assessment.'
    running.value = false
  }
}

async function resumeJob() {
  waiting?.abort()
  running.value = false
  const job = await api.latestJob('assessment').catch(() => null)
  if (job?.status === 'running') followJob(job)
}

// The latest assessment for the event. The list arrives oldest first, and
// .find returned the first — so every card showed the assessment from the
// first week ("39 days out", "no training data") however many had run since.
const assessmentFor = (id) => assessments.value
  .filter(a => a.event_id === id)
  .reduce((latest, a) => (!latest || a.generated_at > latest.generated_at ? a : latest), null)

const VERDICT = {
  conservative: { color: 'info', icon: 'mdi-arrow-up-circle-outline', label: 'Conservative' },
  realistic: { color: 'success', icon: 'mdi-check-circle-outline', label: 'Realistic' },
  ambitious: { color: 'warning', icon: 'mdi-trending-up', label: 'Ambitious' },
  unrealistic: { color: 'error', icon: 'mdi-alert-outline', label: 'Out of reach' },
}
const IMPACT = { high: 'error', medium: 'warning', low: 'secondary' }

// Readiness returns the scored event; the editor needs the raw one with its
// targets attached.
function edit(id) {
  editing.value = rawEvents.value.find(e => e.id === id) || null
  showEditor.value = true
}
function newEvent() { editing.value = null; showEditor.value = true }
watch(currentUser, () => { load(); resumeJob() }, { immediate: true })

function scoreColor(n) {
  if (n >= 75) return 'success'
  if (n >= 55) return 'warning'
  return 'error'
}

const trajLabel = {
  ahead: { text: 'Ahead of schedule', color: 'success', icon: 'mdi-trending-up' },
  on_track: { text: 'On track', color: 'success', icon: 'mdi-check-circle-outline' },
  behind: { text: 'Behind', color: 'warning', icon: 'mdi-trending-down' },
  at_risk: { text: 'At risk', color: 'error', icon: 'mdi-alert-outline' },
}

const COMPONENTS = [
  { key: 'fitness_ratio', label: 'Fitness', hint: 'Now vs. what the distance and your target ask for' },
  { key: 'specificity', label: 'Specificity', hint: 'Have you done the actual event demands?' },
  { key: 'trajectory', label: 'Trajectory', hint: 'Does the current trend arrive in time?' },
  { key: 'freshness', label: 'Freshness', hint: 'Projected TSB on race day' },
]

// A strength event is measured in lifts, not in training done.
const LIFT_HINTS = {
  fitness_ratio: 'Your latest maxes vs. your goal lifts',
  trajectory: 'Where your maxes should be by the day',
}
const measured = (e) => (e.lifts || []).some(l => l.current_kg)
const hint = (e, c) => (measured(e) && LIFT_HINTS[c.key]) || c.hint

// How much more or less training a target asks for than the distance alone.
function demand(d) {
  if (!d.target_demand) return ''
  const pct = Math.round((d.target_demand - 1) * 100)
  if (Math.abs(pct) < 5) return 'Your target asks for about the training the distance needs.'
  return `Your target asks for about ${Math.abs(pct)}% ${pct > 0 ? 'more' : 'less'} training than the distance alone.`
}

function delta(d) {
  if (d == null || d === 0) return null
  return (d > 0 ? '+' : '') + d.toFixed(1) + '%'
}

// A model adjustment, as a signed mm:ss — the sign is the whole point, so it
// is always shown, including for a value that rounds to zero minutes.
function signed(seconds) {
  if (!seconds) return ''
  const sign = seconds > 0 ? '+' : '−'
  const abs = Math.abs(seconds)
  const m = Math.floor(abs / 60)
  const sec = abs % 60
  return `${sign}${m}:${String(sec).padStart(2, '0')}`
}
</script>

<template>
  <div class="pa-4">
    <GoalsTabs />
    <!-- flex-wrap, or three buttons and a title push the page 190px wider
         than the screen and the last one is unreachable. -->
    <v-alert
      v-if="jobError" type="error" variant="tonal" density="compact" class="mb-3"
      closable @click:close="jobError = ''"
    >{{ jobError }}</v-alert>
    <div class="d-flex align-center flex-wrap ga-2 mb-4">
      <span class="text-body-1 font-weight-medium">Event readiness</span>
      <v-spacer />
      <v-btn
        size="small" variant="tonal" prepend-icon="mdi-link-variant"
        @click="showLinks = true"
      >Review<span v-if="!mobile">&nbsp;matches</span></v-btn>
      <v-btn
        size="small" variant="tonal" color="primary" prepend-icon="mdi-brain"
        :loading="running" @click="runJob"
      >
        <span v-if="mobile">Assess</span><span v-else>Run assessment</span>
        <v-tooltip activator="parent" location="bottom">
          Reconciles what you did against the plan, then reassesses every event
        </v-tooltip>
      </v-btn>
      <v-btn size="small" variant="flat" color="primary" prepend-icon="mdi-plus" @click="newEvent">
        Add event
      </v-btn>
    </div>

    <!-- Whether the plan can prepare them for their triathlon at all. -->
    <PlanCheck ref="planCheck" />

    <!-- Compliance: what actually happened, which the assessment reasons from -->
    <v-card v-if="compliance.length" flat color="surface" border class="mb-4">
      <v-card-text class="py-3">
        <div class="text-caption font-weight-medium mb-2">Recent weeks</div>
        <div v-for="c in compliance" :key="c.week_start" class="d-flex align-center ga-3 py-1">
          <span class="text-caption mono text-medium-emphasis" style="width: 88px">
            {{ dateLabel(c.week_start) }}
          </span>
          <div class="bar-row">
            <span v-if="c.completed" class="seg" :style="{ flex: c.completed, background: '#3ecf8e' }" />
            <span v-if="c.modified" class="seg" :style="{ flex: c.modified, background: '#f5a623' }" />
            <span v-if="c.substituted" class="seg" :style="{ flex: c.substituted, background: '#4f9cf9' }" />
            <span v-if="c.missed" class="seg" :style="{ flex: c.missed, background: '#f5595b' }" />
          </div>
          <span class="text-caption mono" style="width: 42px; text-align: right">
            {{ c.compliance_pct.toFixed(0) }}%
          </span>
          <v-chip
            v-if="c.key_sessions" size="x-small" variant="tonal"
            :color="c.key_sessions_hit === c.key_sessions ? 'success' : 'warning'"
          >key {{ c.key_sessions_hit }}/{{ c.key_sessions }}</v-chip>
          <span class="text-caption text-disabled">{{ c.note }}</span>
        </div>
        <div class="d-flex ga-3 mt-2">
          <span v-for="l in [
            ['#3ecf8e','completed'],['#f5a623','modified'],
            ['#4f9cf9','substituted'],['#f5595b','missed']
          ]" :key="l[1]" class="d-flex align-center ga-1">
            <span class="dot" :style="{ background: l[0] }" />
            <span class="text-caption text-disabled">{{ l[1] }}</span>
          </span>
        </div>
      </v-card-text>
    </v-card>

    <!-- A proposal waiting for the athlete: the weekly revision wanted a
         bigger change than it may make on its own to a plan whose peak they
         chose. Nothing changes until they say so. -->
    <v-card v-if="pending" flat color="surface" border class="mb-4 revised">
      <v-card-text class="py-3">
        <div class="d-flex align-start ga-2">
          <v-icon icon="mdi-clipboard-arrow-right-outline" color="warning" size="18" class="mt-1" />
          <div class="flex-grow-1">
            <div class="d-flex align-center ga-2 mb-1 flex-wrap">
              <span class="text-body-2 font-weight-medium">Proposed change to your plan</span>
              <v-chip size="x-small" variant="tonal" color="warning">needs your approval</v-chip>
            </div>
            <p class="text-body-2 mb-1">{{ pending.athlete_message }}</p>
            <p class="text-caption text-medium-emphasis mb-2">
              You set this plan's peak, so changes this size wait for you.
              {{ pending.reason }}
            </p>
            <div
              v-for="r in pending.revisions" :key="r.week_start"
              class="text-caption d-flex ga-2 py-1 wk-row flex-wrap"
            >
              <span class="mono text-medium-emphasis">{{ r.week_start }}</span>
              <span v-if="r.hours" class="mono">→ {{ r.hours }}h</span>
              <span v-if="r.recovery" class="mono">→ recovery week</span>
              <span class="text-disabled">{{ r.why }}</span>
            </div>
            <v-alert
              v-if="decideError" type="error" variant="tonal" density="compact"
              class="mt-2 text-caption"
            >{{ decideError }}</v-alert>
            <div class="d-flex ga-2 mt-3">
              <v-btn
                size="small" variant="flat" color="primary" :loading="deciding"
                @click="approvePending"
              >Apply changes</v-btn>
              <v-btn size="small" variant="text" :disabled="deciding" @click="dismissPending">
                Keep my plan
              </v-btn>
            </div>
          </div>
        </div>
      </v-card-text>
    </v-card>

    <!-- What the weekly assessment decided about the rest of the plan. Shown
         whether or not anything changed: "your plan still fits" is the answer
         most weeks and is worth saying rather than leaving silent. -->
    <v-card
      v-if="revision" flat color="surface" border class="mb-4"
      :class="revision.needs_revision ? 'revised' : ''"
    >
      <v-card-text class="py-3">
        <div class="d-flex align-start ga-2">
          <v-icon
            :icon="revision.needs_revision ? 'mdi-clipboard-edit-outline' : 'mdi-clipboard-check-outline'"
            :color="revision.needs_revision ? 'warning' : 'success'" size="18" class="mt-1"
          />
          <div class="flex-grow-1">
            <div class="d-flex align-center ga-2 mb-1">
              <span class="text-body-2 font-weight-medium">
                {{ revision.needs_revision
                  ? (revision.weeks_applied ? 'Plan adjusted' : 'Plan unchanged — change proposed')
                  : 'Plan unchanged' }}
              </span>
              <v-chip
                v-if="revision.needs_revision" size="x-small" variant="tonal"
                :color="{ minor: 'info', significant: 'warning', major: 'error' }[revision.severity] || 'secondary'"
              >{{ revision.severity }}</v-chip>
              <v-spacer />
              <span v-if="revision.weeks_applied" class="text-caption text-medium-emphasis">
                {{ revision.weeks_applied }} week{{ revision.weeks_applied === 1 ? '' : 's' }} changed<template
                  v-if="revision.weeks_regenerated"
                >, {{ revision.weeks_regenerated }} rewritten</template>
              </span>
            </div>
            <p class="text-body-2 mb-1">{{ revision.athlete_message }}</p>
            <p class="text-caption text-medium-emphasis mb-0">{{ revision.reason }}</p>

            <div v-if="revision.revisions?.length" class="mt-2">
              <div
                v-for="r in revision.revisions" :key="r.week_start"
                class="text-caption d-flex ga-2 py-1 wk-row"
              >
                <span class="mono text-medium-emphasis">{{ r.week_start }}</span>
                <span v-if="r.hours" class="mono">→ {{ r.hours }}h</span>
                <span class="text-disabled">{{ r.why }}</span>
              </div>
            </div>

            <v-alert
              v-if="revision.target_advice" type="warning" variant="tonal"
              density="compact" class="mt-2 text-caption"
            >{{ revision.target_advice }}</v-alert>
          </div>
        </div>
      </v-card-text>
    </v-card>

    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-3" />

    <div v-if="!loading && !events.length" class="empty text-center py-10">
      <v-icon icon="mdi-chart-arc" size="40" class="mb-2 d-block mx-auto text-disabled" />
      <div class="text-body-2 text-medium-emphasis">Nothing to be ready for yet</div>
      <div class="text-caption text-disabled mb-3" style="max-width: 420px; margin: 0 auto">
        Add an event with a target time and this becomes a readiness score, a
        predicted finish, and the discipline worth spending your next hour on.
      </div>
      <v-btn size="small" variant="tonal" color="primary" @click="newEvent">Add an event</v-btn>
    </div>

    <v-card
      v-for="e in events" :key="e.event.id"
      flat color="surface" border class="mb-4"
    >
      <v-card-text>
        <!-- Header -->
        <div class="d-flex align-start flex-wrap ga-4">
          <!-- With too little history the score is arithmetic on zeros;
               showing it as a number would read as a measurement. -->
          <v-progress-circular
            :model-value="e.insufficient_data ? 0 : e.overall.readiness"
            size="86" width="8"
            :color="e.insufficient_data ? 'secondary' : scoreColor(e.overall.readiness)"
          >
            <div class="text-center">
              <template v-if="e.insufficient_data">
                <v-icon icon="mdi-help" size="20" color="secondary" />
                <div class="text-caption text-disabled" style="font-size: 9px">NO DATA</div>
              </template>
              <template v-else>
                <div class="text-h6 mono">{{ e.overall.readiness }}</div>
                <div class="text-caption text-medium-emphasis" style="font-size: 9px">READY</div>
              </template>
            </div>
          </v-progress-circular>

          <div class="flex-grow-1">
            <div class="d-flex align-center ga-2 flex-wrap">
              <span
                class="text-body-1 font-weight-medium event-name"
                @click="edit(e.event.id)"
              >{{ e.event.name }}</span>
              <v-btn
                icon="mdi-pencil-outline" size="x-small" variant="text"
                @click="edit(e.event.id)"
              />
              <v-chip size="x-small" variant="tonal"
                :color="e.event.priority === 'A' ? 'error' : e.event.priority === 'B' ? 'warning' : 'secondary'"
              >{{ e.event.priority }} race</v-chip>
              <v-chip
                v-if="!e.insufficient_data && trajLabel[e.overall.trajectory]"
                size="x-small" variant="tonal" :color="trajLabel[e.overall.trajectory]?.color"
                :prepend-icon="trajLabel[e.overall.trajectory]?.icon"
              >{{ trajLabel[e.overall.trajectory]?.text }}</v-chip>
            </div>
            <div class="text-caption text-medium-emphasis mt-1">
              {{ e.event.date }} · {{ e.event.location }} · {{ e.days_out }} days out
              <span v-if="e.event.altitude_m"> · {{ e.event.altitude_m }}m</span>
            </div>

            <div v-if="!e.overall.target_time_s && e.overall.predicted_time_s" class="mt-3">
              <v-btn size="x-small" variant="tonal" color="primary"
                prepend-icon="mdi-target" @click="edit(e.event.id)">
                Set a target time
              </v-btn>
              <span class="text-caption text-medium-emphasis ml-2">
                predicted {{ duration(e.overall.predicted_time_s) }} — readiness is
                more useful measured against a goal
              </span>
            </div>

            <div v-if="e.event.kind === 'strength' && !e.lifts?.length" class="mt-3">
              <v-btn size="small" height="44" variant="tonal" color="primary"
                prepend-icon="mdi-target" @click="edit(e.event.id)">
                Set your goal lifts
              </v-btn>
              <div class="text-caption text-medium-emphasis mt-1">
                Until then this only scores how much you have been lifting.
              </div>
            </div>

            <!-- Overall target vs prediction -->
            <div v-if="e.overall.predicted_time_s && e.overall.target_time_s" class="d-flex ga-6 mt-3 flex-wrap">
              <div>
                <div class="text-caption text-medium-emphasis">Target</div>
                <div class="text-body-1 mono">{{ duration(e.overall.target_time_s) }}</div>
              </div>
              <div>
                <div class="text-caption text-medium-emphasis">Predicted</div>
                <div class="d-flex align-baseline ga-2">
                  <span class="text-body-1 mono">{{ duration(e.overall.predicted_time_s) }}</span>
                  <span
                    v-if="delta(e.overall.delta_pct)"
                    class="text-caption mono"
                    :class="e.overall.delta_pct > 0 ? 'text-warning' : 'text-success'"
                  >{{ delta(e.overall.delta_pct) }}</span>
                </div>
                <div class="text-caption text-disabled mono">
                  {{ duration(e.overall.ci_low_s) }} – {{ duration(e.overall.ci_high_s) }}
                </div>
                <div v-if="e.overall.note" class="text-caption text-disabled">{{ e.overall.note }}</div>
                <!-- When a model has adjusted the formula's number, show both.
                     A prediction you cannot decompose is one you cannot
                     argue with. -->
                <div
                  v-if="e.overall.prediction_adjustment_s"
                  class="text-caption mt-1"
                >
                  <span class="text-disabled mono">
                    {{ duration(e.overall.base_predicted_time_s) }}
                  </span>
                  <span class="text-disabled"> formula </span>
                  <span
                    class="mono"
                    :class="e.overall.prediction_adjustment_s > 0 ? 'text-warning' : 'text-success'"
                  >{{ signed(e.overall.prediction_adjustment_s) }}</span>
                  <v-tooltip activator="parent" location="bottom" max-width="320">
                    {{ e.overall.prediction_note }}
                  </v-tooltip>
                </div>
              </div>
              <div v-if="e.biggest_lever">
                <div class="text-caption text-medium-emphasis">Biggest lever</div>
                <v-chip size="small" variant="tonal" :color="sport(e.biggest_lever).color"
                  :prepend-icon="sport(e.biggest_lever).icon">
                  {{ sport(e.biggest_lever).label }}
                </v-chip>
              </div>
            </div>

            <!-- The model's verdict on whether the formulas' picture holds. -->
            <div
              v-if="e.prediction_summary"
              class="text-caption text-medium-emphasis mt-2 d-flex ga-1 align-start"
            >
              <v-icon icon="mdi-tune-variant" size="13" class="mt-1" />
              <span>{{ e.prediction_summary }}</span>
            </div>
          </div>
        </div>

        <v-alert
          v-if="e.insufficient_data" type="info" variant="tonal"
          density="compact" class="mt-3 text-caption" icon="mdi-database-clock-outline"
        >{{ e.data_note }}</v-alert>

        <!-- Altitude, when it matters -->
        <v-alert
          v-if="e.altitude_note" type="info" variant="tonal"
          density="compact" class="mt-3 text-caption"
          icon="mdi-image-filter-hdr"
        >{{ e.altitude_note }}</v-alert>

        <!-- AI assessment: judgment the deterministic score cannot make -->
        <template v-if="assessmentFor(e.event.id)">
          <v-divider class="my-4" />
          <div class="assessment pa-3 rounded">
            <div class="d-flex align-center ga-2 mb-2 flex-wrap">
              <v-icon icon="mdi-brain" size="15" color="primary" />
              <span class="text-caption font-weight-medium">Assessment</span>
              <v-chip
                size="x-small" variant="tonal"
                :color="VERDICT[assessmentFor(e.event.id).target_verdict]?.color"
                :prepend-icon="VERDICT[assessmentFor(e.event.id).target_verdict]?.icon"
              >{{ VERDICT[assessmentFor(e.event.id).target_verdict]?.label }} target</v-chip>
              <v-chip size="x-small" variant="text" density="compact">
                {{ assessmentFor(e.event.id).confidence }} confidence
              </v-chip>
              <v-spacer />
              <span v-if="assessmentFor(e.event.id).stubbed" class="text-caption text-disabled">
                stubbed · {{ assessmentFor(e.event.id).model }}
              </span>
            </div>

            <div class="text-body-2 mb-2">{{ assessmentFor(e.event.id).headline }}</div>
            <p class="text-caption text-medium-emphasis mb-3">
              {{ assessmentFor(e.event.id).assessment }}
            </p>

            <div v-if="assessmentFor(e.event.id).limiter" class="d-flex align-start ga-2 mb-3">
              <v-icon
                :icon="sport(assessmentFor(e.event.id).limiter).icon"
                :color="sport(assessmentFor(e.event.id).limiter).color" size="15" class="mt-1"
              />
              <div>
                <span class="text-caption font-weight-medium">
                  Limiter: {{ sport(assessmentFor(e.event.id).limiter).label }}
                </span>
                <div class="text-caption text-medium-emphasis">
                  {{ assessmentFor(e.event.id).limiter_reason }}
                </div>
              </div>
            </div>

            <template v-if="assessmentFor(e.event.id).recommendations?.length">
              <div class="text-caption font-weight-medium mb-1">What to change</div>
              <div
                v-for="(r, i) in assessmentFor(e.event.id).recommendations" :key="i"
                class="rec mb-2"
              >
                <div class="d-flex align-center ga-2">
                  <v-chip size="x-small" variant="tonal" :color="IMPACT[r.impact]" density="compact">
                    {{ r.impact }}
                  </v-chip>
                  <span class="text-caption font-weight-medium">{{ r.action }}</span>
                </div>
                <div class="text-caption text-medium-emphasis ml-1">{{ r.why }}</div>
              </div>
            </template>

            <template v-if="assessmentFor(e.event.id).risks?.length">
              <div
                v-for="(k, i) in assessmentFor(e.event.id).risks" :key="i"
                class="d-flex align-start ga-2 mt-1"
              >
                <v-icon icon="mdi-alert-outline" size="13" color="warning" class="mt-1" />
                <span class="text-caption text-medium-emphasis">{{ k }}</span>
              </div>
            </template>

            <v-alert
              v-if="assessmentFor(e.event.id).suggested_target"
              type="warning" variant="tonal" density="compact" class="mt-3 text-caption"
            >
              Current form suggests {{ assessmentFor(e.event.id).suggested_target }} is
              a more likely finish. The target stays yours — this is a data point,
              not a decision.
            </v-alert>
          </div>
        </template>

        <!-- Goal lifts -->
        <template v-if="e.lifts?.length">
          <v-divider class="my-4" />
          <div class="text-caption font-weight-medium mb-3">Goal lifts</div>
          <v-row dense>
            <v-col v-for="l in e.lifts" :key="l.lift" cols="12" md="4">
              <div class="disc pa-3 rounded" :style="{ borderTop: `2px solid ${sport('strength').color}` }">
                <div class="text-caption font-weight-medium mb-2">{{ l.lift }}</div>
                <div class="d-flex justify-space-between text-caption">
                  <span class="text-medium-emphasis">Goal</span>
                  <span class="mono">{{ weight(l.goal_kg) }}</span>
                </div>
                <template v-if="l.current_kg">
                  <div class="d-flex justify-space-between text-caption">
                    <span class="text-medium-emphasis">Max on {{ dateLabel(l.tested) }}</span>
                    <span class="mono">{{ weight(l.current_kg) }}</span>
                  </div>
                  <div class="d-flex justify-space-between text-caption">
                    <span class="text-medium-emphasis">Likely by the day</span>
                    <span class="mono" :class="l.projected_kg < l.goal_kg ? 'text-warning' : 'text-success'">
                      {{ weight(l.projected_kg) }}
                    </span>
                  </div>
                </template>
                <div v-else class="text-caption text-disabled">
                  No max logged yet, so it is not in the score.
                </div>
              </div>
            </v-col>
          </v-row>
        </template>

        <!-- Per-discipline breakdown -->
        <template v-if="e.disciplines?.length">
          <v-divider class="my-4" />
          <div class="text-caption font-weight-medium mb-3">By discipline</div>
          <v-row dense>
            <v-col v-for="d in e.disciplines" :key="d.discipline" cols="12" md="4">
              <div class="disc pa-3 rounded" :style="{ borderTop: `2px solid ${sport(d.discipline).color}` }">
                <div class="d-flex align-center ga-2 mb-2">
                  <v-icon :icon="sport(d.discipline).icon" :color="sport(d.discipline).color" size="16" />
                  <span class="text-caption font-weight-medium">{{ sport(d.discipline).label }}</span>
                  <v-spacer />
                  <span
                    class="text-body-2 mono"
                    :class="e.insufficient_data ? 'text-disabled' : `text-${scoreColor(d.readiness)}`"
                  >{{ e.insufficient_data ? '—' : d.readiness + '%' }}</span>
                </div>
                <v-progress-linear
                  :model-value="e.insufficient_data ? 0 : d.readiness"
                  :color="e.insufficient_data ? 'secondary' : scoreColor(d.readiness)"
                  height="4" rounded class="mb-2"
                />
                <div class="d-flex justify-space-between text-caption">
                  <span class="text-medium-emphasis">Target</span>
                  <span class="mono">{{ duration(d.target_time_s) }}</span>
                </div>
                <div class="d-flex justify-space-between text-caption">
                  <span class="text-medium-emphasis">Predicted</span>
                  <span class="mono" :class="d.delta_pct > 0 ? 'text-warning' : 'text-success'">
                    {{ duration(d.predicted_time_s) }}<sup
                      v-if="d.prediction_adjustment_s"
                      class="text-disabled ml-1"
                      style="font-size: 9px"
                    >adj
                      <v-tooltip activator="parent" location="top" max-width="320">
                        Formula said {{ duration(d.base_predicted_time_s) }}.
                        {{ d.prediction_note }}
                      </v-tooltip>
                    </sup>
                  </span>
                </div>
                <div v-if="d.note" class="text-caption text-disabled mt-1">{{ d.note }}</div>
                <div v-if="demand(d)" class="text-caption text-disabled mt-1">{{ demand(d) }}</div>
                <div v-if="d.limiter && !e.insufficient_data" class="mt-2">
                  <v-chip size="x-small" variant="tonal" color="warning">
                    limiter: {{ d.limiter }}
                  </v-chip>
                </div>
              </div>
            </v-col>
          </v-row>
        </template>

        <!-- Component breakdown: how the score was reached -->
        <v-expansion-panels variant="accordion" class="mt-3">
          <v-expansion-panel elevation="0" bg-color="transparent">
            <v-expansion-panel-title class="text-caption px-2">
              How this score is computed
            </v-expansion-panel-title>
            <v-expansion-panel-text>
              <div v-for="c in COMPONENTS" :key="c.key" class="d-flex align-center ga-3 mb-2">
                <span class="text-caption" style="width: 84px">{{ c.label }}</span>
                <v-progress-linear
                  :model-value="(e.overall.components?.[c.key] ?? 0) * 100"
                  color="primary" height="6" rounded style="max-width: 200px"
                />
                <span class="text-caption mono" style="width: 36px">
                  {{ ((e.overall.components?.[c.key] ?? 0) * 100).toFixed(0) }}%
                </span>
                <span class="text-caption text-disabled">{{ hint(e, c) }}</span>
              </div>
              <p class="text-caption text-disabled mt-3 mb-0">
                Weights: fitness 40% · specificity 25% · trajectory 20% · freshness 15%.
                The fitness an event needs comes from its distance, then rises or
                falls with how your target compares with your predicted time.
                Predictions use Riegel (run), critical power (bike), and CSS (swim),
                with a run-off-bike fatigue multiplier for multisport. These are
                population models — the confidence interval is the honest part.
              </p>
            </v-expansion-panel-text>
          </v-expansion-panel>
        </v-expansion-panels>
      </v-card-text>
    </v-card>

    <EventEditor v-model="showEditor" :event="editing" @saved="load" @deleted="load" />
    <LinkReview v-model="showLinks" @changed="load" />
  </div>
</template>

<style scoped>
.revised { border-left: 2px solid rgb(var(--v-theme-warning)) !important; }
.wk-row { border-bottom: 1px solid rgba(255, 255, 255, .04); }
.disc { background: rgba(255, 255, 255, 0.03); height: 100%; }
.event-name { cursor: pointer; }
.event-name:hover { text-decoration: underline; }
.assessment {
  background: rgba(79, 156, 249, 0.06);
  border: 1px solid rgba(79, 156, 249, 0.18);
}
.rec { background: rgba(255, 255, 255, 0.03); border-radius: 5px; padding: 6px 8px; }
.bar-row { display: flex; flex: 1; gap: 2px; height: 8px; }
.seg { border-radius: 2px; }
.dot { width: 8px; height: 8px; border-radius: 2px; display: inline-block; }
.empty {
  background: rgba(255, 255, 255, 0.02);
  border: 1px dashed rgba(255, 255, 255, 0.1);
  border-radius: 10px;
}
</style>
