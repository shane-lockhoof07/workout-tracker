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
// The general mix: what to train when nothing is scheduled, and what fills
// the time around what is. Stored as 0–3 per discipline.
const AMOUNTS = [
  { title: 'None', value: 0 }, { title: 'A little', value: 1 },
  { title: 'Some', value: 2 }, { title: 'A lot', value: 3 },
]

// What lifting is for. It sets the reps and loads of every lifting session.
const STRENGTH_STYLES = [
  { title: 'Support my other training', value: '' },
  { title: 'Build muscle (more reps)', value: 'muscle' },
  { title: 'Get stronger (heavier, fewer reps)', value: 'max' },
]

const emit = defineEmits(['saved'])

// Every discipline present from the first render: the template binds to
// sessions_per_week[d].min before the stored preferences have arrived.
const blank = () => Object.fromEntries(DISCIPLINES.map(d => [d.key, { min: 0, max: 0 }]))
const blankWeights = () => Object.fromEntries(DISCIPLINES.map(d => [d.key, 0]))
const prefs = ref({ sessions_per_week: blank(), notes: '', sport_weights: blankWeights(), strength_style: '', focus_choices: [], manual_weeks: false })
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
    const weights = blankWeights()
    for (const d of DISCIPLINES) weights[d.key] = p.sport_weights?.[d.key] || 0
    prefs.value = {
      sessions_per_week: spw, notes: p.notes || '', sport_weights: weights,
      strength_style: p.strength_style || '',
      // Answers to "which goal leads?" from the week dialog. Kept so they
      // round-trip: saving this form must not quietly erase them.
      focus_choices: p.focus_choices || [],
      manual_weeks: !!p.manual_weeks,
    }
  } catch {
    error.value = 'Could not load your preferences.'
  }
}
watch(currentUser, load, { immediate: true })

// What a stored choice says, in words.
function choiceLabel(c) {
  const names = c.names?.length === 2 ? c.names : c.between
  if (c.choice === 'balance') return `${names[0]} and ${names[1]}: balanced equally`
  const i = c.between.indexOf(c.choice)
  return `${names[i]} leads over ${names[1 - i]}`
}

function forgetChoice(i) {
  prefs.value.focus_choices = prefs.value.focus_choices.filter((_, k) => k !== i)
  save()
}

async function save() {
  saving.value = true
  error.value = ''
  saved.value = false
  try {
    await api.savePreferences(prefs.value)
    saved.value = true
    emit('saved')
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

      <div class="text-body-2 mb-1">General mix</div>
      <p class="text-caption text-medium-emphasis mb-2">
        What you want to train when nothing is scheduled, and what fills the
        time around your events and goals.
      </p>
      <div class="weights-grid mb-3">
        <template v-for="d in DISCIPLINES" :key="d.key">
          <span class="text-body-2">{{ d.label }}</span>
          <v-select
            v-model="prefs.sport_weights[d.key]" :items="AMOUNTS"
            density="compact" variant="outlined" hide-details
            :aria-label="`${d.label}: how much in general`"
          />
        </template>
      </div>

      <v-select
        v-model="prefs.strength_style" :items="STRENGTH_STYLES" label="Lifting is for"
        density="compact" variant="outlined" hide-details class="mb-4" style="max-width: 340px"
      />

      <template v-if="prefs.focus_choices.length">
        <div class="text-body-2 mb-1">Which goal leads</div>
        <p class="text-caption text-medium-emphasis mb-2">
          Your answers when two A-priority goals needed the same weeks. Remove
          one to be asked again.
        </p>
        <div
          v-for="(c, i) in prefs.focus_choices" :key="c.between.join('|')"
          class="d-flex align-center ga-2 text-caption mb-1"
        >
          <v-icon icon="mdi-swap-vertical" size="14" />
          <span class="flex-grow-1">{{ choiceLabel(c) }}</span>
          <v-btn
            size="x-small" variant="text" icon="mdi-close"
            :aria-label="`Forget: ${choiceLabel(c)}`" @click="forgetChoice(i)"
          />
        </div>
        <div class="mb-3" />
      </template>

      <v-textarea
        v-model="prefs.notes" label="Anything else, in your words"
        placeholder="e.g. Very comfortable swimming — keep it to one easy swim. Long ride on Saturdays."
        density="compact" variant="outlined" rows="2" auto-grow counter="1000"
      />

      <v-switch
        :model-value="!prefs.manual_weeks" label="Write next week for me"
        color="primary" density="compact" hide-details
        @update:model-value="v => (prefs.manual_weeks = !v)"
      />
      <p class="text-caption text-medium-emphasis mb-0">
        While you have a training plan, next week is written early on Friday and
        checked again on Saturday, with another day of training to go on. A week
        you planned or changed yourself is never touched, and neither is the
        week you are in.
      </p>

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
.weights-grid {
  display: grid;
  grid-template-columns: minmax(70px, 1fr) minmax(110px, 140px);
  gap: 6px 10px;
  align-items: center;
  max-width: 260px;
}
.prefs-grid {
  display: grid;
  grid-template-columns: minmax(70px, 1fr) minmax(80px, 110px) minmax(80px, 110px);
  gap: 6px 10px;
  align-items: center;
  max-width: 380px;
}
</style>
