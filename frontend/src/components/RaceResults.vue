<script setup>
import { ref, computed, watch } from 'vue'
import { api, currentUser, errorText } from '../lib/api'
import { sport, isoDate, parseTime, formatTime, pace } from '../lib/format'

// Race results and the PRs the API picks out of them.
//
// Every race goes in here; the server picks the fastest at each event as the
// PR, so deleting a mistyped result moves the PR back.
const events = ref([])
const results = ref([])
const prs = ref([])
const loading = ref(false)

const showEntry = ref(false)
const form = ref({})
const saving = ref(false)
const error = ref('')
const prNote = ref('')

async function load() {
  loading.value = true
  try {
    const d = await api.races()
    events.value = d.events
    results.value = d.results
    prs.value = d.prs
  } catch {
    // The rest of the Testing page still works without this section.
    results.value = []
    prs.value = []
  } finally { loading.value = false }
}
watch(currentUser, load, { immediate: true })

const eventFor = (key) => events.value.find(e => e.key === key) || { label: key, discipline: 'other' }
const prIDs = computed(() => new Set(prs.value.map(p => p.result_id)))

// The year matters here: a PR is often years old.
function dateWithYear(iso) {
  return new Date(iso + 'T00:00:00')
    .toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' })
}

function ageLabel(days) {
  if (days < 1) return 'today'
  if (days < 60) return `${days} day${days === 1 ? '' : 's'} ago`
  if (days < 730) return `${Math.round(days / 30.4)} months ago`
  return `${(days / 365.25).toFixed(1)} years ago`
}

function eventIcon(key) {
  const d = eventFor(key).discipline
  if (d === 'triathlon') return { icon: 'mdi-swim', color: sport('swim').color }
  return { icon: sport(d).icon, color: sport(d).color }
}

function start() {
  form.value = { event: 'run_5k', date: isoDate(new Date()), time: '', name: '', notes: '' }
  error.value = ''
  prNote.value = ''
  showEntry.value = true
}

async function submit() {
  error.value = ''
  const timeS = parseTime(form.value.time)
  // Say what was wrong with the time here, rather than let it arrive as 0.
  // Without a colon it would be read as seconds: 2210 is not 36:50.
  if (!form.value.time.includes(':') || !(timeS > 0)) {
    error.value = 'Time: enter it as mm:ss or h:mm:ss'
    return
  }
  saving.value = true
  try {
    const { event, date, name, notes } = form.value
    const res = await api.saveRace({ event, date, time_s: Math.round(timeS), name, notes })
    await load()
    // Stay open to show a new PR; otherwise there is nothing more to say.
    if (res.pr_note) prNote.value = res.pr_note
    else showEntry.value = false
  } catch (e) {
    error.value = errorText(e, 'Could not save')
  } finally { saving.value = false }
}

async function remove(id) {
  await api.deleteRace(id)
  await load()
}
</script>

<template>
  <v-card flat color="surface" border class="mb-4">
    <v-card-text class="py-3">
      <div class="d-flex align-center ga-2 mb-2 flex-wrap">
        <v-icon icon="mdi-trophy-outline" size="16" color="warning" />
        <span class="text-caption font-weight-medium">Race results</span>
        <span class="text-caption text-medium-emphasis">your PR at each event</span>
        <v-spacer />
        <v-btn size="small" variant="tonal" prepend-icon="mdi-plus" @click="start">
          Log race
        </v-btn>
      </div>

      <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-2" />

      <div v-if="!loading && !results.length" class="text-caption text-medium-emphasis">
        No races logged yet. Add past races too: a mile, a 5K, a 70.3, with
        the date you ran them.
      </div>

      <!-- PRs: one tile per event raced -->
      <div v-if="prs.length" class="pr-grid mb-2">
        <div v-for="p in prs" :key="p.event" class="pr pa-2 rounded">
          <div class="d-flex align-center ga-1">
            <v-icon v-bind="eventIcon(p.event)" size="14" />
            <span class="text-caption font-weight-medium">{{ p.label }}</span>
          </div>
          <div class="text-body-1 mono">{{ formatTime(p.time_s) }}</div>
          <div v-if="p.distance_m" class="text-caption mono text-medium-emphasis">
            {{ pace(p.distance_m, p.time_s, 'run') }}
          </div>
          <div class="text-caption text-disabled">
            {{ ageLabel(p.age_days) }} · {{ p.races }} race{{ p.races === 1 ? '' : 's' }}
          </div>
        </div>
      </div>

      <!-- Every result, newest first -->
      <template v-if="results.length">
        <div
          v-for="r in results" :key="r.id"
          class="d-flex align-center ga-2 hist"
        >
          <span class="text-caption mono text-disabled date">{{ dateWithYear(r.date) }}</span>
          <span class="text-caption flex-grow-1 text-truncate">
            {{ r.event === 'other' ? r.name : eventFor(r.event).label }}
            <span
              v-if="r.name && r.event !== 'other'"
              class="text-medium-emphasis"
            >· {{ r.name }}</span>
          </span>
          <v-chip
            v-if="prIDs.has(r.id)" size="x-small" variant="tonal" color="warning"
          >PR</v-chip>
          <span class="text-caption mono">{{ formatTime(r.time_s) }}</span>
          <v-btn
            icon="mdi-close" size="small" variant="text"
            :aria-label="`Delete ${eventFor(r.event).label} on ${r.date}`"
            @click="remove(r.id)"
          />
        </div>
      </template>
    </v-card-text>
  </v-card>

  <v-dialog v-model="showEntry" max-width="520" scrollable>
    <v-card color="surface">
      <v-card-title class="text-body-1 py-3">
        Log a race
      </v-card-title>
      <v-divider />
      <v-card-text>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3">
          {{ error }}
        </v-alert>
        <v-alert
          v-if="prNote" type="success" variant="tonal" density="compact"
          icon="mdi-trophy-outline" class="mb-3"
        >{{ prNote }}</v-alert>

        <v-row dense>
          <v-col cols="12" sm="6">
            <v-select
              v-model="form.event" :items="events" item-title="label" item-value="key"
              label="Event" density="compact" variant="outlined" hide-details
            />
          </v-col>
          <v-col cols="6" sm="3">
            <v-text-field
              v-model="form.date" label="Date" type="date"
              density="compact" variant="outlined" hide-details
            />
          </v-col>
          <v-col cols="6" sm="3">
            <v-text-field
              v-model="form.time" label="Time" placeholder="h:mm:ss"
              density="compact" variant="outlined" hide-details
            />
          </v-col>
        </v-row>
        <v-text-field
          v-model="form.name"
          :label="form.event === 'other' ? 'Race (what and how far)' : 'Race name (optional)'"
          :placeholder="form.event === 'other' ? 'e.g. 25K trail race' : ''"
          density="compact" variant="outlined" class="mt-2" hide-details
        />
        <v-text-field
          v-model="form.notes" label="Notes"
          placeholder="Course, conditions, how it went"
          density="compact" variant="outlined" class="mt-2" hide-details
        />
      </v-card-text>
      <v-divider />
      <v-card-actions class="py-3">
        <v-spacer />
        <v-btn variant="text" size="small" @click="showEntry = false">
          {{ prNote ? 'Done' : 'Cancel' }}
        </v-btn>
        <v-btn
          v-if="!prNote" color="primary" variant="flat" size="small"
          :loading="saving" :disabled="!form.event || !form.date || !form.time"
          @click="submit"
        >Save</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.pr-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
  gap: 8px;
}
.pr { background: rgba(245, 166, 35, .06); border: 1px solid rgba(245, 166, 35, .18); }
.hist { border-bottom: 1px solid rgba(255, 255, 255, .04); min-height: 44px; }
.date { width: 92px; flex-shrink: 0; }
</style>
