<script setup>
import { ref, computed, watch } from 'vue'
import { api } from '../lib/api'
import { GOAL_KINDS, SPORTS, isoDate } from '../lib/format'

const props = defineProps({
  modelValue: { type: Boolean, default: false },
  goal: { type: Object, default: null },
  events: { type: Array, default: () => [] },
})
const emit = defineEmits(['update:modelValue', 'saved', 'deleted'])

const blank = () => ({
  name: '', kind: 'performance', discipline: '', target_date: '',
  event_id: null, description: '', metric: '', target_value: null,
  current_value: null, unit: '', priority: 'B',
})

const form = ref(blank())
const saving = ref(false)
const deleting = ref(false)
const confirmDelete = ref(false)
const error = ref('')

const isEdit = computed(() => !!props.goal?.id)

watch(() => props.modelValue, (open) => {
  if (!open) return
  error.value = ''
  confirmDelete.value = false
  form.value = props.goal ? { ...blank(), ...props.goal } : blank()
})

// Not every goal is measurable, and pretending otherwise makes the form hostile.
// The numeric fields are opt-in.
const measurable = ref(false)
watch(() => props.modelValue, (open) => {
  if (open) measurable.value = !!(props.goal?.target_value)
})

const UNITS = ['lb', 's', 'yd', 'mi', 'ft', 'bpm', 'W', 'sessions', '%', 'hours']

async function save() {
  error.value = ''
  saving.value = true
  try {
    const payload = {
      ...form.value,
      event_id: form.value.event_id || null,
      target_value: measurable.value ? Number(form.value.target_value) || 0 : 0,
      current_value: measurable.value ? Number(form.value.current_value) || 0 : 0,
      metric: measurable.value ? form.value.metric : '',
      unit: measurable.value ? form.value.unit : '',
    }
    const saved = isEdit.value
      ? await api.updateGoal(props.goal.id, payload)
      : await api.createGoal(payload)
    emit('saved', saved)
    emit('update:modelValue', false)
  } catch (e) {
    error.value = e.response?.data?.error || e.message || 'Could not save'
  } finally { saving.value = false }
}

async function remove() {
  deleting.value = true
  try {
    await api.deleteGoal(props.goal.id)
    emit('deleted', props.goal.id)
    emit('update:modelValue', false)
  } finally { deleting.value = false }
}

const kindItems = Object.entries(GOAL_KINDS).map(([value, v]) => ({ value, title: v.label }))
const discItems = [
  { value: '', title: 'Not discipline-specific' },
  ...Object.keys(SPORTS).filter(k => k !== 'other' && k !== 'hunt' && k !== 'hike' && k !== 'walk')
    .map(k => ({ value: k, title: SPORTS[k].label })),
]
// Only events still ahead can anchor a new goal; one already linked to a past
// event keeps it, so editing an old goal does not silently unlink it.
const todayIso = isoDate(new Date())
const eventItems = computed(() => [
  { value: null, title: 'Not tied to an event' },
  ...props.events
    .filter(e => (e.end_date || e.date) >= todayIso || e.id === props.goal?.event_id)
    .map(e => ({ value: e.id, title: `${e.name} (${e.date})` })),
])
</script>

<template>
  <v-dialog
    :model-value="modelValue" max-width="600" scrollable
    @update:model-value="$emit('update:modelValue', $event)"
  >
    <v-card color="surface">
      <v-card-title class="d-flex align-center ga-2 py-3">
        <v-icon icon="mdi-target" color="primary" size="20" />
        <span class="text-body-1">{{ isEdit ? 'Edit goal' : 'New goal' }}</span>
      </v-card-title>
      <v-divider />

      <v-card-text>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4">
          {{ error }}
        </v-alert>

        <v-text-field
          v-model="form.name" label="Goal" density="compact" variant="outlined"
          autofocus placeholder="e.g. Swim CSS under 1:45/100m"
        />

        <v-row dense>
          <v-col cols="12" sm="6">
            <v-select
              v-model="form.kind" :items="kindItems" label="Kind"
              density="compact" variant="outlined"
            />
          </v-col>
          <v-col cols="12" sm="6">
            <v-select
              v-model="form.discipline" :items="discItems" label="Discipline"
              density="compact" variant="outlined"
            />
          </v-col>
          <v-col cols="12" sm="6">
            <v-select
              v-model="form.priority" :items="[
                { value: 'A', title: 'A — primary focus' },
                { value: 'B', title: 'B — secondary' },
                { value: 'C', title: 'C — nice to have' },
              ]" label="Priority" density="compact" variant="outlined"
            />
          </v-col>
          <v-col cols="12" sm="6">
            <v-text-field
              v-model="form.target_date" label="Target date" type="date"
              density="compact" variant="outlined"
            />
          </v-col>
          <v-col cols="12">
            <v-select
              v-model="form.event_id" :items="eventItems" label="Linked event"
              density="compact" variant="outlined"
            />
          </v-col>
        </v-row>

        <v-switch
          v-model="measurable" label="Track a number" color="primary"
          density="compact" hide-details class="mb-1"
        />
        <p class="text-caption text-medium-emphasis mb-2">
          Plenty of worthwhile goals aren't measurable. Only turn this on if a
          number genuinely captures it.
        </p>

        <v-row v-if="measurable" dense>
          <v-col cols="12" sm="4">
            <v-text-field
              v-model="form.metric" label="Metric" density="compact" variant="outlined"
              placeholder="css_per_100m"
            />
          </v-col>
          <v-col cols="6" sm="3">
            <v-text-field
              v-model.number="form.current_value" label="Current" type="number"
              density="compact" variant="outlined"
            />
          </v-col>
          <v-col cols="6" sm="3">
            <v-text-field
              v-model.number="form.target_value" label="Target" type="number"
              density="compact" variant="outlined"
            />
          </v-col>
          <v-col cols="12" sm="2">
            <v-combobox
              v-model="form.unit" :items="UNITS" label="Unit"
              density="compact" variant="outlined"
            />
          </v-col>
        </v-row>

        <v-textarea
          v-model="form.description" label="Why this matters" rows="2"
          density="compact" variant="outlined" class="mt-2" hide-details
          placeholder="Context the planner should weigh — history, constraints, what's gone wrong before"
        />
      </v-card-text>

      <v-divider />
      <v-card-actions class="py-3">
        <template v-if="isEdit">
          <v-btn
            v-if="!confirmDelete" color="error" variant="text" size="small"
            prepend-icon="mdi-delete-outline" @click="confirmDelete = true"
          >Delete</v-btn>
          <template v-else>
            <span class="text-caption text-medium-emphasis mx-2">Delete this goal?</span>
            <v-btn variant="text" size="small" @click="confirmDelete = false">No</v-btn>
            <v-btn color="error" variant="flat" size="small" :loading="deleting" @click="remove">
              Yes, delete
            </v-btn>
          </template>
        </template>
        <v-spacer />
        <v-btn variant="text" size="small" @click="$emit('update:modelValue', false)">Cancel</v-btn>
        <v-btn
          color="primary" variant="flat" size="small" :loading="saving"
          :disabled="!form.name" @click="save"
        >{{ isEdit ? 'Save' : 'Create goal' }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
