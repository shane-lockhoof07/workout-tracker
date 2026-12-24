<script setup>
import { ref, watch, computed } from 'vue'
import { useDisplay } from 'vuetify'
import { api, currentUser } from '../lib/api'
import { GOAL_KINDS, sport, dateLabel, isoDate, elevation } from '../lib/format'
import GoalEditor from '../components/GoalEditor.vue'
import EventEditor from '../components/EventEditor.vue'
import EventReview from '../components/EventReview.vue'
import BlockBuilder from '../components/BlockBuilder.vue'
import PlanPreferences from '../components/PlanPreferences.vue'
import SeasonOutline from '../components/SeasonOutline.vue'
import BlockBenchmarks from '../components/BlockBenchmarks.vue'
import GoalsTabs from '../components/GoalsTabs.vue'
import BlockIntent from '../components/BlockIntent.vue'

const { mobile } = useDisplay()
const goals = ref([])
const events = ref([])
const loading = ref(false)
const editing = ref(null)
const showGoal = ref(false)
const editingEvent = ref(null)
const showEvent = ref(false)
const reviewing = ref(null)
const showReview = ref(false)
const today = isoDate(new Date())
const blocks = ref([])
const showBlock = ref(false)
const snack = ref({ show: false, text: '', color: 'success' })

// The plan currently being trained to, if any. Its absence is the thing worth
// surfacing: with no block every generated week is a maintenance week, however
// many races are on the calendar.
const activeBlock = computed(() => blocks.value.find(b => b.status === 'active') || null)
// Something with a date to build a plan toward: an event, or a goal with a
// sport and a target date.
const hasFutureEvent = computed(() => events.value.some(e => !eventPast(e)) ||
  goals.value.some(g => g.active !== false && g.discipline && g.target_date >= isoDate(new Date())))

// Events and goals that have already happened are kept — their targets and
// assessments are history — but hidden by default, and the planner no longer
// sees them. A multi-day event (a week-long hunt) is current until it ends.
const showPast = ref(false)
// Bumped whenever goals, events or preferences change, so the season
// outline is recomputed from them.
const seasonKey = ref(0)
function eventPast(e) { return (e.end_date || e.date) < today }
function goalPast(g) {
  if (g.target_date && g.target_date < today) return true
  const ev = g.event_id && eventById.value[g.event_id]
  return !!ev && eventPast(ev)
}

function onBlockBuilt(res) {
  snack.value = {
    show: true,
    text: `Plan saved: ${res.block?.name || 'your new plan'}.`,
    color: 'success',
  }
  load()
}

async function load() {
  loading.value = true
  try {
    const [g, e, b] = await Promise.all([api.goals(), api.events(), api.blocks()])
    goals.value = g
    events.value = e
    blocks.value = b || []
    seasonKey.value++
  } finally { loading.value = false }
}
watch(currentUser, load, { immediate: true })

function newGoal() { editing.value = null; showGoal.value = true }
function editGoal(g) { editing.value = g; showGoal.value = true }
function newEvent() { editingEvent.value = null; showEvent.value = true }
function editEvent(e) { editingEvent.value = e; showEvent.value = true }
function reviewEvent(e) { reviewing.value = e; showReview.value = true }

const eventById = computed(() =>
  Object.fromEntries(events.value.map(e => [e.id, e]))
)

// Priority first, then nearest deadline — the order you'd actually work through.
// Past goals follow, most recent first, when they are shown at all.
const currentGoals = computed(() =>
  goals.value.filter(g => !goalPast(g)).sort((a, b) => {
    if (a.priority !== b.priority) return a.priority.localeCompare(b.priority)
    return (a.target_date || '9999').localeCompare(b.target_date || '9999')
  })
)
const pastGoals = computed(() =>
  goals.value.filter(goalPast)
    .sort((a, b) => (b.target_date || '').localeCompare(a.target_date || ''))
)
const sorted = computed(() =>
  showPast.value ? [...currentGoals.value, ...pastGoals.value] : currentGoals.value
)

const upcomingEvents = computed(() =>
  events.value.filter(e => !eventPast(e)).sort((a, b) => a.date.localeCompare(b.date))
)
const pastEvents = computed(() =>
  events.value.filter(eventPast).sort((a, b) => b.date.localeCompare(a.date))
)
const visibleEvents = computed(() =>
  showPast.value ? [...upcomingEvents.value, ...pastEvents.value] : upcomingEvents.value
)
const pastCount = computed(() => pastEvents.value.length + pastGoals.value.length)

function progress(g) {
  if (!g.target_value) return null
  const start = g.current_value
  // Lower-is-better metrics (a swim time, a body weight) count down.
  const descending = g.target_value < start
  const pct = descending
    ? Math.max(0, Math.min(100, ((start - g.target_value) === 0 ? 100 : 0)))
    : Math.max(0, Math.min(100, (start / g.target_value) * 100))
  return { pct, descending }
}

function daysOut(date) {
  if (!date) return null
  return Math.round((new Date(date + 'T00:00:00') - new Date(today + 'T00:00:00')) / 86400000)
}
</script>

<template>
  <div class="pa-4">
    <GoalsTabs />
    <!-- Events -->
    <div class="d-flex align-center ga-2 mb-3">
      <v-icon icon="mdi-flag-checkered" size="18" color="primary" />
      <span class="text-body-1 font-weight-medium">Events</span>
      <v-spacer />
      <v-btn
        v-if="pastCount" size="small" variant="text"
        :prepend-icon="showPast ? 'mdi-eye-off-outline' : 'mdi-history'"
        @click="showPast = !showPast"
      >{{ showPast ? 'Hide past' : `Show past (${pastCount})` }}</v-btn>
      <v-btn
        size="small" variant="flat" color="primary" prepend-icon="mdi-plus"
        @click="newEvent"
      >Add event</v-btn>
    </div>

    <!-- Training plan.
         Directly under the events, because the question it answers is "is
         anything actually pointed at these?". An event with no plan produced
         maintenance weeks indefinitely and nothing said so. -->
    <v-card
      flat border class="mb-6"
      :color="hasFutureEvent && !activeBlock ? 'surface' : 'surface'"
    >
      <v-card-text class="py-3">
        <div class="d-flex align-center ga-3 flex-wrap">
          <v-icon
            :icon="activeBlock ? 'mdi-chart-timeline-variant' : 'mdi-alert-circle-outline'"
            :color="activeBlock ? 'primary' : (hasFutureEvent ? 'warning' : 'secondary')"
            size="18"
          />
          <div class="flex-grow-1" style="min-width: 200px">
            <template v-if="activeBlock">
              <div class="text-body-2">{{ activeBlock.name }}</div>
              <div class="text-caption text-medium-emphasis">
                {{ activeBlock.weeks?.length || 0 }} weeks ·
                {{ dateLabel(activeBlock.start_date) }} –
                {{ dateLabel(activeBlock.end_date) }} ·
                peak {{ activeBlock.peak_hours }} h
              </div>
            </template>
            <template v-else-if="hasFutureEvent">
              <div class="text-body-2">No training plan</div>
              <div class="text-caption text-warning">
                You have something coming up but nothing planned toward it —
                every week you generate will be a maintenance week.
              </div>
            </template>
            <template v-else>
              <div class="text-body-2">No training plan</div>
              <div class="text-caption text-medium-emphasis">
                Add an event, or a goal with a sport and a date, to plan toward.
              </div>
            </template>
          </div>
          <v-btn
            size="small"
            :variant="activeBlock ? 'tonal' : 'flat'"
            :color="activeBlock ? undefined : 'primary'"
            :disabled="!hasFutureEvent"
            :prepend-icon="activeBlock ? 'mdi-refresh' : 'mdi-plus'"
            @click="showBlock = true"
          >{{ activeBlock ? 'Replace plan' : 'Build plan' }}</v-btn>
        </div>
        <BlockIntent v-if="activeBlock" :block="activeBlock" @saved="load" />
        <BlockBenchmarks v-if="activeBlock" :block="activeBlock" />
      </v-card-text>
    </v-card>

    <!-- How the weeks divide between everything above, from their dates. -->
    <SeasonOutline :refresh-key="seasonKey" />

    <!-- Standing instructions to the planner: said once, honoured every week. -->
    <PlanPreferences @saved="seasonKey++" />

    <v-row dense class="mb-6">
      <v-col v-for="e in visibleEvents" :key="e.id" cols="12" md="6" lg="4">
        <v-card
          flat color="surface" border class="h-100 clickable"
          :class="{ past: eventPast(e) }" @click="editEvent(e)"
        >
          <v-card-text class="py-3">
            <div class="d-flex align-center ga-2 mb-1">
              <v-chip size="x-small" variant="tonal"
                :color="e.priority === 'A' ? 'error' : e.priority === 'B' ? 'warning' : 'secondary'"
              >{{ e.priority }}</v-chip>
              <span class="text-body-2 font-weight-medium">{{ e.name }}</span>
              <v-spacer />
              <v-icon icon="mdi-pencil-outline" size="14" class="edit-hint" />
            </div>
            <div class="text-caption text-medium-emphasis">
              {{ dateLabel(e.date) }}
              <span v-if="daysOut(e.date) >= 0"> · {{ daysOut(e.date) }} days</span>
              <span v-else-if="!eventPast(e)"> · under way</span>
              <span v-else class="text-disabled"> · past</span>
            </div>
            <div class="text-caption text-medium-emphasis">
              {{ e.location }}<span v-if="e.altitude_m"> · {{ elevation(e.altitude_m) }}</span>
            </div>
            <div v-if="e.targets?.length" class="d-flex ga-1 flex-wrap mt-2">
              <v-chip
                v-for="t in e.targets.filter(x => !x.discipline)" :key="t.id"
                size="x-small" variant="tonal" color="primary"
              >
                target {{ Math.floor(t.target_time_s / 3600) }}:{{
                  String(Math.floor((t.target_time_s % 3600) / 60)).padStart(2, '0') }}
              </v-chip>
              <v-chip
                v-for="se in (e.sub_events || [])" :key="se.discipline"
                size="x-small" variant="outlined"
              >
                <v-icon :icon="sport(se.discipline).icon" size="10" start />
                {{ (se.distance_m / 1000).toFixed(se.distance_m >= 10000 ? 0 : 1) }}k
              </v-chip>
            </div>
            <!-- From the day itself: a race run this morning can be written
                 up before the app asks. -->
            <template v-if="e.date <= today">
              <div v-if="e.result" class="text-caption mt-2">Result {{ e.result }}</div>
              <div v-if="e.review" class="text-caption mt-2 review">{{ e.review }}</div>
              <v-btn
                variant="text" height="44" color="primary" class="text-none px-1 mt-1"
                prepend-icon="mdi-comment-text-outline" @click.stop="reviewEvent(e)"
              >{{ e.review ? 'Edit how it went' : 'Add how it went' }}</v-btn>
            </template>
          </v-card-text>
        </v-card>
      </v-col>
      <v-col v-if="!upcomingEvents.length" cols="12">
        <div class="empty text-center py-8">
          <v-icon icon="mdi-flag-outline" size="36" class="mb-2 d-block mx-auto text-disabled" />
          <div class="text-body-2 text-medium-emphasis">
            {{ pastEvents.length ? 'No upcoming events' : 'No events yet' }}
          </div>
          <div class="text-caption text-disabled mb-3">
            Readiness scoring and race predictions need an event to aim at.
          </div>
          <v-btn size="small" variant="tonal" color="primary" @click="newEvent">
            Add your first event
          </v-btn>
        </div>
      </v-col>
    </v-row>

    <!-- Goals -->
    <div class="d-flex align-center ga-2 mb-3">
      <v-icon icon="mdi-target" size="18" color="primary" />
      <span class="text-body-1 font-weight-medium">Goals</span>
      <v-spacer />
      <v-btn
        size="small" variant="flat" color="primary" prepend-icon="mdi-plus"
        @click="newGoal"
      >Add goal</v-btn>
    </div>

    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-2" />

    <v-card v-if="sorted.length" flat color="surface" border>
      <v-list density="compact" bg-color="transparent">
        <v-list-item
          v-for="g in sorted" :key="g.id"
          class="border-b py-3" :class="{ past: goalPast(g) }" @click="editGoal(g)"
        >
          <template #prepend>
            <v-icon
              :icon="GOAL_KINDS[g.kind]?.icon || 'mdi-target'"
              :color="g.discipline ? sport(g.discipline).color : 'secondary'"
              size="18" class="mr-3"
            />
          </template>

          <v-list-item-title class="text-body-2 d-flex align-center flex-wrap ga-2 goal-title">
            {{ g.name }}
            <v-chip size="x-small" variant="tonal"
              :color="g.priority === 'A' ? 'error' : g.priority === 'B' ? 'warning' : 'secondary'"
            >{{ g.priority }}</v-chip>
            <v-chip v-if="goalPast(g)" size="x-small" variant="text" class="text-disabled">past</v-chip>
            <v-chip v-if="g.event_id && eventById[g.event_id]" size="x-small" variant="outlined">
              <v-icon icon="mdi-flag-checkered" size="10" start />
              {{ eventById[g.event_id].name }}
            </v-chip>
          </v-list-item-title>

          <v-list-item-subtitle class="text-caption goal-sub">
            {{ GOAL_KINDS[g.kind]?.label }}
            <span v-if="g.discipline"> · {{ sport(g.discipline).label }}</span>
            <span v-if="g.target_date"> · by {{ dateLabel(g.target_date) }}</span>
          </v-list-item-subtitle>

          <div v-if="g.description" class="text-caption text-disabled mt-1">
            {{ g.description }}
          </div>

          <!-- Beside the text on a laptop, beneath it on a phone. As an
               #append it reserved 110px of a 390px row, which left the goal
               name itself clipped to "Carry 25kg for". -->
          <div v-if="mobile && g.target_value" class="mt-2">
            <div class="text-caption mono">
              {{ g.current_value }} → {{ g.target_value }}{{ g.unit }}
            </div>
            <v-progress-linear
              :model-value="progress(g)?.pct" color="primary"
              height="4" rounded class="mt-1"
            />
          </div>

          <template #append>
            <div
              v-if="!mobile && g.target_value" class="text-right"
              style="min-width: 110px"
            >
              <div class="text-caption mono">
                {{ g.current_value }} → {{ g.target_value }}{{ g.unit }}
              </div>
              <v-progress-linear
                :model-value="progress(g)?.pct" color="primary"
                height="4" rounded class="mt-1"
              />
            </div>
            <v-icon icon="mdi-pencil-outline" size="14" class="ml-3 edit-hint" />
          </template>
        </v-list-item>
      </v-list>
    </v-card>

    <div v-else-if="!loading" class="empty text-center py-8">
      <v-icon icon="mdi-target" size="36" class="mb-2 d-block mx-auto text-disabled" />
      <div class="text-body-2 text-medium-emphasis">
        {{ pastGoals.length ? 'No current goals' : 'No goals yet' }}
      </div>
      <div class="text-caption text-disabled mb-3">
        Goals give the planner intent — what you're training toward, not just what you did.
      </div>
      <v-btn size="small" variant="tonal" color="primary" @click="newGoal">
        Add your first goal
      </v-btn>
    </div>

    <BlockBuilder
      v-model="showBlock"
      :events="events"
      :goals="goals"
      :active-block="activeBlock"
      @built="onBlockBuilt"
    />

    <v-snackbar v-model="snack.show" :color="snack.color" timeout="4500" location="bottom right">
      {{ snack.text }}
    </v-snackbar>

    <GoalEditor
      v-model="showGoal" :goal="editing" :events="events"
      @saved="load" @deleted="load"
    />
    <EventEditor
      v-model="showEvent" :event="editingEvent"
      @saved="load" @deleted="load"
    />
    <EventReview v-model="showReview" :event="reviewing" @saved="load" />
  </div>
</template>

<style scoped>
.border-b { border-bottom: 1px solid rgba(255, 255, 255, 0.05); }
.clickable { cursor: pointer; transition: border-color .15s; }
.clickable:hover { border-color: rgba(255, 255, 255, 0.2); }
.edit-hint { opacity: 0; transition: opacity .15s; }
.clickable:hover .edit-hint, .v-list-item:hover .edit-hint { opacity: .5; }
.past { opacity: .55; }
.review { white-space: pre-line; overflow-wrap: anywhere; }
.empty {
  background: rgba(255, 255, 255, 0.02);
  border: 1px dashed rgba(255, 255, 255, 0.1);
  border-radius: 10px;
}

/* v-list-item-title and -subtitle both set white-space: nowrap, which
   truncates a goal name rather than wrapping it. These are sentences and
   dates, not labels — "by Mon, Oc…" is not a date anyone can use. */
.goal-title,
.goal-sub {
  white-space: normal;
  overflow: visible;
}
</style>
