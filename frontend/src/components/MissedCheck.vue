<script setup>
// "What happened?" for sessions that aged into missed on their own.
//
// The planner reads the reason, and "was ill" and "no time" lead to opposite
// next weeks, but nobody opens an old session to explain it. So it is asked
// where the athlete already looks, one session at a time, answered in one tap.
import { ref, computed, watch } from 'vue'
import { api, currentUser, me } from '../lib/api'
import { sport, isoDate, dateLabel, MISSED_REASONS } from '../lib/format'

// Older than a week, the reason is half remembered and the plan has moved on.
const DAYS = 7
const sessions = ref([])
const saving = ref(false)
const error = ref('')
const last = ref(null) // the answer just given, so a slip can be put right

// Only the athlete can say why, so nobody is asked about someone else's week.
const mine = computed(() => !!me.value && currentUser.value === me.value.id)

async function load() {
  sessions.value = []
  last.value = null
  error.value = ''
  if (!mine.value) return
  const uid = currentUser.value
  const from = new Date()
  from.setDate(from.getDate() - DAYS)
  try {
    const got = await api.schedule(isoDate(from), isoDate(new Date()))
    if (uid !== currentUser.value) return
    sessions.value = (got.sessions || [])
      .filter(s => s.status === 'missed' && !s.status_note && !s.archived)
      .sort((a, b) => b.date.localeCompare(a.date))
  } catch { /* a question that can wait for the next visit */ }
}
watch([currentUser, mine], load, { immediate: true })

const now = computed(() => sessions.value[0])

async function save(session, change, label) {
  saving.value = true
  error.value = ''
  try {
    await api.editSession({ session_id: session.id, ...change })
    sessions.value = sessions.value.filter(s => s.id !== session.id)
    last.value = { session, label }
  } catch {
    error.value = 'That did not save. Try again.'
  } finally { saving.value = false }
}

async function undo() {
  const { session } = last.value
  saving.value = true
  error.value = ''
  try {
    await api.editSession({ session_id: session.id, status: 'missed', status_note: '' })
    sessions.value = [session, ...sessions.value]
    last.value = null
  } catch {
    error.value = 'That did not save. Try again.'
  } finally { saving.value = false }
}
</script>

<template>
  <v-card v-if="now || last" flat color="surface" border class="mb-3">
    <v-card-text class="py-3">
      <template v-if="now">
        <div class="d-flex align-center ga-2 mb-1">
          <v-icon :icon="sport(now.sport).icon" :color="sport(now.sport).color" size="16" />
          <span class="text-body-2">
            What happened to <strong>{{ now.title }}</strong>, {{ dateLabel(now.date) }}?
          </span>
          <v-spacer />
          <span v-if="sessions.length > 1" class="text-caption text-disabled text-no-wrap">
            {{ sessions.length - 1 }} more
          </span>
        </div>
        <p class="text-caption text-medium-emphasis mb-2">
          One tap. It shapes next week: ill and out of time lead to different plans.
        </p>
        <div class="d-flex ga-2 flex-wrap">
          <v-btn
            v-for="r in MISSED_REASONS" :key="r" height="44" variant="outlined"
            size="small" color="primary" class="text-none" :disabled="saving"
            @click="save(now, { status_note: r }, r)"
          >{{ r }}</v-btn>
          <v-btn
            height="44" variant="tonal" size="small" color="success" class="text-none"
            prepend-icon="mdi-check" :disabled="saving"
            @click="save(now, { status: 'completed' }, 'Done')"
          >I did it</v-btn>
        </div>
      </template>
      <div v-if="last" class="d-flex align-center ga-2" :class="{ 'mt-2': now }">
        <span class="text-caption text-medium-emphasis">
          {{ last.session.title }}: {{ last.label }}
        </span>
        <v-btn height="44" variant="text" size="small" :disabled="saving" @click="undo">Undo</v-btn>
      </div>
      <div v-if="error" class="text-caption text-error mt-2">{{ error }}</div>
    </v-card-text>
  </v-card>
</template>
