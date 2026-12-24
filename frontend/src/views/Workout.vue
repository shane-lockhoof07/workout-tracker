<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, errorText, me } from '../lib/api'
import { dateLabel, duration, fromPounds, isoDate, mins, relativeDay, toPounds } from '../lib/format'
import { parseSteps } from '../lib/steps'
import { linkedToNext, setLinked } from '../lib/supersets'
import {
  addRest, adopt, changed, discard, dropWaiting, feedbackSent, feedbackWaiting, finish, finishedCount, giveFeedback,
  keepAwake, log, now, restEnds,
  restLeft, restTotal, retryWaiting, saveError, saveState, start, startRest, stopRest, unlockSound, waiting,
} from '../lib/workout'

// Logging a strength workout on a phone.
//
// Built for one thumb between sets: the planned sets are already filled in, so
// the usual action is one tap on the tick. The watch records time and heart
// rate; the server joins the two afterwards.

const route = useRoute()
const router = useRouter()

const page = ref(null)
const error = ref('')
const busy = ref(false)
const open = ref(false) // the workout itself, over the whole screen

const metric = computed(() => me.value?.units === 'metric')
const unit = computed(() => metric.value ? 'kg' : 'lb')
const step = computed(() => metric.value ? 2.5 : 5)
// A pair of big plates, one each side: 2 × 45 lb or 2 × 20 kg.
const plates = computed(() => metric.value ? 40 : 90)
const shown = (kg) => Math.round((metric.value ? kg : toPounds(kg)) * 10) / 10
const stored = (v) => metric.value ? v : fromPounds(v)

async function loadPage() {
  try {
    page.value = await api.workouts(me.value.id)
    adopt(page.value.active)
    error.value = ''
  } catch (e) {
    // With no signal, a workout already on this phone can still be logged.
    if (!page.value) error.value = e.response ? errorText(e) : 'No connection. A workout you have already started still works.'
  }
}
watch(finishedCount, loadPage)
watch(feedbackSent, loadPage)

onMounted(async () => {
  await loadPage()
  const id = Number(route.query.session)
  if (id) {
    router.replace({ path: '/workout' })
    if (log.value?.session_id === id) resume()
    else begin(id)
  }
})

async function begin(sessionID) {
  unlockSound()
  if (log.value && !confirm('You have a workout open. Discard it and start this one?')) return
  busy.value = true
  try {
    const plan = await api.workoutPlan(me.value.id, sessionID)
    if (log.value) discard()
    known.value = plan.known || []
    start(plan)
    open.value = true
  } catch (e) {
    error.value = e.response ? errorText(e) : 'No connection. You need signal to open a workout, then it works without.'
  } finally { busy.value = false }
}

async function resume() {
  unlockSound()
  open.value = true
  if (!known.value.length) {
    try { known.value = (await api.workoutPlan(me.value.id)).known || [] } catch { /* names can be typed */ }
  }
}

watch([open, log], () => keepAwake(open.value && !!log.value))
function onVisible() {
  if (document.visibilityState === 'visible') keepAwake(open.value && !!log.value)
}
document.addEventListener('visibilitychange', onVisible)
onBeforeUnmount(() => {
  document.removeEventListener('visibilitychange', onVisible)
  keepAwake(false)
})

// --- the workout ------------------------------------------------------------------

const elapsed = computed(() => log.value
  ? duration(Math.max(1, Math.floor((now.value - new Date(log.value.started_at)) / 1000))) : '')
const allSets = computed(() => (log.value?.exercises || []).flatMap(e => e.sets))
const doneCount = computed(() => allSets.value.filter(s => s.done).length)
const steps = computed(() => parseSteps(log.value?.description).steps)
const showNotes = ref(false)

// Exercises done in rotation are drawn as one card.
const groups = computed(() => {
  const out = []
  for (const [i, e] of (log.value?.exercises || []).entries()) {
    const last = out.at(-1)
    if (e.group && last?.group === e.group) last.items.push({ e, i })
    else out.push({ group: e.group, items: [{ e, i }] })
  }
  return out
})

// The next set to do: in a superset, the rotation's next exercise rather than
// the same one again.
const next = computed(() => {
  for (const g of groups.value) {
    const rounds = Math.max(...g.items.map(x => x.e.sets.length))
    for (let n = 0; n < rounds; n++) {
      for (const { e, i } of g.items) if (e.sets[n] && !e.sets[n].done) return { i, n, e }
    }
  }
  return null
})
const isNext = (i, n) => next.value?.i === i && next.value?.n === n

function tick(e, i, n) {
  unlockSound()
  const s = e.sets[n]
  s.done = !s.done
  s.done_at = s.done ? new Date().toISOString() : undefined
  changed()
  if (!s.done) return stopRest()
  const g = groups.value.find(x => x.items.some(y => y.i === i))
  const roundLeft = g.items.some(x => x.e.sets[n] && !x.e.sets[n].done)
  if (!next.value) stopRest()
  else if (!roundLeft) startRest(e.rest_s || 90)
}

// A changed weight or rep count carries to the sets still to do that had the
// same value, which is what changing it usually means.
function setValue(e, n, field, value) {
  const before = e.sets[n][field] || 0
  for (let k = n; k < e.sets.length; k++) {
    if (k === n || (!e.sets[k].done && (e.sets[k][field] || 0) === before)) e.sets[k][field] = value
  }
  changed()
}
const num = (v) => Math.max(0, parseFloat(String(v).replace(',', '.')) || 0)
const setWeight = (e, n, v) => setValue(e, n, 'weight_kg', Math.min(1000, stored(num(v))))
const bump = (e, n, by) => setWeight(e, n, Math.max(0, shown(e.sets[n].weight_kg) + by))
const setReps = (e, n, v) => setValue(e, n, e.sets[n].seconds ? 'seconds' : 'reps', Math.min(1000, Math.round(num(v))))
const reps = (s) => s.seconds || s.reps

// What is being typed into a weight or rep box, until it is committed. The
// clock redraws the screen several times a second, and each redraw would put
// the stored value back into the box over the typing.
const draft = ref(null)
const typed = (key, v) => draft.value?.key === key ? draft.value.text : v
const typing = (key, ev) => { draft.value = { key, text: ev.target.value } }
function commit(save, ev) {
  draft.value = null
  save(ev.target.value)
}
const repLabel = (e) => (e.sets[0]?.seconds ? 'sec' : 'reps') + (e.each ? ' each' : '')

// Each tap moves to the next way of counting: reps, reps each, sec, sec each.
// "Each" is per side, for single-arm or single-leg work and side holds. Going
// to or from "each" keeps the numbers already typed; only a switch between reps
// and seconds resets them, as a count of one is no guide to the other.
function switchCount(e) {
  if (!e.each) {
    e.each = true
    changed()
    return
  }
  e.each = undefined
  const held = !e.sets[0]?.seconds
  for (const s of e.sets) {
    if (s.done) continue
    s.seconds = held ? 30 : undefined
    s.reps = held ? 0 : 8
  }
  changed()
}

function addSet(e) {
  const s = e.sets.at(-1) || { reps: 8, weight_kg: 0 }
  e.sets.push({ reps: s.reps, seconds: s.seconds, weight_kg: s.weight_kg, done: false })
  changed()
}
function removeSet(e) {
  if (e.sets.at(-1)?.done && !confirm('That set is ticked off. Remove it?')) return
  e.sets.pop()
  if (!e.sets.length) log.value.exercises.splice(log.value.exercises.indexOf(e), 1)
  changed()
}

const lastText = (e) => {
  if (!e.last?.sets?.length) return ''
  const sets = e.last.sets
  const one = (s) => `${s.seconds ? s.seconds + 's' : s.reps}${s.weight_kg ? ' × ' + shown(s.weight_kg) : ''}`
  const same = sets.every(s => one(s) === one(sets[0]))
  return `Last time, ${dateLabel(e.last.date)}: ` +
    (same ? `${sets.length} sets of ${one(sets[0])}` : sets.map(one).join(', '))
}

// --- supersets ----------------------------------------------------------------------
//
// The link icon on an exercise is about it and the one after: done in rotation
// or not. Asked in a sheet, so a stray tap changes nothing.

const linking = ref(null) // the exercise's index
const linkNext = computed(() => linking.value == null ? null : log.value?.exercises[linking.value + 1])
const linked = computed(() => linking.value != null && linkedToNext(log.value?.exercises || [], linking.value))
function setLink(on) {
  setLinked(log.value.exercises, linking.value, on)
  linking.value = null
  changed()
}

// --- adding and renaming an exercise -------------------------------------------------

const known = ref([])
const picker = ref(false)
const renaming = ref(null)
const pick = ref('')
const matches = computed(() => {
  const q = pick.value.trim().toLowerCase()
  return known.value.filter(k => !q || k.name.toLowerCase().includes(q)).slice(0, 40)
})
function openPicker(e = null) {
  renaming.value = e
  pick.value = ''
  picker.value = true
}
function choose(name) {
  name = name.trim()
  if (!name) return
  const item = known.value.find(k => k.name.toLowerCase() === name.toLowerCase())
  const last = item?.last
  if (renaming.value) {
    // A different movement: the planned weight was for the other one.
    const e = renaming.value
    // What was planned is kept, so that the plan can learn from the swap.
    if (e.sets.some(s => s.planned)) {
      const planned = e.swapped_from || e.name
      e.swapped_from = planned.toLowerCase() === name.toLowerCase() ? undefined : planned
    }
    e.name = name
    e.last = last
    e.note = ''
    e.each = item?.each
    for (const [n, s] of e.sets.entries()) {
      if (s.done) continue
      s.weight_kg = last?.sets[Math.min(n, last.sets.length - 1)]?.weight_kg || 0
      s.target_kg = s.weight_kg || undefined
    }
  } else {
    const sets = (last?.sets?.length ? last.sets : Array(3).fill(item?.sets?.[0] || {})).slice(0, 10).map(s => ({
      reps: s.seconds ? 0 : (s.reps || 8), seconds: s.seconds, weight_kg: s.weight_kg || 0, done: false,
    }))
    log.value.exercises.push({ name, rest_s: 90, last, each: item?.each, sets })
  }
  picker.value = false
  changed()
}

// --- finishing ------------------------------------------------------------------------

const closing = ref(false)
const message = ref('')

// How it went, in the athlete's words, for the planner writing next week. Kept
// on the log, so it goes the same offline-first way as the sets.
const feels = [
  { value: 'too_easy', label: 'Too easy' },
  { value: 'about_right', label: 'About right' },
  { value: 'too_hard', label: 'Too hard' },
]
function setFeel(value) {
  log.value.feel = log.value.feel === value ? undefined : value
  changed()
}
// Once typing starts the sheet moves to the top, above the keyboard, and stays
// there until it closes: moving back on blur would slide the buttons out from
// under a thumb already on its way to "Finish and save".
const writing = ref(false)
watch(closing, (on) => { if (!on) writing.value = false })

// The same, later, for a workout already finished: from the Recent list. What
// is still waiting on this phone is shown over the server's copy.
const reviewing = ref(null) // { id, title, feel, feedback }
const said = (l) => feedbackWaiting.value[l.id] || l
function review(l) {
  const f = said(l)
  reviewing.value = { id: l.id, title: l.title, feel: f.feel || '', feedback: f.feedback || '' }
}
function saveReview() {
  const r = reviewing.value
  giveFeedback(r.id, r.feel, r.feedback)
  reviewing.value = null
}
const feelLabel = (l) => feels.find(f => f.value === said(l).feel)?.label
function finishNow() {
  closing.value = false
  open.value = false
  error.value = ''
  finish()
  message.value = 'Well done. Your watch recording will be added to this workout when it syncs.'
}
function discardNow() {
  if (doneCount.value && !confirm(`Discard this workout and its ${doneCount.value} finished set(s)?`)) return
  closing.value = false
  open.value = false
  discard()
}

async function match(u, activityID) {
  busy.value = true
  try {
    await api.matchWorkout(me.value.id, u.log.id, activityID)
    await loadPage()
  } catch (e) { error.value = errorText(e) } finally { busy.value = false }
}
async function decideMax(m, accept) {
  busy.value = true
  try {
    await api.decideMax(me.value.id, m.log_id, m.lift, accept)
    if (accept) message.value = `${m.lift} is now planned from a max of ${shownLb(m.max_lb)} ${unit.value}.`
    await loadPage()
  } catch (e) { error.value = errorText(e) } finally { busy.value = false }
}
async function undoSwap(s) {
  busy.value = true
  try {
    await api.undoSwap(me.value.id, s.from)
    await loadPage()
  } catch (e) { error.value = errorText(e) } finally { busy.value = false }
}
const shownLb = (lb) => shown(fromPounds(lb))

const refused = computed(() => waiting.value.filter(w => w.refused))
const unsent = computed(() => waiting.value.length - refused.value.length)
function dropRefused(w) {
  if (confirm(`Delete ${w.title} for good?`)) dropWaiting(w.id)
}
const clock = (iso) => new Date(iso).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })
const restClock = computed(() => {
  const s = Math.abs(restLeft.value)
  return `${restLeft.value < 0 ? '+' : ''}${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`
})
const setsDone = (l) => l.exercises.reduce((n, e) => n + e.sets.filter(s => s.done).length, 0)
const today = computed(() => page.value?.today || isoDate(new Date()))
</script>

<template>
  <div class="pa-4 home">
    <v-alert v-if="error" type="warning" variant="tonal" density="compact" class="mb-3" closable
      @click:close="error = ''">{{ error }}</v-alert>
    <v-alert v-if="saveError" type="error" variant="tonal" density="compact" class="mb-3">{{ saveError }}</v-alert>
    <v-alert v-if="message" type="success" variant="tonal" density="compact" class="mb-3" closable
      @click:close="message = ''">{{ message }}</v-alert>
    <v-alert v-for="w in refused" :key="w.id" type="error" variant="tonal" density="compact" class="mb-3">
      {{ w.title }}, {{ dateLabel(isoDate(new Date(w.started_at))) }}, was not saved: {{ w.refused }}.
      It is still on this phone.
      <div class="mt-2">
        <v-btn variant="tonal" class="mr-2" @click="retryWaiting(w.id)">Try again</v-btn>
        <v-btn variant="text" @click="dropRefused(w)">Delete it</v-btn>
      </div>
    </v-alert>
    <v-alert v-if="unsent && saveState === 'local'" type="info" variant="tonal" density="compact" class="mb-3">
      {{ unsent === 1 ? 'A finished workout is' : `${unsent} finished workouts are` }}
      saved on this phone and will upload when you have a connection.
    </v-alert>

    <v-card v-if="log" color="surface" border class="mb-4 pa-4">
      <div class="text-caption text-medium-emphasis">In progress · {{ elapsed }}</div>
      <div class="text-h6 mb-3">{{ log.title }}</div>
      <v-btn block size="x-large" color="primary" variant="flat" @click="resume">Continue</v-btn>
    </v-card>

    <!-- The watch recorded lifting that day, but not clearly this workout. -->
    <v-card v-for="u in page?.unmatched || []" :key="u.log.id" color="surface" border class="mb-4 pa-4">
      <div class="text-body-1 font-weight-medium mb-1">Is this the same workout?</div>
      <p class="text-body-2 text-medium-emphasis mb-3">
        You logged {{ u.log.title }} at {{ clock(u.activity.start_time) }}
        on {{ dateLabel(isoDate(new Date(u.activity.start_time))) }}.
        Your watch has strength work from that day at a different time.
      </p>
      <v-btn v-for="c in u.candidates" :key="c.id" block size="large" variant="tonal" color="primary" class="mb-2"
        :disabled="busy" @click="match(u, c.id)">
        {{ clock(c.start_time) }}, {{ mins(Math.round(c.duration_s / 60)) }}
      </v-btn>
      <v-btn block size="large" variant="text" :disabled="busy" @click="match(u, 0)">No, keep them separate</v-btn>
    </v-card>

    <v-card v-for="m in page?.maxes || []" :key="m.log_id + m.lift" color="surface" border class="mb-4 pa-4">
      <div class="text-body-1 font-weight-medium mb-1">New max for {{ m.lift }}?</div>
      <p class="text-body-2 text-medium-emphasis mb-3">
        You did {{ shownLb(m.weight_lb) }} {{ unit }} × {{ m.reps }} on {{ dateLabel(m.date) }}. That puts your
        one-rep max near {{ shownLb(m.max_lb) }} {{ unit }}.
        <template v-if="m.was_lb">Your plan now uses {{ shownLb(m.was_lb) }} {{ unit }}.</template>
        <template v-else>Your plan has no max for this lift yet.</template>
      </p>
      <v-btn block size="large" variant="tonal" color="primary" class="mb-2" :disabled="busy" @click="decideMax(m, true)">
        Plan from {{ shownLb(m.max_lb) }} {{ unit }}
      </v-btn>
      <v-btn block size="large" variant="text" :disabled="busy" @click="decideMax(m, false)">No, leave it</v-btn>
    </v-card>

    <h2 v-if="page" class="text-subtitle-1 mb-2">Planned lifting</h2>
    <p v-if="page && !page.planned.length" class="text-body-2 text-medium-emphasis mb-3">
      Nothing planned in the next week.
    </p>
    <v-card v-for="s in page?.planned || []" :key="s.id" color="surface" border class="mb-3 pa-4">
      <div class="text-caption text-medium-emphasis">
        {{ relativeDay(s.date, today) }} · {{ mins(s.duration_min) }}
      </div>
      <div class="text-body-1 font-weight-medium mb-1">{{ s.title }}</div>
      <div v-if="s.blocks?.length" class="text-body-2 text-medium-emphasis mb-3">
        {{ s.blocks.flatMap(b => b.exercises || []).map(e => e.name).join(', ') }}
      </div>
      <div v-else class="text-body-2 text-medium-emphasis mb-3">
        Planned before sets were saved, so you add the exercises yourself.
      </div>
      <v-btn block size="large" :variant="s.date === today ? 'flat' : 'tonal'" color="primary"
        :loading="busy" @click="begin(s.id)">Start</v-btn>
    </v-card>
    <v-btn block size="large" variant="text" color="primary" class="mb-6" :disabled="busy" @click="begin()">
      Start an empty workout
    </v-btn>

    <template v-if="page?.recent?.length">
      <h2 class="text-subtitle-1 mb-1">Recent</h2>
      <p class="text-body-2 text-medium-emphasis mb-1">Tap one to say how it felt.</p>
      <button v-for="l in page.recent" :key="l.id" class="d-flex justify-space-between align-center py-2 recent scroll-item"
        @click="review(l)">
        <span class="text-body-2">
          {{ l.title }}
          <span class="d-block text-caption text-medium-emphasis">
            {{ feelLabel(l) || (said(l).feedback ? 'Note added' : 'How did it feel?') }}
            <template v-if="feedbackWaiting[l.id]"> · saved on this phone</template>
          </span>
        </span>
        <span class="text-body-2 text-medium-emphasis text-no-wrap ml-3">
          {{ dateLabel(isoDate(new Date(l.started_at))) }} · {{ setsDone(l) }} {{ setsDone(l) === 1 ? 'set' : 'sets' }}
        </span>
      </button>
    </template>

    <v-bottom-sheet :model-value="!!reviewing" @update:model-value="v => { if (!v) reviewing = null }">
      <v-card v-if="reviewing" class="pa-4">
        <div class="text-h6">{{ reviewing.title }}</div>
        <div id="review-feel" class="text-body-2 text-medium-emphasis mb-3">How did it feel? Next week's plan reads this.</div>
        <v-btn-toggle v-model="reviewing.feel" class="d-flex mb-3" color="primary" variant="outlined" divided
          aria-labelledby="review-feel">
          <v-btn v-for="f in feels" :key="f.value" :value="f.value" class="flex-1-1 text-none" height="48">{{ f.label }}</v-btn>
        </v-btn-toggle>
        <v-textarea v-model="reviewing.feedback" label="Anything else? (optional)" rows="2" auto-grow maxlength="2000"
          variant="outlined" />
        <v-btn block size="x-large" color="primary" variant="flat" @click="saveReview">Save</v-btn>
        <v-btn block size="large" variant="text" class="mt-1" @click="reviewing = null">Cancel</v-btn>
      </v-card>
    </v-bottom-sheet>

    <template v-if="page?.swaps?.length">
      <h2 class="text-subtitle-1 mt-6 mb-1">Swaps the plan has learned</h2>
      <p class="text-body-2 text-medium-emphasis mb-1">
        You replaced these each time, so new weeks use your choice.
      </p>
      <div v-for="s in page.swaps" :key="s.from" class="d-flex align-center justify-space-between recent scroll-item">
        <span class="text-body-2">{{ s.to }} instead of {{ s.from }}</span>
        <v-btn variant="text" size="large" :disabled="busy" :aria-label="`Undo: plan ${s.from} again`" @click="undoSwap(s)">Undo</v-btn>
      </div>
    </template>
  </div>

  <!-- The workout, over everything: no menu to hit by accident. -->
  <Teleport to="body">
    <div v-if="open && log" class="v-theme--dark workout">
      <header class="top">
        <button class="icon" aria-label="Back to the app" @click="open = false">
          <v-icon icon="mdi-chevron-down" size="28" />
        </button>
        <div class="title">
          <strong>{{ log.title }}</strong>
          <span class="mono">
            {{ elapsed }} · {{ doneCount }}/{{ allSets.length }} sets
            <template v-if="saveState === 'local'"> · saved on this phone</template>
          </span>
        </div>
        <button class="finish" @click="closing = true">Finish</button>
      </header>

      <main class="body" :class="{ resting: restEnds }">
        <button v-if="steps.length" class="notes" :aria-expanded="showNotes" @click="showNotes = !showNotes">
          <v-icon :icon="showNotes ? 'mdi-chevron-up' : 'mdi-chevron-down'" size="18" />
          {{ showNotes ? 'Hide the plan' : 'Warm-up and plan' }}
        </button>
        <ul v-if="showNotes" class="plan"><li v-for="(s, i) in steps" :key="i">{{ s.text }}</li></ul>

        <section v-for="(g, gi) in groups" :key="gi" class="group" :class="{ superset: g.items.length > 1 }">
          <div v-if="g.items.length > 1" class="rotate">Alternate these, then rest</div>
          <div v-for="{ e, i } in g.items" :key="i" class="exercise">
            <div class="name">
              <span v-if="e.tag" class="tag">{{ e.tag }}</span>
              <button class="rename" @click="openPicker(e)">{{ e.name }}</button>
              <span v-if="e.note" class="note">{{ e.note }}</span>
              <button v-if="i < log.exercises.length - 1" class="link" :class="{ on: linkedToNext(log.exercises, i) }"
                :aria-label="`Superset options for ${e.name}`" @click="linking = i">
                <v-icon icon="mdi-link-variant" size="20" />
              </button>
            </div>
            <div v-if="lastText(e)" class="last">{{ lastText(e) }}</div>
            <div class="row head">
              <span class="n" /><span class="weight">{{ unit }}</span><button class="reps" :aria-label="`Counting ${repLabel(e)}. Switch`" @click="switchCount(e)">{{ repLabel(e) }}</button><span class="tick" />
            </div>
            <div v-for="(s, n) in e.sets" :key="n" class="row" :class="{ done: s.done, next: isNext(i, n) }">
              <span class="n">{{ n + 1 }}</span>
              <div class="weight">
                <button :aria-label="`Set ${n + 1}: less weight`" @click="bump(e, n, -step)">−</button>
                <input type="text" inputmode="decimal" :value="typed(`${i}.${n}.w`, shown(s.weight_kg))"
                  :aria-label="`Set ${n + 1} weight, ${unit}`" @focus="$event.target.select()"
                  @input="typing(`${i}.${n}.w`, $event)" @change="commit(v => setWeight(e, n, v), $event)"
                  @blur="draft = null" />
                <button :aria-label="`Set ${n + 1}: more weight`" @click="bump(e, n, step)">+</button>
                <button class="plates" :aria-label="`Set ${n + 1}: add ${plates} ${unit}`" @click="bump(e, n, plates)">++</button>
              </div>
              <input class="reps" type="text" inputmode="numeric" :value="typed(`${i}.${n}.r`, reps(s))"
                :aria-label="`Set ${n + 1} ${repLabel(e)}`" @focus="$event.target.select()"
                @input="typing(`${i}.${n}.r`, $event)" @change="commit(v => setReps(e, n, v), $event)"
                @blur="draft = null" />
              <button class="tick" :aria-pressed="s.done" :aria-label="`Set ${n + 1} done`" @click="tick(e, i, n)">
                <v-icon icon="mdi-check-bold" size="24" />
              </button>
            </div>
            <div class="sets">
              <button @click="addSet(e)">+ Add set</button>
              <button @click="removeSet(e)">Remove set</button>
            </div>
          </div>
        </section>

        <p v-if="!groups.length" class="empty">Add your first exercise to begin.</p>
        <button class="add" @click="openPicker()">+ Add exercise</button>
      </main>

      <footer v-if="restEnds" class="rest" :class="{ over: restLeft <= 0 }">
        <div class="bar" :style="{ width: Math.max(0, Math.min(100, restLeft / restTotal * 100)) + '%' }" />
        <div class="rest-row">
          <div class="clock">
            <span class="mono">{{ restClock }}</span>
            <small v-if="next">{{ restLeft <= 0 ? 'Go' : 'Next' }}: {{ next.e.name }}</small>
          </div>
          <button @click="addRest(-15)">−15</button>
          <button @click="addRest(30)">+30</button>
          <button class="skip" @click="stopRest">{{ restLeft <= 0 ? 'Done' : 'Skip' }}</button>
        </div>
      </footer>

      <!-- Sheets, rather than dialogs: they sit where the thumb is. -->
      <div v-if="closing || picker || linkNext" class="shade" @click.self="closing = picker = false; linking = null">
        <div v-if="closing" class="sheet" :class="{ tall: writing }" role="dialog" aria-label="Finish workout">
          <h2>Finish this workout?</h2>
          <p>
            {{ doneCount }} of {{ allSets.length }} sets ticked off.
            <template v-if="doneCount && doneCount < allSets.length">Only those are saved.</template>
            <template v-if="!doneCount">Tick off at least one to save it.</template>
          </p>
          <div id="feel-label" class="feel-label">How did it feel? Next week's plan reads this.</div>
          <div class="feel" role="group" aria-labelledby="feel-label">
            <button v-for="f in feels" :key="f.value" :aria-pressed="log.feel === f.value" @click="setFeel(f.value)">
              {{ f.label }}
            </button>
          </div>
          <textarea class="feedback" rows="2" maxlength="2000" :value="log.feedback || ''"
            placeholder="Anything else? A sore knee, a lift that felt off (optional)" aria-label="Notes for next week's plan"
            @focus="writing = true" @input="log.feedback = $event.target.value" @change="changed()" />
          <button class="primary" :disabled="!doneCount" @click="finishNow">Finish and save</button>
          <button @click="closing = false">Keep going</button>
          <button class="danger" @click="discardNow">Discard workout</button>
        </div>
        <div v-else-if="linkNext" class="sheet" role="dialog" aria-label="Superset">
          <h2>{{ log.exercises[linking].name }}</h2>
          <p v-if="linked">Done in rotation with {{ linkNext.name }}.</p>
          <p v-else>Next: {{ linkNext.name }}</p>
          <button v-if="linked" class="primary" @click="setLink(false)">Split from the next</button>
          <button v-else class="primary" @click="setLink(true)">Superset with the next</button>
          <button @click="linking = null">Cancel</button>
        </div>
        <div v-else class="sheet tall" role="dialog" :aria-label="renaming ? 'Change exercise' : 'Add exercise'">
          <h2>{{ renaming ? `Instead of ${renaming.name}` : 'Add exercise' }}</h2>
          <input v-model="pick" class="search" type="text" placeholder="Search or type a name" autocapitalize="sentences"
            @keyup.enter="choose(pick)" />
          <div class="options">
            <button v-if="pick.trim() && !matches.some(m => m.name.toLowerCase() === pick.trim().toLowerCase())"
              class="new" @click="choose(pick)">Add “{{ pick.trim() }}”</button>
            <button v-for="m in matches" :key="m.name" @click="choose(m.name)">{{ m.name }}</button>
          </div>
          <button @click="picker = false">Cancel</button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.home { max-width: 560px; margin: 0 auto; }
.recent { border-bottom: 1px solid rgba(255, 255, 255, 0.06); }
button.recent { width: 100%; min-height: 48px; text-align: left; color: inherit; }

/* Above the app bar and drawer. Text fields are 16px or more throughout:
   iPhones zoom the page into anything smaller. */
.workout {
  position: fixed; inset: 0; z-index: 2400;
  display: flex; flex-direction: column;
  background: var(--backdrop); color: #e8ebf0;
  font-size: 16px; line-height: 1.35;
  padding-top: env(safe-area-inset-top);
  -webkit-tap-highlight-color: transparent;
}
.workout button { touch-action: manipulation; color: inherit; font: inherit; }
.workout button:focus-visible, .workout input:focus-visible { outline: 2px solid #4f9cf9; outline-offset: 1px; }
.workout input { color: inherit; font: inherit; font-size: 18px; font-variant-numeric: tabular-nums; text-align: center; min-width: 0; }

.top {
  display: flex; align-items: center; gap: 8px; padding: 8px 12px 8px 4px;
  border-bottom: 1px solid var(--glass-edge); background: var(--glass);
}
.icon { width: 44px; height: 44px; }
.title { flex: 1; min-width: 0; display: flex; flex-direction: column; }
.title strong { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 600; }
.title span { font-size: 13px; color: #a3adbd; }
.finish { height: 44px; padding: 0 16px; border-radius: 10px; background: rgba(255, 255, 255, .11); font-weight: 600; }

.body {
  flex: 1; overflow-y: auto; -webkit-overflow-scrolling: touch; overscroll-behavior: contain;
  padding: 12px 12px calc(32px + env(safe-area-inset-bottom));
  width: 100%; max-width: 560px; margin: 0 auto;
}
.notes { color: #a3adbd; font-size: 14px; min-height: 44px; }
.plan { margin: 0 0 12px; padding-left: 20px; font-size: 14px; color: #c4cbd6; }
.plan li { margin-bottom: 6px; }

.group { background: var(--glass); box-shadow: var(--glass-shine); border-radius: 14px; padding: 12px; margin-bottom: 12px; }
.rotate { font-size: 13px; color: #a78bfa; margin-bottom: 4px; }
.exercise + .exercise { margin-top: 14px; padding-top: 14px; border-top: 1px solid var(--glass-edge); }
.name { display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; }
.rename { font-size: 18px; font-weight: 600; text-align: left; min-height: 36px; }
.tag { font-size: 13px; font-weight: 700; color: #a78bfa; }
.note { font-size: 13px; color: #a3adbd; }
.workout .link { margin-left: auto; width: 36px; height: 36px; flex: none; align-self: center; color: #5b667a; }
.workout .link.on { color: #a78bfa; }
.last { font-size: 13px; color: #a3adbd; margin-bottom: 4px; }

.row { display: flex; align-items: center; gap: 8px; padding: 4px; border-radius: 12px; margin: 0 -4px; }
.row.head { font-size: 12px; color: #8b95a7; padding-bottom: 0; text-align: center; }
.row.next { background: rgba(79, 156, 249, 0.12); }
.row.done .weight, .row.done input.reps { opacity: 0.6; }
.n { width: 18px; text-align: center; color: #8b95a7; font-size: 14px; flex: none; }
.weight { flex: 1; display: flex; min-width: 0; }
.row.head .weight { display: block; }
.row.head button.reps { font-size: 12px; min-height: 28px; text-decoration: underline dotted; text-underline-offset: 3px; }
.weight button { width: 40px; height: 48px; background: rgba(255, 255, 255, .11); font-size: 22px; flex: none; }
.weight button:first-child { border-radius: 10px 0 0 10px; }
.weight button:last-child { border-radius: 0 10px 10px 0; }
.weight button.plates { font-size: 17px; font-weight: 600; letter-spacing: -2px; border-left: 1px solid rgba(0, 0, 0, .35); }
.weight input { flex: 1; width: 100%; height: 48px; background: rgba(255, 255, 255, .06); border-radius: 0; }
.reps { width: 60px; flex: none; }
input.reps { height: 48px; background: rgba(255, 255, 255, .06); border-radius: 10px; }
.tick { width: 56px; flex: none; }
button.tick {
  height: 48px; border-radius: 10px; border: 2px solid #46506340; background: rgba(255, 255, 255, .06); color: #5b667a;
  display: grid; place-items: center;
}
.row.next button.tick { border-color: #4f9cf9; color: #4f9cf9; }
.row.done button.tick { background: #3ecf8e; border-color: #3ecf8e; color: #0d1512; }

.sets { display: flex; gap: 20px; padding-left: 26px; }
.sets button { min-height: 44px; font-size: 14px; color: #a3adbd; }
.add { width: 100%; height: 52px; border-radius: 14px; border: 1px dashed #465063; color: #c4cbd6; }
.empty { text-align: center; color: #a3adbd; margin: 32px 0; }

.rest { position: relative; background: #223a5e; padding-bottom: env(safe-area-inset-bottom); overflow: hidden; }
.rest.over { background: #1f6b4a; }
.rest .bar { position: absolute; inset: 0 auto 0 0; background: rgba(79, 156, 249, 0.28); transition: width 0.25s linear; }
.rest-row { position: relative; display: flex; align-items: center; gap: 8px; padding: 10px 12px; max-width: 560px; margin: 0 auto; }
.clock { flex: 1; min-width: 0; display: flex; flex-direction: column; }
.clock span { font-size: 30px; font-weight: 600; line-height: 1.1; }
.clock small { font-size: 13px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.rest-row button { height: 48px; min-width: 52px; padding: 0 10px; border-radius: 10px; background: rgba(0, 0, 0, 0.25); }
.rest-row .skip { font-weight: 600; min-width: 64px; }

.shade { position: absolute; inset: 0; background: rgba(0, 0, 0, 0.6); display: flex; align-items: flex-end; }
.sheet {
  width: 100%; max-width: 560px; margin: 0 auto; border-radius: 18px 18px 0 0;
  background: var(--glass-dialog); backdrop-filter: var(--glass-blur);
  padding: 20px 16px calc(16px + env(safe-area-inset-bottom)); display: flex; flex-direction: column; gap: 8px;
}
/* Short enough to stay above the keyboard, which covers the lower half. */
.sheet.tall { align-self: flex-start; height: 100%; border-radius: 0; padding-top: calc(16px + env(safe-area-inset-top)); }
.sheet h2 { font-size: 20px; font-weight: 600; }
.sheet p { color: #c4cbd6; margin-bottom: 8px; }
.sheet > button { min-height: 52px; border-radius: 12px; background: rgba(255, 255, 255, .11); font-weight: 600; }
.sheet > button.primary { background: #4f9cf9; color: #0b1220; }
.sheet > button.primary:disabled { opacity: 0.4; }
.sheet > button.danger { background: none; color: #ff8a8b; }
.feel-label { font-size: 14px; color: #c4cbd6; }
.feel { display: flex; gap: 8px; }
.feel button { flex: 1; min-width: 0; min-height: 48px; padding: 0 4px; border-radius: 12px; background: rgba(255, 255, 255, .06); font-size: 15px; }
.feel button[aria-pressed="true"] { background: #4f9cf9; color: #0b1220; font-weight: 600; }
.feedback {
  width: 100%; min-height: 64px; padding: 10px 12px; border-radius: 12px; background: rgba(255, 255, 255, .06);
  color: inherit; font: inherit; font-size: 16px; resize: none; margin-bottom: 8px;
}
.feedback::placeholder { color: #8b95a7; }
.feedback:focus-visible { outline: 2px solid #4f9cf9; outline-offset: 1px; }
.workout .search { height: 48px; border-radius: 10px; background: rgba(255, 255, 255, .06); text-align: left; padding: 0 14px; }
.options { flex: 1; overflow-y: auto; min-height: 0; }
.options button { display: block; width: 100%; text-align: left; min-height: 48px; padding: 0 8px; border-bottom: 1px solid var(--glass-edge); }
.options .new { color: #4f9cf9; }
</style>
