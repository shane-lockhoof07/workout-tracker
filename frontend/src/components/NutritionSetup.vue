<script setup>
import { computed, ref, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { api, errorText, me } from '../lib/api'
import { fromPounds, toPounds } from '../lib/format'

// What the targets are worked out from, who may look, and the reminder.
const open = defineModel({ type: Boolean })
const emit = defineEmits(['saved'])
const { mobile } = useDisplay()

const f = ref(null)
const busy = ref(false)
const problem = ref('')
const notify = ref(null)

const DAILY = [
  { value: 'sitting', title: 'Mostly sitting' },
  { value: 'standing', title: 'On my feet a lot' },
  { value: 'physical', title: 'Physical work' },
]
const PACE = [
  { value: -0.5, title: 'Lose about 1 lb a week' },
  { value: -0.25, title: 'Lose about ½ lb a week' },
  { value: 0, title: 'Stay the same' },
  { value: 0.25, title: 'Gain about ½ lb a week' },
]
const OWN = [['energy', 'Calories', 'kcal'], ['protein', 'Protein', 'g'], ['carbs', 'Carbs', 'g'], ['fat', 'Fat', 'g'], ['fiber', 'Fiber', 'g'], ['sodium', 'Sodium', 'mg']]

watch(open, async (v) => {
  if (!v) return
  f.value = null
  problem.value = ''
  api.notifyStatus().then(s => { notify.value = s }).catch(() => { notify.value = null })
  try {
    const p = await api.nutritionProfile(me.value.id) ||
      { sex: '', birth_day: '', height_cm: 0, weight_kg: 0, daily: 'sitting', weekly_kg: 0, shared: false, remind_at: '' }
    const inches = p.height_cm ? Math.round(p.height_cm / 2.54) : null
    f.value = { ...p, own: { ...p.own }, feet: inches && Math.floor(inches / 12), inches: inches && inches % 12,
      pounds: p.weight_kg ? Math.round(toPounds(p.weight_kg)) : null, remind: !!p.remind_at, remind_at: p.remind_at || '20:30' }
    f.value.was = { inches, pounds: f.value.pounds }
  } catch (e) {
    problem.value = errorText(e)
  }
}, { immediate: true })

const paces = computed(() => PACE.some(x => x.value === f.value?.weekly_kg)
  ? PACE : [...PACE, { value: f.value?.weekly_kg, title: 'As set before' }])

async function save() {
  busy.value = true
  problem.value = ''
  const { feet, inches, pounds, remind, was, own, ...p } = f.value
  // Untouched figures go back as they came, not rounded through inches and pounds.
  const all = Number(feet || 0) * 12 + Number(inches || 0)
  if (all !== was.inches) p.height_cm = all * 2.54
  if (Number(pounds) !== was.pounds) p.weight_kg = fromPounds(Number(pounds || 0))
  p.remind_at = remind ? f.value.remind_at : ''
  p.own = Object.fromEntries(Object.entries(own).filter(([, v]) => v !== '' && v != null).map(([k, v]) => [k, Number(v)]))
  try {
    await api.saveNutritionProfile(me.value.id, p)
    emit('saved')
    open.value = false
  } catch (e) {
    problem.value = errorText(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <v-dialog v-model="open" :fullscreen="mobile" max-width="560" scrollable>
    <v-card>
      <v-card-title class="d-flex align-center">
        Nutrition settings<v-spacer />
        <v-btn icon="mdi-close" variant="text" aria-label="Close" @click="open = false" />
      </v-card-title>
      <v-card-text>
        <v-alert v-if="problem" type="error" variant="tonal" density="compact" class="mb-3">{{ problem }}</v-alert>
        <template v-if="f">
          <div class="text-subtitle-2 mb-2">About you</div>
          <v-btn-toggle v-model="f.sex" variant="outlined" divided class="mb-1">
            <v-btn value="female" height="44">Female</v-btn>
            <v-btn value="male" height="44">Male</v-btn>
          </v-btn-toggle>
          <div class="text-caption text-medium-emphasis mb-4">The formula for energy at rest only knows these two.</div>
          <v-text-field v-model="f.birth_day" type="date" label="Birthday" variant="outlined" density="comfortable" />
          <v-row dense>
            <v-col cols="3"><v-text-field v-model="f.feet" label="Height" suffix="ft" type="number" inputmode="numeric" variant="outlined" density="comfortable" /></v-col>
            <v-col cols="3"><v-text-field v-model="f.inches" suffix="in" type="number" inputmode="numeric" aria-label="Inches" variant="outlined" density="comfortable" /></v-col>
            <v-col cols="6"><v-text-field v-model="f.pounds" label="Weight" suffix="lb" type="number" inputmode="decimal" variant="outlined" density="comfortable" hint="Your scale's readings replace this" persistent-hint /></v-col>
          </v-row>
          <v-select v-model="f.daily" :items="DAILY" label="A day apart from training" variant="outlined" density="comfortable" class="mt-3" hint="Once Garmin has measured a few of your days, those are used instead" persistent-hint />
          <v-select v-model="f.weekly_kg" :items="paces" label="Weight" variant="outlined" density="comfortable" class="mt-3" />

          <div class="text-subtitle-2 mt-2">Your own targets</div>
          <div class="text-caption text-medium-emphasis mb-2">Empty ones follow your body and the day's training.</div>
          <v-row dense>
            <v-col v-for="[k, name, unit] in OWN" :key="k" cols="6">
              <v-text-field v-model="f.own[k]" :label="name" :suffix="unit" placeholder="auto" persistent-placeholder type="number" inputmode="decimal" min="0" variant="outlined" density="comfortable" hide-details />
            </v-col>
          </v-row>

          <v-switch v-model="f.shared" color="primary" hide-details label="Let the household see my diary" class="mt-4" />
          <v-switch v-model="f.remind" color="primary" hide-details label="Remind me in the evening if something is missing" />
          <template v-if="f.remind">
            <v-text-field v-model="f.remind_at" type="time" label="At" variant="outlined" density="comfortable" hide-details class="mt-2" />
            <div class="text-caption mt-1" :class="notify && !notify.on ? 'text-warning' : 'text-medium-emphasis'">
              {{ notify && !notify.on ? 'Phone notifications are off. Turn them on under Weekly report first.' : 'The message never says what you ate.' }}
            </div>
          </template>
        </template>
        <div v-else-if="!problem" class="text-center py-8"><v-progress-circular indeterminate /></div>
      </v-card-text>
      <v-card-actions class="px-4 pb-4">
        <v-spacer />
        <v-btn color="primary" variant="flat" height="48" :loading="busy" :disabled="!f || !f.sex || !f.birth_day || !f.feet || !f.pounds" @click="save">Save</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
