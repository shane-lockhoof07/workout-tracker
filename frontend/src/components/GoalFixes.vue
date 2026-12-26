<script setup>
import { ref } from 'vue'
import { api, errorText } from '../lib/api'
import { sport } from '../lib/format'

// What can be done about a goal that is short, each with one tap. A goal is
// something the athlete chose, so changing it asks first.
const props = defineProps({
  fixes: { type: Array, required: true },
  eventId: { type: Number, required: true },
  eventName: { type: String, required: true },
})
const emit = defineEmits(['changed'])
const busy = ref('')
const error = ref('')
const asking = ref(null)

const clock = (s) => {
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), sec = s % 60
  return (h ? `${h}:${String(m).padStart(2, '0')}` : m) + ':' + String(sec).padStart(2, '0')
}

async function run(fix) {
  error.value = ''
  busy.value = fix.label
  try {
    if (fix.do === 'test') await api.planGoalTest(props.eventId, fix.test_kind)
    else await api.setEventGoal(props.eventId, fix.targets)
    asking.value = null
    emit('changed')
  } catch (e) {
    asking.value = null
    error.value = errorText(e, 'Could not make that change')
  } finally {
    busy.value = ''
  }
}
const tap = (fix) => (fix.do === 'goal' ? (asking.value = fix) : run(fix))
</script>

<template>
  <div class="mt-3">
    <div class="text-caption font-weight-medium">What you can do</div>
    <button
      v-for="f in fixes" :key="f.label" type="button" class="fix" :disabled="!!busy" @click="tap(f)"
    >
      <v-icon :icon="f.do === 'test' ? 'mdi-calendar-plus' : 'mdi-flag-outline'" size="18" color="primary" />
      <span>
        <span class="d-block label">{{ f.label }}</span>
        <span class="d-block detail">{{ f.detail }}</span>
      </span>
      <v-progress-circular v-if="busy === f.label" indeterminate size="16" width="2" class="ml-auto" />
    </button>
    <div v-if="error" class="text-caption text-error mt-1" role="alert">{{ error }}</div>

    <v-dialog :model-value="!!asking" max-width="360" @update:model-value="asking = null">
      <v-card v-if="asking" color="surface">
        <v-card-title class="text-body-1">Change your goal for {{ eventName }}?</v-card-title>
        <v-card-text class="text-body-2">
          <div v-for="t in asking.targets" :key="t.discipline || 'all'" class="d-flex justify-space-between py-1">
            <span>{{ t.discipline ? sport(t.discipline).label : 'Finish time' }}</span>
            <span class="font-weight-medium">{{ clock(t.target_time_s) }}</span>
          </div>
          <div class="text-caption text-medium-emphasis mt-2">This replaces the goal times you set.</div>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn min-height="44" @click="asking = null">Keep mine</v-btn>
          <v-btn min-height="44" color="primary" variant="tonal" :loading="!!busy" @click="run(asking)">Change it</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<style scoped>
.fix {
  display: flex; align-items: center; gap: 10px; width: 100%; min-height: 44px; margin-top: 6px; padding: 6px 10px;
  text-align: left; border: 1px solid rgba(255, 255, 255, .15); border-radius: 8px;
}
.fix:hover, .fix:focus-visible { border-color: rgb(var(--v-theme-primary)); }
.label { font-size: 13px; font-weight: 500; }
.detail { font-size: 12px; line-height: 16px; color: rgba(255, 255, 255, .7); }
</style>
