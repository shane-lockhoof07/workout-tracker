<script setup>
import { ref, computed, watch } from 'vue'
import { api, errorText } from '../lib/api'
import { toMiles, fromMiles } from '../lib/format'
import { PR_SPORTS } from '../lib/prs'

// Making or changing a PR of your own: what is measured, its parts, and the
// test it shares results with.
const open = defineModel({ type: Boolean })
const props = defineProps({ tracker: { type: Object, default: null } }) // null = new
const emit = defineEmits(['saved', 'deleted'])

// Mirrors the value types in api-go/internal/testing_protocols.go, which
// validates them.
const VALUE_TYPES = [
  { value: 'time', title: 'Time' }, { value: 'weight', title: 'Weight' },
  { value: 'reps', title: 'Reps' }, { value: 'distance', title: 'Distance' },
  { value: 'pace', title: 'Pace' }, { value: 'power', title: 'Power' },
  { value: 'speed', title: 'Speed' }, { value: 'heart_rate', title: 'Heart rate' },
  { value: 'number', title: 'Other number' },
]
const UNITS_FOR = {
  distance: ['mi', 'km', 'm', 'yd', 'ft'], weight: ['lb', 'kg'],
  pace: ['/mi', '/km', '/100yd', '/100m'], power: ['W'], heart_rate: ['bpm'], speed: ['mph', 'km/h'],
}

const form = ref({})
const customTests = ref([])
const saving = ref(false)
const error = ref('')
const confirmDelete = ref(false)

watch(open, async (v) => {
  if (!v) return
  error.value = ''
  confirmDelete.value = false
  const t = props.tracker
  form.value = {
    label: t?.label || '', sport: t?.sport || '', value_type: t?.value_type || 'time', unit: t?.unit || '',
    higher_is_better: t?.higher_is_better ?? false,
    parts: (t?.parts || []).map(p => ({ ...p })),
    link: t?.link?.kind || '', lift: t?.link?.lift || '',
    miles: t?.link?.distance_m ? Math.round(toMiles(t.link.distance_m) * 1000) / 1000 : '',
  }
  try { customTests.value = await api.customProtocols() } catch { customTests.value = [] }
})

const hasResults = computed(() => (props.tracker?.results || []).some(r => !r.from_test))

function setValueType(t) {
  form.value.unit = UNITS_FOR[t]?.[0] || ''
  form.value.higher_is_better = !['time', 'pace'].includes(t)
  if (!links.value.some(l => l.value === form.value.link)) form.value.link = ''
}

// Only tests that measure the same thing can share results.
const links = computed(() => {
  const f = form.value
  const out = [{ value: '', title: 'None' }]
  if (f.value_type === 'time') out.push({ value: 'run_time_trial', title: 'Run time trial, at a distance' })
  if (f.value_type === 'weight') out.push({ value: 'one_rm', title: 'Estimated 1RM, for a lift' })
  for (const c of customTests.value) {
    if (c.value_type !== f.value_type) continue
    if (c.value_type === 'number' && (c.unit || '').toLowerCase() !== (f.unit || '').toLowerCase()) continue
    out.push({ value: c.kind, title: c.name })
  }
  // Keep showing the saved link while the tests load.
  if (f.link && !out.some(l => l.value === f.link) && props.tracker?.link?.kind === f.link) {
    out.push({ value: f.link, title: props.tracker.link_label || 'A test that no longer exists' })
  }
  return out
})

const removedParts = computed(() => {
  const kept = new Set((form.value.parts || []).map(p => p.key))
  const used = (p) => props.tracker.results.some(r => r.parts[p.key])
  return (props.tracker?.parts || []).filter(p => !kept.has(p.key) && used(p)).map(p => p.name)
})

async function save() {
  error.value = ''
  const f = form.value
  const body = {
    label: f.label, sport: f.sport, value_type: f.value_type, unit: f.unit,
    higher_is_better: f.higher_is_better, parts: f.parts.filter(p => p.name.trim()),
  }
  if (f.link === 'one_rm') body.link = { kind: f.link, lift: f.lift }
  else if (f.link === 'run_time_trial') {
    // The untouched box is a rounded figure: send back the exact distance.
    const old = props.tracker?.link?.distance_m
    const same = old && Math.round(toMiles(old) * 1000) / 1000 === Number(f.miles)
    body.link = { kind: f.link, distance_m: same ? old : fromMiles(Number(f.miles) || 0) }
  } else if (f.link) body.link = { kind: f.link }
  saving.value = true
  try {
    await api.savePRTracker(body, props.tracker?.id)
    open.value = false
    emit('saved')
  } catch (e) {
    error.value = errorText(e, 'Could not save')
  } finally { saving.value = false }
}

async function remove() {
  error.value = ''
  try {
    await api.deletePRTracker(props.tracker.id)
    open.value = false
    emit('deleted')
  } catch (e) { error.value = errorText(e, 'Could not delete') }
}
</script>

<template>
  <v-dialog v-model="open" max-width="560" scrollable>
    <v-card color="surface">
      <v-card-title class="text-body-1 py-3">{{ tracker ? 'Edit PR' : 'New PR' }}</v-card-title>
      <v-divider />
      <v-card-text>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3">
          {{ error }}
        </v-alert>
        <v-text-field
          v-model="form.label" label="Name" variant="outlined" hide-details class="mb-3"
          placeholder="e.g. Open water mile"
        />
        <v-row dense>
          <v-col cols="6">
            <v-select v-model="form.sport" :items="PR_SPORTS" label="Sport" variant="outlined" hide-details />
          </v-col>
          <v-col cols="6">
            <v-select
              v-model="form.value_type" :items="VALUE_TYPES" label="Result is a"
              variant="outlined" hide-details :disabled="hasResults"
              @update:model-value="setValueType"
            />
          </v-col>
          <v-col v-if="UNITS_FOR[form.value_type]" cols="6">
            <v-select
              v-model="form.unit" :items="UNITS_FOR[form.value_type]" label="Unit"
              variant="outlined" hide-details
            />
          </v-col>
          <v-col v-else-if="form.value_type === 'number'" cols="6">
            <v-text-field v-model="form.unit" label="Unit" variant="outlined" hide-details />
          </v-col>
          <v-col cols="6">
            <v-select
              v-model="form.higher_is_better" label="Better is" variant="outlined" hide-details
              :items="[{ value: false, title: 'Lower' }, { value: true, title: 'Higher' }]"
            />
          </v-col>
        </v-row>
        <div v-if="hasResults" class="text-caption text-medium-emphasis mt-1">
          What it measures is fixed now that it has results.
        </div>

        <div class="text-body-2 font-weight-medium mt-4">Parts</div>
        <div class="text-caption text-medium-emphasis mb-2">
          Optional. Recorded with each result and ranked by themselves, like the
          swim, T1, bike, T2 and run of a triathlon.
        </div>
        <div v-for="(p, i) in form.parts" :key="i" class="d-flex align-center ga-1 mb-2">
          <v-text-field
            v-model="p.name" :label="`Part ${i + 1}`" variant="outlined" density="comfortable" hide-details
          />
          <v-btn
            icon="mdi-arrow-up" variant="text" size="small" width="44" height="44" :disabled="i === 0"
            :aria-label="`Move ${p.name || 'part'} up`"
            @click="form.parts.splice(i - 1, 0, form.parts.splice(i, 1)[0])"
          />
          <v-btn
            icon="mdi-close" variant="text" size="small" width="44" height="44" :aria-label="`Remove ${p.name || 'part'}`"
            @click="form.parts.splice(i, 1)"
          />
        </div>
        <v-btn
          variant="text" height="44" prepend-icon="mdi-plus"
          @click="form.parts.push({ name: '' })"
        >Add part</v-btn>
        <v-alert
          v-if="removedParts.length" type="warning" variant="tonal" density="compact" class="text-caption mt-1"
        >
          Results already logged will no longer show {{ removedParts.join(', ') }}.
          To rename a part, edit its name instead.
        </v-alert>

        <div class="text-body-2 font-weight-medium mt-4">Link to a test</div>
        <div class="text-caption text-medium-emphasis mb-2">
          A result logged on either one then counts on both.
        </div>
        <v-select v-model="form.link" :items="links" label="Test" variant="outlined" hide-details />
        <v-text-field
          v-if="form.link === 'one_rm'" v-model="form.lift" label="Lift, as named on the test"
          placeholder="Overhead press" variant="outlined" hide-details class="mt-2"
        />
        <v-text-field
          v-if="form.link === 'run_time_trial'" v-model="form.miles" label="Distance" suffix="mi"
          type="number" inputmode="decimal" variant="outlined" hide-details class="mt-2"
        />

        <v-alert v-if="confirmDelete" type="warning" variant="tonal" density="compact" class="mt-4">
          Delete this PR and the results logged on it? To keep them, hide it instead.
          <div class="d-flex ga-2 mt-2">
            <v-btn variant="text" height="44" @click="confirmDelete = false">Keep</v-btn>
            <v-btn color="error" variant="flat" height="44" @click="remove">Delete</v-btn>
          </div>
        </v-alert>
      </v-card-text>
      <v-divider />
      <v-card-actions class="py-3">
        <v-btn v-if="tracker" color="error" variant="text" height="44" @click="confirmDelete = true">Delete</v-btn>
        <v-spacer />
        <v-btn variant="text" height="44" @click="open = false">Cancel</v-btn>
        <v-btn
          color="primary" variant="flat" height="44" :loading="saving"
          :disabled="!form.label?.trim()" @click="save"
        >{{ tracker ? 'Save' : 'Create' }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
