<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { api, errorText } from '../lib/api'
import { SPORTS, sport, mins, distance } from '../lib/format'
import { parseSteps, proseToSteps } from '../lib/steps'
import { estimateMinutes } from '../lib/blocks'
import StrengthBlocks from './StrengthBlocks.vue'

// The coach's workout library.
//
// Sessions written here are offered to the week planner as examples: for each
// week it picks up to four whose sport is in play for the athlete, whose
// phases include the week's phase, and whose tags best match the athlete's
// goals. The planner uses them as the standard to write to, and may use one
// whole in place of a session of the same sport and effort that is as long or a
// little longer. A strength workout needs its sets for that: they are what the
// workout screen counts off.

const emit = defineEmits(['error', 'notice'])

const rows = ref([])
const loading = ref(false)
const filterSport = ref('all')
const search = ref('')

const SPORT_ITEMS = Object.keys(SPORTS)
  .filter(k => k !== 'hunt' && k !== 'walk')
  .map(k => ({ value: k, title: SPORTS[k].label }))
const INTENSITIES = ['easy', 'moderate', 'hard', 'max']
const PHASES = ['base', 'build', 'peak', 'taper', 'recovery', 'maintenance']
const TAG_SUGGESTIONS = [
  'intervals', 'tempo', 'threshold', 'long', 'hills', 'technique', 'brick',
  'open water', 'hunt prep', 'mobility', 'core', 'upper body', 'lower body',
]
// Distance is stored in metres; entered in whatever the coach thinks in.
const UNITS = { m: 1, km: 1000, mi: 1609.344, yd: 0.9144 }

async function load() {
  loading.value = true
  try { rows.value = await api.libraryList() } catch (e) { emit('error', errorText(e)) }
  finally { loading.value = false }
}
onMounted(load)

const shown = computed(() => {
  const q = search.value.trim().toLowerCase()
  return rows.value.filter(w =>
    (filterSport.value === 'all' || w.sport === filterSport.value) &&
    (!q || `${w.title} ${w.description} ${(w.tags || []).join(' ')} ${w.notes || ''}`
      .toLowerCase().includes(q)))
})
const counts = computed(() => {
  const c = { all: rows.value.length }
  for (const w of rows.value) c[w.sport] = (c[w.sport] || 0) + 1
  return c
})

// --- editor -----------------------------------------------------------------
const editing = ref(null)
const open = ref(false)
const saving = ref(false)
const formError = ref('')

function blank() {
  return {
    id: 0, sport: 'run', title: '', description: '', intensity: 'moderate',
    duration_min: null, distance: null, distance_unit: 'km',
    phases: [], tags: [], notes: '', active: true, blocks: [],
  }
}
function edit(w) {
  formError.value = ''
  if (!w) {
    editing.value = blank()
  } else {
    // Show a stored distance in the unit that gives the tidiest number.
    let unit = 'km'
    if (w.sport === 'swim') unit = 'm'
    const d = w.distance_m ? +(w.distance_m / UNITS[unit]).toFixed(2) : null
    editing.value = {
      ...blank(), ...w, phases: [...(w.phases || [])], tags: [...(w.tags || [])],
      blocks: JSON.parse(JSON.stringify(w.blocks || [])),
      distance: d, distance_unit: unit,
    }
  }
  open.value = true
}
function duplicate(w) {
  edit(w)
  editing.value.id = 0
  editing.value.title = `${w.title} (copy)`
}

const isStrength = computed(() => editing.value?.sport === 'strength')
const estimated = computed(() => isStrength.value ? estimateMinutes(editing.value.blocks) : 0)
// The length follows the sets until it is typed.
watch(estimated, (now, before) => {
  const f = editing.value
  if (f && now && (!f.duration_min || f.duration_min === before)) f.duration_min = now
})

const preview = computed(() => {
  const text = editing.value?.description || ''
  const parsed = parseSteps(text)
  if (parsed.structured) return parsed
  const derived = proseToSteps(text)
  return derived && derived.steps?.length ? derived : parsed
})

async function save() {
  const f = editing.value
  formError.value = ''
  saving.value = true
  const body = {
    sport: f.sport, title: f.title, description: f.description,
    intensity: f.intensity, duration_min: Number(f.duration_min) || 0,
    distance_m: f.distance ? Math.round(Number(f.distance) * UNITS[f.distance_unit]) : 0,
    phases: f.phases, tags: f.tags.map(t => String(t).trim().toLowerCase()).filter(Boolean),
    notes: f.notes, active: f.active, 
    // A cleared number box holds '', which is not a number to the API.
    blocks: !isStrength.value ? [] : f.blocks.map(b => ({
      ...b, rounds: Number(b.rounds) || 0, rest_s: Number(b.rest_s) || 0,
    })),
  }
  try {
    if (f.id) await api.libraryUpdate(f.id, body)
    else await api.libraryCreate(body)
    emit('notice', `Saved “${f.title.trim()}”.`)
    open.value = false
    load()
  } catch (e) {
    formError.value = errorText(e)
  } finally { saving.value = false }
}

async function toggleActive(w) {
  try {
    await api.libraryUpdate(w.id, { ...w, active: !w.active })
    w.active = !w.active
  } catch (e) { emit('error', errorText(e)) }
}

const confirmDelete = ref(null)
async function remove() {
  const w = confirmDelete.value
  confirmDelete.value = null
  try {
    await api.libraryDelete(w.id)
    emit('notice', `Deleted “${w.title}”.`)
    load()
  } catch (e) { emit('error', errorText(e)) }
}
</script>

<template>
  <v-card color="surface" border class="pa-4">
    <div class="d-flex align-center ga-2 mb-2 flex-wrap">
      <span class="text-body-1 font-weight-medium">Workout library</span>
      <v-spacer />
      <v-text-field
        v-model="search" placeholder="Search" density="compact" variant="outlined"
        hide-details prepend-inner-icon="mdi-magnify" style="max-width: 220px"
      />
      <v-btn color="primary" size="small" prepend-icon="mdi-plus" @click="edit(null)">
        Add workout
      </v-btn>
    </div>
    <p class="text-caption text-medium-emphasis mb-3">
      Sessions here are shown to the week planner as examples of how to write a
      workout. For each week it picks up to four — only sports the athlete is
      doing, only phases that match the week (leave phases empty for “any”),
      ranked by how well the tags match the athlete’s goals. A <em>brick</em> tag
      is only offered to multi-sport athletes, and hard sessions are never
      offered in a recovery week. The planner may also use one whole, when its sport
      and effort match a planned session and it is as long or a little shorter.
      A strength workout needs its sets entered for that.
    </p>

    <v-chip-group v-model="filterSport" mandatory selected-class="text-primary" class="mb-2">
      <v-chip value="all" size="small" variant="outlined">All ({{ counts.all || 0 }})</v-chip>
      <v-chip
        v-for="s in SPORT_ITEMS.filter(x => counts[x.value])" :key="s.value"
        :value="s.value" size="small" variant="outlined"
      >
        <v-icon :icon="sport(s.value).icon" size="14" start />
        {{ s.title }} ({{ counts[s.value] }})
      </v-chip>
    </v-chip-group>

    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-2" />

    <div v-if="!loading && !rows.length" class="empty text-center py-8">
      <v-icon icon="mdi-bookshelf" size="36" class="mb-2 d-block mx-auto text-disabled" />
      <div class="text-body-2 text-medium-emphasis">The library is empty</div>
      <div class="text-caption text-disabled mb-3">
        Add the sessions you’d want the planner to write like — your go-to
        intervals, the strength circuit that works, a long-ride format.
      </div>
      <v-btn size="small" variant="tonal" color="primary" @click="edit(null)">Add the first one</v-btn>
    </div>

    <v-list v-else density="compact" bg-color="transparent">
      <v-list-item
        v-for="w in shown" :key="w.id" class="border-b py-2"
        :class="{ inactive: !w.active }" @click="edit(w)"
      >
        <template #prepend>
          <v-icon :icon="sport(w.sport).icon" :color="sport(w.sport).color" size="18" class="mr-3" />
        </template>
        <v-list-item-title class="text-body-2 d-flex align-center flex-wrap ga-2 wrap">
          {{ w.title }}
          <v-chip size="x-small" variant="tonal">{{ w.intensity }}</v-chip>
          <v-chip v-if="!w.active" size="x-small" variant="text" class="text-disabled">not offered</v-chip>
        </v-list-item-title>
        <v-list-item-subtitle class="text-caption wrap">
          <template v-if="w.duration_min">{{ mins(w.duration_min) }}</template>
          <template v-if="w.sport === 'strength'"> · {{ w.blocks?.length ? 'with sets' : 'example only, no sets' }}</template>
          <template v-if="w.distance_m"> · {{ distance(w.distance_m, w.sport) }}</template>
          <template v-if="w.phases?.length"> · {{ w.phases.join(', ') }}</template>
          <template v-else> · any phase</template>
          <template v-if="w.tags?.length"> · #{{ w.tags.join(' #') }}</template>
        </v-list-item-subtitle>
        <template #append>
          <v-btn
            :icon="w.active ? 'mdi-eye-outline' : 'mdi-eye-off-outline'" size="x-small" variant="text"
            :title="w.active ? 'Offered to the planner — click to stop' : 'Not offered — click to offer'"
            @click.stop="toggleActive(w)"
          />
          <v-btn icon="mdi-content-copy" size="x-small" variant="text" title="Duplicate"
            @click.stop="duplicate(w)" />
          <v-btn icon="mdi-delete-outline" size="x-small" variant="text" title="Delete"
            @click.stop="confirmDelete = w" />
        </template>
      </v-list-item>
      <div v-if="rows.length && !shown.length" class="text-caption text-disabled pa-3">
        Nothing matches.
      </div>
    </v-list>
  </v-card>

  <!-- Editor -->
  <v-dialog v-model="open" max-width="860" scrollable>
    <v-card v-if="editing" color="surface">
      <v-card-title class="text-body-1 py-3">
        {{ editing.id ? 'Edit workout' : 'New workout' }}
      </v-card-title>
      <v-divider />
      <v-card-text class="py-4">
        <v-alert v-if="formError" type="error" variant="tonal" density="compact" class="mb-3">
          {{ formError }}
        </v-alert>
        <v-row dense>
          <v-col cols="12" sm="4">
            <v-select v-model="editing.sport" :items="SPORT_ITEMS" label="Sport"
              density="compact" variant="outlined" />
          </v-col>
          <v-col cols="12" sm="8">
            <v-text-field v-model="editing.title" label="Title" placeholder="e.g. 5 × 4 min at threshold"
              density="compact" variant="outlined" counter="120" />
          </v-col>
          <v-col cols="6" sm="3">
            <v-select v-model="editing.intensity" :items="INTENSITIES" label="Intensity"
              density="compact" variant="outlined" />
          </v-col>
          <v-col cols="6" sm="3">
            <v-text-field v-model.number="editing.duration_min" type="number" min="0"
              label="Duration (min)" density="compact" variant="outlined" />
          </v-col>
          <v-col cols="8" sm="4">
            <v-text-field v-model.number="editing.distance" type="number" min="0"
              label="Distance (optional)" density="compact" variant="outlined" />
          </v-col>
          <v-col cols="4" sm="2">
            <v-select v-model="editing.distance_unit" :items="Object.keys(UNITS)" label="Unit"
              density="compact" variant="outlined" />
          </v-col>

          <v-col v-if="isStrength" cols="12" class="mb-4">
            <StrengthBlocks :blocks="editing.blocks" weight="share" />
            <div class="text-caption text-medium-emphasis">
              Weights are a share of each person's own max. Leave it empty for
              lifts done by feel. A count can be a range, such as 8-10.
            </div>
          </v-col>
          <v-col cols="12" md="7">
            <v-textarea
              v-model="editing.description" :label="isStrength ? 'Notes (optional with sets)' : 'Session'"
              :rows="isStrength ? 4 : 10" auto-grow
              density="compact" variant="outlined" counter="3000"
              :placeholder="isStrength ? '- Brace before every rep\n- Stop a set if your back rounds' : '- 15 min easy warm-up\n- 5 × 4 min at threshold, 2 min easy between\n  - hold power steady, do not start hot\n- 10 min easy\n*Why: raises the ceiling for race pace.*'"
              hint="A markdown list: one '- ' line per step, details indented two spaces under the step, an optional *italic* closing line saying why."
              persistent-hint
            />
          </v-col>
          <v-col cols="12" md="5">
            <div class="text-caption text-medium-emphasis mb-1">How it reads on the calendar</div>
            <div class="preview pa-2">
              <ul v-if="preview.steps?.length" class="steps">
                <li v-for="(st, j) in preview.steps" :key="j" class="text-caption">
                  {{ st.text }}
                  <ul v-if="st.detail.length" class="detail">
                    <li v-for="(d, k) in st.detail" :key="k" class="text-caption text-disabled">{{ d }}</li>
                  </ul>
                </li>
              </ul>
              <p v-if="preview.note" class="text-caption text-disabled font-italic mt-1 mb-0">{{ preview.note }}</p>
              <span v-if="!preview.steps?.length && !preview.note" class="text-caption text-disabled">
                Nothing yet.
              </span>
            </div>
          </v-col>

          <v-col cols="12">
            <div class="text-caption text-medium-emphasis mb-1">
              Phases it suits — leave all off for any phase
            </div>
            <v-chip-group v-model="editing.phases" multiple column selected-class="text-primary">
              <v-chip v-for="p in PHASES" :key="p" :value="p" size="small" variant="outlined" filter>
                {{ p }}
              </v-chip>
            </v-chip-group>
          </v-col>
          <v-col cols="12">
            <v-combobox
              v-model="editing.tags" :items="TAG_SUGGESTIONS" label="Tags" multiple chips closable-chips
              density="compact" variant="outlined"
              hint="Matched against the athlete's goals: a goal about hills lifts a session tagged 'hills'."
              persistent-hint
            />
          </v-col>
          <v-col cols="12">
            <v-text-field v-model="editing.notes" label="When to use it (optional)" counter="500"
              placeholder="e.g. Early build, once they can hold 20 min at tempo"
              density="compact" variant="outlined" />
          </v-col>
          <v-col cols="12">
            <v-switch v-model="editing.active" color="primary" density="compact" hide-details
              label="Offer to the planner" />
          </v-col>
        </v-row>
      </v-card-text>
      <v-divider />
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" size="small" @click="open = false">Cancel</v-btn>
        <v-btn color="primary" variant="flat" size="small" :loading="saving"
          :disabled="!editing.title.trim() || (!editing.description.trim() && !(isStrength && editing.blocks.length))" @click="save">Save</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>

  <v-dialog :model-value="!!confirmDelete" max-width="420" @update:model-value="confirmDelete = null">
    <v-card v-if="confirmDelete" color="surface">
      <v-card-text>
        Delete “{{ confirmDelete.title }}” from the library? To stop the planner
        using it but keep it, turn off “Offer to the planner” instead.
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" size="small" @click="confirmDelete = null">Cancel</v-btn>
        <v-btn color="error" variant="flat" size="small" @click="remove">Delete</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.border-b { border-bottom: 1px solid rgba(255, 255, 255, 0.05); }
.inactive { opacity: .5; }
.wrap { white-space: normal; overflow: visible; }
.empty {
  background: rgba(255, 255, 255, 0.02);
  border: 1px dashed rgba(255, 255, 255, 0.1);
  border-radius: 10px;
}
.preview {
  background: rgba(var(--v-theme-on-surface), 0.04);
  border-radius: 4px;
  min-height: 120px;
}
.steps, .detail { list-style: none; padding-left: 0; margin: 0; }
.steps > li { line-height: 1.5; }
.steps > li::before { content: '· '; opacity: 0.5; }
.detail { padding-left: 14px; }
.detail > li::before { content: '– '; opacity: 0.5; }
</style>
