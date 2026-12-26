<script setup>
import { ref, watch, computed } from 'vue'
import { api, currentUser, users } from '../lib/api'
import { sport, mins, relativeDay, isoDate, dateLabel, GOAL_KINDS } from '../lib/format'
import SessionCard from '../components/SessionCard.vue'
import MissedCheck from '../components/MissedCheck.vue'
import EventCheck from '../components/EventCheck.vue'
import InfoTip from '../components/InfoTip.vue'
import WeekBars from '../components/WeekBars.vue'
import TrainingNumbers from '../components/TrainingNumbers.vue'

// Every card leads with what it means, written by the server
// (dashboard_story.go). Numbers that need explaining are in TrainingNumbers.
const d = ref(null)
const today = isoDate(new Date())
const showNumbers = ref(false)

async function load() {
  d.value = await api.dashboard()
  try { setupState.value = await api.onboardingState() } catch { /* optional */ }
}
watch(currentUser, load, { immediate: true })

const userName = computed(() =>
  users.value.find(u => u.id === currentUser.value)?.name || `User ${currentUser.value}`)
const userInitial = computed(() => (userName.value[0] || '?').toUpperCase())
// A stable colour per user, so the two dashboards are distinguishable at a
// glance rather than only by reading the name.
const userColor = computed(() => (currentUser.value === 1 ? 'primary' : 'purple'))

// One colour per meaning, everywhere on the page.
const TONES = {
  good: { color: 'success', icon: 'mdi-check-circle-outline' },
  info: { color: 'info', icon: 'mdi-information-outline' },
  watch: { color: 'warning', icon: 'mdi-alert-circle-outline' },
  act: { color: 'error', icon: 'mdi-alert-outline' },
}
const tone = (t) => TONES[t] || TONES.info

// Every upcoming event, not only the nearest: a later A-race slipping behind
// matters more than a nearby C-race on track, and the nearest alone hid it.
const events = computed(() => d.value?.readiness || [])
// A goal tied to an event is listed under it, beside the event's readiness;
// the rest (or any whose event has no readiness entry) stand on their own.
const eventIds = computed(() => new Set(events.value.map(e => e.event.id)))
const goalsFor = (eventId) => (d.value?.goals || []).filter(g => g.event_id === eventId)
const looseGoals = computed(() =>
  (d.value?.goals || []).filter(g => !g.event_id || !eventIds.value.has(g.event_id)))

const noteFor = (eventId) => (d.value?.goal_notes || []).find(n => n.event_id === eventId)

const donePct = computed(() => {
  const w = d.value?.week
  return w?.planned ? (w.done / w.planned) * 100 : 0
})
const missedPct = computed(() => {
  const w = d.value?.week
  return w?.planned ? ((w.done + w.missed) / w.planned) * 100 : 0
})

const setupState = ref(null)
const setupIncomplete = computed(() => setupState.value && !setupState.value.complete)
const setupNext = computed(() => {
  const step = (setupState.value?.steps || []).find(s => !s.done)
  return step ? step.title.toLowerCase() : ''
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
        <!-- Sleep and HRV only matter for what they change about today. -->
        <div v-if="d.recovery" class="d-flex align-start ga-2 mb-3">
          <v-icon :icon="tone(d.recovery.tone).icon" :color="tone(d.recovery.tone).color" size="18" class="mt-1" />
          <div class="text-body-2">
            <span class="font-weight-medium mr-1">{{ d.recovery.headline }}.</span>
            <span class="text-medium-emphasis">{{ d.recovery.detail }}</span>
          </div>
        </div>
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

        <template v-if="d.upcoming?.length">
          <div class="text-caption text-medium-emphasis mt-4 mb-1">Coming up</div>
          <router-link
            v-for="s in d.upcoming" :key="s.id" to="/schedule" class="coming d-flex align-center ga-2"
          >
            <span class="day text-caption text-medium-emphasis">{{ relativeDay(s.date, today) }}</span>
            <v-icon :icon="sport(s.sport).icon" :color="sport(s.sport).color" size="16" />
            <span class="text-body-2 truncate flex-grow-1">{{ s.title }}</span>
            <v-icon v-if="s.key" icon="mdi-star" color="warning" size="14" aria-label="Key session" />
            <span class="text-caption mono text-medium-emphasis">{{ mins(s.duration_min) }}</span>
          </router-link>
        </template>
      </v-card-text>
    </v-card>

    <EventCheck />
    <MissedCheck />

    <v-row dense>
      <v-col cols="12" md="6">
        <v-card flat color="surface" border class="mb-3">
          <v-card-title class="text-body-2 py-3">This week</v-card-title>
          <v-card-text class="pt-0">
            <div class="d-flex align-center ga-2 mb-2">
              <v-icon :icon="tone(d.week.tone).icon" :color="tone(d.week.tone).color" size="20" />
              <span class="text-h6">{{ d.week.headline }}</span>
            </div>
            <template v-if="d.week.planned">
              <!-- Done in green, missed in red up to where the week has got to. -->
              <v-progress-linear
                :model-value="donePct" :buffer-value="missedPct" color="success" buffer-color="error"
                buffer-opacity="0.55" height="8" rounded class="mb-2"
              />
              <div class="d-flex flex-wrap text-caption text-medium-emphasis mb-2" style="column-gap: 14px">
                <span>{{ d.week.done }} of {{ d.week.planned }} sessions done</span>
                <span v-if="d.week.missed">{{ d.week.missed }} missed</span>
                <span v-if="d.week.left">{{ d.week.left }} left ({{ mins(d.week.left_min) }})</span>
                <span>{{ mins(d.week.done_min) }} of {{ mins(d.week.planned_min) }} trained</span>
              </div>
            </template>
            <div class="text-body-2 text-medium-emphasis">{{ d.week.detail }}</div>
          </v-card-text>
        </v-card>

        <v-card flat color="surface" border class="mb-3">
          <v-card-title class="text-body-2 py-3">Following the plan</v-card-title>
          <v-card-text class="pt-0">
            <div class="d-flex align-start ga-2 mb-1">
              <v-icon :icon="tone(d.trend.tone).icon" :color="tone(d.trend.tone).color" size="20" class="mt-1" />
              <span class="text-body-1 font-weight-medium">{{ d.trend.headline }}</span>
            </div>
            <div class="text-body-2 text-medium-emphasis mb-3">{{ d.trend.detail }}</div>
            <WeekBars :weeks="d.trend.weeks" />
          </v-card-text>
        </v-card>

        <v-card flat color="surface" border class="mb-3">
          <v-card-title class="text-body-2 py-3 d-flex align-center">
            How hard you're pushing
            <v-spacer />
            <InfoTip title="What this compares" :width="320">
              <p>
                Your last 7 days against your average over the last 4 weeks.
                +20% means a fifth more than you are used to.
              </p>
              <p>
                Up to about 15% more is normal building. Above 30%, injuries
                get likelier. Well below usual is rest.
              </p>
              <p>
                Different training tires different things: a long ride is mostly
                heart and lungs, a long run is hard on the legs, and heavy
                lifting or sprints take strength and speed.
              </p>
            </InfoTip>
          </v-card-title>
          <v-card-text class="pt-0">
            <div class="d-flex align-start ga-2 mb-1">
              <v-icon :icon="tone(d.load.tone).icon" :color="tone(d.load.tone).color" size="20" class="mt-1" />
              <span class="text-body-1 font-weight-medium">{{ d.load.headline }}</span>
            </div>
            <div class="text-body-2 text-medium-emphasis mb-3">{{ d.load.detail }}</div>
            <div v-for="a in d.load.areas" :key="a.vector" class="d-flex align-center ga-2 text-body-2 mb-1">
              <span class="flex-grow-1">{{ a.name }}</span>
              <span class="text-caption" :class="`text-${tone(a.tone).color}`">{{ a.level }}</span>
              <span class="mono text-caption text-medium-emphasis pct">{{ a.percent > 0 ? '+' : '' }}{{ a.percent }}%</span>
            </div>
          </v-card-text>
        </v-card>
      </v-col>

      <v-col cols="12" md="6">
        <!-- How each goal is going. Goals without an event have nothing to
             predict from, so they show where the athlete said they stand. -->
        <v-card flat color="surface" border class="mb-3">
          <v-card-title class="text-body-2 py-3 d-flex align-center">
            Goals
            <InfoTip title="Reading your goals" :width="320">
              <p>
                <strong>The ring</strong> is how much of the training the event
                needs is in place, out of 100.
              </p>
              <p>
                <strong>The label</strong> is how far today's you is from the
                goal. It is not a verdict on the plan: there is still training
                to come before the day. It turns amber or red when the event is
                within 12 weeks and the gap is still large.
              </p>
            </InfoTip>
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
            <div v-for="e in events" :key="'e' + e.event.id" class="d-flex align-start ga-3 mb-4">
              <v-progress-circular
                :model-value="e.insufficient_data ? 0 : e.overall.readiness"
                size="44" width="4" class="flex-shrink-0"
                :color="noteFor(e.event.id) ? tone(noteFor(e.event.id).tone).color : 'secondary'"
              >
                <v-icon v-if="e.insufficient_data" icon="mdi-help" size="14" color="secondary" />
                <span v-else class="text-caption mono">{{ e.overall.readiness }}</span>
              </v-progress-circular>
              <div class="flex-grow-1" style="min-width: 0">
                <div class="d-flex align-center ga-2">
                  <span class="text-body-2 font-weight-medium truncate">{{ e.event.name }}</span>
                  <v-spacer />
                  <v-chip
                    v-if="noteFor(e.event.id)" size="x-small" variant="tonal" class="flex-shrink-0"
                    :color="tone(noteFor(e.event.id).tone).color"
                  >{{ noteFor(e.event.id).status }}</v-chip>
                </div>
                <div class="text-caption text-medium-emphasis">
                  {{ e.days_out }} days out
                  <template v-if="e.insufficient_data"> · not enough history to score yet</template>
                </div>
                <template v-if="noteFor(e.event.id)">
                  <div v-if="noteFor(e.event.id).gap" class="text-caption mt-1">{{ noteFor(e.event.id).gap }}</div>
                  <div v-if="noteFor(e.event.id).help" class="text-caption text-medium-emphasis mt-1">
                    {{ noteFor(e.event.id).help }}
                  </div>
                </template>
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
      </v-col>
    </v-row>

    <v-btn
      variant="text" color="secondary" block class="mb-3" :aria-expanded="showNumbers"
      :append-icon="showNumbers ? 'mdi-chevron-up' : 'mdi-chevron-down'"
      @click="showNumbers = !showNumbers"
    >The numbers behind this</v-btn>
    <TrainingNumbers v-if="showNumbers" :dashboard="d" />
  </div>
  <v-progress-linear v-else indeterminate color="primary" />
</template>

<style scoped>
.goal-icon {
  width: 44px; display: flex; justify-content: center;
}
.truncate { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.coming { min-height: 44px; color: inherit; text-decoration: none; border-top: 1px solid rgba(255, 255, 255, .06); }
.coming .day { width: 76px; flex: none; }
.pct { width: 48px; text-align: right; }
</style>
