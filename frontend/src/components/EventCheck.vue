<script setup>
// "How did it go?" once an event is over, asked where the athlete already
// looks, one event at a time. The API decides which are due.
import { ref, computed, watch } from 'vue'
import { api, currentUser, me } from '../lib/api'
import { dateLabel } from '../lib/format'
import EventReview from './EventReview.vue'

const due = ref([])
const saving = ref(false)
const error = ref('')
const showReview = ref(false)

// Only the athlete can say how it went, so nobody is asked about someone else's.
const mine = computed(() => !!me.value && currentUser.value === me.value.id)

async function load() {
  error.value = ''
  if (!mine.value) { due.value = []; return }
  const uid = currentUser.value
  try {
    const got = await api.events()
    if (uid !== currentUser.value) return
    due.value = got.filter(e => e.review_due).sort((a, b) => b.date.localeCompare(a.date))
  } catch { /* a question that can wait for the next visit */ }
}
watch([currentUser, mine], load, { immediate: true })

const now = computed(() => due.value[0])

async function skip() {
  saving.value = true
  error.value = ''
  try {
    await api.saveEventReview(now.value.id, '')
    await load()
  } catch {
    error.value = 'That did not save. Try again.'
  } finally { saving.value = false }
}
</script>

<template>
  <v-card v-if="now" flat color="surface" border class="mb-3">
    <v-card-text class="py-3">
      <div class="d-flex align-center ga-2 mb-1">
        <v-icon icon="mdi-flag-checkered" color="primary" size="16" />
        <span class="text-body-2">
          How did <strong>{{ now.name }}</strong> go, {{ dateLabel(now.date) }}?
        </span>
        <v-spacer />
        <span v-if="due.length > 1" class="text-caption text-disabled text-no-wrap">
          {{ due.length - 1 }} more
        </span>
      </div>
      <p class="text-caption text-medium-emphasis mb-2">
        A few words shape your next plans. You can add or change them later under
        Goals &amp; events, with past events shown.
      </p>
      <div class="d-flex ga-2 flex-wrap">
        <v-btn
          height="44" variant="flat" size="small" color="primary" class="text-none"
          @click="showReview = true"
        >Say how it went</v-btn>
        <v-btn
          height="44" variant="text" size="small" class="text-none" :loading="saving"
          @click="skip"
        >Nothing to add</v-btn>
      </div>
      <div v-if="error" class="text-caption text-error mt-2">{{ error }}</div>
    </v-card-text>
    <EventReview v-model="showReview" :event="now" @saved="load" />
  </v-card>
</template>
