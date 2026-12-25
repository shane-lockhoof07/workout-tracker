<script setup>
import { computed, ref, watch } from 'vue'
import { api, currentUser } from '../lib/api'

// When someone usually trains, how much, and when they work. The planner
// starts sessions at the same few times for everyone until they say.
const props = defineProps({ shiftWorker: Boolean })

const DAYS = [
  { key: 'weekday', label: 'Weekdays', own: '6:00 AM, noon or 5:30 PM' },
  { key: 'weekend', label: 'Weekends', own: '7:00 AM or 4:00 PM' },
]
const MAX_TIMES = 3

const blank = () => ({ weekday: [], weekend: [], work_start: '', work_end: '', typical_weekly_hours: '' })
const form = ref(blank())
const loaded = ref(false)
const saving = ref(false)
const saved = ref(false)
const error = ref('')

const fill = d => {
  form.value = {
    weekday: d.weekday || [], weekend: d.weekend || [],
    work_start: d.work_start || '', work_end: d.work_end || '',
    typical_weekly_hours: d.typical_weekly_hours || '',
  }
}

async function load() {
  const id = currentUser.value
  loaded.value = saved.value = false
  error.value = ''
  form.value = blank()
  try {
    const d = await api.trainingTimes()
    if (id !== currentUser.value) return
    fill(d)
    loaded.value = true
  } catch {
    if (id === currentUser.value) error.value = 'Could not load your training times.'
  }
}
watch(currentUser, load, { immediate: true })

// A weekday time during work is kept but never used, so say so.
const duringWork = computed(() => {
  const { work_start: a, work_end: b, weekday } = form.value
  return !props.shiftWorker && !!a && !!b && weekday.some(t => t && t >= a && t < b)
})

// The server's errors start with its name for the field.
const NAMES = {
  weekday: 'Weekdays', weekend: 'Weekends', work_start: 'Work starts', work_end: 'Work ends',
  typical_weekly_hours: 'Usual training hours a week',
}
const readable = msg => msg.replace(/\b(weekday|weekend|work_start|work_end|typical_weekly_hours)\b/g, k => NAMES[k])

async function save() {
  saving.value = true
  saved.value = false
  error.value = ''
  try {
    fill(await api.saveTrainingTimes({
      ...form.value, typical_weekly_hours: Number(form.value.typical_weekly_hours) || 0,
    }))
    saved.value = true
    api.loadUsers().catch(() => {}) // the list carries work hours; a stale one is harmless
  } catch (e) {
    error.value = readable(e.response?.data?.error || 'Could not save.')
  } finally { saving.value = false }
}
</script>

<template>
  <v-card flat color="surface" border>
    <v-card-text class="py-3">
      <div class="d-flex align-center ga-2 mb-1">
        <v-icon icon="mdi-clock-outline" size="18" color="primary" />
        <span class="text-body-2 font-weight-medium">When you train</span>
      </div>
      <p class="text-caption text-medium-emphasis mb-3">
        New workouts start at these times when they can. If a day is busy or the
        week is full, the plan may use another time.
      </p>

      <div v-for="d in DAYS" :key="d.key" class="mb-3">
        <div class="text-body-2">{{ d.label }}</div>
        <p v-if="!form[d.key].length" class="text-caption text-medium-emphasis mb-1">
          The plan picks: {{ d.own }}.
        </p>
        <div v-for="(t, i) in form[d.key]" :key="i" class="d-flex align-center ga-1 mb-2">
          <v-text-field
            v-model="form[d.key][i]" type="time" class="time"
            variant="outlined" density="comfortable" hide-details
            :aria-label="`${d.label}: usual time ${i + 1}`"
          />
          <v-btn
            icon="mdi-close" variant="text" width="44" height="44"
            :aria-label="`Remove ${d.label.toLowerCase()} time ${i + 1}`"
            @click="form[d.key].splice(i, 1)"
          />
        </div>
        <v-btn
          v-if="form[d.key].length < MAX_TIMES" variant="text" color="primary" height="44"
          prepend-icon="mdi-plus" class="px-2" :disabled="!loaded"
          :aria-label="`Add a ${d.key} time`" @click="form[d.key].push('')"
        >Add a time</v-btn>
      </div>

      <template v-if="!shiftWorker">
        <div class="text-body-2 mb-2">Work hours, Monday to Friday</div>
        <div class="d-flex ga-2 mb-1">
          <v-text-field
            v-model="form.work_start" type="time" label="Work starts" class="time"
            variant="outlined" density="comfortable" hide-details :disabled="!loaded"
          />
          <v-text-field
            v-model="form.work_end" type="time" label="Work ends" class="time"
            variant="outlined" density="comfortable" hide-details :disabled="!loaded"
          />
        </div>
        <p class="text-caption text-medium-emphasis mb-3">
          Nothing is planned between these. Clear both if you have no set hours.
        </p>
        <v-alert v-if="duringWork" type="warning" variant="tonal" density="compact" class="mb-3 text-caption">
          One of your weekday times is during work, so the plan won't use it.
        </v-alert>
      </template>
      <p v-else class="text-caption text-medium-emphasis mb-3">
        Your working days come from the shift calendar.
      </p>

      <v-text-field
        v-model="form.typical_weekly_hours" type="number" inputmode="decimal" min="0" max="40" step="0.5"
        label="Usual training hours a week" class="hours" :disabled="!loaded"
        variant="outlined" density="comfortable" hide-details
      />
      <p class="text-caption text-medium-emphasis mt-1 mb-0">
        A normal week when you're healthy. Plans build from it, so rebuild your
        plan after changing it.
      </p>

      <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mt-3 text-caption">
        {{ error }}
      </v-alert>
      <div class="d-flex align-center justify-end ga-2 mt-3">
        <span v-if="saved" class="text-caption text-success">Saved. New workouts will use this.</span>
        <v-btn variant="flat" color="primary" height="44" :loading="saving" :disabled="!loaded" @click="save">Save</v-btn>
      </div>
    </v-card-text>
  </v-card>
</template>

<style scoped>
.time { flex: 1 1 0; min-width: 0; max-width: 170px; }
.hours { max-width: 260px; }
</style>
