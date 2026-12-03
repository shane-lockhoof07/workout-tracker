<script setup>
import { ref, computed, watch } from 'vue'
import { api, currentUser } from '../lib/api'

// Can this plan actually prepare the athlete for their triathlon?
//
// A bad week used to be the first sign that anything was wrong — a block
// revised down to 3.5 hours, no test values reaching the planner, compliance
// reading zero because nothing linked. This answers the question up front,
// without a model call: are the inputs and the plan's structure good enough
// for a good build to exist at all, and if not, what fixes it.

const props = defineProps({
  // An unsaved block ({ block }) or week ({ week_start, sessions }) to grade
  // instead of the saved plan — so a preview is checked before it is kept.
  candidate: { type: Object, default: null },
  // Inside a dialog: the problems only, no outer card chrome.
  compact: { type: Boolean, default: false },
})
const emit = defineEmits(['loaded'])

const audit = ref(null)
const loading = ref(false)
const expanded = ref(false)

async function load() {
  loading.value = true
  try {
    audit.value = props.candidate
      ? await api.auditCandidate(props.candidate)
      : await api.planAudit()
    emit('loaded', audit.value)
  } catch {
    audit.value = null
  } finally {
    loading.value = false
  }
}
watch([currentUser, () => props.candidate], load, { immediate: true })
defineExpose({ load })

const VERDICT = {
  ready: { color: 'success', icon: 'mdi-check-decagram-outline', label: 'Plan can do the job' },
  at_risk: { color: 'warning', icon: 'mdi-alert-outline', label: 'Plan is held back' },
  not_ready: { color: 'error', icon: 'mdi-close-octagon-outline', label: 'Plan will not get you there' },
}
const CANDIDATE = {
  ready: 'This would do the job',
  at_risk: 'This would be held back',
  not_ready: 'This would not get you there',
}
const STATUS = {
  fail: { color: 'error', icon: 'mdi-close-circle' },
  warn: { color: 'warning', icon: 'mdi-alert-circle' },
  unknown: { color: 'secondary', icon: 'mdi-help-circle-outline' },
  pass: { color: 'success', icon: 'mdi-check-circle-outline' },
  info: { color: 'info', icon: 'mdi-information-outline' },
}
const AREA = { inputs: 'What the planner has to work with', plan: 'The training block', sessions: 'The written weeks' }
const ORDER = { fail: 0, warn: 1, info: 2, unknown: 3, pass: 4 }

const verdict = computed(() => {
  const v = VERDICT[audit.value?.verdict]
  if (!v) return null
  return audit.value.candidate ? { ...v, label: CANDIDATE[audit.value.verdict] } : v
})
// Failures first: the one thing that blocks a good plan should not sit
// below four warnings. Info — optional tests — is listed after them, and only
// in the full view's terms: it never counts against the plan.
const problems = computed(() =>
  (audit.value?.checks || [])
    .filter(c => c.status === 'fail' || c.status === 'warn')
    .sort((a, b) => ORDER[a.status] - ORDER[b.status]))
const optional = computed(() =>
  (audit.value?.checks || []).filter(c => c.status === 'info'))
const groups = computed(() => {
  const out = {}
  for (const c of audit.value?.checks || []) (out[c.area] ||= []).push(c)
  for (const k of Object.keys(out)) out[k].sort((a, b) => ORDER[a.status] - ORDER[b.status])
  return Object.entries(out)
})
</script>

<template>
  <v-card
    v-if="audit && verdict" flat :color="compact ? 'transparent' : 'surface'"
    :border="!compact" :class="compact ? 'mb-3' : 'mb-4'"
  >
    <v-card-text :class="compact ? 'pa-0' : 'py-3'">
      <div class="d-flex align-start ga-3">
        <v-icon :icon="verdict.icon" :color="verdict.color" size="20" class="mt-1" />
        <div class="flex-grow-1" style="min-width: 0">
          <div class="d-flex align-center flex-wrap ga-2 mb-1">
            <span class="text-body-2 font-weight-medium">{{ verdict.label }}</span>
            <v-chip size="x-small" variant="tonal" :color="verdict.color">
              {{ audit.event_name }} · {{ audit.distance }} · {{ audit.weeks_out }} wk
            </v-chip>
            <v-chip
              v-if="audit.recommended_peak_hours" size="x-small" variant="outlined"
            >safe peak {{ audit.recommended_peak_hours }} h
              <v-tooltip activator="parent" location="bottom" max-width="300">
                The biggest week your recent training can safely ramp to before
                the taper. A plan can peak higher — that is your call — and the
                checks below say what it costs.
              </v-tooltip>
            </v-chip>
          </div>
          <p class="text-caption text-medium-emphasis mb-2">{{ audit.summary }}</p>

          <!-- What to do first: the failing and warning checks, with fixes. -->
          <div v-if="problems.length && !expanded" class="d-flex flex-column ga-1">
            <div v-for="c in problems.slice(0, 4)" :key="c.id" class="d-flex ga-2 text-caption">
              <v-icon :icon="STATUS[c.status].icon" :color="STATUS[c.status].color" size="14" class="mt-px" />
              <span><strong>{{ c.title }}.</strong> {{ c.fix || c.detail }}</span>
            </div>
            <div v-if="optional.length" class="text-caption text-disabled mt-1">
              {{ optional.length }} optional test{{ optional.length === 1 ? '' : 's' }} would
              add exact targets — never required.
            </div>
          </div>

          <div v-if="expanded" class="d-flex flex-column ga-3 mt-1">
            <div v-for="[area, checks] in groups" :key="area">
              <div class="text-caption text-disabled mb-1">{{ AREA[area] || area }}</div>
              <div v-for="c in checks" :key="c.id" class="d-flex ga-2 text-caption mb-1">
                <v-icon :icon="STATUS[c.status].icon" :color="STATUS[c.status].color" size="14" class="mt-px" />
                <div>
                  <strong>{{ c.title }}</strong>
                  <span v-if="c.detail" class="text-medium-emphasis"> — {{ c.detail }}</span>
                  <div v-if="c.fix" class="text-primary">{{ c.fix }}</div>
                </div>
              </div>
            </div>
          </div>

          <v-btn
            size="x-small" variant="text" class="mt-1 px-0"
            :append-icon="expanded ? 'mdi-chevron-up' : 'mdi-chevron-down'"
            @click="expanded = !expanded"
          >{{ expanded ? 'Less' : `All ${audit.checks.length} checks` }}</v-btn>
        </div>
      </div>
    </v-card-text>
  </v-card>
</template>
