import { computed, ref, watch } from 'vue'
import { api, errorText, me } from './api'

// The workout being logged.
//
// It lives on the phone first: every tap is written to localStorage, then sent
// to the server when there is signal. A gym with no reception, a locked phone
// or a closed tab loses nothing, and a finished workout waits here until the
// server has it. `rev` counts changes, so the server can tell an old copy from
// a new one.
//
// Module state rather than the page's, so leaving the workout screen to look
// something up stops neither the rest timer nor the saving.

// Always your own training, whoever you are looking at.
const uid = () => me.value?.id
const key = () => `wt.workout.${uid()}`

export const log = ref(null)
// 'saved' | 'saving' | 'local' (kept on this phone, not sent yet)
export const saveState = ref('saved')
export const saveError = ref('')
// Finished workouts the server has not confirmed. Normally empty.
export const waiting = ref([])

const waitingKey = () => `wt.workout.waiting.${uid()}`
// Ids discarded with no signal, for the server to drop its copy later.
const droppedKey = () => `wt.workout.dropped.${uid()}`
// Feedback given on a finished workout after the fact, by id, until the
// server has it. Only the latest for each workout is kept.
export const feedbackWaiting = ref({})
const feedbackKey = () => `wt.workout.feedback.${uid()}`
// Goes up each time such feedback reaches the server, for pages to reload.
export const feedbackSent = ref(0)

function read(k) {
  try { return JSON.parse(localStorage.getItem(k)) } catch { return null }
}
function write(k, v) {
  try {
    if (v == null) localStorage.removeItem(k)
    else localStorage.setItem(k, JSON.stringify(v))
  } catch { /* private browsing: the server copy is the only one */ }
}

// A save that failed for want of signal or a server, not because it was refused.
const retry = (e) => !e.response || e.response.status >= 500 || [401, 408, 429].includes(e.response.status)

function newID() {
  if (crypto.randomUUID) return crypto.randomUUID()
  return [...crypto.getRandomValues(new Uint8Array(16))].map(b => b.toString(16).padStart(2, '0')).join('')
}

let timer = null
let sending = false
let again = false // asked to send while already sending
let loadedFor = null

// load restores the workout in progress for whoever is signed in.
export function load() {
  if (!uid() || loadedFor === uid()) return
  loadedFor = uid()
  log.value = read(key())
  waiting.value = read(waitingKey()) || []
  feedbackWaiting.value = read(feedbackKey()) || {}
  if (pending()) schedule(0)
}

const pending = () => log.value || read(droppedKey()) || waiting.value.some(w => !w.refused) ||
  Object.keys(feedbackWaiting.value).length

// adopt takes the server's unfinished workout when this phone has none, or an
// older copy of the same one.
export function adopt(server) {
  if (!server || read(droppedKey())?.includes(server.id) || waiting.value.some(w => w.id === server.id)) return
  if (!log.value || (log.value.id === server.id && server.rev > log.value.rev)) {
    log.value = server
    write(key(), server)
  }
}

export function start(plan) {
  log.value = {
    id: newID(), session_id: plan.session_id || 0, title: plan.title || 'Strength',
    description: plan.description || '', started_at: new Date().toISOString(), rev: 0,
    exercises: plan.exercises || [],
  }
  changed()
}

// changed is called after every edit to log.value.
export function changed() {
  log.value.rev++
  write(key(), log.value)
  saveState.value = 'saving'
  schedule(1200)
}

function schedule(ms) {
  clearTimeout(timer)
  timer = setTimeout(send, ms)
}

async function send() {
  if (!uid()) return
  if (sending) { again = true; return }
  sending = true
  const user = uid()
  try {
    for (const id of read(droppedKey()) || []) {
      await api.discardWorkout(user, id).catch(e => { if (retry(e)) throw e })
      const left = read(droppedKey()).filter(x => x !== id)
      write(droppedKey(), left.length ? left : null)
    }
    for (const w of waiting.value.filter(x => !x.refused)) {
      try {
        await api.saveWorkout(user, w)
        setWaiting(waiting.value.filter(x => x.id !== w.id))
        finishedCount.value++
      } catch (e) {
        if (retry(e)) throw e
        // Refused: kept, with the reason, until the athlete decides. It must
        // not hold up the others.
        setWaiting(waiting.value.map(x => x.id === w.id ? { ...x, refused: errorText(e) } : x))
      }
    }
    // After the finished workouts, as feedback can be on one that was waiting.
    for (const [id, f] of Object.entries(feedbackWaiting.value)) {
      try {
        await api.workoutFeedback(user, id, f)
        feedbackSent.value++
      } catch (e) {
        if (retry(e)) throw e
        saveError.value = errorText(e) // refused: said, and let go
      }
      // Feedback changed again while this was sent is kept for the next go.
      if (feedbackWaiting.value[id] === f) {
        const rest = { ...feedbackWaiting.value }
        delete rest[id]
        setFeedbackWaiting(rest)
      }
    }
    if (log.value) {
      const rev = log.value.rev
      const id = log.value.id
      try {
        const saved = await api.saveWorkout(user, log.value)
        saveError.value = ''
        if (saved.finished_at && log.value?.id === id) { // finished on another device
          log.value = null
          write(key(), null)
          stopRest()
          finishedCount.value++
        }
      } catch (e) {
        const newer = e.response?.status === 409 && e.response.data?.log
        if (!newer) throw e
        if (log.value?.id === newer.id) {
          log.value = newer.finished_at ? null : newer
          write(key(), log.value)
        }
      }
      if (log.value?.id === id && log.value.rev !== rev) schedule(1200)
    }
    saveState.value = 'saved'
  } catch (e) {
    saveState.value = 'local'
    if (!retry(e)) saveError.value = errorText(e)
    schedule(15000)
  } finally {
    sending = false
    if (again) { again = false; schedule(0) }
  }
}

function setFeedbackWaiting(map) {
  feedbackWaiting.value = map
  write(feedbackKey(), Object.keys(map).length ? map : null)
}

// giveFeedback changes what the athlete said about a finished workout. Like a
// set, it is safe on this phone from here, and sent when there is signal.
export function giveFeedback(id, feel, feedback) {
  setFeedbackWaiting({ ...feedbackWaiting.value, [id]: { feel: feel || '', feedback: (feedback || '').trim() } })
  saveState.value = 'saving'
  schedule(0)
}

function setWaiting(list) {
  waiting.value = list
  write(waitingKey(), list.length ? list : null)
}

// For a finished workout the server refused: try again, or let it go.
export function retryWaiting(id) {
  setWaiting(waiting.value.map(w => w.id === id ? { ...w, refused: undefined } : w))
  schedule(0)
}
export function dropWaiting(id) {
  setWaiting(waiting.value.filter(w => w.id !== id))
}

// Goes up each time a finished workout reaches the server, for pages to reload.
export const finishedCount = ref(0)

// finish closes the workout and hands it to the queue. It is safe from here on,
// with or without signal.
export function finish() {
  const done = { ...log.value, finished_at: new Date().toISOString(), rev: log.value.rev + 1 }
  setWaiting([...waiting.value, done])
  log.value = null
  write(key(), null)
  stopRest()
  saveState.value = 'saving'
  schedule(0)
}

export function discard() {
  write(droppedKey(), [...(read(droppedKey()) || []), log.value.id])
  log.value = null
  write(key(), null)
  stopRest()
  schedule(0)
}

if (typeof window !== 'undefined') {
  window.addEventListener('online', () => { if (pending()) schedule(0) })
  // iOS suspends the page as soon as it is hidden; send what there is now.
  document.addEventListener('visibilitychange', () => {
    if (saveState.value !== 'saved' && pending()) schedule(0)
    if (document.visibilityState === 'visible') now.value = Date.now()
  })
}

// --- the clock and the rest timer ---------------------------------------------
//
// The rest is kept as the moment it ends, not a countdown, so a phone that
// slept comes back to the right number.

export const now = ref(Date.now())
setInterval(() => { if (log.value) now.value = Date.now() }, 250)

export const restEnds = ref(0)
export const restTotal = ref(0)
export const restLeft = computed(() => restEnds.value ? Math.ceil((restEnds.value - now.value) / 1000) : 0)

let audio = null
let beeps = []

// iPhones only let a page make sound after a tap, so this runs from one.
// Left alone, an iPhone stops the user's music as soon as the sound is opened;
// "ambient" plays the beeps over it. It has to be set before the sound is opened.
// The cost: the beeps follow the phone's silent switch.
export function unlockSound() {
  try {
    if (navigator.audioSession) navigator.audioSession.type = 'ambient'
    audio ||= new (window.AudioContext || window.webkitAudioContext)()
    if (audio.state !== 'running') audio.resume()
  } catch { audio = null }
}

// The beeps are booked with the audio clock when the rest starts, so they sound
// on time even if the page is busy.
function bookBeeps(seconds) {
  beeps.forEach(o => { try { o.stop() } catch { /* already over */ } })
  beeps = []
  if (!audio || seconds <= 0) return
  for (const [at, hz, len] of [[-2, 660, 0.12], [-1, 660, 0.12], [0, 990, 0.45]]) {
    if (seconds + at < 0) continue
    const t = audio.currentTime + seconds + at
    const osc = audio.createOscillator()
    const gain = audio.createGain()
    osc.frequency.value = hz
    gain.gain.setValueAtTime(0.35, t)
    gain.gain.exponentialRampToValueAtTime(0.001, t + len)
    osc.connect(gain).connect(audio.destination)
    osc.start(t)
    osc.stop(t + len)
    beeps.push(osc)
  }
}

export function startRest(seconds) {
  now.value = Date.now()
  restTotal.value = seconds
  restEnds.value = now.value + seconds * 1000
  bookBeeps(seconds)
}
export function addRest(seconds) {
  now.value = Date.now()
  const left = Math.max(0, (restEnds.value - now.value) / 1000) + seconds
  if (left <= 0) return stopRest()
  restTotal.value = Math.max(restTotal.value, left)
  restEnds.value = now.value + left * 1000
  bookBeeps(left)
}
export function stopRest() {
  restEnds.value = 0
  bookBeeps(0)
}

// --- keeping the screen on -------------------------------------------------------

let lock = null
export async function keepAwake(on) {
  try {
    if (on && !lock && document.visibilityState === 'visible') {
      lock = await navigator.wakeLock?.request('screen')
      lock?.addEventListener('release', () => { lock = null })
    } else if (!on && lock) {
      await lock.release()
    }
  } catch { /* low battery, or an older iPhone: the screen dims as usual */ }
}

// Last, because it runs at once and uses everything above.
watch(() => me.value?.id, (id) => {
  if (!id) { loadedFor = null; log.value = null; waiting.value = []; stopRest() } else load()
}, { immediate: true })
