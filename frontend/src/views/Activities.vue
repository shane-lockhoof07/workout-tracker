<script setup>
import { ref, watch, computed } from 'vue'
import { useDisplay } from 'vuetify'
import { api, currentUser } from '../lib/api'
import ActivityLaps from '../components/ActivityLaps.vue'
import RidePower from '../components/RidePower.vue'
import { sport, duration, distance, elevation, weight, toPounds, fromPounds, dateLabel, SPORTS } from '../lib/format'

const { mobile } = useDisplay()
const items = ref([])
const loading = ref(false)
const filter = ref(null)
const selected = ref(null)
const editSets = ref([])
const packWeight = ref(null)
const saving = ref(false)
// Archived activities stay on record but out of planning, compliance and
// load. Hidden unless asked for, so they can be reviewed and restored.
const showArchived = ref(false)

async function load() {
  loading.value = true
  try {
    items.value = await api.activities({
      sport: filter.value, limit: 80,
      archived: showArchived.value ? 'include' : undefined,
    })
  } finally { loading.value = false }
}
watch([currentUser, filter, showArchived], load, { immediate: true })

async function setArchived(a, archived) {
  const updated = await api.archive({ type: 'activity', id: a.id, archived })
  if (selected.value?.id === a.id) selected.value = { ...selected.value, ...updated }
  await load()
}

async function open(a) {
  selected.value = await api.activity(a.id)
  // Deleted sets stay in the payload (soft delete) but are hidden here.
  editSets.value = JSON.parse(JSON.stringify(selected.value.strength_sets || []))
  // Stored metric, edited imperial.
  packWeight.value = selected.value.pack_weight_kg
    ? Math.round(toPounds(selected.value.pack_weight_kg))
    : null
}

async function save() {
  saving.value = true
  try {
    const body = {}
    // Send the array even when empty: guarding on length meant removing every
    // set silently did nothing, because the empty result was never sent.
    if (isStrength.value) body.strength_sets = editSets.value
    if (packWeight.value != null) body.pack_weight_kg = fromPounds(Number(packWeight.value))
    const updated = await api.patchActivity(selected.value.id, body)
    selected.value = updated
    editSets.value = JSON.parse(JSON.stringify(updated.strength_sets || []))
    await load()
  } finally { saving.value = false }
}

// Strength work is the one thing Garmin often records as a duration and
// nothing else — a lift logged on the watch as "strength, 45 min", or one
// tracked in another app entirely. The editor used to appear only when Garmin
// had already returned sets, so exactly those activities could not be filled
// in.
const isStrength = computed(() => selected.value?.sport === 'strength')

let nextTempID = -1
function addSet(exercise = '') {
  editSets.value.push({
    // Negative ids mark sets the server has not seen; it assigns real ones.
    id: nextTempID--,
    exercise,
    set_num: editSets.value.filter(s => s.exercise === exercise && !s.deleted).length + 1,
    reps: 8, weight_kg: 0, source: 'user', edited: true, deleted: false,
  })
}

// Adding to an exercise that already exists, which is the common case — most
// lifts are several sets of the same movement.
function addSetTo(exercise) { addSet(exercise) }

function renameExercise(from, to) {
  for (const s of editSets.value) {
    if (s.exercise === from) {
      s.exercise = to
      s.edited = true
    }
  }
}

// Weights are stored in kilograms and shown in pounds. Rounded to the nearest
// pound going out, and back to a plain number going in — a value that
// round-trips through a text field should not accumulate float noise.
const toLb = (kg) => (kg ? Math.round(toPounds(kg)) : 0)
const fromLb = (lb) => fromPounds(Number(lb) || 0)

// Soft delete: a re-sync must never resurrect a set the user removed.
function removeSet(s) { s.deleted = true }
function restoreSet(s) { s.deleted = false }

const grouped = computed(() => {
  const m = {}
  for (const s of editSets.value) (m[s.exercise] ||= []).push(s)
  return Object.entries(m)
})

const sportOptions = Object.keys(SPORTS).map(k => ({ value: k, title: SPORTS[k].label }))
</script>

<template>
  <div class="pa-4">
    <div class="d-flex align-center ga-3 mb-4">
      <v-select
        v-model="filter" :items="sportOptions" label="Sport" clearable
        density="compact" variant="outlined" hide-details style="max-width: 200px"
      />
      <span class="text-caption text-medium-emphasis">{{ items.length }} activities</span>
      <v-spacer />
      <v-switch
        v-model="showArchived" density="compact" hide-details color="primary"
        class="flex-grow-0" label="Show archived"
      />
    </div>

    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-2" />

    <v-card flat color="surface" border class="activity-list">
      <v-list density="compact" bg-color="transparent">
        <v-list-item
          v-for="a in items" :key="a.id" @click="open(a)"
          class="border-b scroll-item" :class="{ 'archived-row': a.archived }"
        >
          <template #prepend>
            <v-icon :icon="sport(a.sport).icon" :color="sport(a.sport).color" size="18" class="mr-3" />
          </template>
          <v-list-item-title class="text-body-2">{{ a.name }}</v-list-item-title>
          <v-list-item-subtitle class="text-caption">
            {{ dateLabel(a.start_time.slice(0, 10)) }} ·
            {{ duration(a.duration_s) }}
            <span v-if="distance(a.distance_m, a.sport)"> · {{ distance(a.distance_m, a.sport) }}</span>
            <span v-if="a.avg_hr"> · {{ a.avg_hr }} bpm</span>
            <span v-if="a.power"> · {{ a.power.source === 'meter' || a.power.source === 'you' ? '' : '≈ ' }}{{ a.power.watts }} W</span>
            <span v-if="a.pack_weight_kg"> · {{ weight(a.pack_weight_kg) }} pack</span>
          </v-list-item-subtitle>
          <template #append>
            <div class="text-right">
              <v-chip v-if="a.archived" size="x-small" variant="tonal" class="mr-1">archived</v-chip>
              <v-chip size="x-small" variant="tonal" :color="sport(a.sport).color">
                {{ a.intensity }}
              </v-chip>
              <!-- The load figures are diagnostic, and on a phone they take
                   the width that the distance needs — the subtitle was
                   truncating mid-value ("1496 yd · …"). They stay one tap
                   away in the detail dialog. -->
              <div v-if="!mobile" class="text-caption text-disabled mono mt-1">
                AL {{ a.vectors.aerobic_load.toFixed(0) }} ·
                SL {{ a.vectors.structural_lower.toFixed(0) }}
              </div>
            </div>
          </template>
        </v-list-item>
      </v-list>
    </v-card>

    <!-- Detail / edit -->
    <v-dialog :model-value="!!selected" max-width="680" scrollable @update:model-value="selected = null">
      <v-card v-if="selected" color="surface">
        <v-card-title class="d-flex align-center ga-2 py-3">
          <v-icon :icon="sport(selected.sport).icon" :color="sport(selected.sport).color" />
          <span class="text-body-1">{{ selected.name }}</span>
        </v-card-title>
        <v-divider />
        <v-card-text>
          <div class="d-flex ga-6 flex-wrap mb-4 text-caption">
            <div><div class="text-medium-emphasis">Duration</div>
              <span class="mono text-body-2">{{ duration(selected.duration_s) }}</span></div>
            <div v-if="distance(selected.distance_m, selected.sport)"><div class="text-medium-emphasis">Distance</div>
              <span class="mono text-body-2">{{ distance(selected.distance_m, selected.sport) }}</span></div>
            <div v-if="selected.avg_hr"><div class="text-medium-emphasis">Avg HR</div>
              <span class="mono text-body-2">{{ selected.avg_hr }}</span></div>
            <div v-if="selected.elevation_gain_m"><div class="text-medium-emphasis">Elevation</div>
              <span class="mono text-body-2">{{ elevation(selected.elevation_gain_m) }}</span></div>
          </div>

          <RidePower
            v-if="selected.sport === 'bike'" :activity="selected" class="mb-4"
            @changed="p => { selected.power = p; const i = items.find(x => x.id === selected.id); if (i) i.power = p }"
          />
          <ActivityLaps :activity="selected" class="mb-4" />

          <!-- Pack weight: Garmin never records it, so it is always user-entered. -->
          <div v-if="['ruck','hike','hunt'].includes(selected.sport)" class="mb-4">
            <v-text-field
              v-model="packWeight" type="number" label="Pack weight (lb)"
              density="compact" variant="outlined" hide-details style="max-width: 200px"
              hint="Not recorded by Garmin — drives structural load"
              persistent-hint
            />
          </div>

          <div class="vectors mb-4">
            <div class="text-caption font-weight-medium mb-2">Load vectors</div>
            <div v-for="(v, k) in selected.vectors" :key="k" class="d-flex align-center ga-2 mb-1">
              <span class="text-caption text-medium-emphasis" style="width: 130px">
                {{ k.replace(/_/g, ' ') }}
              </span>
              <v-progress-linear
                :model-value="Math.min(v, 150) / 1.5" color="primary" height="4" rounded
                style="max-width: 180px"
              />
              <span class="text-caption mono">{{ v.toFixed(1) }}</span>
            </div>
          </div>

          <!-- Strength sets. Shown for every strength activity, not only the
               ones Garmin already filled in — a lift recorded as "45 min" with
               no set data is exactly the one worth writing down. -->
          <template v-if="isStrength">
            <div class="d-flex align-center mb-2">
              <span class="text-caption font-weight-medium">Strength sets</span>
              <v-chip
                v-if="editSets.length" size="x-small" variant="tonal" class="ml-2"
              >{{ editSets.every(s => s.source === 'user') ? 'logged by you' : 'from Garmin' }} — editable</v-chip>
              <v-spacer />
              <v-btn
                size="x-small" variant="tonal" prepend-icon="mdi-plus"
                @click="addSet()"
              >Add exercise</v-btn>
            </div>

            <p v-if="!editSets.length" class="text-caption text-medium-emphasis mb-3">
              Garmin recorded this as a duration with no set detail. Add what you
              actually did — it feeds the load model and your 1RM estimates.
            </p>
            <div v-for="[exercise, sets] in grouped" :key="exercise" class="mb-3">
              <div class="d-flex align-center ga-2 mb-1">
                <!-- Editable: a set added by hand starts with no name, and
                     Garmin's own naming is often not what you call it. -->
                <v-text-field
                  :model-value="exercise"
                  @update:model-value="renameExercise(exercise, $event)"
                  density="compact" variant="plain" hide-details
                  placeholder="Exercise name"
                  class="text-caption exercise-name"
                />
                <v-btn
                  size="x-small" variant="text" icon="mdi-plus"
                  @click="addSetTo(exercise)"
                >
                  <v-icon icon="mdi-plus" size="16" />
                  <v-tooltip activator="parent" location="top">Add a set</v-tooltip>
                </v-btn>
              </div>
              <div
                v-for="s in sets" :key="s.id"
                class="d-flex align-center ga-2 mb-1"
                :class="{ 'deleted-set': s.deleted }"
              >
                <span class="text-caption text-disabled mono" style="width: 22px">{{ s.set_num }}</span>
                <v-text-field
                  v-if="s.seconds" v-model.number="s.seconds" type="number" density="compact" variant="outlined"
                  hide-details style="max-width: 78px" label="sec" :disabled="s.deleted"
                />
                <v-text-field
                  v-else v-model.number="s.reps" type="number" density="compact" variant="outlined"
                  hide-details style="max-width: 78px" label="reps" :disabled="s.deleted"
                />
                <!-- Pounds in the UI, kilograms on the wire: everything else
                     in this app is imperial, and the store is metric. -->
                <v-text-field
                  :model-value="toLb(s.weight_kg)"
                  @update:model-value="s.weight_kg = fromLb($event)"
                  type="number" step="5" density="compact"
                  variant="outlined" hide-details style="max-width: 92px" label="lb"
                  :disabled="s.deleted"
                />
                <v-chip v-if="s.edited" size="x-small" variant="tonal" color="info">
                  edited
                  <v-tooltip activator="parent" location="top" v-if="s.garmin_original">
                    Garmin said {{ s.garmin_original.reps }} ×
                    {{ toLb(s.garmin_original.weight_kg) }} lb
                  </v-tooltip>
                </v-chip>
                <v-spacer />
                <v-btn
                  :icon="s.deleted ? 'mdi-undo' : 'mdi-delete-outline'"
                  size="x-small" variant="text"
                  @click="s.deleted ? restoreSet(s) : removeSet(s)"
                />
              </div>
            </div>
            <p class="text-caption text-disabled">
              Deletes are soft — a future Garmin re-sync will not bring them back.
            </p>
          </template>
        </v-card-text>
        <v-divider />
        <v-card-actions>
          <v-btn
            variant="text" size="small"
            :prepend-icon="selected.archived ? 'mdi-archive-arrow-up-outline' : 'mdi-archive-arrow-down-outline'"
            @click="setArchived(selected, !selected.archived)"
          >{{ selected.archived ? 'Restore' : 'Archive' }}
            <v-tooltip activator="parent" location="top">
              {{ selected.archived
                ? 'Count this activity again in planning, compliance and load'
                : 'Keep it on record, but leave it out of planning, compliance and load — for a GPS glitch, a duplicate, a walk logged as a run' }}
            </v-tooltip>
          </v-btn>
          <v-spacer />
          <v-btn variant="text" size="small" @click="selected = null">Close</v-btn>
          <v-btn color="primary" variant="flat" size="small" :loading="saving" @click="save">
            Save changes
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<style scoped>
.archived-row { opacity: 0.55; }
/* Rows fade by their place on the screen, not in the card: anything that clips
   by scrolling, as both of these do by default, would be measured instead. */
.activity-list { overflow: clip; }
.activity-list > .v-list { overflow: visible; }
.border-b { border-bottom: 1px solid rgba(255, 255, 255, 0.05); }
.deleted-set { opacity: 0.35; }
.vectors { background: rgba(255, 255, 255, 0.02); border-radius: 6px; padding: 10px; }
</style>
