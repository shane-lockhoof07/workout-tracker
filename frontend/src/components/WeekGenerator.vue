<script setup>
import { ref, computed, watch } from 'vue'
import { api, waitForJob } from '../lib/api'
import { sport, mins, distance, dateLabel } from '../lib/format'
import { parseSteps, proseToSteps } from '../lib/steps'
import WarningList from './WarningList.vue'
import PlanCheck from './PlanCheck.vue'

// Generating a week, as a conversation rather than a button.
//
// The button that preceded this wrote a week and saved it in one step. Two
// things were wrong with that: the athlete could not see what the model was
// told, so a week built on a stale assumption looked like the model being
// wrong; and the only way to change the result was to regenerate and hope,
// which cost another call and discarded the parts that were fine.
//
// Three steps instead — see what is being sent, read what came back, ask for
// changes — and nothing is written until the last one.

const props = defineProps({
  modelValue: { type: Boolean, default: false },
  weekStart: { type: String, required: true },
  existingCount: { type: Number, default: 0 },
})
const emit = defineEmits(['update:modelValue', 'generated'])

const open = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
})

// brief -> proposal -> saved
const step = ref('brief')
const loading = ref(false)
const error = ref('')
const preview = ref(null)
const proposal = ref(null)
const request = ref('')
// What was asked for on the last round, shown above the proposal so the
// athlete can see which request produced this week.
const lastRequest = ref('')
// What the planner understood from the request, to agree to before the week
// is written: { understood, adjust, reply, question }.
const understood = ref(null)
const reading = ref(false)
const showRaw = ref(false)
// Replies to the planner's questions, keyed by question id. Sent back with
// the next round, paired with the question text, so the model sees exactly
// what it asked and what was said.
const answers = ref({})

// The planner asks only when an answer would change the shape of the week.
// With sessions, the week is its best guess and answering refines it; with
// none, it needs the answer before it can write anything sensible.
const questions = computed(() => proposal.value?.questions || [])
const asking = computed(() => !!proposal.value && !proposal.value.sessions?.length
  && questions.value.length > 0)
const answered = computed(() => questions.value
  .map(q => ({ question: q.question, answer: (answers.value[q.id] || '').trim() }))
  .filter(a => a.answer))
const canRevise = computed(() => !!request.value.trim() || answered.value.length > 0)

const EXAMPLES = [
  'Fewer swims, more bikes',
  'Keep Saturday free',
  'Go easier this week',
  'More time on the trainer',
]

// The job behind the current proposal. A proposal runs on the server as a
// job, so closing the dialog — or the tab, or putting the phone down — does
// not lose it: reopening finds it by week, still running or finished.
const jobId = ref(null)
const jobUser = ref(null)
// Set when a proposal was picked up from an earlier visit rather than just
// generated, so the athlete knows why it is already there.
const resumed = ref(false)
let waiting = null

// The proposal graded as if saved: does the block still add up with this week
// in it — long sessions on track, enough swims, a brick?
const candidate = computed(() => (proposal.value?.sessions?.length
  ? { week_start: props.weekStart, sessions: proposal.value.sessions }
  : null))

const RESUME_WITHIN_MS = 24 * 3600 * 1000

watch(open, async (v) => {
  if (!v) {
    // Stop polling; the job carries on without us.
    waiting?.abort()
    return
  }
  step.value = 'brief'
  error.value = ''
  proposal.value = null
  request.value = ''
  lastRequest.value = ''
  answers.value = {}
  resumed.value = false
  understood.value = null
  jobId.value = null
  preview.value = null
  await Promise.all([loadPreview(), resume()])
})

async function loadPreview() {
  try {
    preview.value = await api.previewWeek(props.weekStart)
  } catch (e) {
    error.value = e.response?.data?.error || 'Could not read this week’s context.'
  }
}

// Pick up a proposal from an earlier visit: one still being written, or one
// finished but never saved or dismissed.
async function resume() {
  let job
  try {
    job = await api.latestJob('week', props.weekStart)
  } catch {
    return // nothing to resume is the common case; never block the dialog
  }
  if (!job || job.acknowledged) return
  const age = Date.now() - new Date(job.created_at).getTime()
  if (age > RESUME_WITHIN_MS) return
  if (job.status !== 'running' && job.status !== 'done') return
  if (job.status === 'done' && !job.result?.sessions?.length
    && !job.result?.questions?.length) return
  lastRequest.value = job.request?.context || ''
  resumed.value = true
  await follow(job)
}

// Wait for a job and show its result.
async function follow(job) {
  jobId.value = job.id
  jobUser.value = job.user_id
  step.value = 'proposal'
  loading.value = true
  error.value = ''
  waiting?.abort()
  const ctl = new AbortController()
  waiting = ctl
  try {
    proposal.value = await waitForJob(job.id, { user: job.user_id, signal: ctl.signal })
  } catch (e) {
    if (e.name === 'AbortError') return
    error.value = e.response?.data?.error || 'The week could not be generated.'
    if (!proposal.value) step.value = 'brief'
  } finally {
    if (waiting === ctl) loading.value = false
  }
}

// Generate, or refine what was already proposed. The same call either way:
// sending the current proposal back is what makes it a revision rather than
// a fresh week, so untouched sessions survive.
//
// With a request, what the planner understood is shown first, and the week is
// written once the athlete agrees.
async function start() {
  if (!request.value.trim() && !answered.value.length) return propose()
  reading.value = true
  error.value = ''
  try {
    const current = proposal.value?.sessions?.length ? proposal.value.sessions : null
    const res = await api.readWeekRequest(
      props.weekStart, request.value.trim(), current, answered.value,
    )
    if (res.confirm) {
      understood.value = res
      return
    }
  } catch {
    // Not being able to show it is no reason not to write the week.
  } finally {
    reading.value = false
  }
  await propose()
}

async function propose(adjust = null) {
  understood.value = null
  loading.value = true
  error.value = ''
  resumed.value = false
  const replies = answered.value
  lastRequest.value = [
    request.value.trim(),
    ...replies.map(a => `${a.question} — ${a.answer}`),
  ].filter(Boolean).join('\n')
  try {
    // A week that came back as questions only has nothing to revise: the
    // next round writes it fresh, with the answers.
    const current = proposal.value?.sessions?.length ? proposal.value.sessions : null
    const job = await api.startProposeWeek(
      props.weekStart, request.value.trim(), current, replies, adjust,
    )
    request.value = ''
    answers.value = {}
    await follow(job)
  } catch (e) {
    error.value = e.response?.data?.error || 'The week could not be generated.'
    loading.value = false
  }
}

async function save() {
  loading.value = true
  error.value = ''
  try {
    const res = await api.commitWeek(
      props.weekStart, proposal.value.sessions, proposal.value.summary,
    )
    // Saved: do not offer this proposal again next time the dialog opens.
    if (jobId.value) api.ackJob(jobId.value, jobUser.value).catch(() => {})
    emit('generated', res)
    open.value = false
  } catch (e) {
    error.value = e.response?.data?.error || 'Could not save the week.'
  } finally {
    loading.value = false
  }
}

// Throw a proposal away so it is not offered on the next open.
function discard() {
  if (jobId.value) api.ackJob(jobId.value, jobUser.value).catch(() => {})
  jobId.value = null
  proposal.value = null
  resumed.value = false
  lastRequest.value = ''
  answers.value = {}
  step.value = 'brief'
}

function pick(q, option) {
  answers.value = { ...answers.value, [q.id]: answers.value[q.id] === option ? '' : option }
}

const byDay = computed(() => {
  const days = {}
  for (const s of proposal.value?.sessions || []) {
    (days[s.date] ||= []).push(s)
  }
  return Object.entries(days).sort(([a], [b]) => a.localeCompare(b))
})

const totalHours = computed(() => {
  const m = (proposal.value?.sessions || []).reduce((t, s) => t + (s.duration_min || 0), 0)
  return (m / 60).toFixed(1)
})

// Same treatment as the calendar card: structured descriptions parse
// directly, and a prose one is split for display so a proposal reads the same
// way the saved week will.
function describe(s) {
  const parsed = parseSteps(s.description)
  if (parsed.structured) return parsed
  const derived = proseToSteps(s.description)
  return derived && derived.steps?.length ? derived : parsed
}

const scorePct = computed(() => Math.round((proposal.value?.quality_score ?? 0) * 100))
const scoreColor = computed(() =>
  scorePct.value >= 95 ? 'success' : scorePct.value >= 70 ? 'warning' : 'error',
)
</script>

<template>
  <v-dialog v-model="open" max-width="820" scrollable>
    <v-card color="surface">
      <v-card-title class="d-flex align-center ga-2 py-3">
        <v-icon icon="mdi-calendar-edit" color="primary" size="20" />
        <span class="text-body-1">
          {{ step === 'brief' ? 'Generate week' : 'Proposed week' }}
        </span>
        <span class="text-caption text-medium-emphasis">
          week of {{ dateLabel(weekStart) }}
        </span>
        <v-spacer />
        <v-btn icon="mdi-close" size="x-small" variant="text" @click="open = false" />
      </v-card-title>
      <v-divider />

      <v-card-text class="py-4">
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4">
          {{ error }}
        </v-alert>

        <!-- Step 1: what the model is being told. -->
        <template v-if="step === 'brief'">
          <div v-if="!preview && !error" class="d-flex justify-center py-8">
            <v-progress-circular indeterminate size="28" />
          </div>

          <template v-else-if="preview">
            <p class="text-caption text-medium-emphasis mb-3">
              This is what the planner will be told about your week. If something
              here is wrong, fix it first — the plan can only be as good as this.
            </p>

            <v-table density="compact" class="mb-4 context-table">
              <tbody>
                <tr v-for="f in preview.facts" :key="f.label">
                  <td class="text-caption text-medium-emphasis" style="width: 40%">
                    {{ f.label }}
                  </td>
                  <td class="text-caption">{{ f.value }}</td>
                </tr>
              </tbody>
            </v-table>

            <!-- What is actually at risk, which is not the whole week when
                 the week is already underway: completed sessions and days that
                 have passed are kept, and saying otherwise is alarming. -->
            <v-alert
              v-if="preview.would_replace > 0"
              type="info" variant="tonal" density="compact" class="mb-4 text-caption"
            >
              {{ preview.would_replace }} planned session(s) will be replaced.
              <template v-if="preview.completed_kept">
                {{ preview.completed_kept }} already completed or on a day that
                has passed {{ preview.completed_kept === 1 ? 'is' : 'are' }}
                kept — that is your training history.
              </template>
            </v-alert>
            <v-alert
              v-else-if="existingCount"
              type="info" variant="tonal" density="compact" class="mb-4 text-caption"
            >
              Nothing will be replaced — every session this week is either done
              or on a day that has already passed.
            </v-alert>

            <div class="text-caption text-medium-emphasis mb-1">
              Anything you want different this week?
            </div>
            <v-textarea
              v-model="request"
              placeholder="e.g. fewer swims and more bikes"
              rows="2" auto-grow density="compact" variant="outlined"
              hide-details class="mb-2"
            />
            <div class="d-flex flex-wrap ga-1 mb-4">
              <v-chip
                v-for="ex in EXAMPLES" :key="ex"
                size="x-small" variant="tonal" link
                @click="request = request ? `${request}, ${ex.toLowerCase()}` : ex"
              >{{ ex }}</v-chip>
            </div>

            <!-- The assembled brief, for anyone who wants to check the
                 summary above against what is actually sent. -->
            <v-btn
              size="x-small" variant="text"
              :prepend-icon="showRaw ? 'mdi-chevron-up' : 'mdi-chevron-down'"
              @click="showRaw = !showRaw"
            >{{ showRaw ? 'Hide' : 'Show' }} what gets sent</v-btn>
            <v-expand-transition>
              <pre v-if="showRaw" class="raw-brief">{{ JSON.stringify(preview.brief, null, 2) }}</pre>
            </v-expand-transition>
          </template>
        </template>

        <!-- Step 2: what came back. Nothing is saved yet. -->
        <template v-else>
          <div v-if="loading" class="d-flex flex-column align-center py-8 ga-3">
            <v-progress-circular indeterminate size="28" />
            <span class="text-caption text-medium-emphasis">
              Writing the week — this takes up to a minute.
            </span>
            <span class="text-caption text-disabled text-center">
              Safe to close: it keeps going on the server, and the week will be
              here when you open this again.
            </span>
          </div>

          <template v-else-if="proposal">
            <div
              v-if="!asking"
              class="d-flex align-center ga-3 mb-3 text-caption text-medium-emphasis"
            >
              <span>{{ proposal.sessions.length }} sessions</span>
              <span>{{ totalHours }} h</span>
              <v-chip size="x-small" variant="tonal" :color="scoreColor">
                {{ scorePct }}% fit
              </v-chip>
              <v-chip v-if="proposal.stubbed" size="x-small" variant="tonal" color="warning">
                built-in generator
              </v-chip>
              <v-spacer />
              <span v-if="proposal.cost_usd">${{ proposal.cost_usd.toFixed(4) }}</span>
            </div>

            <!-- The fallback keeps the app working when the planner is
                 down, but a silent fallback is worse than a failure: the week
                 comes back as "ruck 34 min" with nothing to explain why. -->
            <v-alert
              v-if="proposal.stubbed"
              type="warning" variant="tonal" density="compact"
              class="mb-3 text-caption"
            >
              <strong>Written by the built-in generator, not a model.</strong>
              These sessions are shaped from your recent volume rather than
              planned — expect "run 23 min", not a written session.
              <div v-if="proposal.stub_reason" class="mt-1 text-disabled">
                {{ proposal.stub_reason }}
              </div>
            </v-alert>

            <PlanCheck v-if="candidate && !loading" compact :candidate="candidate" />

            <v-alert
              v-if="resumed"
              variant="tonal" density="compact" color="info" class="mb-3 text-caption"
              icon="mdi-history"
            >Picked up from earlier — this week has not been saved yet.</v-alert>

            <v-alert
              v-if="lastRequest"
              variant="tonal" density="compact" class="mb-3 text-caption"
              icon="mdi-comment-quote-outline"
            ><span style="white-space: pre-line">You asked for: {{ lastRequest }}</span></v-alert>

            <p v-if="proposal.summary" class="text-body-2 mb-4">{{ proposal.summary }}</p>

            <!-- The planner's questions. Asked only when an answer changes the
                 shape of the week; tap an option or type, then send. -->
            <v-card
              v-if="questions.length" variant="tonal" color="primary"
              class="mb-4 pa-3"
            >
              <div class="text-caption font-weight-medium mb-2 d-flex align-center ga-1">
                <v-icon icon="mdi-help-circle-outline" size="16" />
                {{ asking
                  ? 'The planner needs to know this before it can write your week'
                  : 'The planner made some assumptions — answer to refine the week' }}
              </div>
              <div v-for="q in questions" :key="q.id" class="mb-3">
                <div class="text-body-2">{{ q.question }}</div>
                <div v-if="q.why" class="text-caption text-medium-emphasis">{{ q.why }}</div>
                <div v-if="q.options?.length" class="d-flex flex-wrap ga-1 mt-1">
                  <v-chip
                    v-for="o in q.options" :key="o" size="small" link
                    :variant="answers[q.id] === o ? 'flat' : 'outlined'"
                    :color="answers[q.id] === o ? 'primary' : undefined"
                    @click="pick(q, o)"
                  >{{ o }}</v-chip>
                </div>
                <v-text-field
                  v-model="answers[q.id]"
                  :placeholder="q.options?.length ? 'or type your own answer' : 'Your answer'"
                  density="compact" variant="outlined" hide-details class="mt-1"
                  bg-color="surface"
                />
              </div>
            </v-card>

            <ul v-if="proposal.notes?.length && !proposal.stubbed" class="notes mb-4">
              <li v-for="(n, i) in proposal.notes" :key="i" class="text-caption text-medium-emphasis">
                {{ n }}
              </li>
            </ul>

            <WarningList
              v-if="proposal.warnings?.length"
              :warnings="proposal.warnings" class="mb-4"
            />

            <div v-for="[date, sessions] in byDay" :key="date" class="mb-3">
              <div class="text-caption text-medium-emphasis mb-1">
                {{ dateLabel(date) }}
              </div>
              <v-card
                v-for="(s, i) in sessions" :key="i"
                variant="tonal" class="mb-1 pa-2"
              >
                <div class="d-flex align-center ga-2">
                  <v-icon :icon="sport(s.sport).icon" size="16" />
                  <span class="text-body-2">{{ s.title }}</span>
                  <v-chip v-if="s.key" size="x-small" variant="tonal" color="primary">key</v-chip>
                  <v-spacer />
                  <span class="text-caption text-medium-emphasis">
                    {{ s.start_time }} · {{ mins(s.duration_min) }}
                    <template v-if="s.distance_m">· {{ distance(s.distance_m, s.sport) }}</template>
                  </span>
                </div>
                <div v-if="describe(s).steps.length" class="mt-1">
                  <ul class="steps">
                    <li v-for="(st, j) in describe(s).steps" :key="j" class="text-caption">
                      {{ st.text }}
                      <ul v-if="st.detail.length" class="detail">
                        <li
                          v-for="(d, k) in st.detail" :key="k"
                          class="text-caption text-disabled"
                        >{{ d }}</li>
                      </ul>
                    </li>
                  </ul>
                  <p
                    v-if="describe(s).note"
                    class="text-caption text-disabled font-italic mt-1 mb-0"
                  >{{ describe(s).note }}</p>
                </div>
              </v-card>
            </div>

            <v-divider v-if="!asking" class="my-4" />

            <div class="text-caption text-medium-emphasis mb-1">
              <template v-if="asking">Anything else the planner should know?</template>
              <template v-else>
                Want something changed? Ask, and the week is revised rather than
                rewritten — anything you don’t mention stays put.
              </template>
            </div>
            <v-textarea
              v-model="request"
              placeholder="e.g. move the long ride to Sunday"
              rows="2" auto-grow density="compact" variant="outlined" hide-details
            />
          </template>
        </template>

        <!-- Read back before it is acted on: a misread request is a line to
             correct here, rather than a wrong week. -->
        <v-card v-if="understood" variant="tonal" color="primary" class="mt-4 pa-3">
          <div class="text-caption font-weight-medium mb-1">
            {{ understood.understood?.length
              ? 'This is what I understood' : 'I found nothing to change in that' }}
          </div>
          <div v-for="u in understood.understood" :key="u" class="d-flex align-center ga-2 py-1">
            <v-icon icon="mdi-check" size="14" />
            <span class="text-body-2">{{ u }}</span>
          </div>
          <div v-if="understood.question || understood.reply" class="text-body-2">
            {{ understood.question || understood.reply }}
          </div>
          <div class="d-flex ga-2 mt-2">
            <v-btn size="small" variant="flat" color="primary" @click="propose(understood.adjust)">
              {{ understood.understood?.length ? 'That’s right, write the week' : 'Write the week anyway' }}
            </v-btn>
            <v-btn size="small" variant="text" @click="understood = null">Change my request</v-btn>
          </div>
        </v-card>
      </v-card-text>

      <v-divider />
      <v-card-actions class="py-2">
        <v-btn
          v-if="step === 'proposal' && proposal"
          size="small" variant="text" :disabled="loading"
          @click="discard"
        >Discard</v-btn>
        <v-spacer />
        <!-- Closing never loses a running proposal, so it is never disabled. -->
        <v-btn size="small" variant="text" @click="open = false">
          {{ loading ? 'Close' : 'Cancel' }}
        </v-btn>

        <template v-if="step === 'brief'">
          <v-btn
            size="small" variant="flat" color="primary"
            :loading="loading || reading" :disabled="!preview || !!understood"
            @click="start"
          >Generate</v-btn>
        </template>
        <template v-else>
          <v-btn
            size="small" :variant="asking ? 'flat' : 'tonal'"
            :color="asking ? 'primary' : undefined" :loading="loading || reading"
            :disabled="!canRevise || !!understood" @click="start"
          >{{ asking ? 'Answer & write week' : answered.length ? 'Answer & revise' : 'Revise' }}</v-btn>
          <v-btn
            v-if="!asking"
            size="small" variant="flat" color="primary"
            :loading="loading" :disabled="!proposal?.sessions?.length" @click="save"
          >Save to calendar</v-btn>
        </template>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.context-table :deep(td) { border-bottom: none; padding: 2px 8px; }
.raw-brief {
  font-size: 10px;
  line-height: 1.4;
  max-height: 320px;
  overflow: auto;
  background: rgba(var(--v-theme-on-surface), 0.04);
  border-radius: 4px;
  padding: 8px;
  margin-top: 8px;
  white-space: pre-wrap;
  word-break: break-word;
}
.steps, .detail { list-style: none; padding-left: 0; margin: 0; }
.steps > li { line-height: 1.5; }
.steps > li::before { content: '· '; opacity: 0.5; }
.detail { padding-left: 14px; }
.detail > li::before { content: '– '; opacity: 0.5; }
.notes { padding-left: 16px; margin: 0; }
</style>
