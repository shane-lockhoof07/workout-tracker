import { ref } from 'vue'
import { api, errorText, me } from './api'
import { newID } from './diary'

// Drinks logged by hand, phone first like the food diary (diary.js): each is
// kept here with its own id until the server has it, so one tapped without
// signal is not lost and one sent twice counts once.

// A common enough amount to be useful, round enough not to look like a
// clinical recommendation. It is a line on the chart and a bar, and nothing
// computes against it.
export const WATER_GOAL_ML = 2500

const uid = () => me.value?.id
const key = () => `wt.drinks.waiting.${uid()}`
const unitKey = (user) => `wt.drinks.unit.${user}`

// Drinks the server does not have yet, oldest first. One it refused has `refused`.
export const waiting = ref([])
// Goes up each time a drink reaches the server, for the page to reload, with
// what the server said about the last one.
export const sent = ref(0)
export const answer = ref(null)
export const offline = ref(false)

function read(k) {
  try { return JSON.parse(localStorage.getItem(k)) } catch { return null }
}
function write(k, v) {
  try {
    if (v == null) localStorage.removeItem(k)
    else localStorage.setItem(k, JSON.stringify(v))
  } catch { /* private browsing: the server copy is the only one */ }
}

// The unit is the server's; this copy is for opening the page without signal.
export const keptUnit = (user) => read(unitKey(user)) || 'ml'
export const keepUnit = (user, unit) => write(unitKey(user), unit)

let loadedFor = null
let timer = null
let sending = false
let again = false

const unsent = () => waiting.value.filter(d => !d.refused)
function set(list) {
  waiting.value = list
  write(key(), list.length ? list : null)
}

export function load() {
  if (!uid() || loadedFor === uid()) return
  loadedFor = uid()
  waiting.value = read(key()) || []
  if (unsent().length) schedule(0)
}

// log keeps a drink and sends it. `body` is what the server takes; `date`,
// `name` and `volume_ml` are for showing it meanwhile.
export function log(user, { body, date, name, volume_ml }) {
  set([...waiting.value, { user, date, name, volume_ml, body: { ...body, id: newID() } }])
  schedule(0)
}
export function drop(id) { set(waiting.value.filter(d => d.body.id !== id)) }

function schedule(ms) {
  clearTimeout(timer)
  timer = setTimeout(send, ms)
}

async function send() {
  if (!uid()) return
  if (sending) { again = true; return }
  sending = true
  const by = uid()
  try {
    for (const d of unsent()) {
      let got = null
      try {
        got = await api.logIntake(d.user, d.body)
      } catch (err) {
        const status = err.response?.status
        // No signal, the server down, or signed out: later. The rest is a refusal,
        // which must not hold up the others.
        if (!status || status >= 500 || [401, 408, 429].includes(status)) throw err
        if (uid() !== by) return
        set(waiting.value.map(x => x.body.id === d.body.id ? { ...x, refused: errorText(err) } : x))
        continue
      }
      if (uid() !== by) return // someone else signed in meanwhile
      drop(d.body.id)
      answer.value = { ...got, name: d.name }
      sent.value++
    }
    offline.value = false
  } catch {
    offline.value = true
    schedule(15000)
  } finally {
    sending = false
    if (again) { again = false; schedule(0) }
  }
}

if (typeof window !== 'undefined') {
  window.addEventListener('online', () => { if (unsent().length) schedule(0) })
  document.addEventListener('visibilitychange', () => { if (unsent().length) schedule(0) })
}
