<script setup>
import { ref, watch, computed } from 'vue'
import { api, currentUser, users } from '../lib/api'
import TrainingTimes from '../components/TrainingTimes.vue'
import { isoDate, addDays, monthStart, weekStart, SHIFTS } from '../lib/format'

// Manual shift entry. Tapping a day cycles off -> day12 -> night12 -> pto,
// with drag-across for a run of shifts. Entering a month should take under a
// minute: this is the input the whole adjustment loop depends on, so friction
// here undermines everything downstream. See docs/training-model.md §3,
// The shift-work problem.
const anchor = ref(isoDate(new Date()))
const shifts = ref({})
const saving = ref(false)
const painting = ref(null)

const CYCLE = ['off', 'day12', 'night12', 'pto']

async function load() { shifts.value = await api.shifts() }
watch(currentUser, load, { immediate: true })

const monthLabel = computed(() =>
  new Date(monthStart(anchor.value) + 'T00:00:00')
    .toLocaleDateString(undefined, { month: 'long', year: 'numeric' })
)

const grid = computed(() => {
  const ms = monthStart(anchor.value)
  const first = weekStart(ms)
  const month = new Date(ms + 'T00:00:00').getMonth()
  return Array.from({ length: 6 }, (_, w) =>
    Array.from({ length: 7 }, (_, d) => {
      const iso = addDays(first, w * 7 + d)
      return { iso, inMonth: new Date(iso + 'T00:00:00').getMonth() === month }
    })
  )
})

function typeOf(iso) { return shifts.value[iso]?.shift_type || 'off' }

async function setShift(iso, type) {
  saving.value = true
  try {
    await api.setShift(iso, type)
    if (type === 'off') delete shifts.value[iso]
    else shifts.value[iso] = { date: iso, shift_type: type, source: 'manual', locked: true }
    shifts.value = { ...shifts.value }
  } finally { saving.value = false }
}

function cycle(iso) {
  const next = CYCLE[(CYCLE.indexOf(typeOf(iso)) + 1) % CYCLE.length]
  setShift(iso, next)
  painting.value = next
}
function paint(iso) {
  if (painting.value && typeOf(iso) !== painting.value) setShift(iso, painting.value)
}

const isShiftWorker = computed(() =>
  users.value.find(u => u.id === currentUser.value)?.shift_worker
)

const counts = computed(() => {
  const ms = monthStart(anchor.value)
  const month = new Date(ms + 'T00:00:00').getMonth()
  const c = { day12: 0, night12: 0, pto: 0 }
  for (const [iso, s] of Object.entries(shifts.value)) {
    if (new Date(iso + 'T00:00:00').getMonth() === month && c[s.shift_type] != null) {
      c[s.shift_type]++
    }
  }
  return c
})
</script>

<template>
  <div class="pa-4" @mouseup="painting = null" @mouseleave="painting = null">
    <!-- First for someone who never opens the grid, last for someone who does. -->
    <TrainingTimes v-if="!isShiftWorker" class="mb-6" />

    <v-alert
      v-if="!isShiftWorker" type="info" variant="tonal" density="compact" class="mb-4"
    >
      This user isn't marked as a shift worker. The grid still works — it's here
      for anyone with an irregular schedule.
    </v-alert>

    <div class="d-flex align-center ga-3 mb-4 flex-wrap">
      <v-btn icon="mdi-chevron-left" variant="text" size="small"
        @click="anchor = addDays(anchor, -30)" />
      <span class="text-body-2 font-weight-medium" style="min-width: 150px; text-align: center">
        {{ monthLabel }}
      </span>
      <v-btn icon="mdi-chevron-right" variant="text" size="small"
        @click="anchor = addDays(anchor, 30)" />
      <v-btn variant="text" size="small" @click="anchor = isoDate(new Date())">Today</v-btn>

      <v-spacer />

      <div class="d-flex ga-3 text-caption">
        <span v-for="k in ['day12','night12','pto']" :key="k" class="d-flex align-center ga-1">
          <span class="swatch" :style="{ background: SHIFTS[k].color }" />
          {{ SHIFTS[k].label }}
          <span class="text-medium-emphasis mono">{{ counts[k] }}</span>
        </span>
      </div>
    </div>

    <p class="text-caption text-medium-emphasis mb-3">
      Click a day to cycle through off → day → night → PTO. Click and drag to
      paint a run of shifts. Manual edits are locked and survive calendar re-sync.
    </p>

    <div class="grid">
      <!-- Sunday first. The grid is built from weekStart(), which is
           Sunday-based, so a Monday-first header labelled every column with
           the wrong day — a shift painted on "Sat" was really a Friday. -->
      <div v-for="h in ['Sun','Mon','Tue','Wed','Thu','Fri','Sat']" :key="h" class="head">
        {{ h }}
      </div>
      <template v-for="(week, wi) in grid" :key="wi">
        <div
          v-for="cell in week" :key="cell.iso"
          class="cell"
          :class="{ 'out-month': !cell.inMonth, today: cell.iso === isoDate(new Date()) }"
          :style="typeOf(cell.iso) !== 'off'
            ? { background: SHIFTS[typeOf(cell.iso)].color + '33',
                borderColor: SHIFTS[typeOf(cell.iso)].color }
            : {}"
          @mousedown="cycle(cell.iso)"
          @mouseenter="paint(cell.iso)"
        >
          <span class="text-caption">{{ new Date(cell.iso + 'T00:00:00').getDate() }}</span>
          <span
            v-if="typeOf(cell.iso) !== 'off'"
            class="text-caption font-weight-bold"
            :style="{ color: SHIFTS[typeOf(cell.iso)].color }"
          >{{ SHIFTS[typeOf(cell.iso)].short }}</span>
          <v-icon
            v-if="shifts[cell.iso]?.locked" icon="mdi-lock-outline"
            size="9" class="lock" color="secondary"
          />
        </div>
      </template>
    </div>

    <v-card flat color="surface" border class="mt-4">
      <v-card-text class="py-3 text-caption text-medium-emphasis">
        <v-icon icon="mdi-information-outline" size="14" class="mr-1" />
        Night shifts drive the solver's circadian rules: no key sessions within
        4h of a shift ending, nothing during the post-shift sleep window, and the
        first day of a night block is easy-only.
      </v-card-text>
    </v-card>

    <TrainingTimes v-if="isShiftWorker" shift-worker class="mt-4" />
  </div>
</template>

<style scoped>
.grid { display: grid; grid-template-columns: repeat(7, minmax(0, 1fr)); gap: 5px; user-select: none; }
.head { text-align: center; font-size: 11px; color: rgba(255,255,255,.5); padding-bottom: 4px; }
.cell {
  position: relative;
  aspect-ratio: 1.35;
  background: var(--glass);
  border: 1px solid rgba(255,255,255,.07);
  border-radius: 7px;
  display: flex; flex-direction: column;
  align-items: center; justify-content: center;
  cursor: pointer;
  transition: background .12s;
}
.cell:hover { border-color: rgba(255,255,255,.25); }
.cell.out-month { opacity: .3; }
.cell.today { outline: 1px solid rgb(var(--v-theme-primary)); }
.lock { position: absolute; top: 3px; right: 3px; opacity: .5; }
.swatch { width: 10px; height: 10px; border-radius: 3px; display: inline-block; }
</style>
