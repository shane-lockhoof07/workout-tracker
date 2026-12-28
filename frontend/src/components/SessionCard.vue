<script setup>
import { computed } from 'vue'
import { sport, mins, distance, elevation, STATUS, venue, BLOCK_KINDS, weekdayName } from '../lib/format'
import { currentUser, me } from '../lib/api'
import { parseSteps, proseToSteps } from '../lib/steps'
import RideGuide from './RideGuide.vue'

const props = defineProps({
  session: { type: Object, required: true },
  expanded: { type: Boolean, default: false },
  draggable: { type: Boolean, default: false },
  // The Garmin activity this session reconciled against, when there is one.
  // Passed in rather than fetched so the card stays presentational.
  actual: { type: Object, default: null },
})

const sp = computed(() => sport(props.session.sport))
const st = computed(() => STATUS[props.session.status] || STATUS.planned)
// Lifting still to do, for the person signed in, opens on the workout screen.
const canStart = computed(() => props.session.sport === 'strength' && props.session.id &&
  ['planned', 'missed'].includes(props.session.status) && !props.session.archived &&
  currentUser.value === me.value?.id && Math.abs(new Date(props.session.date + 'T12:00:00') - Date.now()) < 2 * 86400000)
const dim = computed(() => ['missed', 'completed'].includes(props.session.status))
const vn = computed(() => venue(props.session.venue))
const blocks = computed(() => props.session.blocks || [])
// With planned sets the steps say the same thing again, so the card shows only
// the sets; the workout screen and the session editor still have the text.
const showSteps = computed(() => !blocks.value.length && desc.value.steps.length > 0)
// Structured descriptions parse directly. Sessions written before the format
// changed are prose, and do not regenerate on their own — split those into
// steps for display so an old plan does not read as a wall of text beside a
// newly generated one. The stored text is never modified.
const desc = computed(() => {
  const parsed = parseSteps(props.session.description)
  if (parsed.structured) return parsed
  const derived = proseToSteps(props.session.description)
  return derived && derived.steps?.length ? derived : parsed
})
</script>

<template>
  <div
    class="session" :class="{ dim, expanded, archived: session.archived }"
    :style="{ borderLeftColor: sp.color }"
    :draggable="draggable"
  >
    <div class="d-flex align-center ga-2">
      <v-icon :icon="sp.icon" :color="sp.color" size="16" />
      <span class="text-caption font-weight-medium flex-grow-1">{{ session.title }}</span>
      <v-icon v-if="session.test_kind" icon="mdi-flag-checkered" size="12" color="primary">
        <v-tooltip activator="parent" location="top">
          Benchmark test: record the result in Tests to check the plan's prediction
        </v-tooltip>
      </v-icon>
      <v-icon v-if="session.key" icon="mdi-star" size="12" color="warning">
        <v-tooltip activator="parent" location="top">Key session</v-tooltip>
      </v-icon>
    </div>

    <!-- Wraps: in a narrow calendar column this row can hold time, duration,
         intensity, status, venue and a moved-from day, and a non-wrapping
         flex crushed every chip to 8px rather than letting them run on. -->
    <div class="d-flex align-center flex-wrap ga-1 mt-1 meta">
      <span class="text-caption text-medium-emphasis mono">{{ session.start_time }}</span>
      <span class="text-caption text-medium-emphasis">{{ mins(session.duration_min) }}</span>
      <span v-if="session.distance_m" class="text-caption text-medium-emphasis">
        {{ distance(session.distance_m, session.sport) }}
      </span>
      <v-chip size="x-small" variant="tonal" :color="sp.color" density="compact">
        {{ session.intensity }}
      </v-chip>
      <v-chip
        v-if="session.status !== 'planned'"
        size="x-small" variant="tonal" :color="st.color" density="compact"
      >{{ st.label }}</v-chip>
      <v-chip v-if="vn" size="x-small" variant="text" density="compact" class="px-1">
        <v-icon :icon="vn.icon" size="11" start />
        {{ vn.label }}
      </v-chip>
      <!-- This session was planned for another day and followed the training
           onto the day it was actually done. The calendar column already says
           which day that is, so only the original weekday is worth showing. -->
      <v-chip
        v-if="session.planned_date"
        size="x-small" variant="text" density="compact"
        class="px-1 text-disabled moved-chip"
      >
        <v-icon icon="mdi-calendar-arrow-right" size="11" start />
        {{ weekdayName(session.planned_date, true) }}
        <v-tooltip activator="parent" location="top" max-width="260">
          Planned for {{ weekdayName(session.planned_date) }}, done
          {{ weekdayName(session.date) }}. Moved here so the session and the
          activity read as one piece of training; it still counts toward the
          week it was planned in.
        </v-tooltip>
      </v-chip>
    </div>

    <!-- Why it was missed, in the athlete's words. -->
    <div v-if="session.status_note" class="d-flex align-center ga-1 mt-1">
      <v-icon icon="mdi-comment-outline" size="10" class="text-disabled" />
      <span class="text-caption text-disabled">{{ session.status_note }}</span>
    </div>

    <!-- Why matching judged it modified or substituted. A different icon from
         the note above on purpose: one is a measurement the app made, the
         other is the athlete talking, and a "Modified" badge with no
         explanation reads as the app second-guessing them. -->
    <div v-if="session.link_note" class="d-flex align-start ga-1 mt-1">
      <v-icon icon="mdi-scale-balance" size="10" class="text-disabled mt-1" />
      <span class="text-caption text-disabled">{{ session.link_note }}</span>
    </div>

    <!-- How the planned sets went, by the laps. A remark, not a status. -->
    <div v-if="session.sets_note" class="d-flex align-start ga-1 mt-1">
      <v-icon icon="mdi-timer-outline" size="10" class="text-disabled mt-1" />
      <span class="text-caption text-disabled">{{ session.sets_note }}</span>
    </div>

    <!-- What was actually done, when an activity is linked.
         The planned session is the heading; the recorded numbers sit under it
         so one piece of training reads as one entry rather than two. -->
    <div v-if="actual" class="actual-line d-flex align-center ga-2 mt-1">
      <v-icon icon="mdi-check-circle-outline" size="11" color="success" />
      <span class="text-caption text-medium-emphasis">
        {{ mins(Math.round(actual.duration_s / 60)) }}
        <template v-if="actual.distance_m">
          · {{ distance(actual.distance_m, actual.sport) }}
        </template>
        <template v-if="actual.avg_hr"> · {{ actual.avg_hr }} bpm</template>
      </span>
    </div>

    <v-btn
      v-if="canStart" :to="`/workout?session=${session.id}`" block size="small" variant="tonal" color="primary"
      prepend-icon="mdi-play" class="mt-2" @click.stop
    >Start</v-btn>

    <!-- One column in a narrow card; .body below says what a wide one does. -->
    <div v-if="expanded" class="body" :class="{ 'has-blocks': blocks.length }">
      <div v-if="showSteps || actual" class="about">
        <!-- The session as steps. A description read mid-workout on a phone
             needs to be scannable, not a paragraph to parse. -->
        <div v-if="showSteps" class="mt-2">
          <ul class="steps">
            <li v-for="(st, i) in desc.steps" :key="i" class="text-caption">
              {{ st.text }}
              <ul v-if="st.detail.length" class="detail">
                <li v-for="(d, j) in st.detail" :key="j" class="text-caption text-disabled">
                  {{ d }}
                </li>
              </ul>
            </li>
          </ul>
          <p v-if="desc.note" class="text-caption text-disabled font-italic mt-1 mb-0">
            {{ desc.note }}
          </p>
          <RideGuide v-if="session.sport === 'bike' && session.id && session.status === 'planned'" :session="session" />
        </div>

        <!-- The recorded activity in full, beside what was asked for. -->
        <div v-if="actual" class="recorded mt-2 pa-2 rounded">
          <div class="text-caption font-weight-medium mb-1">
            Recorded: {{ actual.name }}
          </div>
          <div class="d-flex ga-3 flex-wrap text-caption text-medium-emphasis">
            <span>
              <span class="text-disabled">planned</span>
              {{ mins(session.duration_min) }}
              <template v-if="session.distance_m">· {{ distance(session.distance_m, session.sport) }}</template>
              {{ session.intensity }}
            </span>
            <span>
              <span class="text-disabled">actual</span>
              {{ mins(Math.round(actual.duration_s / 60)) }} {{ actual.intensity }}
            </span>
            <span v-if="actual.distance_m">
              {{ distance(actual.distance_m, actual.sport) }}
            </span>
            <span v-if="actual.avg_hr">{{ actual.avg_hr }} bpm</span>
            <span v-if="actual.elevation_gain_m">
              {{ elevation(actual.elevation_gain_m) }}
            </span>
          </div>
        </div>
      </div>
      <!-- Strength structure. A superset has to read as one unit, because
           that is how it is performed — the bracket does that work. -->
      <div v-if="blocks.length" class="blocks mt-2">
        <div v-for="b in blocks" :key="b.id" class="blk">
          <div class="d-flex align-center ga-1 mb-1">
            <span class="blk-label mono">{{ b.label }}</span>
            <v-chip
              size="x-small" variant="tonal" density="compact"
              :color="b.kind === 'straight' ? 'secondary' : 'primary'"
            >
              <v-icon :icon="BLOCK_KINDS[b.kind]?.icon" size="10" start />
              {{ BLOCK_KINDS[b.kind]?.short }}
            </v-chip>
            <span class="text-caption text-disabled">
              {{ b.rounds }} round{{ b.rounds > 1 ? 's' : '' }}
              <span v-if="b.rest_s"> · {{ b.rest_s }}s rest</span>
            </span>
          </div>
          <div class="d-flex">
            <div v-if="b.exercises?.length > 1" class="bracket" />
            <div class="flex-grow-1">
              <div
                v-for="(e, i) in (b.exercises || [])" :key="i"
                class="d-flex align-center ga-2"
              >
                <span class="ex-tag mono">{{ b.label.split('/')[i] || b.label }}</span>
                <span class="text-caption flex-grow-1">{{ e.name }}</span>
                <span class="text-caption mono text-medium-emphasis">
                  {{ e.reps }}<span v-if="e.weight_lb"> × {{ e.weight_lb }} lb</span>
                </span>
              </div>
            </div>
          </div>
          <div v-if="b.note" class="text-caption text-disabled mt-1">{{ b.note }}</div>
        </div>
      </div>
      <div v-if="session.rationale" class="rationale mt-2">
        <v-icon icon="mdi-lightbulb-outline" size="12" color="warning" />
        <span class="text-caption ml-1">{{ session.rationale }}</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.session.archived { opacity: 0.45; border-style: dashed; }
/* Tight lists: this sits inside a calendar cell, not an article. */
.steps { margin: 0; padding-left: 16px; }
.steps > li { margin-bottom: 2px; }
.detail { margin: 1px 0 0; padding-left: 14px; list-style-type: '– '; }
.detail > li { margin-bottom: 1px; }
/* The recorded numbers, subordinate to the planned session they belong to. */
.actual-line { opacity: .85; }
.recorded {
  background: rgba(62, 207, 142, .07);
  border: 1px solid rgba(62, 207, 142, .18);
}
/* The card must never set its parent's width — long titles wrap and long
   venue names truncate rather than pushing the day column open. */
.session { min-width: 0; overflow: hidden; }
.session :deep(.v-chip) { max-width: 100%; }
/* Chips in the metadata row keep their own width instead of being squeezed
   to nothing when the row is full; the row wraps instead. */
.meta :deep(.v-chip) { flex: 0 0 auto; }
.moved-chip { opacity: 0.75; }
.blocks { display: grid; gap: 8px; }
/* The card's own width decides, not the screen's: the same card is a third of
   the dashboard on a busy day and all of it when there is one session. */
.session.expanded { container-type: inline-size; }
@container (min-width: 600px) {
  .body:not(.has-blocks) {
    display: grid; column-gap: 16px; align-items: start;
    grid-template-columns: minmax(0, 2fr) minmax(0, 1fr);
  }
  .blocks { display: flex; flex-wrap: wrap; align-items: flex-start; }
  /* Capped, so the reps stay near the exercise they belong to. */
  .blocks > .blk { flex: 1 1 240px; max-width: 480px; }
}
.blk {
  background: rgba(255, 255, 255, 0.03);
  border-radius: 5px;
  padding: 6px 8px;
}
.blk-label {
  font-size: 11px; font-weight: 700;
  color: rgb(var(--v-theme-primary));
  min-width: 34px;
}
/* Binds superset exercises into one visual unit. */
.bracket {
  width: 8px; margin-right: 7px;
  border-left: 2px solid rgb(var(--v-theme-primary));
  border-top: 2px solid rgb(var(--v-theme-primary));
  border-bottom: 2px solid rgb(var(--v-theme-primary));
  border-radius: 3px 0 0 3px;
  opacity: .5;
}
.ex-tag { font-size: 10px; color: rgba(255,255,255,.4); min-width: 20px; }
.session {
  background: rgba(255, 255, 255, 0.04);
  border-left: 3px solid;
  border-radius: 5px;
  padding: 6px 8px;
  cursor: grab;
}
.session.expanded { padding: 10px 12px; cursor: default; }
.session.dim { opacity: 0.5; }
.rationale {
  background: rgba(245, 166, 35, 0.08);
  border-radius: 4px;
  padding: 5px 7px;
}
</style>
