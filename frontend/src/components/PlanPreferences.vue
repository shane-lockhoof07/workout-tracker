<script setup>
import { ref, watch } from 'vue'
import { api, currentUser } from '../lib/api'

// Standing instructions to the planner.
//
// "Only one swim a week" typed into the week dialog shaped that one week and
// was then forgotten — the next week came back with three swims and the
// assessment kept recommending two. These are stored and sent with every
// week, block design, plan review and assessment.

const DISCIPLINES = [
  { key: 'swim', label: 'Swim' },
  { key: 'bike', label: 'Bike' },
  { key: 'run', label: 'Run' },
  { key: 'strength', label: 'Strength' },
]
const COUNTS = [{ title: 'Any', value: 0 }, ...[1, 2, 3, 4, 5, 6, 7].map(n => ({ title: String(n), value: n }))]

// Every discipline present from the first render: the template binds to
// sessions_per_week[d].min before the stored preferences have arrived.
const blank = () => Object.fromEntries(DISCIPLINES.map(d => [d.key, { min: 0, max: 0 }]))
const prefs = ref({ sessions_per_week: blank(), notes: '' })
const saving = ref(false)
const saved = ref(false)
const error = ref('')

async function load() {
  error.value = ''
  saved.value = false
  try {
    const p = await api.preferences()
    const spw = blank()
    for (const d of DISCIPLINES) {
      spw[d.key] = { min: p.sessions_per_week?.[d.key]?.min || 0, max: p.sessions_per_week?.[d.key]?.max || 0 }
    }
    prefs.value = { sessions_per_week: spw, notes: p.notes || '' }
  } catch {
    error.value = 'Could not load your preferences.'
  }
}
watch(currentUser, load, { immediate: true })

async function save() {
  saving.value = true
  error.value = ''
  saved.value = false
  try {
    await api.savePreferences(prefs.value)
    saved.value = true
  } catch (e) {
    error.value = e.response?.data?.error || 'Could not save.'
  } finally { saving.value = false }
}
</script>

<template>
  <v-card flat color="surface" border class="mb-4">
    <v-card-text class="py-3">
      <div class="d-flex align-center ga-2 mb-1">
        <v-icon icon="mdi-tune-variant" size="18" color="primary" />
        <span class="text-body-2 font-weight-medium">Planning preferences</span>
      </div>
      <p class="text-caption text-medium-emphasis mb-3">
        Standing instructions for every week, plan design and weekly review —
        so you only say them once. Session counts are per week, including
        anything already done that week.
      </p>

      <div class="prefs-grid mb-3">
        <span />
        <span class="text-caption text-disabled">at least</span>
        <span class="text-caption text-disabled">at most</span>
        <template v-for="d in DISCIPLINES" :key="d.key">
          <span class="text-body-2">{{ d.label }}</span>
          <v-select
            v-model="prefs.sessions_per_week[d.key].min" :items="COUNTS"
            density="compact" variant="outlined" hide-details
            :aria-label="`${d.label}: at least`"
          />
          <v-select
            v-model="prefs.sessions_per_week[d.key].max" :items="COUNTS"
            density="compact" variant="outlined" hide-details
            :aria-label="`${d.label}: at most`"
          />
        </template>
      </div>

      <v-textarea
        v-model="prefs.notes" label="Anything else, in your words"
        placeholder="e.g. Very comfortable swimming — keep it to one easy swim. Long ride on Saturdays."
        density="compact" variant="outlined" rows="2" auto-grow counter="1000"
      />

      <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mt-2 text-caption">
        {{ error }}
      </v-alert>
      <div class="d-flex align-center ga-2 mt-2">
        <v-spacer />
        <span v-if="saved" class="text-caption text-success">Saved — applies from the next week you generate.</span>
        <v-btn size="small" variant="flat" color="primary" :loading="saving" @click="save">Save</v-btn>
      </div>
    </v-card-text>
  </v-card>
</template>

<style scoped>
.prefs-grid {
  display: grid;
  grid-template-columns: minmax(70px, 1fr) minmax(80px, 110px) minmax(80px, 110px);
  gap: 6px 10px;
  align-items: center;
  max-width: 380px;
}
</style>
