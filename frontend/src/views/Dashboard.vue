<script setup>
import { ref, watch, computed } from 'vue'
import { api, currentUser, users } from '../lib/api'
import { sport, mins, dateLabel, GOAL_KINDS } from '../lib/format'
import MissedCheck from '../components/MissedCheck.vue'
import EventCheck from '../components/EventCheck.vue'
import InfoTip from '../components/InfoTip.vue'
import DayStrip from '../components/DayStrip.vue'
import PlanTimeline from '../components/PlanTimeline.vue'
import GaugeRow from '../components/GaugeRow.vue'
import TrainingNumbers from '../components/TrainingNumbers.vue'

// Every card leads with what it means, written by the server
// (dashboard_story.go). Numbers that need explaining are in TrainingNumbers.
const d = ref(null)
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

// The nearest event and the next A event open by themselves: with seven on the
// calendar, all of them open is a page of its own.
const toggled = ref({})
const openByDefault = computed(() => new Set([events.value[0]?.event.id,
  events.value.find(e => e.event.priority === 'A')?.event.id]))
const isOpen = (id) => toggled.value[id] ?? openByDefault.value.has(id)

const PHASE_NAMES = { base: 'Base', build: 'Build', peak: 'Peak', taper: 'Taper', recovery: 'Recovery' }
const hours = (m) => (m / 60).toFixed(1).replace(/\.0$/, '')
const phaseName = (p) => PHASE_NAMES[p] || p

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
    <!-- What is coming, then the plan it belongs to, then how it is going. -->
    <DayStrip :days="d.days" :recovery="d.recovery" :tone="tone" @changed="load" />

    <EventCheck />
    <MissedCheck />

    <v-card flat color="surface" border class="mb-3">
      <v-card-text class="pa-3">
        <template v-if="d.plan">
          <div class="d-flex flex-wrap align-baseline mb-1" style="column-gap: 10px">
            <span class="text-h6">{{ phaseName(d.plan.phase) }} phase</span>
            <span class="text-body-2 text-medium-emphasis">
              week {{ d.plan.phase_week }} of {{ d.plan.phase_weeks }}<template v-if="d.plan.toward">, toward {{ d.plan.toward }}</template>
            </span>
            <v-spacer />
            <span class="text-caption text-medium-emphasis">Week {{ d.plan.week }} of {{ d.plan.total }} in the plan</span>
          </div>
          <div class="text-body-2 mb-3">
            {{ d.plan.focus }} {{ d.plan.this_week }}
            <span v-if="d.plan.next" class="text-medium-emphasis">
              Next: {{ phaseName(d.plan.next).toLowerCase() }}, from {{ dateLabel(d.plan.next_from) }}.
            </span>
          </div>
          <PlanTimeline :plan="d.plan" />
        </template>
        <div v-else class="d-flex flex-wrap align-center ga-2 text-body-2 text-medium-emphasis">
          There is no plan yet, so there is nothing to place this week in.
          <v-btn to="/goals" size="small" variant="tonal" color="primary">Build a plan</v-btn>
        </div>
        <div class="d-flex align-start ga-2 mt-3">
          <v-icon :icon="tone(d.trend.tone).icon" :color="tone(d.trend.tone).color" size="16" class="mt-1" />
          <span class="text-body-2">
            <span class="font-weight-medium mr-1">{{ d.trend.headline }}.</span>
            <span class="text-medium-emphasis">{{ d.trend.detail }}</span>
          </span>
        </div>
      </v-card-text>
    </v-card>

    <v-row dense>
      <v-col cols="12" md="6" lg="4">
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
                buffer-opacity="0.55" height="8" rounded class="mb-3"
              />
              <div class="stats mb-3">
                <div><span class="mono text-h6">{{ d.week.done }}/{{ d.week.planned }}</span> sessions</div>
                <div><span class="mono text-h6">{{ hours(d.week.done_min) }}/{{ hours(d.week.planned_min) }}</span> hours</div>
                <div><span class="mono text-h6">{{ d.week.key_done }}/{{ d.week.key_sessions }}</span> key sessions</div>
              </div>
            </template>
            <div class="text-body-2 text-medium-emphasis">{{ d.week.detail }}</div>
            <div v-if="d.week.sports.length" class="mt-4">
              <div v-for="s in d.week.sports" :key="s.sport" class="d-flex align-center ga-2 mb-2">
                <v-icon :icon="sport(s.sport).icon" :color="sport(s.sport).color" size="16" />
                <span class="text-caption flex-shrink-0" style="width: 56px">{{ sport(s.sport).label }}</span>
                <v-progress-linear
                  :model-value="s.planned_min ? (s.done_min / s.planned_min) * 100 : 100"
                  :color="sport(s.sport).color" height="6" rounded
                />
                <span class="text-caption mono text-medium-emphasis text-right text-no-wrap flex-shrink-0" style="width: 72px">
                  {{ hours(s.done_min) }}<template v-if="s.planned_min">/{{ hours(s.planned_min) }}</template> h
                </span>
              </div>
            </div>
          </v-card-text>
        </v-card>
      </v-col>

      <v-col cols="12" md="6" lg="4">
        <v-card flat color="surface" border class="mb-3">
          <v-card-title class="text-body-2 py-3">Your body</v-card-title>
          <v-card-text class="pt-0">
            <div class="d-flex align-start ga-2 mb-2">
              <v-icon :icon="tone(d.load.tone).icon" :color="tone(d.load.tone).color" size="20" class="mt-1" />
              <div>
                <div class="text-body-1 font-weight-medium">{{ d.load.headline }}</div>
                <div class="text-caption text-medium-emphasis">{{ d.load.detail }}</div>
              </div>
            </div>
            <GaugeRow v-for="g in d.gauges" :key="g.key" :gauge="g" :color="tone(g.tone).color" />
            <div class="text-caption text-disabled mt-1">
              <span class="centre" /> Your average &nbsp; <span class="zone" /> Where you want to be
            </div>
          </v-card-text>
        </v-card>
      </v-col>

      <v-col cols="12" lg="4">
        <!-- How each goal is going. Goals without an event have nothing to
             predict from, so they show where the athlete said they stand. -->
        <v-card flat color="surface" border class="mb-3">
          <v-card-title class="text-body-2 py-3 d-flex align-center">
            Events and goals
            <InfoTip title="Reading this" :width="320">
              <p>
                <strong>The ring</strong> is a readiness score out of 100. It
                mixes how much of the needed fitness you have, how much of
                your training is in the event's sports, whether your trend
                gets there in time, and how rested you should be on the day.
              </p>
              <p>
                <strong>The sport bars</strong> are hours a week. "1 of 2.5 h"
                means you have averaged 1 hour of it a week over the last 6
                weeks, and someone ready for this distance and goal time
                trains it about 2.5. A faster goal asks for more hours. You
                don't need them today: the plan builds towards the event.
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
            <div v-for="e in events" :key="'e' + e.event.id" class="event">
              <button
                type="button" class="d-flex align-center ga-3 head" :aria-expanded="isOpen(e.event.id)"
                @click="toggled[e.event.id] = !isOpen(e.event.id)"
              >
                <v-progress-circular
                  :model-value="e.insufficient_data ? 0 : e.overall.readiness"
                  size="38" width="4" class="flex-shrink-0"
                  :color="noteFor(e.event.id) ? tone(noteFor(e.event.id).tone).color : 'secondary'"
                >
                  <v-icon v-if="e.insufficient_data" icon="mdi-help" size="14" color="secondary" />
                  <span v-else class="text-caption mono">{{ e.overall.readiness }}</span>
                </v-progress-circular>
                <span class="flex-grow-1" style="min-width: 0">
                  <span class="d-block text-body-2 font-weight-medium truncate">{{ e.event.name }}</span>
                  <span class="d-block text-caption text-medium-emphasis">
                    {{ e.days_out }} days
                    <template v-if="e.insufficient_data"> · not enough history yet</template>
                  </span>
                </span>
                <v-chip
                  v-if="noteFor(e.event.id)" size="x-small" variant="tonal" class="flex-shrink-0"
                  :color="tone(noteFor(e.event.id).tone).color"
                >{{ noteFor(e.event.id).status }}</v-chip>
                <v-icon :icon="isOpen(e.event.id) ? 'mdi-chevron-up' : 'mdi-chevron-down'" size="16" class="text-disabled" />
              </button>
              <div v-if="isOpen(e.event.id)" class="pb-3">
                <template v-if="noteFor(e.event.id)">
                  <div v-if="noteFor(e.event.id).gap" class="text-caption">{{ noteFor(e.event.id).gap }}</div>
                  <template v-if="noteFor(e.event.id).hours.length">
                    <div class="text-caption text-medium-emphasis mt-2">
                      Hours you train a week now, and what {{ e.overall.target_time_s ? 'this goal' : 'the event' }} needs:
                    </div>
                    <div v-for="x in noteFor(e.event.id).hours" :key="x.sport" class="d-flex align-center ga-2 mt-1">
                      <v-icon :icon="sport(x.sport).icon" :color="sport(x.sport).color" size="14" />
                      <span class="text-caption flex-shrink-0" style="width: 52px">{{ sport(x.sport).label }}</span>
                      <v-progress-linear
                        :model-value="(x.now_min / x.need_min) * 100" :color="sport(x.sport).color" height="6" rounded
                      />
                      <span class="text-caption text-no-wrap flex-shrink-0 text-right" style="width: 82px">
                        {{ hours(x.now_min) }} of {{ hours(x.need_min) }} h
                      </span>
                    </div>
                  </template>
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
            <div v-for="g in looseGoals" :key="'g' + g.id" class="d-flex align-center ga-3 py-2 event">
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
.event { border-top: 1px solid rgba(255, 255, 255, .07); }
.head { width: 100%; min-height: 52px; text-align: left; color: inherit; background: none; border: 0; cursor: pointer; }
.stats { display: flex; gap: 18px; font-size: 12px; color: rgba(255, 255, 255, .65); }
.stats .mono { display: block; color: #fff; }
.centre { display: inline-block; width: 2px; height: 12px; background: rgba(255, 255, 255, .75); vertical-align: -2px; }
.zone { display: inline-block; width: 16px; height: 6px; border-radius: 3px; background: rgba(62, 207, 142, .4); vertical-align: 1px; }
</style>
