<script setup>
import { ref, computed, watch } from 'vue'
import { api, currentUser, users } from '../lib/api'
import { EVENT_KINDS, sport, parseTime, formatTime, toMiles, fromMiles, toYards, toFeet, fromFeet, toPounds, fromPounds } from '../lib/format'

const props = defineProps({
  modelValue: { type: Boolean, default: false },
  event: { type: Object, default: null }, // null = create
})
const emit = defineEmits(['update:modelValue', 'saved', 'deleted'])

const blank = () => ({
  name: '', kind: 'run', date: '', end_date: '', priority: 'B',
  location: '', altitude_m: null, arrive_days_before: 0, notes: '',
  sub_events: [...(EVENT_KINDS.run.legs || [])],
  goal_lifts: [],
})

// The usual three, ready to fill in; the ones left blank are not saved.
const usualLifts = () => ['Back squat', 'Bench press', 'Deadlift'].map(lift => ({ lift, weight_kg: 0 }))

const form = ref(blank())
const targets = ref({})     // discipline ('' = overall) -> "h:mm:ss"
const saving = ref(false)
const deleting = ref(false)
const error = ref('')
const confirmDelete = ref(false)

// What the user has typed into each converted field (altitude, leg distance,
// leg elevation gain), keyed by field. Those inputs are shown in feet, miles
// or yards but stored in metres; deriving the shown value back from metres on
// every keystroke rounded it under the cursor (1 ft -> 0 m -> blank, 5 ft ->
// 2 m -> 7 ft), so the typed text is what the field shows until the value
// is replaced from elsewhere.
const drafts = ref({})
const shown = (key, fallback) => (key in drafts.value ? drafts.value[key] : fallback)
function typed(key, v, commit) {
  drafts.value[key] = v
  commit(v)
}

const isEdit = computed(() => !!props.event?.id)
const meta = computed(() => EVENT_KINDS[form.value.kind] || EVENT_KINDS.other)

const homeAltitude = computed(
  () => users.value.find(u => u.id === currentUser.value)?.home_altitude_m ?? 0
)

watch(() => props.modelValue, (open) => {
  if (!open) return
  error.value = ''
  confirmDelete.value = false
  drafts.value = {}
  if (props.event) {
    form.value = {
      ...blank(), ...props.event,
      sub_events: (props.event.sub_events || []).map(s => ({ ...s })),
      goal_lifts: (props.event.goal_lifts || []).map(l => ({ ...l })),
    }
    if (form.value.kind === 'strength' && !form.value.goal_lifts.length) form.value.goal_lifts = usualLifts()
    const t = {}
    for (const x of props.event.targets || []) t[x.discipline || ''] = formatTime(x.target_time_s)
    targets.value = t
  } else {
    form.value = blank()
    targets.value = {}
  }
})

// Changing the kind swaps in that kind's standard legs, unless the user has
// already customised them on an existing event.
function onKindChange(kind) {
  const k = EVENT_KINDS[kind]
  drafts.value = {}
  form.value.sub_events = (k?.legs || []).map(l => ({ ...l }))
  targets.value = {}
  if (kind === 'strength' && !form.value.goal_lifts.length) form.value.goal_lifts = usualLifts()
}

function removeLift(i) {
  form.value.goal_lifts.splice(i, 1)
  // The typed text is kept by position, and the positions just moved.
  for (const k of Object.keys(drafts.value)) if (k.startsWith('lift')) delete drafts.value[k]
}

// Distances are shown in the units each sport uses and stored in metres.
function displayDistance(leg) {
  if (!leg.distance_m) return null
  return leg.discipline === 'swim'
    ? Math.round(toYards(leg.distance_m))
    : Number(toMiles(leg.distance_m).toFixed(2))
}
function setDistance(leg, v) {
  const n = Number(v) || 0
  leg.distance_m = leg.discipline === 'swim' ? n * 0.9144 : fromMiles(n)
}

function setRunDistance(m) {
  delete drafts.value.dist0
  if (form.value.sub_events.length) form.value.sub_events[0].distance_m = m
  else form.value.sub_events = [{ discipline: 'run', distance_m: m }]
}

const altitudeGain = computed(() => {
  if (!form.value.altitude_m) return null
  return form.value.altitude_m - homeAltitude.value
})

// Live altitude advice, so the effect is visible while entering the event
// rather than only after saving. Mirrors the backend model.
const altitudeAdvice = computed(() => {
  const gain = altitudeGain.value
  if (gain == null) return null
  const gainFt = Math.round(toFeet(gain))
  if (gain < -300 && gain > -1200) {
    return { tone: 'warning',
      text: `You live ${Math.abs(gainFt).toLocaleString()} ft above this. Descending isn't ` +
        `automatically free — acute performance can dip.` }
  }
  if (gainFt <= 3000) {
    return gain > 200
      ? { tone: 'info', text: `${gainFt.toLocaleString()} ft above home — within your adapted range.` }
      : null
  }
  const raw = 1.5 * (gainFt - 3000) / 1000
  const days = Number(form.value.arrive_days_before) || 0
  const acc = days > 0 ? Math.min(0.85, 1 - Math.exp(-days / 7)) : 0
  const adj = raw * (1 - acc)
  return {
    tone: adj > 2 ? 'warning' : 'info',
    text: days > 0
      ? `${gainFt.toLocaleString()} ft above home. Arriving ${days} day${days > 1 ? 's' : ''} early leaves ~${adj.toFixed(1)}% expected decrement.`
      : `${gainFt.toLocaleString()} ft above home with no acclimatization: ~${adj.toFixed(1)}% slower. Arriving 6+ days early recovers about half.`,
  }
})

const targetRows = computed(() => {
  const rows = []
  if (form.value.sub_events.length > 1) {
    rows.push({ key: '', label: 'Overall', icon: 'mdi-flag-checkered' })
    for (const se of form.value.sub_events) {
      rows.push({ key: se.discipline, label: sport(se.discipline).label, icon: sport(se.discipline).icon })
    }
  } else if (form.value.sub_events.length === 1) {
    rows.push({ key: '', label: 'Finish time', icon: 'mdi-flag-checkered' })
  }
  return rows
})

async function save() {
  error.value = ''
  saving.value = true
  try {
    const ts = []
    // Only the times on screen: a single-leg race also holds a copy under its
    // leg, and sending the old copy back left it with two different targets.
    for (const { key: discipline } of targetRows.value) {
      const secs = parseTime(targets.value[discipline])
      if (secs > 0) ts.push({ discipline, target_time_s: secs })
    }
    // A single-discipline race stores the same time as both overall and leg,
    // so the readiness model has a per-discipline target to score against.
    if (form.value.sub_events.length === 1 && targets.value[''] ) {
      const secs = parseTime(targets.value[''])
      if (secs > 0) ts.push({ discipline: form.value.sub_events[0].discipline, target_time_s: secs })
    }

    const payload = {
      ...form.value,
      // altitude_m is an integer on the backend and this value came from a
      // feet→metres conversion, so it must be rounded rather than passed
      // through as a float.
      altitude_m: Math.round(Number(form.value.altitude_m) || 0),
      arrive_days_before: Math.round(Number(form.value.arrive_days_before) || 0),
      sub_events: form.value.sub_events.map(s => ({
        ...s,
        distance_m: Number(s.distance_m) || 0,
        elevation_gain_m: Number(s.elevation_gain_m) || 0,
      })),
      goal_lifts: form.value.goal_lifts.filter(l => l.weight_kg > 0),
      targets: ts,
    }
    const saved = isEdit.value
      ? await api.updateEvent(props.event.id, payload)
      : await api.createEvent(payload)
    emit('saved', saved)
    emit('update:modelValue', false)
  } catch (e) {
    error.value = e.response?.data?.error || e.message || 'Could not save'
  } finally {
    saving.value = false
  }
}

async function remove() {
  deleting.value = true
  try {
    await api.deleteEvent(props.event.id)
    emit('deleted', props.event.id)
    emit('update:modelValue', false)
  } finally {
    deleting.value = false
  }
}

const kindItems = Object.entries(EVENT_KINDS).map(([value, v]) => ({ value, title: v.label }))
</script>

<template>
  <v-dialog
    :model-value="modelValue" max-width="720" scrollable
    @update:model-value="$emit('update:modelValue', $event)"
  >
    <v-card color="surface">
      <v-card-title class="d-flex align-center ga-2 py-3">
        <v-icon :icon="meta.icon" color="primary" size="20" />
        <span class="text-body-1">{{ isEdit ? 'Edit event' : 'New event' }}</span>
      </v-card-title>
      <v-divider />

      <v-card-text>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4">
          {{ error }}
        </v-alert>

        <v-row dense>
          <v-col cols="12" sm="7">
            <v-text-field
              v-model="form.name" label="Event name" density="compact"
              variant="outlined" autofocus placeholder="e.g. Boulder 70.3"
            />
          </v-col>
          <v-col cols="12" sm="5">
            <v-select
              :model-value="form.kind" :items="kindItems" label="Type"
              density="compact" variant="outlined"
              @update:model-value="v => { form.kind = v; onKindChange(v) }"
            />
          </v-col>

          <v-col cols="6" sm="4">
            <v-text-field
              v-model="form.date" label="Date" type="date"
              density="compact" variant="outlined"
            />
          </v-col>
          <v-col v-if="meta.multiDay" cols="6" sm="4">
            <v-text-field
              v-model="form.end_date" label="End date" type="date"
              density="compact" variant="outlined"
            />
          </v-col>
          <v-col cols="6" :sm="meta.multiDay ? 4 : 4">
            <v-select
              v-model="form.priority" :items="[
                { value: 'A', title: 'A — peak for this' },
                { value: 'B', title: 'B — important' },
                { value: 'C', title: 'C — train through' },
              ]" label="Priority" density="compact" variant="outlined"
            />
          </v-col>
          <v-col v-if="!meta.multiDay" cols="12" sm="4">
            <v-text-field
              v-model="form.location" label="Location" density="compact"
              variant="outlined" placeholder="Boulder, CO"
            />
          </v-col>
          <v-col v-if="meta.multiDay" cols="12">
            <v-text-field
              v-model="form.location" label="Location" density="compact" variant="outlined"
            />
          </v-col>
        </v-row>

        <v-alert
          v-if="meta.hint" type="info" variant="tonal" density="compact"
          class="mb-3 text-caption"
        >{{ meta.hint }}</v-alert>

        <!-- Legs -->
        <template v-if="form.sub_events.length">
          <div class="text-caption font-weight-medium mt-2 mb-2">
            {{ meta.multisport ? 'Legs' : 'Distance' }}
          </div>

          <div v-if="meta.distancePresets" class="d-flex ga-1 flex-wrap mb-3">
            <v-chip
              v-for="p in meta.distancePresets" :key="p.label"
              size="x-small" variant="tonal"
              :color="form.sub_events[0]?.distance_m === p.m ? 'primary' : undefined"
              @click="setRunDistance(p.m)"
            >{{ p.label }}</v-chip>
          </div>

          <div
            v-for="(leg, i) in form.sub_events" :key="i"
            class="d-flex align-center ga-2 mb-2"
          >
            <v-icon :icon="sport(leg.discipline).icon" :color="sport(leg.discipline).color" size="16" />
            <span class="text-caption" style="width: 58px">{{ sport(leg.discipline).label }}</span>
            <!-- Swim legs are entered in yards; everything else in miles.
                 Storage stays metric. -->
            <v-text-field
              :model-value="shown(`dist${i}`, displayDistance(leg))"
              :label="leg.discipline === 'swim' ? 'yards' : 'miles'"
              type="number" step="0.1"
              density="compact" variant="outlined" hide-details style="max-width: 120px"
              @update:model-value="v => typed(`dist${i}`, v, x => setDistance(leg, x))"
            />
            <v-text-field
              :model-value="shown(`gain${i}`, leg.elevation_gain_m ? Math.round(toFeet(leg.elevation_gain_m)) : null)"
              label="elev gain (ft)" type="number"
              density="compact" variant="outlined" hide-details style="max-width: 140px"
              @update:model-value="v => typed(`gain${i}`, v, x => leg.elevation_gain_m = fromFeet(Number(x) || 0))"
            />
          </div>
        </template>

        <!-- Altitude -->
        <v-divider class="my-4" />
        <div class="text-caption font-weight-medium mb-2">Altitude</div>
        <div class="d-flex ga-3 align-start flex-wrap">
          <v-text-field
            :model-value="shown('alt', form.altitude_m ? Math.round(toFeet(form.altitude_m)) : null)"
            label="Event altitude (ft)" type="number"
            density="compact" variant="outlined" style="max-width: 190px"
            :hint="`You live at ${Math.round(toFeet(homeAltitude)).toLocaleString()} ft`"
            persistent-hint
            @update:model-value="v => typed('alt', v, x => form.altitude_m = fromFeet(Number(x) || 0))"
          />
          <v-text-field
            v-model.number="form.arrive_days_before" label="Arrive days early" type="number"
            density="compact" variant="outlined" style="max-width: 170px"
            hint="Acclimatization credit" persistent-hint
          />
        </div>
        <v-alert
          v-if="altitudeAdvice" :type="altitudeAdvice.tone" variant="tonal"
          density="compact" class="mt-3 text-caption" icon="mdi-image-filter-hdr"
        >{{ altitudeAdvice.text }}</v-alert>

        <!-- Targets -->
        <template v-if="targetRows.length">
          <v-divider class="my-4" />
          <div class="d-flex align-center ga-2 mb-1">
            <span class="text-caption font-weight-medium">Target times</span>
            <span class="text-caption text-disabled">optional · h:mm:ss</span>
          </div>
          <p class="text-caption text-medium-emphasis mb-3">
            Readiness is scored relative to these. Leave blank to track fitness
            without a time goal.
          </p>
          <div v-for="row in targetRows" :key="row.key" class="d-flex align-center ga-2 mb-2">
            <v-icon :icon="row.icon" size="15" color="secondary" />
            <span class="text-caption" style="width: 84px">{{ row.label }}</span>
            <v-text-field
              v-model="targets[row.key]" density="compact" variant="outlined"
              hide-details style="max-width: 130px" placeholder="5:45:00"
            />
          </div>
        </template>

        <!-- Goal lifts -->
        <template v-if="form.kind === 'strength'">
          <v-divider class="my-4" />
          <div class="d-flex align-center ga-2 mb-1">
            <span class="text-caption font-weight-medium">Goal lifts</span>
            <span class="text-caption text-disabled">optional · one-rep max</span>
          </div>
          <p class="text-caption text-medium-emphasis mb-3">
            What you want to lift on the day. Readiness compares your latest max
            for each one with these.
          </p>
          <div v-for="(l, i) in form.goal_lifts" :key="i" class="d-flex align-center ga-2 mb-2">
            <v-text-field
              v-model="l.lift" label="Lift" density="compact" variant="outlined"
              hide-details maxlength="80" style="max-width: 220px; min-width: 0"
            />
            <v-text-field
              :model-value="shown(`lift${i}`, l.weight_kg ? Math.round(toPounds(l.weight_kg) * 10) / 10 : null)"
              label="lb" type="number" inputmode="decimal" density="compact" variant="outlined"
              hide-details class="flex-shrink-0" style="width: 82px"
              @update:model-value="v => typed(`lift${i}`, v, x => l.weight_kg = fromPounds(Number(x) || 0))"
            />
            <v-btn
              icon="mdi-close" variant="text" width="44" height="44"
              :aria-label="`Remove ${l.lift || 'this lift'}`" @click="removeLift(i)"
            />
          </div>
          <v-btn
            v-if="form.goal_lifts.length < 12" variant="text" height="44" prepend-icon="mdi-plus"
            @click="form.goal_lifts.push({ lift: '', weight_kg: 0 })"
          >Add a lift</v-btn>
        </template>

        <v-divider class="my-4" />
        <v-textarea
          v-model="form.notes" label="Notes" rows="2"
          density="compact" variant="outlined" hide-details
          placeholder="Course profile, conditions, anything the planner should know"
        />
      </v-card-text>

      <v-divider />
      <v-card-actions class="py-3">
        <template v-if="isEdit">
          <v-btn
            v-if="!confirmDelete" color="error" variant="text" size="small"
            prepend-icon="mdi-delete-outline" @click="confirmDelete = true"
          >Delete</v-btn>
          <template v-else>
            <span class="text-caption text-medium-emphasis ml-2 mr-2">Delete this event?</span>
            <v-btn variant="text" size="small" @click="confirmDelete = false">No</v-btn>
            <v-btn color="error" variant="flat" size="small" :loading="deleting" @click="remove">
              Yes, delete
            </v-btn>
          </template>
        </template>
        <v-spacer />
        <v-btn variant="text" size="small" @click="$emit('update:modelValue', false)">
          Cancel
        </v-btn>
        <v-btn
          color="primary" variant="flat" size="small" :loading="saving"
          :disabled="!form.name || !form.date" @click="save"
        >{{ isEdit ? 'Save' : 'Create event' }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
