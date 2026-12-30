import { ref } from 'vue'
import { api, errorText, me } from './api'

// The food diary's saves, phone first like a workout's (workout.js): an entry
// is written here, then sent when there is signal. `rev` counts its changes,
// so a late or repeated save cannot undo a newer one.
//
// Always your own diary, whoever you are looking at.
const uid = () => me.value?.id
const key = () => `wt.diary.waiting.${uid()}`
const mealKey = () => `wt.diary.meal.${uid()}`
const foodsKey = () => `wt.diary.foods.${uid()}`

// Entries the server does not have yet, by id. One it refused has `refused`.
export const waiting = ref({})
// Goes up each time an entry reaches the server, for the page to reload.
export const sent = ref(0)
// True when the last try to send found no signal or no server.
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

// Kept for later, not refused: no signal, the server down, or signed out.
const retry = (e) => !e.response || e.response.status >= 500 || [401, 408, 429].includes(e.response.status)

export function newID() {
  if (crypto.randomUUID) return crypto.randomUUID()
  return [...crypto.getRandomValues(new Uint8Array(16))].map(b => b.toString(16).padStart(2, '0')).join('')
}

let loadedFor = null
let timer = null
let sending = false
let again = false

export function load() {
  if (!uid() || loadedFor === uid()) return
  loadedFor = uid()
  waiting.value = read(key()) || {}
  if (unsent().length) schedule(0)
}

const unsent = () => Object.values(waiting.value).filter(e => !e.refused)

function set(map) {
  waiting.value = map
  write(key(), Object.keys(map).length ? map : null)
}

// save keeps an entry, new or changed, and sends it.
export function save(entry) {
  const { facts, refused, ...e } = entry
  const e2 = { ...e, id: e.id || newID(), rev: (e.rev || 0) + 1 }
  set({ ...waiting.value, [e2.id]: e2 })
  schedule(0)
  return e2
}
export const remove = (e) => save({ id: e.id, rev: e.rev, date: e.date, meal: e.meal, deleted: true })

// forget lets go of an entry the server refused.
export function forget(id) {
  const rest = { ...waiting.value }
  delete rest[id]
  set(rest)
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
    for (const e of unsent()) {
      try {
        await api.saveDiaryEntry(user, e)
      } catch (err) {
        if (retry(err)) throw err
        // It must not hold up the others.
        if (uid() === user && waiting.value[e.id]?.rev === e.rev) {
          set({ ...waiting.value, [e.id]: { ...e, refused: errorText(err) } })
        }
        continue
      }
      if (uid() !== user) return // someone else signed in meanwhile
      // Changed again while it was sent: that one still has to go.
      if (waiting.value[e.id]?.rev === e.rev) forget(e.id)
      else again = true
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

// recentFoods are what you ate lately, kept here to log without signal.
export async function recentFoods() {
  const user = uid()
  try {
    const foods = await api.searchFoods('')
    if (uid() === user) write(foodsKey(), foods)
    return foods
  } catch (e) {
    const kept = read(foodsKey())
    if (kept && retry(e)) return kept
    throw e
  }
}

// A meal being put together stays on the phone until it is saved: it can take
// a while, and a locked screen or a lost signal must not cost it.
export const mealDraft = { read: () => read(mealKey()), write: (d) => write(mealKey(), d) }

// Planned meals and recipes are counted in servings only, whose weight the
// server works out.
export const perServing = (food) => !!food && (food.startsWith('meal:') || food.startsWith('recipe:'))

// scaled is a preview of what an amount holds while it is being chosen. What
// counts, and every total, comes from the server.
export function scaled(per100g, grams) {
  return Object.fromEntries(Object.entries(per100g || {}).map(([k, v]) => [k, v * grams / 100]))
}

// "170 g", "1.5 servings", "2 × 1 cup, sliced", and just "1 cup" for one.
export function quantity(e) {
  if (['g', 'oz', 'servings'].includes(e.measure)) return `${Math.round(e.amount * 100) / 100} ${e.amount === 1 && e.measure === 'servings' ? 'serving' : e.measure}`
  return e.amount === 1 ? e.measure : `${Math.round(e.amount * 100) / 100} × ${e.measure}`
}

export const today = () => day(new Date())
export function day(d) {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}
export function shift(date, n) {
  const d = new Date(`${date}T12:00:00`)
  d.setDate(d.getDate() + n)
  return day(d)
}

export const MEALS = [
  { key: 'breakfast', label: 'Breakfast', icon: 'mdi-coffee-outline' },
  { key: 'lunch', label: 'Lunch', icon: 'mdi-food-outline' },
  { key: 'dinner', label: 'Dinner', icon: 'mdi-silverware-fork-knife' },
  { key: 'snack', label: 'Snacks', icon: 'mdi-food-apple-outline' },
]

export const UNITS = { ug: 'µg' }
// amount is a figure with as many digits as mean something.
export function amount(v, unit = '') {
  if (v == null) return '—'
  const n = v >= 100 ? Math.round(v).toLocaleString() : v >= 10 ? String(Math.round(v)) : String(Math.round(v * 10) / 10)
  return unit ? `${n} ${UNITS[unit] || unit}` : n
}
