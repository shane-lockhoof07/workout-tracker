<script setup>
import { ref, computed, watch } from 'vue'
import { api, currentUser } from '../lib/api'
import { sport, dateLabel, isoDate, parseTime } from '../lib/format'
import TestTrendChart from '../components/TestTrendChart.vue'
import InfoTip from '../components/InfoTip.vue'
import TestingTabs from '../components/TestingTabs.vue'

// Fitness testing.
//
// Everything else in the app infers fitness from training history. These
// protocols measure it, and a result writes through to the reference
// performances that race prediction and readiness are built on.
//
// Each test is its own card carrying its own history, because a test is only
// meaningful against its own past results — a single FTP number says little,
// three of them say whether you are getting fitter.
const protocols = ref([])
const tests = ref([])
const profile = ref(null)
const loading = ref(false)

const showEntry = ref(false)
const selected = ref(null)
const form = ref({})
const notes = ref('')
const applyResult = ref(true)
const saving = ref(false)
const error = ref('')
const lastResult = ref(null)

const showCustom = ref(false)
const editingCustom = ref(null)
const custom = ref({})
const savingCustom = ref(false)
const customError = ref('')

async function load() {
  loading.value = true
  try {
    const [p, t, f] = await Promise.all([
      api.protocols(), api.tests(), api.fitnessProfile(),
    ])
    protocols.value = p
    tests.value = t
    profile.value = f
  } finally { loading.value = false }
}
watch(currentUser, load, { immediate: true })

// --- test entry ---------------------------------------------------------
function start(proto) {
  selected.value = proto
  form.value = { date: isoDate(new Date()) }
  notes.value = ''
  applyResult.value = true
  error.value = ''
  lastResult.value = null
  showEntry.value = true
}

async function submit() {
  error.value = ''
  saving.value = true
  try {
    const inputs = {}
    for (const i of selected.value.inputs) {
      const raw = form.value[i.key]
      if (raw === undefined || raw === '') continue
      inputs[i.key] = i.kind === 'duration' ? parseTime(raw) : Number(raw)
      // Say what was wrong with a time here, rather than let it arrive as 0
      // and come back as "required".
      if (i.kind === 'duration' && !(inputs[i.key] > 0)) {
        error.value = `${i.label}: enter a time as mm:ss or h:mm:ss`
        return
      }
    }
    lastResult.value = await api.saveTest({
      kind: selected.value.kind,
      date: form.value.date,
      inputs,
      notes: notes.value,
      apply: applyResult.value,
    })
    await load()
  } catch (e) {
    error.value = e.response?.data?.error || e.message || 'Could not save'
  } finally { saving.value = false }
}

async function removeResult(id) {
  await api.deleteTest(id)
  await load()
}

// --- pinning ------------------------------------------------------------
async function togglePin(proto) {
  await api.pinProtocol(proto.kind, !proto.pinned)
  await load()
}

// --- custom protocols ---------------------------------------------------
// What a custom test records. Mirrors the value types in
// api-go/internal/testing_protocols.go, which validates them.
const VALUE_TYPES = [
  { value: 'time', title: 'Time' },
  { value: 'pace', title: 'Pace' },
  { value: 'distance', title: 'Distance' },
  { value: 'power', title: 'Power' },
  { value: 'heart_rate', title: 'Heart rate' },
  { value: 'speed', title: 'Speed' },
  { value: 'weight', title: 'Weight' },
  { value: 'reps', title: 'Reps' },
  { value: 'number', title: 'Other number' },
]
const UNITS_FOR = {
  distance: ['mi', 'km', 'm', 'yd', 'ft'],
  weight: ['lb', 'kg'],
  pace: ['/mi', '/km', '/100yd', '/100m'],
  power: ['W'],
  heart_rate: ['bpm'],
  speed: ['mph', 'km/h'],
}
const originalValueType = ref(null)
const originalUnit = ref(null)

function setValueType(t) {
  custom.value.unit = UNITS_FOR[t]?.[0] || ''
  // A falling time or pace is progress; for the rest, more usually is. Only
  // a default — the direction is still there to change.
  custom.value.higher_is_better = !['time', 'pace'].includes(t)
}

// A test with history keeps its type: the server refuses the change, since
// "17" logged as a number is not 0:17 as a time. A unit change is fine —
// the history is converted (3.1 mi becomes 4.99 km).
const typeChangeWarning = computed(() =>
  editingCustom.value && originalValueType.value !== custom.value.value_type &&
  resultsFor(editingCustom.value.kind).length > 0
)
const unitChangeNote = computed(() =>
  editingCustom.value && !typeChangeWarning.value &&
  originalUnit.value && originalUnit.value !== custom.value.unit &&
  UNITS_FOR[custom.value.value_type]?.length > 1 &&
  resultsFor(editingCustom.value.kind).length > 0
)

function newCustom() {
  editingCustom.value = null
  originalValueType.value = null
  custom.value = {
    name: '', discipline: '', measures: '', value_type: 'time', unit: '',
    higher_is_better: false, retest_after_days: 42,
    description: '', steps: [''],
  }
  customError.value = ''
  showCustom.value = true
}

function editCustom(proto) {
  const c = protocols.value.find(p => p.kind === proto.kind)
  editingCustom.value = proto
  custom.value = {
    id: Number(String(proto.kind).replace('custom_', '')),
    name: c.name, discipline: c.discipline, measures: c.measures,
    value_type: c.value_type || 'number',
    // A time's input unit is the h:mm:ss format label, not a unit to keep.
    unit: ['time', 'reps'].includes(c.value_type) ? '' : c.inputs?.[0]?.unit || '',
    higher_is_better: trendFor(proto.kind)?.higher_is_better ?? true,
    retest_after_days: c.retest_after_days || 42,
    description: c.description || '',
    steps: c.steps?.length ? [...c.steps] : [''],
  }
  originalValueType.value = custom.value.value_type
  originalUnit.value = custom.value.unit
  customError.value = ''
  showCustom.value = true
}

async function saveCustom() {
  customError.value = ''
  savingCustom.value = true
  try {
    const payload = {
      ...custom.value,
      retest_after_days: Number(custom.value.retest_after_days) || 0,
      steps: custom.value.steps.filter(s => s.trim()),
    }
    await api.saveCustomProtocol(payload)
    showCustom.value = false
    await load()
  } catch (e) {
    customError.value = e.response?.data?.error || e.message || 'Could not save'
  } finally { savingCustom.value = false }
}

async function deleteCustom(id) {
  await api.deleteCustomProtocol(id)
  showCustom.value = false
  await load()
}

// --- archiving ------------------------------------------------------------
// Archived results and tests stay on record but drop out of trends, reference
// values and planning. A result logged while ill, or a test no longer used,
// can be put away without being deleted.
const showArchived = ref(false)
const archivedKinds = computed(() => new Set(profile.value?.archived || []))

async function setResultArchived(t, archived) {
  await api.archive({ type: 'test_result', id: t.id, archived })
  await load()
}
async function setTestArchived(p, archived) {
  await api.archive({ type: 'test', kind: p.kind, archived })
  await load()
}

// --- data shaping -------------------------------------------------------
// A reference with no live test behind it reads as untested, not as zero —
// archiving the only CSS result used to leave "0:00 /100yd" on screen.
const refValues = computed(() => {
  const r = profile.value?.refs || {}
  const none = 'not tested'
  return {
    'FTP': r.ftp_w ? `${Math.round(r.ftp_w)} W` : none,
    'Swim CSS': r.swim_css_per_100yd && r.swim_css_per_100yd !== '0:00'
      ? `${r.swim_css_per_100yd} /100yd` : none,
    'Run reference': r.run_ref && r.run_ref.trim() !== 'in' ? r.run_ref : none,
    'Weight': r.weight_lb ? `${r.weight_lb} lb` : none,
  }
})

const trendFor = (kind) => (profile.value?.trends || []).find(t => t.kind === kind)

// Archived results are shown (dimmed) only when asked for; they never count.
const resultsFor = (kind) =>
  tests.value
    .filter(t => t.kind === kind && (showArchived.value || !t.archived))
    .sort((a, b) => b.date.localeCompare(a.date))

const dueKinds = computed(() => new Set((profile.value?.due || []).map(d => d.kind)))

// Tests with history first — those are the ones worth looking at — then the
// rest of the library, so an untested protocol is still one click away.
const active = computed(() => protocols.value.filter(p => !archivedKinds.value.has(p.kind)))
const withHistory = computed(() =>
  active.value.filter(p => resultsFor(p.kind).length > 0)
)
const untested = computed(() =>
  active.value.filter(p => resultsFor(p.kind).length === 0)
)
const archivedTests = computed(() => protocols.value.filter(p => archivedKinds.value.has(p.kind)))

const DIRECTION = {
  improving: { color: 'success', icon: 'mdi-trending-up' },
  declining: { color: 'error', icon: 'mdi-trending-down' },
  flat: { color: 'secondary', icon: 'mdi-trending-neutral' },
}
</script>

<template>
  <div class="pa-4">
    <TestingTabs />
    <div class="d-flex align-center ga-2 mb-4 flex-wrap">
      <span class="text-body-1 font-weight-medium">Fitness testing</span>
      <v-chip v-if="profile" size="x-small" variant="tonal">
        {{ profile.test_count }} results
      </v-chip>
      <InfoTip title="What this page is for" :width="400">
        <p>
          The rest of the app <strong>infers</strong> fitness from what you
          trained. These protocols <strong>measure</strong> it.
        </p>
        <p>
          Results write through to your reference values, so a test immediately
          changes every race prediction and readiness score. Three run time
          trials at different distances also refit the pace-fade curve to you
          rather than a population average.
        </p>
        <p>
          <strong>Star a test</strong> to track it on the dashboard.
        </p>
      </InfoTip>
      <v-spacer />
      <v-switch
        v-model="showArchived" density="compact" hide-details color="primary"
        class="flex-grow-0 mr-2" label="Show archived"
      />
      <v-btn size="small" variant="tonal" prepend-icon="mdi-plus" @click="newCustom">
        Custom test
      </v-btn>
    </div>

    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-3" />

    <!-- Reference values: what tests feed into -->
    <v-card v-if="profile" flat color="surface" border class="mb-4">
      <v-card-text class="py-3">
        <div class="d-flex align-center ga-2 mb-2">
          <span class="text-caption font-weight-medium">Reference values</span>
          <span class="text-caption text-medium-emphasis">
            what race predictions are built from
          </span>
        </div>
        <div class="d-flex ga-6 flex-wrap mb-2">
          <div v-for="(v, k) in refValues" :key="k">
            <div class="text-caption text-medium-emphasis">{{ k }}</div>
            <div class="text-body-2 mono">{{ v }}</div>
          </div>
        </div>
        <v-alert
          :type="profile.riegel.fitted ? 'success' : 'info'"
          variant="tonal" density="compact" class="text-caption"
        >{{ profile.riegel.note }}</v-alert>
      </v-card-text>
    </v-card>

    <!-- One card per test, each with its own history -->
    <v-row dense>
      <v-col v-for="p in withHistory" :key="p.kind" cols="12" md="6" xl="4">
        <v-card flat color="surface" border class="h-100 test-card">
          <!-- Favourite: same position on every card, so it is findable
               without reading. Absolute rather than in the header row so a
               long test name cannot push it out of the corner. -->
          <v-btn
            class="fav-star"
            :color="p.pinned ? 'warning' : 'secondary'"
            size="x-small" variant="text" density="comfortable"
            :aria-label="p.pinned ? `Remove ${p.name} from the overview` : `Add ${p.name} to the overview`"
            @click.stop="togglePin(p)"
          >
            <v-icon :icon="p.pinned ? 'mdi-star' : 'mdi-star-outline'" size="18" />
            <v-tooltip activator="parent" location="top">
              {{ p.pinned ? 'Showing on the overview' : 'Add to the overview' }}
            </v-tooltip>
          </v-btn>

          <v-card-text>
            <div class="d-flex align-start ga-2 mb-1 pr-6">
              <v-icon
                v-if="p.discipline"
                :icon="sport(p.discipline).icon"
                :color="sport(p.discipline).color" size="16" class="mt-1"
              />
              <v-icon v-else icon="mdi-clipboard-pulse-outline" size="16" color="secondary" class="mt-1" />
              <div class="flex-grow-1">
                <div class="text-body-2 font-weight-medium">{{ p.name }}</div>
                <div class="text-caption text-medium-emphasis">{{ p.measures }}</div>
              </div>
            </div>

            <!-- Latest value and direction -->
            <template v-if="trendFor(p.kind)">
              <div class="d-flex align-baseline ga-2 mb-1">
                <span class="text-h6 mono">{{ trendFor(p.kind).points.at(-1).display }}</span>
                <v-chip
                  v-if="trendFor(p.kind).points.length > 1"
                  size="x-small" variant="tonal"
                  :color="DIRECTION[trendFor(p.kind).direction].color"
                  :prepend-icon="DIRECTION[trendFor(p.kind).direction].icon"
                >
                  {{ trendFor(p.kind).change_pct > 0 ? '+' : ''
                  }}{{ trendFor(p.kind).change_pct }}%
                </v-chip>
              </div>
              <TestTrendChart
                v-if="trendFor(p.kind).points.length > 1"
                :trend="trendFor(p.kind)" :height="110"
              />
              <div v-if="trendFor(p.kind).stale" class="d-flex align-start ga-1 mt-1">
                <v-icon icon="mdi-clock-alert-outline" size="12" color="warning" class="mt-1" />
                <span class="text-caption text-medium-emphasis">
                  {{ trendFor(p.kind).stale_note }}
                </span>
              </div>
            </template>

            <!-- 1RM is per-lift, so it needs its own presentation -->
            <template v-if="p.kind === 'one_rm' && profile?.one_rm">
              <div
                v-for="(pts, lift) in profile.one_rm" :key="lift"
                class="d-flex align-center ga-2 mb-1"
              >
                <span class="text-caption" style="width: 92px">{{ lift }}</span>
                <span class="text-caption mono text-medium-emphasis">
                  {{ pts.map(x => x.display).join(' → ') }}
                </span>
              </div>
            </template>

            <!-- History, in the card it belongs to -->
            <v-divider class="my-3" />
            <div class="text-caption text-medium-emphasis mb-1">
              {{ resultsFor(p.kind).length }} result(s)
            </div>
            <div
              v-for="t in resultsFor(p.kind).slice(0, 4)" :key="t.id"
              class="d-flex align-center ga-2 hist" :class="{ 'archived-row': t.archived }"
            >
              <span class="text-caption mono text-disabled" style="width: 74px">
                {{ dateLabel(t.date) }}
              </span>
              <span class="text-caption mono flex-grow-1">
                <span v-for="(v, k) in t.display" :key="k" class="mr-2">{{ v }}</span>
              </span>
              <span v-if="t.notes" class="text-caption text-disabled">{{ t.notes }}</span>
              <v-icon
                v-if="t.applied" icon="mdi-check-circle-outline" size="12" color="success"
              ><v-tooltip activator="parent" location="top">Applied to references</v-tooltip></v-icon>
              <v-chip v-if="t.archived" size="x-small" variant="tonal">archived</v-chip>
              <!-- Logged on a linked PR, so it is changed there -->
              <v-chip v-if="t.from_pr" size="x-small" variant="tonal" to="/prs">PR</v-chip>
              <v-btn
                v-if="!t.from_pr"
                icon size="x-small" variant="text"
                :aria-label="t.archived ? 'Restore result' : 'Archive result'"
                @click="setResultArchived(t, !t.archived)"
              >
                <v-icon :icon="t.archived ? 'mdi-archive-arrow-up-outline' : 'mdi-archive-arrow-down-outline'" size="16" />
                <v-tooltip activator="parent" location="top">
                  {{ t.archived ? 'Restore — count this result again'
                    : 'Archive — keep it, but leave it out of trends and planning' }}
                </v-tooltip>
              </v-btn>
              <v-btn
                v-if="!t.from_pr"
                icon="mdi-close" size="x-small" variant="text"
                aria-label="Delete result"
                @click="removeResult(t.id)"
              />
            </div>
            <div
              v-if="resultsFor(p.kind).length > 4"
              class="text-caption text-disabled mt-1"
            >+ {{ resultsFor(p.kind).length - 4 }} older</div>
          </v-card-text>

          <v-divider />
          <v-card-actions class="py-2">
            <v-btn
              v-if="p.custom" size="x-small" variant="text"
              prepend-icon="mdi-pencil-outline" @click="editCustom(p)"
            >Edit</v-btn>
            <v-btn
              size="x-small" variant="text" prepend-icon="mdi-archive-arrow-down-outline"
              @click="setTestArchived(p, true)"
            >Archive
              <v-tooltip activator="parent" location="top">
                Stop using this test. Its results are kept but leave trends and planning.
              </v-tooltip>
            </v-btn>
            <v-spacer />
            <v-chip v-if="dueKinds.has(p.kind)" size="x-small" variant="tonal" color="warning">
              due
            </v-chip>
            <v-btn size="small" variant="tonal" color="primary" @click="start(p)">
              Log result
            </v-btn>
          </v-card-actions>
        </v-card>
      </v-col>
    </v-row>

    <!-- Protocols not yet run -->
    <template v-if="untested.length">
      <div class="text-caption font-weight-medium mt-5 mb-2">
        Not yet tested
      </div>
      <v-row dense>
        <v-col v-for="p in untested" :key="p.kind" cols="12" sm="6" md="4" xl="3">
          <v-card flat color="surface" border class="untested h-100" @click="start(p)">
            <!-- Same control here: a test worth watching is often one you
                 have not done yet, and pinning it should not require
                 recording a result first. @click.stop so starring does not
                 also open the record dialog. -->
            <v-btn
              class="fav-star"
              :color="p.pinned ? 'warning' : 'secondary'"
              size="x-small" variant="text" density="comfortable"
              :aria-label="p.pinned ? `Remove ${p.name} from the overview` : `Add ${p.name} to the overview`"
              @click.stop="togglePin(p)"
            >
              <v-icon :icon="p.pinned ? 'mdi-star' : 'mdi-star-outline'" size="16" />
              <v-tooltip activator="parent" location="top">
                {{ p.pinned ? 'Showing on the overview' : 'Add to the overview' }}
              </v-tooltip>
            </v-btn>

            <v-card-text class="py-3">
              <div class="d-flex align-center ga-2 pr-6">
                <v-icon
                  v-if="p.discipline"
                  :icon="sport(p.discipline).icon"
                  :color="sport(p.discipline).color" size="14"
                />
                <v-icon v-else icon="mdi-clipboard-pulse-outline" size="14" color="secondary" />
                <span class="text-caption font-weight-medium flex-grow-1">{{ p.name }}</span>
                <v-chip v-if="p.custom" size="x-small" variant="tonal">custom</v-chip>
              </div>
              <div class="text-caption text-medium-emphasis ml-6">
                {{ p.measures }} · {{ p.duration }}
              </div>
            </v-card-text>
          </v-card>
        </v-col>
      </v-row>
    </template>

    <!-- Archived tests: kept, out of the way, one click from coming back -->
    <template v-if="archivedTests.length && showArchived">
      <div class="text-caption font-weight-medium mt-5 mb-2">Archived tests</div>
      <v-row dense>
        <v-col v-for="p in archivedTests" :key="p.kind" cols="12" sm="6" md="4" xl="3">
          <v-card flat color="surface" border class="h-100 archived-row">
            <v-card-text class="py-3 d-flex align-center ga-2">
              <v-icon icon="mdi-archive-outline" size="14" color="secondary" />
              <span class="text-caption font-weight-medium flex-grow-1">{{ p.name }}</span>
              <v-btn size="x-small" variant="tonal" @click="setTestArchived(p, false)">Restore</v-btn>
            </v-card-text>
          </v-card>
        </v-col>
      </v-row>
    </template>
    <div
      v-else-if="archivedTests.length" class="text-caption text-disabled mt-4"
    >{{ archivedTests.length }} archived test{{ archivedTests.length === 1 ? '' : 's' }} hidden —
      <a href="#" class="text-primary" @click.prevent="showArchived = true">show</a></div>

    <!-- Result entry -->
    <v-dialog v-model="showEntry" max-width="620" scrollable>
      <v-card v-if="selected" color="surface">
        <v-card-title class="d-flex align-center ga-2 py-3">
          <v-icon
            v-if="selected.discipline"
            :icon="sport(selected.discipline).icon"
            :color="sport(selected.discipline).color" size="20"
          />
          <span class="text-body-1">{{ selected.name }}</span>
        </v-card-title>
        <v-divider />

        <v-card-text>
          <p v-if="selected.description" class="text-body-2 mb-3">
            {{ selected.description }}
          </p>

          <template v-if="selected.steps?.length">
            <div class="text-caption font-weight-medium mb-1">Protocol</div>
            <div v-for="(s, i) in selected.steps" :key="i" class="d-flex ga-2 mb-1">
              <span class="step mono">{{ i + 1 }}</span>
              <span class="text-caption text-medium-emphasis">{{ s }}</span>
            </div>
            <v-divider class="my-4" />
          </template>

          <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3">
            {{ error }}
          </v-alert>

          <div class="text-caption font-weight-medium mb-2">Result</div>
          <v-row dense>
            <v-col cols="6" sm="4">
              <v-text-field
                v-model="form.date" label="Date" type="date"
                density="compact" variant="outlined" hide-details
              />
            </v-col>
            <v-col v-for="i in selected.inputs" :key="i.key" cols="6" sm="4">
              <v-text-field
                v-model="form[i.key]"
                :label="`${i.label}${i.unit ? ' (' + i.unit + ')' : ''}`"
                :type="i.kind === 'number' ? 'number' : 'text'"
                :placeholder="i.kind === 'duration' ? 'mm:ss' : ''"
                :hint="i.hint" :persistent-hint="!!i.hint"
                density="compact" variant="outlined" :hide-details="!i.hint"
              />
            </v-col>
          </v-row>

          <v-text-field
            v-model="notes"
            :label="selected.kind === 'one_rm' ? 'Exercise' : 'Notes'"
            density="compact" variant="outlined" class="mt-2" hide-details
            :placeholder="selected.kind === 'one_rm' ? 'Back squat' : 'Conditions, course, anything worth remembering'"
          />

          <v-switch
            v-if="selected.updates?.length"
            v-model="applyResult" color="primary" density="compact"
            hide-details class="mt-2"
            :label="`Update reference values (${selected.updates.join(', ')})`"
          />

          <v-alert
            v-if="selected.caveat" type="info" variant="tonal"
            density="compact" class="mt-3 text-caption" icon="mdi-information-outline"
          >
            <div>{{ selected.caveat }}</div>
            <div class="text-disabled mt-1">{{ selected.source }}</div>
          </v-alert>

          <template v-if="lastResult">
            <v-divider class="my-4" />
            <div class="result pa-3 rounded">
              <div class="text-caption font-weight-medium mb-2">Result</div>
              <div
                v-for="(v, k) in lastResult.test.display" :key="k"
                class="d-flex justify-space-between mb-1"
              >
                <span class="text-caption text-medium-emphasis">
                  {{ k.replace(/_/g, ' ') }}
                </span>
                <span class="text-body-2 mono">{{ v }}</span>
              </div>
              <div v-for="(c, i) in lastResult.changes || []" :key="i" class="d-flex ga-1 mt-1">
                <v-icon icon="mdi-arrow-right" size="12" color="success" class="mt-1" />
                <span class="text-caption">{{ c }}</span>
              </div>
            </div>
          </template>
        </v-card-text>

        <v-divider />
        <v-card-actions class="py-3">
          <v-spacer />
          <v-btn variant="text" size="small" @click="showEntry = false">
            {{ lastResult ? 'Done' : 'Cancel' }}
          </v-btn>
          <v-btn
            v-if="!lastResult" color="primary" variant="flat" size="small"
            :loading="saving" @click="submit"
          >Save result</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Custom protocol editor -->
    <v-dialog v-model="showCustom" max-width="600" scrollable>
      <v-card color="surface">
        <v-card-title class="text-body-1 py-3">
          {{ editingCustom ? 'Edit custom test' : 'New custom test' }}
        </v-card-title>
        <v-divider />
        <v-card-text>
          <v-alert v-if="customError" type="error" variant="tonal" density="compact" class="mb-3">
            {{ customError }}
          </v-alert>

          <p class="text-caption text-medium-emphasis mb-3">
            Anything repeatable you want to track — a benchmark workout, a known
            route, a gym assessment. The app charts it against its own history;
            it cannot know a formula, so record what you measured.
          </p>

          <v-text-field
            v-model="custom.name" label="Test name" density="compact"
            variant="outlined" autofocus placeholder="e.g. Hill repeat benchmark"
          />
          <v-row dense>
            <v-col cols="12" sm="8">
              <v-text-field
                v-model="custom.measures" label="What it measures"
                density="compact" variant="outlined"
                placeholder="Time for 5× the hill"
              />
            </v-col>
            <v-col cols="12" sm="4">
              <v-select
                v-model="custom.discipline"
                :items="[
                  { value: '', title: 'General' },
                  { value: 'run', title: 'Run' }, { value: 'bike', title: 'Bike' },
                  { value: 'swim', title: 'Swim' }, { value: 'ruck', title: 'Ruck' },
                  { value: 'strength', title: 'Strength' },
                ]" label="Discipline" density="compact" variant="outlined"
              />
            </v-col>
            <!-- The type decides how a result is typed and shown: a time is
                 entered as mm:ss and reads back as one. -->
            <v-col :cols="['time', 'reps'].includes(custom.value_type) ? 12 : 6" sm="8">
              <v-select
                v-model="custom.value_type" :items="VALUE_TYPES" label="Result is a"
                density="compact" variant="outlined"
                @update:model-value="setValueType"
              />
            </v-col>
            <v-col v-if="UNITS_FOR[custom.value_type]" cols="6" sm="4">
              <v-select
                v-model="custom.unit" :items="UNITS_FOR[custom.value_type]" label="Unit"
                density="compact" variant="outlined"
              />
            </v-col>
            <v-col v-else-if="custom.value_type === 'number'" cols="6" sm="4">
              <v-text-field
                v-model="custom.unit" label="Unit" density="compact"
                variant="outlined" placeholder="score, kcal, level"
              />
            </v-col>
          </v-row>
          <p v-if="custom.value_type === 'time'" class="text-caption text-medium-emphasis mb-3">
            Logged as mm:ss, or h:mm:ss for longer efforts, and charted as a time.
          </p>
          <v-alert
            v-if="typeChangeWarning" type="warning" variant="tonal"
            density="compact" class="mb-3 text-caption"
          >
            This test already has results, so its type cannot change — they
            were recorded as {{ VALUE_TYPES.find(v => v.value === originalValueType)?.title.toLowerCase() }}s.
            Create a new test for the new measure, and archive this one.
          </v-alert>
          <v-alert
            v-else-if="unitChangeNote" type="info" variant="tonal"
            density="compact" class="mb-3 text-caption"
          >
            Existing results will be converted from {{ originalUnit }} to
            {{ custom.unit }}.
          </v-alert>

          <v-select
            v-model="custom.higher_is_better"
            :items="[
              { value: true, title: 'Higher is better (weight, distance, reps)' },
              { value: false, title: 'Lower is better (time, heart rate)' },
            ]" label="Which direction is progress?"
            density="compact" variant="outlined"
          />
          <p class="text-caption text-medium-emphasis mb-2">
            There is no way to infer this — a falling time is progress, a falling
            weight is not.
          </p>

          <v-text-field
            v-model.number="custom.retest_after_days" label="Retest after (days)"
            type="number" density="compact" variant="outlined"
            style="max-width: 200px"
            hint="Flags the result as stale past this" persistent-hint
          />

          <v-textarea
            v-model="custom.description" label="Description" rows="2"
            density="compact" variant="outlined" class="mt-3" hide-details
          />

          <div class="text-caption font-weight-medium mt-3 mb-1">Protocol steps</div>
          <div v-for="(s, i) in custom.steps" :key="i" class="d-flex align-center ga-2 mb-1">
            <span class="step mono">{{ i + 1 }}</span>
            <v-text-field
              v-model="custom.steps[i]" density="compact" variant="outlined"
              hide-details placeholder="What to do"
            />
            <v-btn
              icon="mdi-close" size="x-small" variant="text"
              @click="custom.steps.splice(i, 1)"
            />
          </div>
          <v-btn size="x-small" variant="text" prepend-icon="mdi-plus" @click="custom.steps.push('')">
            Add step
          </v-btn>
        </v-card-text>

        <v-divider />
        <v-card-actions class="py-3">
          <v-btn
            v-if="editingCustom" color="error" variant="text" size="small"
            prepend-icon="mdi-delete-outline" @click="deleteCustom(custom.id)"
          >Delete</v-btn>
          <v-spacer />
          <v-btn variant="text" size="small" @click="showCustom = false">Cancel</v-btn>
          <v-btn
            color="primary" variant="flat" size="small" :loading="savingCustom"
            :disabled="!custom.name || !custom.measures" @click="saveCustom"
          >{{ editingCustom ? 'Save' : 'Create' }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<style scoped>
.test-card { display: flex; flex-direction: column; }
.test-card .v-card-text { flex: 1; }
.untested { cursor: pointer; transition: border-color .15s; }
.untested:hover { border-color: rgba(255, 255, 255, .22); }

/* The favourite star sits in the same corner on every card. Absolutely
   positioned so a long test name or a "custom" chip cannot shift it, and the
   cards keep pr-6 on their header row to reserve the space. */
.test-card, .untested { position: relative; }
.fav-star {
  position: absolute;
  top: 4px;
  right: 4px;
  z-index: 1;
  min-width: 0;
}
/* Unpinned stars stay quiet until the card is hovered — on a page of a dozen
   tests, a dozen bright stars is noise. A pinned one always shows, because
   that is state rather than an affordance. */
.fav-star { opacity: .45; transition: opacity .15s; }
.test-card:hover .fav-star,
.untested:hover .fav-star,
.fav-star:focus-visible { opacity: 1; }
.fav-star.text-warning { opacity: 1; }
.hist { border-bottom: 1px solid rgba(255, 255, 255, .04); padding: 2px 0; }
.archived-row { opacity: 0.55; }
.step {
  width: 16px; height: 16px; border-radius: 50%;
  background: rgba(79, 156, 249, .2); color: rgb(var(--v-theme-primary));
  font-size: 10px; display: inline-flex;
  align-items: center; justify-content: center; flex-shrink: 0;
}
.result { background: rgba(62, 207, 142, .08); border: 1px solid rgba(62, 207, 142, .2); }
</style>
