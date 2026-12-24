<script setup>
// How an event went, in the athlete's words, and for a race its time.
//
// The time is a PR result rather than part of the review, so it is ranked and
// corrected in one place: the Personal records page.
import { ref, watch } from 'vue'
import { api, errorText } from '../lib/api'
import { dateLabel } from '../lib/format'
import PrEntry from './PrEntry.vue'

const open = defineModel({ type: Boolean })
const props = defineProps({ event: { type: Object, default: null } })
const emit = defineEmits(['saved'])

const text = ref('')
const result = ref('')
const saving = ref(false)
const error = ref('')
const tracker = ref(null)
const showEntry = ref(false)

watch(open, (v) => {
  if (!v) return
  text.value = props.event?.review || ''
  result.value = props.event?.result || ''
  error.value = ''
  tracker.value = null
  if (props.event?.pr_tracker) loadTracker(props.event.pr_tracker)
})

async function loadTracker(key) {
  try {
    tracker.value = (await api.prs()).trackers.find(t => t.key === key) || null
  } catch { /* the review can be written without it */ }
}

// The review being typed stays as it is: only the result is read back.
async function logged() {
  try {
    const e = (await api.events()).find(x => x.id === props.event.id)
    result.value = e?.result || ''
  } catch { /* logged all the same; it shows on the next visit */ }
  emit('saved')
}

async function save() {
  saving.value = true
  error.value = ''
  try {
    await api.saveEventReview(props.event.id, text.value)
    emit('saved')
    open.value = false
  } catch (e) {
    error.value = errorText(e, 'Could not save')
  } finally { saving.value = false }
}
</script>

<template>
  <v-dialog v-model="open" max-width="520" scrollable>
    <v-card v-if="event" color="surface">
      <v-card-title class="text-body-1 py-3 text-wrap">How did {{ event.name }} go?</v-card-title>
      <v-divider />
      <v-card-text>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3">
          {{ error }}
        </v-alert>
        <p class="text-caption text-medium-emphasis mb-3">
          {{ dateLabel(event.date) }}. What went well, what let you down, and whether the
          training got you ready for it. Your next plans read this.
        </p>
        <v-textarea
          v-model="text" label="How it went" variant="outlined" rows="5" auto-grow
          maxlength="4000" hide-details
          placeholder="Strong on the bike, legs went on the run. Wish I had done more long runs."
        />
        <div v-if="result" class="text-body-2 mt-4">
          <v-icon icon="mdi-trophy-outline" size="16" color="warning" class="mr-1" />
          Result <span class="mono">{{ result }}</span>
          <div class="text-caption text-medium-emphasis">
            To correct it, delete it on the Personal records page and log it again.
          </div>
        </div>
        <v-btn
          v-else-if="tracker" height="44" variant="tonal" color="primary" class="text-none mt-4"
          prepend-icon="mdi-trophy-outline" @click="showEntry = true"
        >Log your {{ tracker.label }} result</v-btn>
      </v-card-text>
      <v-divider />
      <v-card-actions class="py-3">
        <v-spacer />
        <v-btn variant="text" height="44" @click="open = false">Cancel</v-btn>
        <v-btn color="primary" variant="flat" height="44" :loading="saving" @click="save">Save</v-btn>
      </v-card-actions>
    </v-card>
    <PrEntry
      v-model="showEntry" :tracker="tracker"
      :preset="{ date: event?.date, name: event?.name }" @saved="logged"
    />
  </v-dialog>
</template>
