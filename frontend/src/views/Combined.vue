<script setup>
import { ref, computed, watch } from 'vue'
import { api, users } from '../lib/api'
import { sport, mins, dateLabel, isoDate, addDays, weekStart, monthStart, SHIFTS } from '../lib/format'

// Both users on one calendar. Reads span users — shared visibility is the
// agreed model (docs/architecture.md, Sign-in and access) — but nothing here writes.
const view = ref('week')
const anchor = ref(isoDate(new Date()))
const today = isoDate(new Date())
const data = ref(null)
const loading = ref(false)
const hidden = ref(new Set())

const range = computed(() => {
  if (view.value === 'month') {
    const ms = monthStart(anchor.value)
    return { from: addDays(weekStart(ms), -7), to: addDays(ms, 44) }
  }
  const ws = weekStart(anchor.value)
  return { from: ws, to: addDays(ws, 6) }
})

async function load() {
  loading.value = true
  try { data.value = await api.combinedSchedule(range.value.from, range.value.to) }
  finally { loading.value = false }
}
watch(range, load, { immediate: true, deep: true })

const visibleUsers = computed(() =>
  (data.value?.users || []).filter(u => !hidden.value.has(u.user.id))
)

function toggleUser(id) {
  const s = new Set(hidden.value)
  s.has(id) ? s.delete(id) : s.add(id)
  hidden.value = s
}

// Each user gets a colour so the calendar is readable at a glance; sport is
// carried by the icon instead.
const USER_COLORS = ['#4f9cf9', '#f5a623', '#3ecf8e', '#a78bfa']
const colorFor = (id) => {
  const i = (data.value?.users || []).findIndex(u => u.user.id === id)
  return USER_COLORS[i % USER_COLORS.length]
}

const weekDays = computed(() => {
  const ws = weekStart(anchor.value)
  return Array.from({ length: 7 }, (_, i) => addDays(ws, i))
})

const monthGrid = computed(() => {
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

function sessionsOn(userSched, date) {
  return (userSched.sessions || []).filter(s => s.date === date)
}

const sharedByDate = computed(() => {
  const m = {}
  for (const w of data.value?.shared_windows || []) (m[w.date] ||= []).push(w)
  return m
})

const label = computed(() => {
  if (view.value === 'month') {
    return new Date(monthStart(anchor.value) + 'T00:00:00')
      .toLocaleDateString(undefined, { month: 'long', year: 'numeric' })
  }
  const ws = weekStart(anchor.value)
  return `${dateLabel(ws)} – ${dateLabel(addDays(ws, 6))}`
})

function step(n) {
  anchor.value = addDays(anchor.value, n * (view.value === 'month' ? 30 : 7))
}

// Weekly hours per user, so the comparison is quantitative rather than visual.
const weekTotals = computed(() =>
  visibleUsers.value.map(u => {
    const ws = weekStart(anchor.value)
    const we = addDays(ws, 6)
    const mins = (u.sessions || [])
      .filter(s => s.date >= ws && s.date <= we)
      .reduce((t, s) => t + s.duration_min, 0)
    return { user: u.user, hours: (mins / 60).toFixed(1), color: colorFor(u.user.id) }
  })
)
</script>

<template>
  <div class="pa-4">
    <div class="d-flex align-center flex-wrap ga-3 mb-4">
      <v-btn-toggle v-model="view" density="compact" variant="outlined" divided mandatory>
        <v-btn value="week" size="small" prepend-icon="mdi-calendar-week">Week</v-btn>
        <v-btn value="month" size="small" prepend-icon="mdi-calendar-month">Month</v-btn>
      </v-btn-toggle>

      <v-btn icon="mdi-chevron-left" variant="text" size="small" @click="step(-1)" />
      <span class="text-body-2 font-weight-medium" style="min-width: 190px; text-align: center">
        {{ label }}
      </span>
      <v-btn icon="mdi-chevron-right" variant="text" size="small" @click="step(1)" />
      <v-btn variant="text" size="small" @click="anchor = today">Today</v-btn>

      <v-spacer />

      <!-- Legend doubles as a per-user filter -->
      <div class="d-flex ga-2">
        <v-chip
          v-for="u in (data?.users || [])" :key="u.user.id"
          size="small" :variant="hidden.has(u.user.id) ? 'outlined' : 'flat'"
          :style="hidden.has(u.user.id) ? {} : { background: colorFor(u.user.id), color: '#0d0f14' }"
          @click="toggleUser(u.user.id)"
        >
          {{ u.user.name }}
          <v-icon v-if="u.user.shift_worker" icon="mdi-briefcase-clock-outline" size="12" end />
        </v-chip>
      </div>
    </div>

    <div class="d-flex ga-4 mb-3">
      <div v-for="t in weekTotals" :key="t.user.id" class="d-flex align-center ga-2">
        <span class="dot" :style="{ background: t.color }" />
        <span class="text-caption text-medium-emphasis">{{ t.user.name }}</span>
        <span class="text-caption mono">{{ t.hours }}h</span>
      </div>
    </div>

    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-2" />

    <!-- WEEK -->
    <div v-if="view === 'week'" class="week-scroll">
      <div class="week-grid">
      <div v-for="d in weekDays" :key="d" class="day-col" :class="{ 'is-today': d === today }">
        <div class="day-head">
          <div class="text-caption text-medium-emphasis day-weekday">
            {{ new Date(d + 'T00:00:00').toLocaleDateString(undefined, { weekday: 'short' }) }}
          </div>
          <div class="text-body-2 font-weight-medium day-date">
            {{ new Date(d + 'T00:00:00').getDate() }}
          </div>
          <v-tooltip v-if="sharedByDate[d]" location="top">
            <template #activator="{ props }">
              <v-icon
                v-bind="props" icon="mdi-account-multiple" size="13"
                color="success" class="mt-1"
              />
            </template>
            <span class="text-caption">{{ sharedByDate[d][0].note }}</span>
          </v-tooltip>
        </div>

        <div class="day-body">
          <div v-for="u in visibleUsers" :key="u.user.id">
            <div
              v-if="u.shifts?.[d]"
              class="shift-band text-caption"
              :style="{ borderColor: SHIFTS[u.shifts[d].shift_type]?.color }"
            >
              <span class="text-medium-emphasis">{{ u.user.name }}</span>
              {{ SHIFTS[u.shifts[d].shift_type]?.label }}
            </div>
            <div
              v-for="s in sessionsOn(u, d)" :key="s.id"
              class="sess" :style="{ borderLeftColor: colorFor(u.user.id) }"
            >
              <div class="d-flex align-center ga-1">
                <v-icon :icon="sport(s.sport).icon" :color="sport(s.sport).color" size="12" />
                <span class="text-caption flex-grow-1 truncate">{{ s.title }}</span>
                <v-icon v-if="s.key" icon="mdi-star" size="9" color="warning" />
              </div>
              <div class="d-flex align-center ga-1">
                <span class="who" :style="{ background: colorFor(u.user.id) }">
                  {{ u.user.name[0] }}
                </span>
                <span class="text-caption text-disabled mono">
                  {{ s.start_time }} · {{ s.duration_min }}m
                </span>
              </div>
            </div>
          </div>
        </div>
      </div>
      </div>
    </div>

    <!-- MONTH -->
    <div v-else class="month-grid">
      <!-- Sunday first: the calendar runs Sunday–Saturday everywhere else, and
           a header that starts on Monday labels every cell with the wrong day. -->
      <div v-for="h in ['Sun','Mon','Tue','Wed','Thu','Fri','Sat']" :key="h" class="month-head">
        {{ h }}
      </div>
      <template v-for="(week, wi) in monthGrid" :key="wi">
        <div
          v-for="cell in week" :key="cell.iso"
          class="month-cell"
          :class="{ 'out-month': !cell.inMonth, 'is-today': cell.iso === today }"
        >
          <div class="d-flex align-center">
            <span class="text-caption">{{ new Date(cell.iso + 'T00:00:00').getDate() }}</span>
            <v-icon
              v-if="sharedByDate[cell.iso]" icon="mdi-account-multiple"
              size="10" color="success" class="ml-auto"
            />
          </div>
          <div v-for="u in visibleUsers" :key="u.user.id">
            <div
              v-for="s in sessionsOn(u, cell.iso)" :key="s.id"
              class="m-pill"
              :style="{ background: colorFor(u.user.id) + '22', borderLeft: `2px solid ${colorFor(u.user.id)}` }"
            >
              <v-icon :icon="sport(s.sport).icon" size="9" :color="sport(s.sport).color" />
              <span class="m-text">{{ s.title }}</span>
            </div>
          </div>
        </div>
      </template>
    </div>

    <!-- Shared training opportunities -->
    <v-card v-if="data?.shared_windows?.length" flat color="surface" border class="mt-4">
      <v-card-text class="py-3">
        <div class="d-flex align-center ga-2 mb-2">
          <v-icon icon="mdi-account-multiple" size="16" color="success" />
          <span class="text-caption font-weight-medium">Could train together</span>
        </div>
        <div
          v-for="(w, i) in data.shared_windows" :key="i"
          class="d-flex align-center ga-2 py-1"
        >
          <span class="text-caption mono text-medium-emphasis" style="width: 104px">
            {{ dateLabel(w.date) }}
          </span>
          <v-icon :icon="sport(w.sports[0]).icon" :color="sport(w.sports[0]).color" size="13" />
          <span class="text-caption text-medium-emphasis">{{ w.note }}</span>
          <v-chip v-if="w.overlap" size="x-small" variant="tonal" color="success" class="ml-1">
            similar time
          </v-chip>
        </div>
      </v-card-text>
    </v-card>
  </div>
</template>

<style scoped>
.dot { width: 9px; height: 9px; border-radius: 50%; display: inline-block; }
/* minmax(0, 1fr) rather than 1fr: a grid track will not shrink below its
   widest content, so long session titles pushed this page to 1120px and the
   whole layout — app bar included — hung off the side of a phone. */
.week-grid { display: grid; grid-template-columns: repeat(7, minmax(0, 1fr)); gap: 8px; }
.week-scroll { overflow-x: auto; }
.day-col {
  background: rgb(var(--v-theme-surface));
  border: 1px solid rgba(255, 255, 255, .07);
  border-radius: 10px; min-height: 320px;
  display: flex; flex-direction: column;
  min-width: 0;
  overflow: hidden;
}
.day-col.is-today { border-color: rgb(var(--v-theme-primary)); }
.day-head { padding: 8px; text-align: center; border-bottom: 1px solid rgba(255,255,255,.06); }
.day-body { padding: 5px; display: flex; flex-direction: column; gap: 5px; }
.sess {
  background: rgba(255, 255, 255, .04);
  border-left: 3px solid; border-radius: 4px; padding: 5px 6px;
}
.shift-band {
  border-left: 3px solid; border-radius: 3px;
  padding: 2px 5px; background: rgba(255,255,255,.02);
  margin-bottom: 3px;
}
.who {
  width: 13px; height: 13px; border-radius: 50%;
  font-size: 8px; font-weight: 700; color: #0d0f14;
  display: inline-flex; align-items: center; justify-content: center;
}
.truncate { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.month-grid { display: grid; grid-template-columns: repeat(7, minmax(0, 1fr)); gap: 4px; }
.month-head { text-align: center; font-size: 11px; color: rgba(255,255,255,.5); padding-bottom: 4px; }
.month-cell {
  background: rgb(var(--v-theme-surface));
  border: 1px solid rgba(255,255,255,.06);
  border-radius: 6px; min-height: 92px; padding: 4px;
  display: flex; flex-direction: column; gap: 2px;
}
.month-cell.out-month { opacity: .35; }
.month-cell.is-today { border-color: rgb(var(--v-theme-primary)); }
.m-pill {
  display: flex; align-items: center; gap: 3px;
  font-size: 9px; padding: 1px 3px; border-radius: 2px;
}
.m-text { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; flex: 1; }

/* Seven columns stop being legible before they stop fitting, so scroll the
   grid on a tablet rather than crushing it. */
@media (max-width: 1100px) {
  .week-grid { min-width: 900px; }
}
/* On a phone, stack the week instead. This page compares two athletes' days;
   side-by-side columns 55px wide compare nothing, whereas one day per row
   keeps both people's sessions visible together. */
@media (max-width: 700px) {
  .week-scroll { overflow-x: visible; }
  .week-grid { min-width: 0; grid-template-columns: 1fr; gap: 6px; }
  .day-col { min-height: 0; }
  .day-head {
    display: flex; align-items: baseline; gap: 6px;
    text-align: left; padding: 6px 10px;
  }
  .day-weekday { order: 1; }
  .day-date { order: 0; }
  .month-cell { min-height: 58px; }
}
</style>
