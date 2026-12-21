<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import { useDisplay } from 'vuetify'
import { api, currentUser, users } from '../lib/api'

import {
  sport, mins, dateLabel, relativeDay, isoDate, addDays,
  weekStart, monthStart, SHIFTS, STATUS,
} from '../lib/format'
import SessionCard from '../components/SessionCard.vue'
import PlanProposal from '../components/PlanProposal.vue'
import WarningList from '../components/WarningList.vue'
import PlanChat from '../components/PlanChat.vue'
import SessionEditor from '../components/SessionEditor.vue'
import WeekGenerator from '../components/WeekGenerator.vue'

// The three ways to look at the same plan. Calendar answers "what does my week
// look like"; list answers "what am I doing next".
const view = ref('week')
const anchor = ref(isoDate(new Date()))
const today = ref(isoDate(new Date()))

const data = ref(null)
const loading = ref(false)
const { mobile, width } = useDisplay()

// Reflow / Adjust / Replan move into a menu when the toolbar cannot hold
// them on one row. Measured, not guessed: the full bar — view toggle, date
// navigation, and the four actions — needs about 1220px beside the sidebar,
// so a 1280px laptop wraps "Adjust" and "Replan" onto a second line while a
// 1440px one does not. Collapsing is steadier than a row that reflows as the
// window resizes, and the primary action keeps its place either way.
const compactActions = computed(() => mobile.value || width.value < 1430)
const busy = ref(false)
const proposal = ref(null)
const snack = ref({ show: false, text: '', color: 'success' })
const noteDialog = ref(false)
const note = ref('')

// Drag state. Kept deliberately simple — HTML5 DnD, no library.
const dragging = ref(null)

// Click a session to edit its time, duration, sport, venue, or structure.
const editing = ref(null)
const showEditor = ref(false)
function editSession(s) {
  editing.value = s
  showEditor.value = true
}

const range = computed(() => {
  if (view.value === 'month') {
    const ms = monthStart(anchor.value)
    return { from: addDays(weekStart(ms), -7), to: addDays(ms, 44) }
  }
  if (view.value === 'list') {
    return { from: today.value, to: addDays(today.value, 28) }
  }
  const ws = weekStart(anchor.value)
  return { from: ws, to: addDays(ws, 6) }
})

// Background plan generation, for the user currently being viewed.
//
// Filling a block is one model call per week and runs for minutes. It used to
// be visible only on the Setup page, so leaving that page meant no way to tell
// whether the plan was still being written or had quietly failed — and the
// schedule just looked empty either way.
const fill = ref(null)
let fillTimer = null

async function checkFill() {
  try {
    const st = await api.fillStatus()
    fill.value = st?.never_run ? null : st
    // Poll only while something is actually running.
    clearInterval(fillTimer)
    fillTimer = null
    if (st?.running) {
      fillTimer = setInterval(async () => {
        const cur = await api.fillStatus().catch(() => null)
        fill.value = cur?.never_run ? null : cur
        if (!cur?.running) {
          clearInterval(fillTimer)
          fillTimer = null
          await load()   // the finished weeks are on the calendar now
        }
      }, 4000)
    }
  } catch { fill.value = null }
}

onBeforeUnmount(() => clearInterval(fillTimer))

// Archived sessions are off the calendar unless asked for — they no longer
// count — but shown on request, dimmed, so one can be opened and restored.
// Declared before load(), which an immediate watcher runs during setup.
const showArchived = ref(false)

async function load() {
  loading.value = true
  try {
    data.value = await api.schedule(range.value.from, range.value.to, showArchived.value)
  } finally {
    loading.value = false
  }
}

watch([range, currentUser], load, { immediate: true, deep: true })
watch(showArchived, () => load())
// Per user: switching user must show that user's fill, not the previous one's.
watch(currentUser, checkFill, { immediate: true })

const sessionsByDate = computed(() => {
  const m = {}
  for (const s of data.value?.sessions || []) (m[s.date] ||= []).push(s)
  return m
})

const activitiesByDate = computed(() => {
  const m = {}
  for (const a of data.value?.activities || []) {
    const d = a.start_time.slice(0, 10)
    ;(m[d] ||= []).push(a)
  }
  return m
})

// --- week view ---------------------------------------------------------
const weekDays = computed(() => {
  const ws = weekStart(anchor.value)
  return Array.from({ length: 7 }, (_, i) => addDays(ws, i))
})

// --- month view --------------------------------------------------------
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

const monthLabel = computed(() =>
  new Date(monthStart(anchor.value) + 'T00:00:00')
    .toLocaleDateString(undefined, { month: 'long', year: 'numeric' })
)

const weekLabel = computed(() => {
  const ws = weekStart(anchor.value)
  return `${dateLabel(ws)} – ${dateLabel(addDays(ws, 6))}`
})

// --- list view ---------------------------------------------------------
// Grouped by date so the list reads as "what's next", not a flat table.
const upcomingGroups = computed(() => {
  const out = []
  const byDate = {}
  for (const s of data.value?.sessions || []) {
    if (s.date < today.value) continue
    ;(byDate[s.date] ||= []).push(s)
  }
  for (const date of Object.keys(byDate).sort()) {
    out.push({ date, sessions: byDate[date].sort((a, b) => a.start_time.localeCompare(b.start_time)) })
  }
  return out
})

function step(n) {
  const unit = view.value === 'month' ? 30 : 7
  anchor.value = addDays(anchor.value, n * unit)
}
function goToday() {
  anchor.value = today.value
}

// --- drag & drop (path 0) ---------------------------------------------
// Manual moves ALWAYS succeed. The API returns advisory warnings which we
// surface, but nothing is ever blocked. See docs/training-model.md §3.
function onDragStart(session, ev) {
  dragging.value = session
  ev.dataTransfer.effectAllowed = 'move'
}
async function onDrop(date) {
  const s = dragging.value
  dragging.value = null
  if (!s || s.date === date) return
  const res = await api.moveSession({ session_id: s.id, date, start_time: s.start_time })
  await load()
  const strong = (res.warnings || []).some(w => w.severity === 'strong')
  snack.value = {
    show: true,
    text: res.message,
    color: strong ? 'warning' : 'success',
  }
}

// Sessions already planned in the visible week. Drives whether the generate
// button offers to fill the week or to replace it — regenerating over an
// existing week silently doubling it would be the obvious bug here.
const userName = computed(() =>
  users.value.find(u => u.id === currentUser.value)?.name || `User ${currentUser.value}`)

// Activities on a day with no planned session standing in for them.
//
// An activity that reconciled against a session is already shown as that
// session — with its planned title, its status chip, and the real duration.
// Listing it again underneath makes one swim look like two.
// The recorded activity behind a session, if it linked to one.
function actualFor(session) {
  if (!session.linked_activity_id) return null
  return (data.value?.activities || [])
    .find(a => a.id === session.linked_activity_id) || null
}

function unlinkedActivities(date) {
  const acts = activitiesByDate.value[date] || []
  const linked = new Set(
    (data.value?.sessions || [])
      .map(s => s.linked_activity_id)
      .filter(Boolean)
  )
  return acts.filter(a => !linked.has(a.id) && !a.planned_session_id)
}

const weekSessionCount = computed(() => {
  const ws = weekStart(anchor.value)
  const we = addDays(ws, 6)
  return (data.value?.sessions || [])
    .filter(s => s.date >= ws && s.date <= we && !s.archived).length
})


// --- solver & AI paths -------------------------------------------------
const showGenerator = ref(false)

// The dialog saves the week itself; this just refreshes the calendar and
// reports what landed.
async function onWeekGenerated(res) {
  await load()
  snack.value = {
    show: true,
    text: res.mode === 'maintenance'
      ? `Maintenance week saved — ${res.sessions.length} sessions.`
      : `Week saved — ${res.sessions.length} sessions.`,
    color: 'success',
  }
}

async function reflow() {
  busy.value = true
  try {
    const res = await api.reflow(weekStart(anchor.value))
    proposal.value = {
      kind: 'reflow',
      title: 'Auto-reflow',
      subtitle: 'Deterministic solver · free · instant',
      ...res,
    }
  } finally {
    busy.value = false
  }
}

async function runAdjust() {
  noteDialog.value = false
  busy.value = true
  try {
    const res = await api.adjust({ note: note.value, week_start: weekStart(anchor.value) })
    proposal.value = { kind: 'adjust', title: 'Adjustment', ...res }
  } finally {
    busy.value = false
    note.value = ''
  }
}

// Replan is a conversation rather than a one-shot call: "confident in the swim,
// worried about the bike" is how people actually describe what they want, and
// the follow-ups matter as much as the opening ask.
const showChat = ref(false)
function runReplan() {
  showChat.value = true
}

async function applyProposal() {
  await api.applyPlan(proposal.value.sessions)
  proposal.value = null
  await load()
  snack.value = { show: true, text: 'Plan applied.', color: 'success' }
}

const currentPlan = computed(() => {
  const ws = weekStart(anchor.value)
  return (data.value?.plans || []).find(p => p.week_start === ws)
})
</script>

<template>
  <div class="pa-4">
    <!-- Header: view switch + navigation -->
    <div class="d-flex align-center flex-wrap ga-3 mb-4">
      <v-btn-toggle v-model="view" density="compact" variant="outlined" divided mandatory>
        <v-btn value="week" size="small" prepend-icon="mdi-calendar-week">Week</v-btn>
        <v-btn value="month" size="small" prepend-icon="mdi-calendar-month">Month</v-btn>
        <v-btn value="list" size="small" prepend-icon="mdi-format-list-bulleted">List</v-btn>
      </v-btn-toggle>

      <template v-if="view !== 'list'">
        <!-- The date range label is wide enough on a phone to push the arrows
             apart; it shrinks rather than reserving laptop-sized space. -->
        <v-btn icon="mdi-chevron-left" variant="text" size="small" @click="step(-1)" />
        <span
          class="text-body-2 font-weight-medium text-center"
          :style="{ minWidth: mobile ? '120px' : '190px' }"
        >
          {{ view === 'month' ? monthLabel : weekLabel }}
        </span>
        <v-btn icon="mdi-chevron-right" variant="text" size="small" @click="step(1)" />
        <v-btn variant="text" size="small" @click="goToday">Today</v-btn>
        <v-btn
          icon size="small" variant="text"
          :color="showArchived ? 'primary' : undefined"
          :aria-label="showArchived ? 'Hide archived sessions' : 'Show archived sessions'"
          @click="showArchived = !showArchived"
        >
          <v-icon icon="mdi-archive-outline" size="18" />
          <v-tooltip activator="parent" location="bottom">
            {{ showArchived ? 'Hide archived sessions' : 'Show archived sessions' }}
          </v-tooltip>
        </v-btn>
      </template>

      <v-spacer />

      <!-- Generating the week is the action people come here for, so it keeps
           its label at every width. The other three are occasional, and on a
           phone four side-by-side buttons wrap into a block that pushes the
           calendar below the fold — so they collapse into one menu. -->
      <v-btn
        size="small" variant="flat" color="primary"
        :prepend-icon="weekSessionCount ? 'mdi-refresh' : 'mdi-calendar-plus'"
        :loading="busy" @click="showGenerator = true"
      >
        {{ weekSessionCount ? 'Regenerate' : 'Generate' }}<span v-if="!mobile">&nbsp;week</span>
        <v-tooltip activator="parent" location="bottom" max-width="300">
          Review what the planner is told, add anything you want different,
          and read the week before it is saved.
        </v-tooltip>
      </v-btn>

      <template v-if="!compactActions">
        <v-btn
          size="small" variant="tonal" prepend-icon="mdi-auto-fix"
          :loading="busy" @click="reflow"
        >
          Reflow
          <v-tooltip activator="parent" location="bottom">
            Deterministic solver — free, instant, no model call
          </v-tooltip>
        </v-btn>
        <v-btn
          size="small" variant="tonal" color="info" prepend-icon="mdi-tune"
          :loading="busy" @click="noteDialog = true"
        >
          Adjust
        </v-btn>
        <v-btn
          size="small" variant="tonal" color="primary" prepend-icon="mdi-message-text-outline"
          @click="runReplan"
        >
          Replan
          <v-tooltip activator="parent" location="bottom">
            Talk it through — shift focus between disciplines, change the volume
          </v-tooltip>
        </v-btn>
      </template>

      <v-menu v-else>
        <template #activator="{ props }">
          <v-btn v-bind="props" size="small" variant="tonal" icon="mdi-dots-vertical" />
        </template>
        <v-list density="compact">
          <v-list-item
            prepend-icon="mdi-auto-fix" title="Reflow"
            subtitle="Free, instant" :disabled="busy" @click="reflow"
          />
          <v-list-item
            prepend-icon="mdi-tune" title="Adjust"
            :disabled="busy" @click="noteDialog = true"
          />
          <v-list-item
            prepend-icon="mdi-message-text-outline" title="Replan"
            subtitle="Talk it through" @click="runReplan"
          />
        </v-list>
      </v-menu>
    </div>

    <!-- Plan summary + week quality -->
    <v-card v-if="currentPlan && view !== 'list'" flat color="surface" class="mb-4" border>
      <v-card-text class="py-3">
        <div class="d-flex align-start ga-3">
          <v-icon icon="mdi-text-box-outline" size="18" color="secondary" class="mt-1" />
          <div class="flex-grow-1">
            <div class="text-body-2">{{ currentPlan.summary }}</div>
            <div class="text-caption text-medium-emphasis mt-1">
              {{ currentPlan.model }} · ${{ currentPlan.cost_usd.toFixed(3) }}
            </div>
          </div>
          <v-chip
            v-if="data?.quality_score != null"
            size="small" variant="tonal"
            :color="data.quality_score >= 0.95 ? 'success' : data.quality_score >= 0.7 ? 'warning' : 'error'"
          >
            Sequence {{ Math.round(data.quality_score * 100) }}%
          </v-chip>
        </div>
      </v-card-text>
    </v-card>

    <WarningList v-if="data?.warnings?.length && view !== 'list'" :warnings="data.warnings" class="mb-4" />

    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-2" />

    <!-- ============ WEEK VIEW ============ -->
    <!-- Plan generation running in the background, for whoever is being
         viewed. Shown here because this is where someone looks when the
         calendar is emptier than they expected. -->
    <v-card
      v-if="fill" flat color="surface" border class="mb-3"
      :class="fill.running ? 'filling' : ''"
    >
      <v-card-text class="py-2">
        <div class="d-flex align-center ga-2">
          <v-icon
            :icon="fill.running ? 'mdi-progress-clock'
                  : (fill.error ? 'mdi-alert-circle-outline' : 'mdi-check-circle-outline')"
            :color="fill.running ? 'info' : (fill.error ? 'warning' : 'success')"
            size="17"
          />
          <span class="text-body-2">
            <template v-if="fill.running">Writing {{ userName }}'s plan</template>
            <template v-else-if="fill.error">{{ userName }}'s plan finished with problems</template>
            <template v-else>{{ userName }}'s plan is complete</template>
          </span>
          <v-spacer />
          <span class="text-caption mono text-medium-emphasis">
            {{ fill.weeks_done || 0 }} / {{ fill.weeks_total || '?' }} weeks
          </span>
          <v-btn
            v-if="!fill.running" size="x-small" variant="text"
            icon="mdi-close" @click="fill = null"
          />
        </div>
        <v-progress-linear
          v-if="fill.running"
          :model-value="fill.weeks_total ? (fill.weeks_done / fill.weeks_total) * 100 : 0"
          :indeterminate="!fill.weeks_done"
          color="info" height="3" rounded class="mt-2"
        />
        <div v-if="fill.error" class="text-caption text-warning mt-1">
          {{ fill.error }}
        </div>
        <div v-else-if="fill.running" class="text-caption text-medium-emphasis mt-1">
          One model call per week — a few minutes. Weeks appear as they finish.
        </div>
      </v-card-text>
    </v-card>

    <div v-if="view === 'week'" class="week-scroll">
      <div class="week-grid">
      <div
        v-for="d in weekDays" :key="d"
        class="day-col"
        :class="{ 'is-today': d === today }"
        @dragover.prevent
        @drop="onDrop(d)"
      >
        <!-- Stacked in the grid, one line when the week stacks: a left-aligned
             header with the weekday above the date wastes a row per day. -->
        <div class="day-head">
          <div class="text-caption text-medium-emphasis day-weekday">
            {{ new Date(d + 'T00:00:00').toLocaleDateString(undefined, { weekday: 'short' }) }}
          </div>
          <div class="text-body-2 font-weight-medium day-date">
            {{ new Date(d + 'T00:00:00').getDate() }}
          </div>
          <v-chip
            v-if="data?.shifts?.[d]"
            size="x-small" variant="flat" class="mt-1"
            :style="{ background: SHIFTS[data.shifts[d].shift_type]?.color, color: '#0d0f14' }"
          >
            {{ SHIFTS[data.shifts[d].shift_type]?.label }}
          </v-chip>
        </div>

        <div class="day-body">
          <SessionCard
            v-for="s in (sessionsByDate[d] || [])" :key="s.id"
            :session="s" :actual="actualFor(s)" draggable
            @dragstart="onDragStart(s, $event)"
            @click="editSession(s)"
          />
          <!-- Only activities that are NOT already represented by a session
               above. A linked activity and its planned session are one piece
               of training; showing both reads as having done it twice. -->
          <div
            v-for="a in unlinkedActivities(d)" :key="'a' + a.id"
            class="actual" :style="{ borderColor: sport(a.sport).color }"
          >
            <v-icon :icon="sport(a.sport).icon" size="12" :color="sport(a.sport).color" />
            <span class="text-caption ml-1">{{ a.name }}</span>
            <span class="text-caption text-medium-emphasis ml-auto">
              {{ Math.round(a.duration_s / 60) }}m
            </span>
          </div>
          <div
            v-for="b in (data?.blocks || []).filter(x => x.date === d)" :key="'b' + b.id"
            class="busy text-caption"
          >
            <v-icon icon="mdi-calendar-blank" size="11" /> {{ b.label }}
            <span class="text-medium-emphasis">{{ b.start_time }}</span>
          </div>
        </div>
        </div>
      </div>
    </div>

    <!-- ============ MONTH VIEW ============ -->
    <div v-else-if="view === 'month'" class="month-grid">
      <div v-for="h in ['Sun','Mon','Tue','Wed','Thu','Fri','Sat']" :key="h" class="month-head">
        {{ h }}
      </div>
      <template v-for="(week, wi) in monthGrid" :key="wi">
        <div
          v-for="cell in week" :key="cell.iso"
          class="month-cell"
          :class="{ 'is-today': cell.iso === today, 'out-month': !cell.inMonth }"
          @dragover.prevent
          @drop="onDrop(cell.iso)"
        >
          <div class="d-flex align-center">
            <span class="text-caption" :class="cell.iso === today ? 'font-weight-bold text-primary' : ''">
              {{ new Date(cell.iso + 'T00:00:00').getDate() }}
            </span>
            <span
              v-if="data?.shifts?.[cell.iso]"
              class="shift-dot ml-auto"
              :style="{ background: SHIFTS[data.shifts[cell.iso].shift_type]?.color }"
              :title="SHIFTS[data.shifts[cell.iso].shift_type]?.label"
            />
          </div>
          <div
            v-for="s in (sessionsByDate[cell.iso] || [])" :key="s.id"
            class="pill" draggable="true"
            :style="{ background: sport(s.sport).color + '22', borderLeft: `3px solid ${sport(s.sport).color}` }"
            @dragstart="onDragStart(s, $event)"
          >
            <v-icon :icon="sport(s.sport).icon" size="10" :color="sport(s.sport).color" />
            <span class="pill-text">{{ s.title }}</span>
            <v-icon v-if="s.key" icon="mdi-star" size="9" color="warning" />
          </div>
          <div
            v-for="a in (activitiesByDate[cell.iso] || [])" :key="'a' + a.id"
            class="pill done"
          >
            <v-icon icon="mdi-check" size="10" color="success" />
            <span class="pill-text text-medium-emphasis">{{ a.name }}</span>
          </div>
        </div>
      </template>
    </div>

    <!-- ============ LIST VIEW ============ -->
    <div v-else>
      <div v-if="!upcomingGroups.length" class="text-center py-12 text-medium-emphasis">
        <v-icon icon="mdi-calendar-blank-outline" size="48" class="mb-2 d-block mx-auto" />
        No upcoming sessions in the next four weeks.
      </div>
      <div v-for="g in upcomingGroups" :key="g.date" class="mb-4">
        <div class="d-flex align-center ga-2 mb-2">
          <span class="text-body-2 font-weight-medium">{{ relativeDay(g.date, today) }}</span>
          <span class="text-caption text-medium-emphasis">{{ dateLabel(g.date) }}</span>
          <v-chip
            v-if="data?.shifts?.[g.date]" size="x-small" variant="flat"
            :style="{ background: SHIFTS[data.shifts[g.date].shift_type]?.color, color: '#0d0f14' }"
          >
            {{ SHIFTS[data.shifts[g.date].shift_type]?.label }}
          </v-chip>
          <v-divider class="ml-2" />
        </div>
        <SessionCard
          v-for="s in g.sessions" :key="s.id"
          :session="s" expanded class="mb-2 clickable"
          @click="editSession(s)"
        />
      </div>
    </div>

    <!-- Adjust dialog -->
    <v-dialog v-model="noteDialog" max-width="520">
      <v-card color="surface">
        <v-card-title class="text-body-1">What changed?</v-card-title>
        <v-card-text>
          <p class="text-caption text-medium-emphasis mb-3">
            Describe it in your own words. This runs the cheap adjustment path —
            small changes within this week, keeping key sessions intact.
          </p>
          <v-textarea
            v-model="note" rows="3" variant="outlined" density="compact" autofocus
            placeholder="e.g. left achilles is sore / got called in Thursday / feeling run down"
          />
          <div class="d-flex ga-2 flex-wrap">
            <v-chip
              v-for="ex in ['Left achilles is sore', 'Got called in Thursday', 'Feeling run down / sick']"
              :key="ex" size="x-small" variant="tonal" @click="note = ex"
            >{{ ex }}</v-chip>
          </div>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" size="small" @click="noteDialog = false">Cancel</v-btn>
          <v-btn color="info" variant="flat" size="small" :disabled="!note" @click="runAdjust">
            Adjust
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <PlanProposal
      v-if="proposal" :proposal="proposal"
      @apply="applyProposal" @dismiss="proposal = null"
      @escalate="proposal = null; runReplan()"
    />

    <SessionEditor
      v-model="showEditor" :session="editing" :actual="editing ? actualFor(editing) : null"
      @saved="load" @deleted="load(); snack = { show: true, text: 'Session deleted.', color: 'success' }"
    />

    <PlanChat
      v-model="showChat" :week-start="weekStart(anchor)"
      @applied="load(); snack = { show: true, text: 'Plan updated.', color: 'success' }"
    />

    <WeekGenerator
      v-model="showGenerator"
      :week-start="weekStart(anchor)"
      :existing-count="weekSessionCount"
      @generated="onWeekGenerated"
    />

    <v-snackbar v-model="snack.show" :color="snack.color" timeout="4500" location="bottom right">
      {{ snack.text }}
    </v-snackbar>
  </div>
</template>

<style scoped>
.filling { border-left: 2px solid rgb(var(--v-theme-info)) !important; }
.clickable { cursor: pointer; }
.week-grid {
  display: grid;
  /* minmax(0, 1fr), not 1fr: a grid track defaults to min-width auto, so a
     column cannot shrink below its widest content. Long session titles and
     venue names ("Long endurance ride + 15 min brick", "Indoor trainer")
     forced every column past its share and pushed Sunday off screen. */
  grid-template-columns: repeat(7, minmax(0, 1fr));
  gap: 8px;
}
/* Below a laptop width seven columns stop being readable at all, so scroll
   the grid rather than crushing them. */
@media (max-width: 1100px) {
  .week-scroll { overflow-x: auto; }
  .week-grid { min-width: 900px; }
}
.day-col {
  background: rgb(var(--v-theme-surface));
  border: 1px solid rgba(255, 255, 255, 0.07);
  border-radius: 10px;
  min-height: 340px;
  display: flex;
  flex-direction: column;
  /* Let the column shrink to its grid track. Without this the cards' content
     sets the width and seven of them overflow the viewport. */
  min-width: 0;
  overflow: hidden;
}
.day-col.is-today { border-color: rgb(var(--v-theme-primary)); }
.day-head {
  padding: 8px;
  text-align: center;
  border-bottom: 1px solid rgba(255, 255, 255, 0.06);
}
.day-body { padding: 6px; display: flex; flex-direction: column; gap: 6px; }

.actual {
  display: flex;
  align-items: center;
  padding: 4px 6px;
  border-left: 3px solid;
  border-radius: 4px;
  background: rgba(255, 255, 255, 0.03);
  opacity: 0.75;
}
.busy {
  padding: 3px 6px;
  border-radius: 4px;
  background: rgba(255, 255, 255, 0.02);
  color: rgba(255, 255, 255, 0.35);
}

.month-grid {
  display: grid;
  grid-template-columns: repeat(7, minmax(0, 1fr));
  gap: 4px;
}
.month-head {
  text-align: center;
  font-size: 11px;
  color: rgba(255, 255, 255, 0.5);
  padding-bottom: 4px;
}
.month-cell {
  background: rgb(var(--v-theme-surface));
  border: 1px solid rgba(255, 255, 255, 0.06);
  border-radius: 6px;
  min-height: 96px;
  padding: 4px;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.month-cell.out-month { opacity: 0.35; }
.month-cell.is-today { border-color: rgb(var(--v-theme-primary)); }
.shift-dot { width: 7px; height: 7px; border-radius: 50%; display: inline-block; }
.pill {
  display: flex;
  align-items: center;
  gap: 3px;
  font-size: 10px;
  padding: 2px 4px;
  border-radius: 3px;
  cursor: grab;
  background: rgba(255, 255, 255, 0.04);
}
.pill.done { opacity: 0.6; cursor: default; }
.pill-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  flex: 1;
}

/* On a phone, stop pretending it is a grid. Sideways-scrolling a 900px
   calendar on a 390px screen means never seeing a week at once and losing the
   day you were reading every time you scroll back.
   Sunday-to-Saturday down the page is the same information in the order it is
   already in, and it reads like the agenda it actually is. Each day shrinks to
   its contents so an empty Tuesday costs one line instead of 340px. */
@media (max-width: 700px) {
  .week-scroll { overflow-x: visible; }
  .week-grid {
    min-width: 0;
    grid-template-columns: 1fr;
    gap: 6px;
  }
  .day-col { min-height: 0; }
  .day-head {
    display: flex;
    align-items: baseline;
    gap: 6px;
    text-align: left;
    padding: 6px 10px;
  }
  .day-weekday { order: 1; }
  .day-date { order: 0; }
  .month-cell { min-height: 62px; }
}
</style>
