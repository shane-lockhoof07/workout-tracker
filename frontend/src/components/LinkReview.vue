<script setup>
import { ref, watch, computed } from 'vue'
import { api, currentUser } from '../lib/api'
import { sport, mins, duration, distance, dateLabel, STATUS } from '../lib/format'

// Reviewing what the matcher decided.
//
// Auto-links above the confidence threshold are applied; anything less certain
// is offered here for a one-tap confirm. A user's decision is authoritative and
// the matcher never revisits it.
const props = defineProps({ modelValue: { type: Boolean, default: false } })
const emit = defineEmits(['update:modelValue', 'changed'])

const data = ref(null)
const loading = ref(false)
const busy = ref(false)

async function load() {
  loading.value = true
  try { data.value = await api.reconcile(28) } finally { loading.value = false }
}
watch(() => props.modelValue, (o) => { if (o) load() })
watch(currentUser, () => { if (props.modelValue) load() })

async function applyAll() {
  busy.value = true
  try {
    await api.applyReconcile(28)
    await load()
    emit('changed')
  } finally { busy.value = false }
}

async function confirm(s) {
  busy.value = true
  try {
    await api.link({ activity_id: s.activity.id, planned_session_id: s.session.id })
    await load()
    emit('changed')
  } finally { busy.value = false }
}

const confidence = (score) =>
  score >= 0.75 ? 'success' : score >= 0.6 ? 'warning' : 'error'
</script>

<template>
  <v-dialog
    :model-value="modelValue" max-width="760" scrollable
    @update:model-value="$emit('update:modelValue', $event)"
  >
    <v-card color="surface">
      <v-card-title class="d-flex align-center ga-2 py-3">
        <v-icon icon="mdi-link-variant" color="primary" size="20" />
        <span class="text-body-1">Matching activities to your plan</span>
      </v-card-title>
      <v-divider />

      <v-card-text>
        <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-3" />

        <template v-if="data">
          <div class="d-flex ga-4 mb-4 flex-wrap">
            <div v-for="k in [
              { key: 'linked', label: 'Auto-matched', color: 'success' },
              { key: 'suggestions', label: 'Needs review', color: 'warning' },
              { key: 'missed', label: 'Missed', color: 'error' },
              { key: 'unplanned', label: 'Unplanned', color: 'info' },
            ]" :key="k.key">
              <div class="text-caption text-medium-emphasis">{{ k.label }}</div>
              <div class="text-h6 mono" :class="`text-${k.color}`">
                {{ (data[k.key] || []).length }}
              </div>
            </div>
            <v-spacer />
            <v-btn
              size="small" color="primary" variant="flat" :loading="busy"
              :disabled="!(data.linked || []).length" @click="applyAll"
            >Apply {{ (data.linked || []).length }} auto-match(es)</v-btn>
          </div>

          <!-- Uncertain matches: one tap to confirm -->
          <template v-if="(data.suggestions || []).length">
            <div class="text-caption font-weight-medium mb-2">
              Needs your call
            </div>
            <p class="text-caption text-medium-emphasis mb-3">
              These are close but not certain. Confirming one makes it
              authoritative — the matcher won't second-guess it later.
            </p>
            <div v-for="(s, i) in data.suggestions" :key="i" class="pair mb-2">
              <div class="d-flex align-center ga-2 mb-1">
                <v-chip size="x-small" variant="tonal" :color="confidence(s.score)">
                  {{ Math.round(s.score * 100) }}% match
                </v-chip>
                <v-chip size="x-small" variant="tonal" :color="STATUS[s.status]?.color">
                  {{ STATUS[s.status]?.label }}
                </v-chip>
                <span class="text-caption text-medium-emphasis">{{ s.reason }}</span>
              </div>
              <!-- Wraps on a phone: two detail columns plus a button need
                   more than 342px, and the Confirm button was landing 200px
                   outside the dialog where it could not be tapped. -->
              <div class="d-flex align-center flex-wrap ga-3 compare">
                <div class="side">
                  <div class="text-caption text-disabled">You did</div>
                  <div class="d-flex align-center ga-1">
                    <v-icon
                      :icon="sport(s.activity.sport).icon"
                      :color="sport(s.activity.sport).color" size="14"
                    />
                    <span class="text-caption">{{ s.activity.name }}</span>
                  </div>
                  <div class="text-caption text-disabled mono">
                    {{ dateLabel(s.activity.start_time.slice(0, 10)) }}
                    {{ s.activity.start_time.slice(11, 16) }} ·
                    {{ duration(s.activity.duration_s) }}
                    <template v-if="s.activity.distance_m">
                      · {{ distance(s.activity.distance_m, s.activity.sport) }}
                    </template>
                  </div>
                </div>
                <v-icon icon="mdi-arrow-left-right" size="14" color="secondary" />
                <div class="side">
                  <div class="text-caption text-disabled">Planned</div>
                  <div class="d-flex align-center ga-1">
                    <v-icon
                      :icon="sport(s.session.sport).icon"
                      :color="sport(s.session.sport).color" size="14"
                    />
                    <span class="text-caption">{{ s.session.title }}</span>
                  </div>
                  <div class="text-caption text-disabled mono">
                    {{ dateLabel(s.session.date) }} {{ s.session.start_time }} ·
                    {{ mins(s.session.duration_min) }}
                    <template v-if="s.session.distance_m">
                      · {{ distance(s.session.distance_m, s.session.sport) }}
                    </template>
                  </div>
                </div>
                <v-spacer />
                <v-btn
                  size="x-small" variant="tonal" color="success"
                  :loading="busy" @click="confirm(s)"
                >Confirm</v-btn>
              </div>
            </div>
          </template>

          <v-alert
            v-else-if="!(data.linked || []).length" type="info"
            variant="tonal" density="compact" class="text-caption"
          >
            Nothing to review — every recent activity is either matched or
            clearly unplanned.
          </v-alert>
        </template>
      </v-card-text>

      <v-divider />
      <v-card-actions class="py-3">
        <span class="text-caption text-medium-emphasis ml-2">
          Unmatched activities still count toward fitness — they're just not plan compliance.
        </span>
        <v-spacer />
        <v-btn variant="text" size="small" @click="$emit('update:modelValue', false)">Close</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.pair {
  background: rgba(255, 255, 255, 0.03);
  border-radius: 6px;
  padding: 8px 10px;
}
/* Two of these plus a button want 190+190+button, which is more than a
   phone's dialog has. Let them share whatever is there and wrap when it runs
   out, rather than forcing the row wider than the card. */
.side { flex: 1 1 190px; min-width: 0; }
.compare > .v-btn { flex: 0 0 auto; }

@media (max-width: 560px) {
  /* Side by side stops being a comparison at this width; stacked, each half
     keeps its full label and the arrow still reads as "these two". */
  .side { flex-basis: 100%; }
}
</style>
