<script setup>
import { ref, computed, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { api } from '../lib/api'
import { sport, SPORTS, INTENSITIES, BLOCK_KINDS, venue, mins, weekdayName, dateLabel, distance, elevation, toYards, toMiles, fromYards, fromMiles } from '../lib/format'

// Full session editor: time, duration, sport, intensity, venue, and — for
// strength — the block structure. Like every manual path it warns but never
// blocks; see docs/architecture.md §4.
const { mobile } = useDisplay()

const props = defineProps({
  modelValue: { type: Boolean, default: false },
  session: { type: Object, default: null },
  // The Garmin activity this session reconciled against, when there is one.
  // Passed in rather than fetched so the editor stays presentational, matching
  // SessionCard — and because the schedule already has it loaded.
  actual: { type: Object, default: null },
})
const emit = defineEmits(['update:modelValue', 'saved', 'deleted'])

const form = ref({})
const blocks = ref([])
const venues = ref([])
const saving = ref(false)
const confirmDelete = ref(false)
const result = ref(null)
const durationTouched = ref(false)

const isStrength = computed(() => form.value.sport === 'strength')

// Target distance, edited in the unit the sport is thought in — yards for a
// swim, miles otherwise — and kept in metres on the form, so switching sport
// re-expresses the same distance rather than reinterpreting the number typed.
const distanceUnit = computed(() => form.value.sport === 'swim' ? 'yd' : 'mi')
const distanceField = computed({
  get() {
    const m = form.value.distance_m
    if (!m) return null
    return form.value.sport === 'swim' ? Math.round(toYards(m)) : Number(toMiles(m).toFixed(2))
  },
  set(v) {
    const n = Number(v)
    form.value.distance_m = !v || isNaN(n) || n <= 0 ? 0
      : Math.round(form.value.sport === 'swim' ? fromYards(n) : fromMiles(n))
  },
})
// Easy runs and rides are matched on time whatever distance is set — they are
// held to heart rate. Mirrors DistanceTargeted in api-go/internal/linking.go.
const timeGoverned = computed(() =>
  form.value.intensity === 'easy' && ['run', 'bike'].includes(form.value.sport))

watch(() => props.modelValue, async (open) => {
  if (!open || !props.session) return
  confirmDelete.value = false
  result.value = null
  durationTouched.value = false
  form.value = { ...props.session }
  blocks.value = JSON.parse(JSON.stringify(props.session.blocks || []))
  if (!venues.value.length) venues.value = await api.venues()
})

const venueOptions = computed(() =>
  venues.value
    .filter(v => v.sport === form.value.sport)
    .sort((a, b) => a.preference - b.preference)
    .map(v => ({ value: v.id, title: v.label, raw: v }))
)

const selectedVenue = computed(() =>
  venues.value.find(v => v.id === form.value.venue)
)

// Warn when a venue is a poor fit for the session, rather than preventing it.
const venueWarning = computed(() => {
  const v = selectedVenue.value
  if (!v?.poor_for?.length) return null
  const d = form.value.duration_min
  const i = form.value.intensity
  const character = (i === 'hard' || i === 'max') ? 'intervals'
    : d >= 120 ? 'long' : i === 'easy' ? 'recovery' : 'endurance'
  return v.poor_for.includes(character) ? v.note || 'Not ideal for this kind of session.' : null
})

// Supersets share their rest, so the estimate has to follow the structure —
// that time saving is most of why people superset at all.
const estimatedMinutes = computed(() => {
  if (!blocks.value.length) return 0
  let total = 0
  for (const b of blocks.value) {
    const rounds = b.rounds || 1
    let work = 0
    for (const e of b.exercises || []) {
      const n = parseInt(String(e.reps).match(/\d+/)?.[0] ?? '8', 10)
      work += (isNaN(n) || n > 50 ? 8 : n) * 3
    }
    const rest = b.rest_s || (b.kind === 'straight' ? 120 : 90)
    total += b.kind === 'straight'
      ? rounds * (work + rest * (b.exercises?.length || 1))
      : rounds * (work + Math.max(0, ((b.exercises?.length || 1) - 1) * 15) + rest)
  }
  return Math.round((total + 600) / 60)
})

watch(estimatedMinutes, (v) => {
  // Follow the structure unless the user has set a duration by hand.
  if (v > 0 && isStrength.value && !durationTouched.value) form.value.duration_min = v
})

function addBlock(kind) {
  const n = blocks.value.length
  const label = String.fromCharCode(65 + n)
  blocks.value.push({
    id: -Date.now(), kind, rounds: 3,
    rest_s: kind === 'straight' ? 120 : 90,
    label: kind === 'straight' ? label : `${label}1/${label}2`,
    exercises: kind === 'straight'
      ? [{ name: '', reps: '8', weight_lb: null }]
      : [{ name: '', reps: '8', weight_lb: null }, { name: '', reps: '10', weight_lb: null }],
  })
}

function addExercise(b) {
  b.exercises.push({ name: '', reps: '10', weight_lb: null })
  relabel(b)
}
function removeExercise(b, i) {
  b.exercises.splice(i, 1)
  if (!b.exercises.length) blocks.value.splice(blocks.value.indexOf(b), 1)
  else relabel(b)
}
function removeBlock(i) { blocks.value.splice(i, 1) }

// A block's label reflects how many exercises it pairs — B1/B2 becomes
// B1/B2/B3 when a third is added.
function relabel(b) {
  const base = b.label.replace(/\d.*$/, '').charAt(0) || 'A'
  b.label = b.exercises.length === 1
    ? base
    : b.exercises.map((_, i) => `${base}${i + 1}`).join('/')
  if (b.exercises.length > 1 && b.kind === 'straight') b.kind = 'superset'
  if (b.exercises.length === 1) b.kind = 'straight'
}

function changeKind(b, kind) {
  b.kind = kind
  if (kind === 'straight' && b.exercises.length > 1) {
    b.exercises = b.exercises.slice(0, 1)
  }
  if (kind !== 'straight' && b.exercises.length === 1) {
    b.exercises.push({ name: '', reps: '10', weight_lb: null })
  }
  relabel(b)
}

async function save() {
  saving.value = true
  try {
    const res = await api.editSession({
      session_id: props.session.id,
      date: form.value.date,
      start_time: form.value.start_time,
      duration_min: Number(form.value.duration_min),
      distance_m: isStrength.value ? 0 : (form.value.distance_m || 0),
      sport: form.value.sport,
      intensity: form.value.intensity,
      venue: form.value.venue,
      title: form.value.title,
      description: form.value.description,
      key: form.value.key,
      blocks: isStrength.value ? blocks.value : null,
    })
    result.value = res
    emit('saved', res)
    // Hold the dialog open briefly when the change introduced a warning, so
    // it is actually read rather than flashing past.
    if (!res.warnings?.length) emit('update:modelValue', false)
  } finally { saving.value = false }
}

// Mark a session done — or undo that.
//
// Reconciliation handles this automatically when a Garmin activity matches,
// which covers most sessions and none of the ones a watch never saw. Without
// this, a lift logged on paper or a swim with the watch in the bag counts as
// missed, and compliance — which the weekly assessment reasons from — is
// quietly wrong.
// Marking missed asks why first. The reason is the one thing the planner
// cannot infer, and "was ill" versus "no time" lead to opposite plans next
// week — but it is skippable, because a forced field just gets junk in it.
const missedDialog = ref(false)
const missedReason = ref('')
const MISSED_REASONS = [
  'Ran out of time',
  'Work / shift ran over',
  'Ill or run down',
  'Sore or a niggle',
  'Weather or travel',
  'Did something else instead',
]

async function setStatus(status, note) {
  saving.value = true
  try {
    const res = await api.editSession({
      session_id: props.session.id, status,
      ...(note !== undefined ? { status_note: note } : {}),
    })
    result.value = res
    emit('saved', res)
    emit('update:modelValue', false)
  } finally { saving.value = false }
}

const isDone = computed(() =>
  ['completed', 'modified', 'substituted'].includes(props.session?.status))

async function remove() {
  saving.value = true
  try {
    await api.editSession({ session_id: props.session.id, delete: true })
    emit('deleted')
    emit('update:modelValue', false)
  } finally { saving.value = false }
}

// Archive rather than delete: the session stays on record (and in its week's
// history) but leaves compliance, planning and linking, and a regenerated
// week neither reads nor replaces it. Restored from the calendar's "Show
// archived" view.
async function toggleArchived() {
  saving.value = true
  try {
    const res = await api.archive({
      type: 'session', id: props.session.id, archived: !props.session.archived,
    })
    emit('saved', res)
    emit('update:modelValue', false)
  } finally { saving.value = false }
}

const sportOptions = Object.keys(SPORTS)
  .filter(k => k !== 'other')
  .map(k => ({ value: k, title: SPORTS[k].label }))
</script>

<template>
  <v-dialog
    :model-value="modelValue" max-width="760" scrollable
    @update:model-value="$emit('update:modelValue', $event)"
  >
    <v-card v-if="session" color="surface">
      <v-card-title class="d-flex align-center ga-2 py-3">
        <v-icon :icon="sport(form.sport).icon" :color="sport(form.sport).color" size="20" />
        <span class="text-body-1">Edit session</span>
        <v-chip v-if="form.key" size="x-small" variant="tonal" color="warning">key</v-chip>
      </v-card-title>
      <v-divider />

      <v-card-text>
        <!-- Moved to follow the activity it was linked to. Said plainly here
             because the date field below shows the new day, and without this
             the session looks as though it was always planned for it. -->
        <v-alert
          v-if="session?.planned_date"
          variant="tonal" density="compact" class="mb-3 text-caption"
          icon="mdi-calendar-arrow-right"
        >
          Planned for {{ dateLabel(session.planned_date) }}, completed
          {{ weekdayName(session.date) }} — moved to match. It still counts
          toward the week it was planned in. Unlinking the activity puts it
          back.
        </v-alert>

        <!-- Why matching gave this session its status. A "Modified" badge on
             its own invites the question and answers nothing. -->
        <v-alert
          v-if="session?.link_note"
          variant="tonal" density="compact" class="mb-3 text-caption"
          icon="mdi-scale-balance"
        >
          {{ session.link_note }}
        </v-alert>

        <!-- What was actually recorded, beside what was asked for.
             The card shows a condensed version; this is the place someone
             opens to ask "modified how?", so it answers with the numbers
             rather than making them close the dialog and squint at a chip. -->
        <div v-if="actual" class="recorded mb-3 pa-3 rounded">
          <div class="d-flex align-center ga-2 mb-2">
            <v-icon :icon="sport(actual.sport).icon" :color="sport(actual.sport).color" size="16" />
            <span class="text-body-2">{{ actual.name }}</span>
            <v-chip size="x-small" variant="tonal" class="ml-1">recorded</v-chip>
          </div>
          <v-table density="compact" class="compare">
            <thead>
              <tr>
                <th class="text-caption text-disabled"></th>
                <th class="text-caption text-disabled">Planned</th>
                <th class="text-caption text-disabled">Actual</th>
              </tr>
            </thead>
            <tbody>
              <tr>
                <td class="text-caption text-disabled">Duration</td>
                <td class="text-caption mono">{{ mins(session.duration_min) }}</td>
                <td class="text-caption mono">
                  {{ mins(Math.round(actual.duration_s / 60)) }}
                </td>
              </tr>
              <tr>
                <td class="text-caption text-disabled">Intensity</td>
                <td class="text-caption">{{ session.intensity }}</td>
                <td class="text-caption">{{ actual.intensity || '—' }}</td>
              </tr>
              <tr v-if="actual.distance_m || session.distance_m">
                <td class="text-caption text-disabled">Distance</td>
                <td v-if="session.distance_m" class="text-caption mono">
                  {{ distance(session.distance_m, session.sport) }}
                </td>
                <td v-else class="text-caption text-disabled">—</td>
                <td class="text-caption mono">{{ distance(actual.distance_m, actual.sport) || '—' }}</td>
              </tr>
              <tr v-if="actual.avg_hr">
                <td class="text-caption text-disabled">Avg HR</td>
                <td class="text-caption text-disabled">—</td>
                <td class="text-caption mono">{{ actual.avg_hr }} bpm</td>
              </tr>
              <tr v-if="actual.elevation_gain_m">
                <td class="text-caption text-disabled">Climbing</td>
                <td class="text-caption text-disabled">—</td>
                <td class="text-caption mono">{{ elevation(actual.elevation_gain_m) }}</td>
              </tr>
            </tbody>
          </v-table>
          <div class="text-caption text-disabled mt-2">
            Recorded {{ dateLabel(actual.start_time.slice(0, 10)) }}
            at {{ actual.start_time.slice(11, 16) }}. Editing the fields below
            changes the plan, not what was recorded.
          </div>
        </div>

        <v-text-field
          v-model="form.title" label="Title" density="compact" variant="outlined" class="mb-1"
        />

        <v-row dense>
          <v-col cols="6" sm="3">
            <v-text-field
              v-model="form.date" label="Date" type="date"
              density="compact" variant="outlined"
            />
          </v-col>
          <v-col cols="6" sm="3">
            <v-text-field
              v-model="form.start_time" label="Start" type="time"
              density="compact" variant="outlined"
            />
          </v-col>
          <v-col :cols="isStrength ? 12 : 6" :sm="isStrength ? 6 : 3">
            <v-text-field
              v-model.number="form.duration_min" label="Minutes" type="number"
              density="compact" variant="outlined"
              @update:model-value="durationTouched = true"
            />
          </v-col>
          <!-- Beside minutes: the two are the session's volume, and this is
               what a recorded activity is matched against where it is set.
               Blank means the session is prescribed by time. -->
          <v-col v-if="!isStrength" cols="6" sm="3">
            <v-text-field
              v-model="distanceField" :label="`Distance (${distanceUnit})`"
              type="number" min="0" :step="distanceUnit === 'yd' ? 25 : 0.1"
              density="compact" variant="outlined"
              :hint="timeGoverned && form.distance_m ? 'Easy runs and rides match on time' : ''"
              :persistent-hint="timeGoverned && !!form.distance_m"
            />
          </v-col>

          <v-col cols="12" sm="3">
            <v-select
              v-model="form.sport" :items="sportOptions" label="Sport"
              density="compact" variant="outlined"
              @update:model-value="form.venue = ''"
            />
          </v-col>
          <v-col cols="12" sm="4">
            <v-select
              v-model="form.intensity" :items="INTENSITIES" label="Intensity"
              density="compact" variant="outlined"
            />
          </v-col>
          <v-col cols="12" sm="5">
            <v-select
              v-model="form.venue" :items="venueOptions" label="Where"
              density="compact" variant="outlined" clearable
            >
              <template #item="{ props: ip, item }">
                <v-list-item v-bind="ip" :subtitle="item.raw.raw?.note">
                  <template #prepend>
                    <v-icon
                      :icon="venue(item.value)?.icon || 'mdi-map-marker-outline'"
                      size="16" class="mr-2"
                    />
                  </template>
                </v-list-item>
              </template>
            </v-select>
          </v-col>
        </v-row>

        <v-alert
          v-if="venueWarning" type="warning" variant="tonal"
          density="compact" class="mb-3 text-caption"
        >{{ venueWarning }}</v-alert>
        <p v-else-if="selectedVenue?.note" class="text-caption text-medium-emphasis mb-3">
          <v-icon icon="mdi-information-outline" size="13" /> {{ selectedVenue.note }}
        </p>

        <v-switch
          v-model="form.key" label="Key session" color="warning"
          density="compact" hide-details class="mb-1"
        />
        <p class="text-caption text-medium-emphasis mb-3">
          Key sessions are protected when the plan is rearranged or trimmed.
        </p>

        <!-- Raw text here, rendered as steps on the card. Taller than it was:
             a bulleted session needs room to see its own shape while editing.

             The format hint is on focus rather than always-on: it is only
             useful while typing, and permanently parked under the field it
             explains it just crowds the dialog. -->
        <v-textarea
          v-model="form.description" label="Description" rows="5" auto-grow
          density="compact" variant="outlined"
          hint="One '- ' line per step. Indent two spaces for a cue. Close with *why*."
        />

        <!-- Strength blocks -->
        <template v-if="isStrength">
          <v-divider class="my-4" />
          <div class="d-flex align-center ga-2 mb-2">
            <span class="text-caption font-weight-medium">Structure</span>
            <v-chip v-if="estimatedMinutes" size="x-small" variant="tonal">
              ~{{ estimatedMinutes }} min
            </v-chip>
            <v-spacer />
            <v-btn
              size="x-small" variant="tonal" prepend-icon="mdi-plus"
              @click="addBlock('superset')"
            >Superset</v-btn>
            <v-btn
              size="x-small" variant="text" prepend-icon="mdi-plus"
              @click="addBlock('straight')"
            >Straight set</v-btn>
          </div>

          <div v-for="(b, bi) in blocks" :key="b.id" class="block mb-3">
            <div class="d-flex align-center ga-2 mb-2">
              <v-chip
                size="small" variant="flat"
                :color="b.kind === 'straight' ? 'secondary' : 'primary'"
                class="font-weight-bold"
              >{{ b.label }}</v-chip>

              <v-btn-toggle
                :model-value="b.kind" density="compact" variant="outlined" divided mandatory
                @update:model-value="k => changeKind(b, k)"
              >
                <v-btn
                  v-for="(k, key) in BLOCK_KINDS" :key="key" :value="key"
                  size="x-small"
                >{{ k.short }}</v-btn>
              </v-btn-toggle>

              <v-spacer />
              <v-text-field
                v-model.number="b.rounds" label="rounds" type="number"
                density="compact" variant="outlined" hide-details style="max-width: 84px"
              />
              <v-text-field
                v-model.number="b.rest_s" label="rest (s)" type="number"
                density="compact" variant="outlined" hide-details style="max-width: 92px"
              />
              <v-btn icon="mdi-delete-outline" size="x-small" variant="text" @click="removeBlock(bi)" />
            </div>

            <!-- Exercises. The bracket on the left is what makes a superset
                 read as one unit rather than a list. -->
            <div class="d-flex">
              <div v-if="b.exercises.length > 1" class="bracket" />
              <div class="flex-grow-1">
                <div
                  v-for="(e, ei) in b.exercises" :key="ei"
                  class="d-flex align-center ga-2 mb-1"
                >
                  <span class="ex-label mono">
                    {{ b.exercises.length > 1 ? `${b.label.split('/')[ei] || ''}` : b.label }}
                  </span>
                  <v-text-field
                    v-model="e.name" placeholder="Exercise" density="compact"
                    variant="outlined" hide-details
                  />
                  <v-text-field
                    v-model="e.reps" label="reps" density="compact"
                    variant="outlined" hide-details style="max-width: 84px"
                  />
                  <v-text-field
                    v-model.number="e.weight_lb" label="lb" type="number"
                    density="compact" variant="outlined" hide-details style="max-width: 84px"
                  />
                  <v-btn
                    icon="mdi-close" size="x-small" variant="text"
                    @click="removeExercise(b, ei)"
                  />
                </div>
              </div>
            </div>

            <div class="d-flex align-center ga-2 mt-1">
              <v-btn size="x-small" variant="text" prepend-icon="mdi-plus" @click="addExercise(b)">
                Add exercise
              </v-btn>
              <span v-if="b.kind !== 'straight'" class="text-caption text-disabled">
                No rest between exercises · {{ b.rest_s }}s after each round
              </span>
            </div>
          </div>

          <div v-if="!blocks.length" class="text-caption text-medium-emphasis py-2">
            No structure yet. Add a superset or a straight set.
          </div>
        </template>

        <!-- Result of the last save -->
        <template v-if="result">
          <v-divider class="my-4" />
          <div class="d-flex align-center ga-2 mb-2">
            <span class="text-caption">Week sequence</span>
            <v-chip
              size="x-small" variant="tonal"
              :color="result.quality_score >= 0.95 ? 'success'
                : result.quality_score >= 0.7 ? 'warning' : 'error'"
            >{{ Math.round(result.quality_score * 100) }}%</v-chip>
          </div>
          <div
            v-for="(w, i) in (result.warnings || [])" :key="i"
            class="d-flex align-start ga-2 py-1"
          >
            <v-chip size="x-small" variant="tonal" color="warning" density="compact">
              {{ w.severity }}
            </v-chip>
            <span class="text-caption text-medium-emphasis">{{ w.message }}</span>
          </div>
          <p v-if="result.warnings?.length" class="text-caption text-disabled mt-2 mb-0">
            Saved anyway — these are advisory.
          </p>
        </template>
      </v-card-text>

      <v-divider />
      <!-- flex-wrap: on a phone these five controls exceed the dialog width
           and the leftmost one gets clipped off the edge entirely. -->
      <v-card-actions class="py-3 flex-wrap ga-1">
        <v-btn
          v-if="!confirmDelete" color="error" variant="text" size="small"
          prepend-icon="mdi-delete-outline" @click="confirmDelete = true"
        >Delete</v-btn>
        <v-btn
          v-if="!confirmDelete" variant="text" size="small" :loading="saving"
          :prepend-icon="session.archived ? 'mdi-archive-arrow-up-outline' : 'mdi-archive-arrow-down-outline'"
          @click="toggleArchived"
        >{{ session.archived ? 'Restore' : 'Archive' }}
          <v-tooltip activator="parent" location="top">
            {{ session.archived
              ? 'Count this session again in compliance and planning'
              : 'Keep it on record, but out of compliance, planning and linking' }}
          </v-tooltip>
        </v-btn>
        <template v-else>
          <span class="text-caption text-medium-emphasis mx-2">Delete this session?</span>
          <v-btn variant="text" size="small" @click="confirmDelete = false">No</v-btn>
          <v-btn color="error" variant="flat" size="small" :loading="saving" @click="remove">
            Yes
          </v-btn>
        </template>
        <v-spacer />
        <!-- Marking done is a different action from saving edits, so it gets
             its own control rather than a status dropdown buried in the form. -->
        <v-btn
          v-if="!isDone" variant="tonal" size="small" color="success"
          :prepend-icon="mobile ? undefined : 'mdi-check'" :loading="saving"
          @click="setStatus('completed')"
        >
          Mark done
          <v-tooltip activator="parent" location="top" max-width="280">
            For sessions your watch never recorded. Ones that match a Garmin
            activity are marked automatically.
          </v-tooltip>
        </v-btn>
        <v-btn
          v-else variant="text" size="small" :loading="saving"
          prepend-icon="mdi-undo" @click="setStatus('planned')"
        >Mark not done</v-btn>
        <!-- Missed is a distinct outcome from not-yet-done: it tells the
             weekly assessment this session was skipped rather than still
             pending, which is what compliance actually measures. -->
        <v-btn
          v-if="session?.status !== 'missed'" variant="text" size="small"
          color="warning"
          :prepend-icon="mobile ? undefined : 'mdi-close-circle-outline'"
          :loading="saving" @click="missedDialog = true"
        >
          <span v-if="mobile">Missed</span><span v-else>Mark missed</span>
          <v-tooltip activator="parent" location="top" max-width="280">
            Skipped rather than still to do. Counts against compliance, which
            is what the weekly review reads.
          </v-tooltip>
        </v-btn>
        <v-btn variant="text" size="small" @click="$emit('update:modelValue', false)">
          {{ result ? 'Close' : 'Cancel' }}
        </v-btn>
        <v-btn color="primary" variant="flat" size="small" :loading="saving" @click="save">
          Save
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>

  <!-- Why it was missed. Optional by design: a required field produces
       "n/a" rather than information. -->
  <v-dialog v-model="missedDialog" max-width="440">
    <v-card color="surface">
      <v-card-title class="text-body-1 py-3">What got in the way?</v-card-title>
      <v-divider />
      <v-card-text>
        <p class="text-caption text-medium-emphasis mb-3">
          Optional, but it changes next week. Being ill and running out of time
          lead to different plans.
        </p>
        <div class="d-flex ga-1 flex-wrap mb-3">
          <v-chip
            v-for="r in MISSED_REASONS" :key="r"
            size="small" variant="outlined" color="primary"
            @click="missedReason = r"
          >{{ r }}</v-chip>
        </div>
        <v-text-field
          v-model="missedReason" label="Reason" density="compact"
          variant="outlined" hide-details
          @keydown.enter="missedDialog = false; setStatus('missed', missedReason)"
        />
      </v-card-text>
      <v-card-actions class="py-2">
        <v-btn
          size="small" variant="text"
          @click="missedDialog = false; setStatus('missed', '')"
        >Skip</v-btn>
        <v-spacer />
        <v-btn size="small" variant="text" @click="missedDialog = false">Cancel</v-btn>
        <v-btn
          size="small" variant="flat" color="warning" :loading="saving"
          @click="missedDialog = false; setStatus('missed', missedReason)"
        >Mark missed</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.block {
  background: rgba(255, 255, 255, 0.03);
  border: 1px solid rgba(255, 255, 255, 0.07);
  border-radius: 8px;
  padding: 10px 12px;
}
/* The bracket is what visually binds a superset into one unit. */
.bracket {
  width: 10px;
  margin-right: 8px;
  border-left: 2px solid rgb(var(--v-theme-primary));
  border-top: 2px solid rgb(var(--v-theme-primary));
  border-bottom: 2px solid rgb(var(--v-theme-primary));
  border-radius: 4px 0 0 4px;
  opacity: 0.55;
}
.ex-label {
  width: 26px;
  font-size: 11px;
  color: rgba(255, 255, 255, 0.5);
}

/* The recorded activity, set apart from the editable plan fields so it is
   obviously a record rather than something to change. */
.recorded {
  background: rgba(255, 255, 255, 0.03);
  border: 1px solid rgba(255, 255, 255, 0.07);
}
.compare :deep(table) { background: transparent; }
.compare :deep(th),
.compare :deep(td) {
  height: auto !important;
  padding: 2px 8px 2px 0 !important;
  border-bottom: none !important;
}
</style>
