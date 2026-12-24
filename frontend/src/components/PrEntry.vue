<script setup>
import { ref, computed, watch } from 'vue'
import { api, errorText } from '../lib/api'
import { isoDate } from '../lib/format'
import { readPR, prPlaceholder, prUnit, clock } from '../lib/prs'

// Logging one result on a PR.
const open = defineModel({ type: Boolean })
const props = defineProps({
  tracker: { type: Object, default: null },
  // What is already known of the result, such as a race's name and date.
  preset: { type: Object, default: () => ({}) },
})
const emit = defineEmits(['saved'])

const form = ref({})
const saving = ref(false)
const error = ref('')
const done = ref(null)

// A race this recent says what the athlete can do now. An older one is worth
// recording, but predictions built on it would be out of date.
const RECENT_DAYS = 56
const isRecent = (iso) => (Date.now() - new Date(iso + 'T12:00:00')) / 864e5 <= RECENT_DAYS

watch(open, (v) => {
  if (!v) return
  const date = props.preset.date || isoDate(new Date())
  form.value = { date, value: '', parts: {}, name: props.preset.name || '', notes: '', apply: isRecent(date) }
  error.value = ''
  done.value = null
})
watch(() => form.value.date, (d) => { if (d) form.value.apply = isRecent(d) })

const isLift = computed(() => props.tracker?.sport === 'strength')

// What the parts come to so far. Only a hint: the API adds up the total that
// is stored.
const partsTotal = computed(() => {
  const t = props.tracker
  if (!t?.sums_up || !t.parts.length) return ''
  let sum = 0
  for (const p of t.parts) {
    try { sum += readPR(t.value_type, form.value.parts?.[p.key]) } catch { return '' }
  }
  if (!sum) return ''
  return t.value_type === 'time' ? clock(sum) : `${Math.round(sum * 100) / 100} ${prUnit(t)}`
})

async function submit() {
  error.value = ''
  const t = props.tracker
  const body = {
    tracker: t.key, date: form.value.date, name: form.value.name, notes: form.value.notes,
    apply: t.feeds_predictions && form.value.apply, parts: {},
  }
  let field = 'Overall'
  try {
    body.value = readPR(t.value_type, form.value.value)
    for (const p of t.parts) {
      field = p.name
      const v = readPR(t.value_type, form.value.parts[p.key])
      if (v) body.parts[p.key] = v
    }
  } catch (e) {
    error.value = `${field}: ${e.message}`
    return
  }
  saving.value = true
  try {
    const res = await api.savePRResult(body)
    emit('saved')
    // Stay open to show a new PR; otherwise there is nothing more to say.
    if (res.note || res.changes?.length) done.value = res
    else open.value = false
  } catch (e) {
    error.value = errorText(e, 'Could not save')
  } finally { saving.value = false }
}
</script>

<template>
  <v-dialog v-model="open" max-width="520" scrollable>
    <v-card v-if="tracker" color="surface">
      <v-card-title class="text-body-1 py-3">Log {{ tracker.label }}</v-card-title>
      <v-divider />
      <v-card-text>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3">
          {{ error }}
        </v-alert>

        <template v-if="done">
          <v-alert
            v-if="done.note" type="success" variant="tonal" density="compact"
            icon="mdi-trophy-outline"
          >{{ done.note }}</v-alert>
          <div v-for="c in done.changes" :key="c" class="text-caption mt-2">{{ c }}</div>
        </template>

        <template v-else>
          <v-row dense>
            <v-col cols="6">
              <v-text-field
                v-model="form.date" label="Date" type="date"
                variant="outlined" hide-details
              />
            </v-col>
            <v-col cols="6">
              <v-text-field
                v-model="form.value" :label="tracker.parts.length ? 'Overall' : tracker.label"
                :placeholder="prPlaceholder(tracker.value_type)" :suffix="prUnit(tracker)"
                variant="outlined" hide-details
              />
            </v-col>
          </v-row>

          <template v-if="tracker.parts.length">
            <div class="text-caption text-medium-emphasis mt-3 mb-2">
              Parts, as many as you have.
              <template v-if="tracker.sums_up">
                Leave Overall blank to use their total<span v-if="partsTotal" class="mono">: {{ partsTotal }}</span>
              </template>
            </div>
            <v-row dense>
              <v-col v-for="p in tracker.parts" :key="p.key" cols="6" sm="4">
                <v-text-field
                  v-model="form.parts[p.key]" :label="p.name"
                  :placeholder="prPlaceholder(tracker.value_type)" :suffix="prUnit(tracker)"
                  variant="outlined" hide-details
                />
              </v-col>
            </v-row>
          </template>

          <v-text-field
            v-model="form.name" :label="isLift ? 'Where (optional)' : 'Race or place (optional)'"
            variant="outlined" class="mt-3" hide-details
          />
          <v-text-field
            v-model="form.notes" label="Notes (optional)"
            variant="outlined" class="mt-2" hide-details
          />
          <template v-if="tracker.feeds_predictions">
            <v-switch
              v-model="form.apply" color="primary" hide-details class="mt-1"
              label="Use for race predictions"
            />
            <div v-if="!isRecent(form.date)" class="text-caption text-medium-emphasis">
              Off for a race more than {{ RECENT_DAYS }} days old, which says less about today.
            </div>
          </template>
          <div v-if="tracker.link_label" class="text-caption text-medium-emphasis mt-2">
            Also counts on the Testing tab: {{ tracker.link_label }}.
          </div>
        </template>
      </v-card-text>
      <v-divider />
      <v-card-actions class="py-3">
        <v-spacer />
        <v-btn variant="text" height="44" @click="open = false">{{ done ? 'Done' : 'Cancel' }}</v-btn>
        <v-btn
          v-if="!done" color="primary" variant="flat" height="44"
          :loading="saving" :disabled="!form.date" @click="submit"
        >Save</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
