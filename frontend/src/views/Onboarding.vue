<script setup>
import { ref, computed, watch, nextTick, onMounted, onBeforeUnmount } from 'vue'
import { useRouter } from 'vue-router'
import { api, currentUser, users } from '../lib/api'
import { sport, mins, dateLabel } from '../lib/format'
import EventEditor from '../components/EventEditor.vue'
import GarminStatus from '../components/GarminStatus.vue'

// First-run setup, per user.
//
// Three steps, in the order the data actually depends on: history first, then
// what you're aiming at, then a plan. The planning step is a conversation
// rather than a form because it starts from what the history already shows —
// asking someone to type their weekly volume when we can see it is wasted
// effort, and gets a worse answer.
const router = useRouter()

const state = ref(null)
const loading = ref(false)
const showEvent = ref(false)

// Conversation state for the planning step.
const messages = ref([])
const input = ref('')
const busy = ref(false)
const proposal = ref(null)
const observations = ref([])
const questions = ref([])
const scroller = ref(null)
const applying = ref(false)

async function loadState() {
  loading.value = true
  try { state.value = await api.onboardingState() }
  finally { loading.value = false }
}
onMounted(loadState)
watch(currentUser, () => {
  // Setup is per-user, so switching resets the conversation with it.
  messages.value = []
  proposal.value = null
  observations.value = []
  questions.value = []
  loadState()
})

const userName = computed(
  () => users.value.find(u => u.id === currentUser.value)?.name || 'you'
)

const steps = computed(() => state.value?.steps || [])
const current = computed(() => state.value?.current_step || 'garmin')
const complete = computed(() => state.value?.complete)

function stepState(id) {
  const s = steps.value.find(x => x.id === id)
  if (!s) return 'pending'
  if (s.done) return 'done'
  return id === current.value ? 'active' : 'pending'
}

// --- planning conversation ---------------------------------------------
async function startPlanning(seed = '') {
  busy.value = true
  try {
    const res = await api.onboardingChat(seed, messages.value)
    handleTurn(seed, res)
  } finally { busy.value = false }
}

function handleTurn(sent, res) {
  if (sent) messages.value.push({ role: 'user', text: sent })
  messages.value.push({ role: 'assistant', text: res.reply })
  observations.value = res.observations || observations.value
  questions.value = res.questions || []
  if (res.phase === 'ready' && res.sessions?.length) {
    // The block must come along. Without it, /onboarding/complete has nothing
    // to save and the background fill never starts — so a thirteen-week block
    // the model just designed produced exactly one week on the calendar.
    proposal.value = {
      sessions: res.sessions,
      summary: res.plan_summary,
      block: res.block,
      preferences: res.preferences,
    }
  }
  scroll()
}

async function send(text) {
  const msg = (text ?? input.value).trim()
  if (!msg || busy.value) return
  input.value = ''
  busy.value = true
  try {
    const res = await api.onboardingChat(msg, messages.value)
    handleTurn(msg, res)
  } finally { busy.value = false }
}

// Add a suggested answer to the box rather than sending it.
//
// Clicking used to submit immediately, which works for a single question and
// fails for three: answering the first ended the turn and the rest were
// dropped. Composing lets several be answered in one reply, and leaves the
// wording editable — "2-4 days out" is usually the start of an answer, not
// the whole of it.
function appendAnswer(text) {
  const cur = input.value.trim()
  input.value = cur ? `${cur}; ${text}` : text
  nextTick(() => {
    const el = document.querySelector('.onboard-input textarea')
    if (el) el.focus()
  })
}

function scroll() {
  nextTick(() => {
    const el = scroller.value
    if (!el) return
    // Scroll so the user's own message sits at the top, with the reply
    // below it. Jumping to the absolute bottom lands the reader inside the
    // middle of a four-paragraph answer, with what they asked scrolled out of
    // sight above — which reads as the message having disappeared.
    const mine = el.querySelectorAll('.turn.from-user')
    const last = mine[mine.length - 1]
    if (last) {
      el.scrollTop = last.offsetTop - el.offsetTop
    } else {
      el.scrollTop = el.scrollHeight
    }
  })
}

// Progress of the background fill that follows accepting a plan.
const filling = ref(null)
let fillPoll = null

async function acceptPlan() {
  applying.value = true
  try {
    const res = await api.onboardingComplete(
      proposal.value.sessions, proposal.value.summary, proposal.value.block,
      proposal.value.preferences)
    await loadState()
    proposal.value = null

    // Week one is saved. The rest of the block generates in the background,
    // so show that rather than dropping onto a schedule that fills in
    // silently over the next few minutes.
    if (res.filling?.started) {
      filling.value = { done: 0, total: res.filling.weeks, running: true }
      pollFill()
      return
    }
    router.push('/schedule')
  } finally { applying.value = false }
}

function pollFill() {
  clearInterval(fillPoll)
  fillPoll = setInterval(async () => {
    try {
      const st = await api.fillStatus()
      filling.value = {
        done: st.weeks_done || 0,
        total: st.weeks_total || filling.value?.total || 0,
        running: st.running,
        error: st.error,
      }
      if (!st.running) {
        clearInterval(fillPoll)
        fillPoll = null
      }
    } catch {
      clearInterval(fillPoll)
      fillPoll = null
    }
  }, 3000)
}

onBeforeUnmount(() => clearInterval(fillPoll))

// Bar height for the block preview, scaled to the biggest week.
function barHeight(hours) {
  const weeks = proposal.value?.block?.weeks || []
  const peak = Math.max(...weeks.map(w => w.hours || 0), 1)
  return `${Math.max(6, Math.round((hours / peak) * 34))}px`
}

const byDay = computed(() => {
  const m = {}
  for (const s of proposal.value?.sessions || []) (m[s.date] ||= []).push(s)
  return Object.entries(m).sort(([a], [b]) => a.localeCompare(b))
})

const planHours = computed(() => {
  const total = (proposal.value?.sessions || [])
    .reduce((t, s) => t + s.duration_min, 0)
  return (total / 60).toFixed(1)
})
</script>

<template>
  <div class="pa-4 wrap">
    <div class="mb-5">
      <div class="text-h6 mb-1">Set up {{ userName }}'s training</div>
      <p class="text-body-2 text-medium-emphasis mb-0">
        Three steps. Each one makes the next better, so they're worth doing in
        order — but nothing here is permanent and you can change all of it later.
      </p>
    </div>

    <!-- After accepting: the block is being written week by week. Shown
         instead of navigating away, so the athlete knows the empty weeks are
         filling rather than missing. -->
    <v-card v-if="filling" flat color="surface" border class="mb-4">
      <v-card-text>
        <div class="d-flex align-center ga-2 mb-2">
          <v-icon
            :icon="filling.running ? 'mdi-progress-clock' : 'mdi-check-circle-outline'"
            :color="filling.running ? 'info' : 'success'" size="18"
          />
          <span class="text-body-2 font-weight-medium">
            {{ filling.running ? 'Writing your plan' : 'Plan ready' }}
          </span>
          <v-spacer />
          <span class="text-caption mono text-medium-emphasis">
            {{ filling.done }} / {{ filling.total }} weeks
          </span>
        </div>
        <v-progress-linear
          :model-value="filling.total ? (filling.done / filling.total) * 100 : 0"
          :indeterminate="filling.running && !filling.done"
          :color="filling.running ? 'info' : 'success'"
          height="4" rounded
        />
        <p class="text-caption text-medium-emphasis mt-2 mb-0">
          <template v-if="filling.running">
            Week one is already on your calendar — you can start now. The rest
            of the block is being written and will appear as it goes.
          </template>
          <template v-else-if="filling.error">
            Some weeks could not be generated: {{ filling.error }}. The ones
            that succeeded are on your calendar; use Generate week for the rest.
          </template>
          <template v-else>
            Every week is on your calendar.
          </template>
        </p>
        <div class="d-flex ga-2 mt-3">
          <v-btn
            size="small" :variant="filling.running ? 'tonal' : 'flat'"
            color="primary" @click="router.push('/schedule')"
          >Go to the schedule</v-btn>
        </div>
      </v-card-text>
    </v-card>

    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-3" />

    <v-alert
      v-if="complete" type="success" variant="tonal" density="compact" class="mb-4"
    >
      Setup is done. This page stays available if you want to revisit anything.
    </v-alert>

    <!-- Step 1: Garmin -->
    <v-card
      flat color="surface" border class="mb-3 step"
      :class="stepState('garmin')"
    >
      <v-card-text>
        <div class="d-flex align-start ga-3">
          <div class="num" :class="stepState('garmin')">
            <v-icon v-if="stepState('garmin') === 'done'" icon="mdi-check" size="16" />
            <span v-else>1</span>
          </div>
          <div class="flex-grow-1">
            <div class="text-body-1 font-weight-medium">Connect Garmin</div>
            <p class="text-caption text-medium-emphasis mb-2">
              Everything else is built on what you've actually been doing. Without
              history the first plan is a guess, and readiness can't be scored at all.
            </p>

            <div v-if="stepState('garmin') === 'done'" class="text-caption text-success">
              <v-icon icon="mdi-check-circle-outline" size="14" />
              {{ state.activities }} activities imported
              <span v-if="state.recent_activities">
                · {{ state.recent_activities }} in the last 8 weeks
              </span>
            </div>
            <template v-else>
              <!-- Connected but empty is its own state, and the commonest one:
                   the button goes green the moment you log in, which reads as
                   "done" when the sync has not run yet. -->
              <v-alert
                v-if="state?.garmin_connected" type="warning" variant="tonal"
                density="compact" class="text-caption mb-2"
              >
                Connected, but no activities have synced yet. Open Garmin below
                and run <strong>Last 90 days</strong> or start a backfill.
              </v-alert>
              <div class="d-flex align-center ga-2">
                <GarminStatus />
                <v-btn
                  size="small" variant="text"
                  prepend-icon="mdi-refresh" @click="loadState"
                >Check again</v-btn>
              </div>
              <p v-if="!state?.garmin_connected" class="text-caption text-disabled mt-2 mb-0">
                Connect, then run a sync or backfill, then check again.
              </p>
            </template>
          </div>
        </div>
      </v-card-text>
    </v-card>

    <!-- Step 2: Events -->
    <v-card
      flat color="surface" border class="mb-3 step"
      :class="stepState('events')"
    >
      <v-card-text>
        <div class="d-flex align-start ga-3">
          <div class="num" :class="stepState('events')">
            <v-icon v-if="stepState('events') === 'done'" icon="mdi-check" size="16" />
            <span v-else>2</span>
          </div>
          <div class="flex-grow-1">
            <div class="text-body-1 font-weight-medium">What are you training for?</div>
            <p class="text-caption text-medium-emphasis mb-2">
              A race, a hunt, a target you want to hit. Readiness scoring and
              finish-time predictions need something to aim at — and the plan
              changes depending on what it is.
            </p>

            <div v-if="stepState('events') === 'done'" class="text-caption text-success mb-2">
              <v-icon icon="mdi-check-circle-outline" size="14" />
              {{ steps.find(s => s.id === 'events')?.detail }}
            </div>
            <div class="d-flex ga-2">
              <v-btn
                size="small" variant="tonal" color="primary"
                prepend-icon="mdi-plus" @click="showEvent = true"
              >Add an event</v-btn>
              <v-btn
                v-if="stepState('events') !== 'done'"
                size="small" variant="text" @click="loadState"
              >Skip for now</v-btn>
            </div>
          </div>
        </div>
      </v-card-text>
    </v-card>

    <!-- Step 3: First plan -->
    <v-card
      flat color="surface" border class="step"
      :class="stepState('plan')"
    >
      <v-card-text>
        <div class="d-flex align-start ga-3">
          <div class="num" :class="stepState('plan')">
            <v-icon v-if="stepState('plan') === 'done'" icon="mdi-check" size="16" />
            <span v-else>3</span>
          </div>
          <div class="flex-grow-1">
            <div class="text-body-1 font-weight-medium">Build your first week</div>
            <p class="text-caption text-medium-emphasis mb-3">
              A short conversation rather than a form — it already knows your
              volume and what you've been training, so it only asks what it
              can't see.
            </p>

            <div v-if="stepState('plan') === 'done'" class="text-caption text-success mb-2">
              <v-icon icon="mdi-check-circle-outline" size="14" />
              {{ steps.find(s => s.id === 'plan')?.detail }}
              <v-btn to="/schedule" size="x-small" variant="text" color="primary">
                View schedule →
              </v-btn>
            </div>

            <template v-else-if="!messages.length">
              <v-alert
                v-if="!state?.activities" type="info" variant="tonal"
                density="compact" class="text-caption mb-3"
              >
                You can do this without Garmin data, but the plan will be generic.
                Connecting first gives you something built around your actual volume.
              </v-alert>
              <v-btn
                color="primary" variant="flat" size="small"
                :loading="busy" prepend-icon="mdi-message-text-outline"
                @click="startPlanning()"
              >Start the conversation</v-btn>
            </template>

            <!-- Conversation -->
            <template v-else>
              <!-- What the history already told us -->
              <div v-if="observations.length" class="obs mb-3">
                <div class="text-caption font-weight-medium mb-1">
                  From your history
                </div>
                <div v-for="(o, i) in observations" :key="i" class="d-flex ga-1">
                  <v-icon icon="mdi-circle-small" size="14" color="secondary" />
                  <span class="text-caption text-medium-emphasis">{{ o }}</span>
                </div>
              </div>

              <div ref="scroller" class="convo mb-2">
                <div
                  v-for="(m, i) in messages" :key="i"
                  class="mb-3 turn" :class="{ 'from-user': m.role === 'user' }"
                >
                  <div v-if="m.role === 'user'" class="d-flex justify-end">
                    <div class="bubble user">{{ m.text }}</div>
                  </div>
                  <div v-else class="d-flex ga-2">
                    <v-icon icon="mdi-lightning-bolt" color="primary" size="15" class="mt-1" />
                    <div class="bubble assistant">{{ m.text }}</div>
                  </div>
                </div>
                <div v-if="busy" class="d-flex ga-2 align-center">
                  <v-progress-circular indeterminate size="13" width="2" color="primary" />
                  <span class="text-caption text-medium-emphasis">Thinking…</span>
                </div>
              </div>

              <!-- The question itself, then why it is being asked, then the
                   suggested answers. The question was previously omitted,
                   which left only a floating hint above some chips. -->
              <div v-if="questions.length && !busy" class="question mb-3">
                <!-- Say how to answer. Chips used to send immediately, so with
                     three questions on screen answering the first ended the
                     turn and the other two went unanswered. They now compose
                     into the box, and typing has always worked. -->
                <div class="text-caption text-disabled mb-2">
                  {{ questions.length > 1
                    ? 'Answer in your own words below — tap a suggestion to add it.'
                    : 'Type an answer below, or tap a suggestion.' }}
                </div>
                <div v-for="q in questions" :key="q.id" class="mb-3">
                  <div class="text-body-2 font-weight-medium mb-1">
                    {{ q.question }}
                  </div>
                  <div v-if="q.why" class="text-caption text-medium-emphasis mb-2">
                    {{ q.why }}
                  </div>
                  <div v-if="q.options?.length" class="d-flex ga-1 flex-wrap">
                    <v-chip
                      v-for="o in q.options" :key="o"
                      size="small" variant="outlined" color="primary"
                      @click="appendAnswer(o)"
                    >{{ o }}</v-chip>
                  </div>
                </div>
                <div v-if="questions.length === 1 && !questions[0].options?.length">
                  <v-btn
                    size="x-small" variant="tonal" @click="send('Nothing in particular')"
                  >Nothing in particular</v-btn>
                </div>
              </div>

              <div v-if="!proposal" class="d-flex ga-2 align-end">
                <v-textarea
                  v-model="input" rows="1" auto-grow max-rows="4"
                  class="onboard-input"
                  density="compact" variant="outlined" hide-details
                  placeholder="Type your answer…" :disabled="busy"
                  @keydown.enter.exact.prevent="send()"
                />
                <v-btn
                  icon="mdi-send" color="primary" variant="flat" size="small"
                  :disabled="!input.trim() || busy" @click="send()"
                />
              </div>

              <!-- The proposed first week -->
              <template v-if="proposal">
                <v-divider class="my-3" />
                <div class="d-flex align-center ga-2 mb-2">
                  <span class="text-body-2 font-weight-medium">Your first week</span>
                  <v-chip size="x-small" variant="tonal">{{ planHours }} h</v-chip>
                  <v-chip size="x-small" variant="tonal">
                    {{ proposal.sessions.length }} sessions
                  </v-chip>
                </div>
                <p v-if="proposal.summary" class="text-caption text-medium-emphasis mb-3">
                  {{ proposal.summary }}
                </p>

                <div v-for="[date, list] in byDay" :key="date" class="mb-2">
                  <div class="text-caption text-medium-emphasis mb-1">
                    {{ dateLabel(date) }}
                  </div>
                  <div
                    v-for="(s, i) in list" :key="i"
                    class="sess" :style="{ borderLeftColor: sport(s.sport).color }"
                  >
                    <div class="d-flex align-center ga-2">
                      <v-icon :icon="sport(s.sport).icon" :color="sport(s.sport).color" size="14" />
                      <span class="text-caption font-weight-medium flex-grow-1">
                        {{ s.title }}
                      </span>
                      <v-icon v-if="s.key" icon="mdi-star" size="11" color="warning" />
                      <span class="text-caption text-medium-emphasis mono">
                        {{ s.start_time }} · {{ mins(s.duration_min) }}
                      </span>
                    </div>
                    <div class="text-caption text-disabled ml-6">{{ s.description }}</div>
                  </div>
                </div>

                <!-- The block week one belongs to. Shown before accepting,
                     because "here is your week" and "here is your next five
                     months" are different commitments. -->
                <div v-if="proposal.block?.weeks?.length" class="block-preview mt-3 pa-3 rounded">
                  <div class="d-flex align-center ga-2 mb-2">
                    <v-icon icon="mdi-chart-timeline-variant" size="14" color="primary" />
                    <span class="text-caption font-weight-medium">
                      {{ proposal.block.name || 'Training block' }}
                    </span>
                    <v-chip size="x-small" variant="tonal">
                      {{ proposal.block.weeks.length }} weeks
                    </v-chip>
                  </div>
                  <p v-if="proposal.block.rationale" class="text-caption text-medium-emphasis mb-2">
                    {{ proposal.block.rationale }}
                  </p>
                  <div class="d-flex ga-1 flex-wrap">
                    <div
                      v-for="w in proposal.block.weeks" :key="w.index"
                      class="wk" :class="[w.phase, { rec: w.recovery }]"
                      :style="{ height: barHeight(w.hours) }"
                    >
                      <v-tooltip activator="parent" location="top">
                        Week {{ w.index }} · {{ w.phase }}{{ w.recovery ? ' · recovery' : '' }}
                        · {{ w.hours }}h<br>{{ w.focus }}
                      </v-tooltip>
                    </div>
                  </div>
                  <div class="text-caption text-disabled mt-2">
                    Week 1 is written below. The rest generate once you start —
                    a few minutes in the background.
                  </div>
                </div>

                <div class="d-flex ga-2 mt-3">
                  <v-btn
                    color="primary" variant="flat" size="small"
                    :loading="applying" @click="acceptPlan"
                  >Start this plan</v-btn>
                  <v-btn
                    variant="text" size="small" :disabled="busy"
                    @click="proposal = null"
                  >Ask for changes</v-btn>
                </div>
              </template>
            </template>
          </div>
        </div>
      </v-card-text>
    </v-card>

    <EventEditor v-model="showEvent" :event="null" @saved="loadState" />
  </div>
</template>

<style scoped>
.block-preview { background: rgba(255, 255, 255, .03); }
/* One bar per week, height by hours. Phase colours make the arc legible at a
   glance — base builds, build climbs, taper drops away. */
.wk {
  flex: 1 1 0;
  min-width: 4px;
  border-radius: 2px 2px 0 0;
  align-self: flex-end;
  background: rgb(var(--v-theme-primary));
  opacity: .55;
}
.wk.build { opacity: .8; }
.wk.peak  { opacity: 1; }
.wk.taper { background: rgb(var(--v-theme-warning)); opacity: .8; }
.wk.rec   { background: rgb(var(--v-theme-secondary)); opacity: .5; }
.wrap { max-width: 860px; }
.step { transition: border-color .15s; }
.step.active { border-color: rgba(79, 156, 249, .5); }
.step.pending { opacity: .72; }
.num {
  width: 26px; height: 26px; border-radius: 50%;
  display: flex; align-items: center; justify-content: center;
  font-size: 12px; font-weight: 600; flex-shrink: 0;
  background: rgba(255, 255, 255, .07);
  color: rgba(255, 255, 255, .55);
}
.num.active { background: rgb(var(--v-theme-primary)); color: #0d0f14; }
.num.done { background: rgb(var(--v-theme-success)); color: #0d0f14; }
.question {
  background: rgba(79, 156, 249, .07);
  border: 1px solid rgba(79, 156, 249, .18);
  border-radius: 8px;
  padding: 10px 12px;
}
.obs {
  background: rgba(255, 255, 255, .03);
  border-radius: 6px; padding: 8px 10px;
}
/* Tall enough to hold a real exchange.
   320px fitted a chat of short replies. These are four-paragraph analyses —
   a single one overflows it, so scrolling to the bottom lands the user deep
   inside the latest reply with their own message pushed out of sight above.
   It looked like the message had vanished. */
.convo { max-height: 55vh; min-height: 200px; overflow-y: auto; scroll-behavior: smooth; }
.bubble {
  padding: 8px 12px; border-radius: 10px;
  font-size: 13px; line-height: 1.55; white-space: pre-wrap;
}
.bubble.user {
  background: rgb(var(--v-theme-primary)); color: #0d0f14; max-width: 80%;
}
.bubble.assistant { background: rgba(255, 255, 255, .05); }
.sess {
  background: rgba(255, 255, 255, .03);
  border-left: 3px solid; border-radius: 5px;
  padding: 6px 8px; margin-bottom: 4px;
}
</style>
