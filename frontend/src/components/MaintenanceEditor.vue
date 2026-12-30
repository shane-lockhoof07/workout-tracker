<script setup>
import { computed, ref, watch } from 'vue'
import { api, errorText } from '../lib/api'
import { SPORTS, fromMiles, isoDate, toMiles } from '../lib/format'

// Making or changing a job: what it is, how often, and what counts towards it.
const open = defineModel({ type: Boolean })
const props = defineProps({
  item: { type: Object, default: null }, // null = new
  gear: { type: Array, required: true },
  distanceUnit: { type: String, required: true },
})
const emit = defineEmits(['saved'])

// Places to start. The intervals are common advice, and there to be changed.
const PRESETS = [
  { name: 'Clean and grease the chain', measure: 'distance', miles: 150, sport: 'bike', kind: 'Bike' },
  { name: 'Check the chain for wear', measure: 'distance', miles: 500, sport: 'bike', kind: 'Bike' },
  { name: 'Defog the goggles', measure: 'sessions', every: 2, sport: 'swim' },
  { name: 'Replace running shoes', measure: 'distance', miles: 400, sport: 'run', kind: 'Shoes' },
]

const km = computed(() => props.distanceUnit === 'km')
const MEASURES = computed(() => [
  { value: 'distance', title: km.value ? 'kilometers' : 'miles' }, { value: 'sessions', title: 'sessions' },
  { value: 'time', title: 'hours' }, { value: 'days', title: 'days' },
])
const toShown = (measure, v) => {
  if (measure === 'distance') v = km.value ? v / 1000 : toMiles(v)
  if (measure === 'time') v /= 3600
  return Math.round(v * 100) / 100
}
const toStored = (measure, v) => {
  if (measure === 'distance') return km.value ? v * 1000 : fromMiles(v)
  return measure === 'time' ? v * 3600 : v
}

const form = ref({})
const saving = ref(false)
const error = ref('')
const confirmDelete = ref(false)

watch(open, (v) => {
  if (!v) return
  error.value = ''
  confirmDelete.value = false
  const m = props.item
  form.value = {
    name: m?.name || '', notes: m?.notes || '', measure: m?.measure || 'distance',
    every: m ? toShown(m.measure, m.every) : '',
    counts: m?.gear_id ? `gear:${m.gear_id}` : `sport:${m ? m.sport : 'bike'}`,
    indoor: m?.indoor ?? true, last_done: isoDate(new Date()),
  }
})

const counts = computed(() => {
  // Gear in use first; retired only where a job has it already.
  const mine = props.gear.filter(g => !g.retired || g.id === props.item?.gear_id)
  const out = mine.map(g => ({ value: `gear:${g.id}`, title: g.name }))
  if (props.item?.gear_missing) out.push({ value: `gear:${props.item.gear_id}`, title: 'Gear no longer in Garmin' })
  for (const [k, s] of Object.entries(SPORTS)) out.push({ value: `sport:${k}`, title: `All ${s.label.toLowerCase()} sessions` })
  out.push({ value: 'sport:', title: 'Every session' })
  return out
})
// Garmin already says which rides used a bike, indoors or out, so this is only
// a question when counting a whole sport.
const asksIndoor = computed(() => ['sport:bike', 'sport:'].includes(form.value.counts))
const onGear = computed(() => form.value.counts?.startsWith('gear:'))

function usePreset(p) {
  // The athlete's own bike or shoes when there is only one it could be.
  const own = props.gear.filter(g => p.kind && g.kind === p.kind && !g.retired)
  Object.assign(form.value, {
    name: p.name, measure: p.measure,
    every: p.miles ? (km.value ? Math.round(fromMiles(p.miles) / 10000) * 10 : p.miles) : p.every,
    counts: own.length === 1 ? `gear:${own[0].id}` : `sport:${p.sport}`,
  })
}

async function send(run, fallback) {
  saving.value = true
  error.value = ''
  try {
    emit('saved', await run())
    open.value = false
  } catch (e) {
    error.value = errorText(e, fallback)
  } finally { saving.value = false }
}
function save() {
  const f = form.value
  const id = f.counts.slice(f.counts.indexOf(':') + 1)
  const typed = Number(f.every)
  // The untouched box is a rounded figure: send back the exact one.
  const same = props.item && props.item.measure === f.measure && toShown(f.measure, props.item.every) === typed
  const body = {
    name: f.name, notes: f.notes, measure: f.measure, every: same ? props.item.every : toStored(f.measure, typed),
    sport: f.counts.startsWith('sport:') ? id : '', gear_id: f.counts.startsWith('gear:') ? id : '', indoor: f.indoor,
  }
  if (!props.item) body.last_done = f.last_done
  send(() => api.saveMaintenance(body, props.item?.id), 'Could not save')
}
const remove = () => send(() => api.deleteMaintenance(props.item.id), 'Could not delete')
</script>

<template>
  <v-dialog v-model="open" max-width="520" scrollable>
    <v-card color="surface">
      <v-card-title class="text-body-1 py-3">{{ item ? 'Edit job' : 'New job' }}</v-card-title>
      <v-divider />
      <v-card-text>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3">{{ error }}</v-alert>
        <div v-if="!item" class="d-flex flex-wrap ga-2 mb-4">
          <v-btn
            v-for="p in PRESETS" :key="p.name" height="44" size="small" variant="outlined" class="text-none"
            @click="usePreset(p)"
          >{{ p.name }}</v-btn>
        </div>
        <v-text-field
          v-model="form.name" label="What to do" maxlength="80" variant="outlined" hide-details class="mb-3"
          placeholder="e.g. Defog the goggles"
        />
        <v-row dense class="mb-1">
          <v-col cols="5">
            <v-text-field
              v-model="form.every" label="Every" type="number" min="0" inputmode="decimal" variant="outlined" hide-details
            />
          </v-col>
          <v-col cols="7">
            <v-select v-model="form.measure" :items="MEASURES" label="Unit" variant="outlined" hide-details />
          </v-col>
        </v-row>
        <template v-if="form.measure !== 'days'">
          <v-select v-model="form.counts" :items="counts" label="Counting" variant="outlined" hide-details class="mt-2" />
          <div v-if="!gear.length" class="text-caption text-medium-emphasis mt-1">
            Bikes and shoes you add as gear in Garmin Connect show up here after a sync.
          </div>
          <div v-else-if="onGear" class="text-caption text-medium-emphasis mt-1">
            Counts the sessions that have this gear in Garmin Connect, indoors and out.
          </div>
          <v-switch v-if="asksIndoor" v-model="form.indoor" label="Count indoor rides" color="primary" hide-details />
        </template>
        <v-text-field
          v-if="!item" v-model="form.last_done" label="Last done" type="date" :max="isoDate(new Date())"
          variant="outlined" class="mt-3" persistent-hint hint="Counting starts after this day, or from now if it is today."
        />
        <v-textarea
          v-model="form.notes" label="Notes" maxlength="500" rows="2" auto-grow variant="outlined" hide-details class="mt-3"
          placeholder="Which lube, how you like it done"
        />
        <v-alert v-if="confirmDelete" type="warning" variant="tonal" density="compact" class="mt-4">
          Delete this job and its history?
          <div class="d-flex ga-2 mt-2">
            <v-btn variant="text" height="44" @click="confirmDelete = false">Keep</v-btn>
            <v-btn color="error" variant="flat" height="44" :loading="saving" @click="remove">Delete</v-btn>
          </div>
        </v-alert>
      </v-card-text>
      <v-divider />
      <v-card-actions class="py-3">
        <v-btn v-if="item" color="error" variant="text" height="44" @click="confirmDelete = true">Delete</v-btn>
        <v-spacer />
        <v-btn variant="text" height="44" @click="open = false">Cancel</v-btn>
        <v-btn
          color="primary" variant="flat" height="44" :loading="saving"
          :disabled="!form.name?.trim() || !(Number(form.every) > 0)" @click="save"
        >{{ item ? 'Save' : 'Create' }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
