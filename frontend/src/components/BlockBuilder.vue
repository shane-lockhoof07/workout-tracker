<script setup>
import { ref, computed, watch } from 'vue'
import { api, waitForJob } from '../lib/api'
import { dateLabel, isoDate } from '../lib/format'
import WarningList from './WarningList.vue'
import PlanCheck from './PlanCheck.vue'

// Building the training block for an event.
//
// Without a block every week generates in maintenance mode, however many
// races are on the calendar — the block is what carries the phase, the hour
// target and the focus that make a week part of a build rather than a
// holding pattern. Onboarding creates one, but only when it produced a block
// design; anyone whose setup finished without one had no way to build it
// afterwards, which is how two athletes ended up with a 70.3 on the calendar
// and no plan pointed at it.
//
// Preview first, commit second: the length is not a setting — it is however
// many weeks remain before the event — so seeing the arc laid out is the
// point.

const props = defineProps({
  modelValue: { type: Boolean, default: false },
  events: { type: Array, default: () => [] },
  goals: { type: Array, default: () => [] },
  // The active block, when there is one. Its presence turns this into a
  // "replace the plan" flow, which needs saying out loud.
  activeBlock: { type: Object, default: null },
})
const emit = defineEmits(['update:modelValue', 'built'])

const open = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
})

// '' is everything on the calendar: the server builds to each dated event
// and goal that leads its week, in turn.
const SEASON = ''
const eventId = ref(null)
const peakHours = ref(null)
// What the athlete wants the plan to do, in their own words: "get much
// faster on the bike". Dates and priorities decide the plan's shape; this
// is the only place to say what matters most inside it. It goes to the
// design and to every week written in the plan.
const intent = ref('')
const MAX_INTENT = 1000
const reason = ref('')
const preview = ref(null)
const fillCost = ref(null)
const loading = ref(false)
const saving = ref(false)
const error = ref('')

// Only events ahead of today can anchor a block.
const futureEvents = computed(() => {
  // isoDate, not toISOString: the UTC date is already tomorrow by evening.
  const today = isoDate(new Date())
  return props.events
    .filter(e => e.date >= today)
    .sort((a, b) => a.date.localeCompare(b.date))
    .map(e => ({
      value: e.id,
      title: `${e.name} — ${dateLabel(e.date)}${e.priority ? ` (${e.priority})` : ''}`,
    }))
})

// Goals can end a plan too, when they have a date and a sport to train.
const datedGoals = computed(() => {
  const today = isoDate(new Date())
  return props.goals.filter(g => g.active !== false && g.discipline && !g.event_id &&
    g.target_date && g.target_date >= today)
})
const hasTarget = computed(() => futureEvents.value.length > 0 || datedGoals.value.length > 0)
const targets = computed(() => [
  { value: SEASON, title: 'Everything on my calendar' },
  ...futureEvents.value.map(e => ({ ...e, title: `Stop at ${e.title}` })),
])

// Designing a block is a model call that can take a couple of minutes, so
// the preview runs as a server-side job: closing the dialog or the tab does
// not lose it, and reopening shows it rather than paying for it again.
const jobId = ref(null)
const jobUser = ref(null)
// The peak the shown preview was designed for. A changed peak is a different
// block, but only redesigned when asked — every keystroke in the field used
// to start a new model call.
const previewedPeak = ref(null)
// Likewise the words it was designed for.
const previewedIntent = ref('')
let waiting = null

// The plan check's recommended peak for this athlete and race: what the
// distance asks, capped by what the weeks left can safely reach.
const recommendedPeak = ref(null)
// The preview, graded with the same checks as a saved plan before it is kept.
const candidate = computed(() => (preview.value ? { block: preview.value } : null))

const RESUME_WITHIN_MS = 24 * 3600 * 1000
// Mirrors blockJobKey in jobs.go: the words are left out when there are none.
const cleanIntent = () => intent.value.trim()
const jobKey = () => {
  const base = `${eventId.value ?? ''}|${peakHours.value || ''}`
  return cleanIntent() ? `${base}|${cleanIntent()}` : base
}

watch(open, (v) => {
  if (!v) {
    waiting?.abort()
    return
  }
  error.value = ''
  preview.value = null
  reason.value = ''
  peakHours.value = null
  previewedPeak.value = null
  // Replacing a plan keeps what the athlete said they wanted from it.
  intent.value = props.activeBlock?.intent || ''
  previewedIntent.value = ''
  recommendedPeak.value = null
  api.planAudit().then(a => { recommendedPeak.value = a?.recommended_peak_hours || null }).catch(() => {})
  eventId.value = hasTarget.value ? SEASON : null
  if (eventId.value != null) load()
})

watch(eventId, (v, old) => { if (open.value && v != null && old != null) load() })

// Only a model reads the words when it lays out the weeks. The built-in
// design goes by dates and priorities, so designing again for other words
// would give the same weeks: they are saved with it as they stand.
const byModel = computed(() => !!preview.value?.provider)
const peakChanged = computed(() =>
  !!preview.value && ((peakHours.value || null) !== (previewedPeak.value || null) ||
    byModel.value && cleanIntent() !== previewedIntent.value))
const intentTooLong = computed(() => intent.value.length > MAX_INTENT)

// Show the preview for the current event and peak: an earlier one if it is
// still fresh and unused, otherwise design a new one.
async function load() {
  error.value = ''
  preview.value = null
  loading.value = true
  try {
    const prior = await api.latestJob('block_preview', jobKey()).catch(() => null)
    const fresh = prior && !prior.acknowledged &&
      Date.now() - new Date(prior.created_at).getTime() < RESUME_WITHIN_MS &&
      (prior.status === 'running' || prior.status === 'done')
    await follow(fresh ? prior : await api.startPreviewBlock(eventId.value, peakHours.value || undefined,
      cleanIntent()))
  } catch (e) {
    error.value = e.response?.data?.error || 'Could not build a preview.'
    loading.value = false
  }
}

async function follow(job) {
  jobId.value = job.id
  jobUser.value = job.user_id
  const peak = peakHours.value || null
  const words = cleanIntent()
  loading.value = true
  waiting?.abort()
  const ctl = new AbortController()
  waiting = ctl
  try {
    const res = await waitForJob(job.id, { user: job.user_id, signal: ctl.signal })
    // The endpoint wraps the block alongside a cost estimate.
    preview.value = res.block || res
    fillCost.value = res.estimated_fill_cost_usd ?? null
    previewedPeak.value = peak
    previewedIntent.value = words
  } catch (e) {
    if (e.name === 'AbortError') return
    error.value = e.response?.data?.error || 'Could not build a preview.'
    preview.value = null
  } finally {
    if (waiting === ctl) loading.value = false
  }
}

async function commit() {
  saving.value = true
  error.value = ''
  try {
    // Save the block that was read, not a fresh design of it.
    const res = await api.buildBlock(eventId.value, previewedPeak.value || undefined,
      reason.value, { ...preview.value, intent: cleanIntent() })
    if (jobId.value) api.ackJob(jobId.value, jobUser.value).catch(() => {})
    emit('built', res)
    open.value = false
  } catch (e) {
    error.value = e.response?.data?.error || 'Could not save the block.'
  } finally {
    saving.value = false
  }
}

// Short names for the benchmark tests a block schedules (benchmarks.go).
const TEST_NAMES = {
  ftp_20: 'FTP', css: 'swim CSS', run_threshold_30: 'run threshold',
  one_rm: '1RM', ruck_time_trial: 'ruck',
}
const testName = (k) => TEST_NAMES[k] || k

const phaseColor = {
  base: 'info', build: 'primary', peak: 'warning', taper: 'success',
}
// What the plan builds toward, in order, when there is more than one thing.
const stages = computed(() => {
  const out = []
  for (const w of preview.value?.weeks || []) {
    if (w.toward && out.at(-1)?.key !== w.toward_key) {
      out.push({ key: w.toward_key, name: w.toward, weeks: 0 })
    }
    if (w.toward) out.at(-1).weeks++
  }
  return out.length > 1 ? out : []
})
// Per-week cost, derived from the total the API quoted rather than hardcoded
// in two places.
const perWeek = computed(() => {
  const n = preview.value?.weeks?.length || 0
  return n && fillCost.value ? (fillCost.value / n).toFixed(2) : '0.10'
})

const peakWeek = computed(() => {
  const ws = preview.value?.weeks || []
  return ws.reduce((m, w) => (w.hours > (m?.hours ?? 0) ? w : m), null)
})
</script>

<template>
  <v-dialog v-model="open" max-width="760" scrollable>
    <v-card color="surface">
      <v-card-title class="d-flex align-center ga-2 py-3">
        <v-icon icon="mdi-chart-timeline-variant" color="primary" size="20" />
        <span class="text-body-1">
          {{ activeBlock ? 'Replace training plan' : 'Build training plan' }}
        </span>
        <v-spacer />
        <v-btn icon="mdi-close" size="x-small" variant="text" @click="open = false" />
      </v-card-title>
      <v-divider />

      <v-card-text class="py-4">
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4">
          {{ error }}
        </v-alert>

        <v-alert
          v-if="!hasTarget"
          type="info" variant="tonal" density="compact" class="text-caption"
        >
          Nothing with a date yet. A plan is the stretch between today and
          something you are training for, so add an event, or a goal with a
          sport and a target date, then come back and build the plan.
        </v-alert>

        <template v-else>
          <p class="text-caption text-medium-emphasis mb-3">
            The plan runs from this week to the last date that matters most,
            up to six months ahead. It builds toward each event and goal that
            leads on the way, eases into it, and recovers from a race before
            building again. Without a plan, every week you generate is a
            maintenance week.
          </p>

          <v-select
            v-model="eventId" :items="targets" label="Plan up to"
            density="compact" variant="outlined" hide-details class="mb-3"
          />

          <v-text-field
            v-model.number="peakHours" type="number" min="1" max="30" step="0.5"
            label="Peak weekly hours (optional)"
            placeholder="leave empty to let the planner choose"
            density="compact" variant="outlined" hide-details class="mb-1"
          />
          <p class="text-caption text-disabled mb-4">
            The biggest week of the plan. Left empty it is derived from your
            recent and typical volume, capped at what the weeks left can safely
            reach. Set it and the plan is designed to peak at exactly that.
            <template v-if="recommendedPeak">
              Recommended for this race:
              <a href="#" @click.prevent="peakHours = recommendedPeak">{{ recommendedPeak }} h</a>.
            </template>
          </p>

          <v-textarea
            v-model="intent" label="Plan focus (optional)"
            placeholder="e.g. get much faster on the bike for the triathlons"
            rows="2" auto-grow density="compact" variant="outlined"
            :counter="MAX_INTENT" :error="intentTooLong" class="mb-1"
          />
          <p class="text-caption text-disabled mb-4">
            In your own words. It decides which workouts are picked and how
            they are written, every week of the plan.
            <template v-if="byModel">The weeks below are designed around it too.</template>
            <template v-else>
              The hours for each sport come from your events, goals and general mix.
            </template>
            You can change it later without replacing the plan.
          </p>

          <v-btn
            v-if="peakChanged && !loading"
            size="small" variant="tonal" class="mb-3" prepend-icon="mdi-refresh"
            :disabled="intentTooLong"
            @click="load"
          >Redesign the plan</v-btn>

          <div v-if="loading" class="d-flex flex-column align-center py-6 ga-2">
            <v-progress-circular indeterminate size="28" />
            <span class="text-caption text-medium-emphasis">
              Designing the plan — this can take a couple of minutes.
            </span>
            <span class="text-caption text-disabled text-center">
              Safe to close: it keeps going on the server and will be here when
              you come back.
            </span>
          </div>

          <template v-else-if="preview">
            <v-divider class="mb-3" />
            <div class="d-flex align-center ga-3 mb-3 text-caption text-medium-emphasis">
              <span class="text-body-2">{{ preview.name }}</span>
              <v-spacer />
              <span>{{ preview.weeks.length }} weeks</span>
              <span v-if="peakWeek">peak {{ peakWeek.hours }} h</span>
            </div>

            <PlanCheck v-if="candidate && !peakChanged" compact :candidate="candidate" />

            <WarningList
              v-if="preview.warnings?.length" :warnings="preview.warnings" class="mb-3"
            />

            <div v-if="stages.length" class="text-caption text-medium-emphasis mb-2">
              <template v-for="(s, i) in stages" :key="s.key">
                <span v-if="i"> → </span>{{ s.name }} ({{ s.weeks }} wk)
              </template>
            </div>

            <div class="weeks mb-3">
              <div
                v-for="w in preview.weeks" :key="w.week_start"
                class="wk" :class="{ recovery: w.recovery }"
              >
                <span class="text-caption text-disabled mono idx">{{ w.index }}</span>
                <span class="text-caption mono date">{{ w.week_start.slice(5) }}</span>
                <v-chip size="x-small" variant="tonal" :color="phaseColor[w.phase] || 'secondary'">
                  {{ w.phase }}
                </v-chip>
                <span class="text-caption mono hrs">{{ w.hours }}h</span>
                <!-- The bar makes the ramp legible at a glance; the numbers
                     alone do not show that a peak is actually a peak. -->
                <span class="bar">
                  <span
                    class="fill"
                    :style="{ width: `${(w.hours / (peakWeek?.hours || 1)) * 100}%` }"
                  />
                </span>
                <span class="text-caption text-disabled focus">
                  {{ w.recovery && w.phase !== 'recovery' ? 'recovery' : w.focus }}
                  <template v-if="w.tests?.length"> · test: {{ w.tests.map(testName).join(', ') }}</template>
                </span>
              </div>
            </div>

            <v-alert
              v-if="activeBlock"
              type="warning" variant="tonal" density="compact" class="text-caption mb-3"
            >
              This replaces <strong>{{ activeBlock.name }}</strong>. Planned
              sessions in the future are cleared; anything already completed is
              kept as history.
            </v-alert>
            <v-alert
              v-else
              type="info" variant="tonal" density="compact" class="text-caption mb-3"
            >
              Saving the plan does not write any sessions, and costs nothing.
              Generate this week from the schedule; after that, each week is
              written for you on the Friday before it, unless you turn that off
              in Planning preferences.
              <template v-if="fillCost">
                Each generated week costs roughly
                ${{ perWeek }}, so filling all
                {{ preview.weeks.length }} would be about
                <strong>${{ fillCost.toFixed(2) }}</strong>.
              </template>
            </v-alert>

            <v-text-field
              v-if="activeBlock"
              v-model="reason" label="Why replace it? (optional)"
              density="compact" variant="outlined" hide-details
            />
          </template>
        </template>
      </v-card-text>

      <v-divider />
      <v-card-actions class="py-2 flex-wrap ga-1">
        <v-spacer />
        <v-btn size="small" variant="text" :disabled="saving" @click="open = false">
          {{ loading ? 'Close' : 'Cancel' }}
        </v-btn>
        <v-btn
          size="small" variant="flat" color="primary"
          :loading="saving" :disabled="!preview || loading || peakChanged || intentTooLong" @click="commit"
        >{{ activeBlock ? 'Replace plan' : 'Save plan' }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.weeks { display: flex; flex-direction: column; gap: 3px; }
.wk {
  display: grid;
  grid-template-columns: 20px 42px 62px 40px minmax(40px, 1fr) minmax(0, 1.4fr);
  align-items: center;
  gap: 8px;
  padding: 3px 6px;
  border-radius: 4px;
  background: rgba(255, 255, 255, 0.02);
}
.wk.recovery { opacity: 0.65; }
.idx, .date, .hrs { text-align: right; }
.bar {
  height: 5px;
  border-radius: 3px;
  background: rgba(255, 255, 255, 0.07);
  overflow: hidden;
}
.fill {
  display: block;
  height: 100%;
  background: rgb(var(--v-theme-primary));
}
.focus { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

/* On a phone the focus text and the bar both lose; the numbers are what
   matter, so the row collapses to those. */
@media (max-width: 620px) {
  .wk { grid-template-columns: 18px 40px 58px 38px minmax(30px, 1fr); }
  .focus { display: none; }
}
</style>
