<script setup>
import { computed, nextTick, ref, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { api, errorText, me } from '../lib/api'
import { amount, newID, quantity, save, scaled } from '../lib/diary'
import FoodPicker from './FoodPicker.vue'

// A planned meal or a recipe eaten another way than written: say in words what
// was different, or change the ingredients by hand. Only this entry of the
// diary changes, never the recipe.
const open = defineModel({ type: Boolean })
const props = defineProps({
  // An entry as the diary has it, or what one is made from: { date, meal,
  // food, name, amount }.
  entry: { type: Object, default: null },
})
const { mobile } = useDisplay()

const items = ref([])
const servings = ref(1)
const chat = ref([]) // { role, text }
const canChat = ref(true)
const message = ref('')
const busy = ref('') // '' | 'loading' | 'asking'
const problem = ref('')
const changed = ref(false)
const talk = ref(null)

const strip = (list) => list.map(({ key, per_100g, ...i }) => ({ ...i, ...(i.food === 'quick' ? { per_100g } : {}) }))
const keyed = (list) => list.map(i => ({ ...i, key: newID() }))

let asked = 0
watch(open, (v) => {
  asked++
  if (!v || !props.entry) return
  message.value = ''
  chat.value = []
  warmed = false
  start(props.entry.items)
}, { immediate: true })

// From the entry's own ingredients, or the recipe's when there are none.
async function start(from) {
  const n = ++asked
  problem.value = ''
  changed.value = false
  servings.value = props.entry.amount
  items.value = keyed(from || [])
  busy.value = 'loading'
  try {
    take(await api.adjustMeal(me.value.id, body()), n)
  } catch (e) {
    if (n === asked) problem.value = e.response ? errorText(e) : 'No signal, so the ingredients cannot be read.'
  } finally {
    if (n === asked) busy.value = ''
  }
}
const body = () => ({ food: props.entry.food, name: props.entry.name, amount: servings.value, items: strip(items.value) })
function take(got, n) {
  if (n !== asked) return false
  items.value = keyed(got.items)
  servings.value = got.amount
  canChat.value = got.chat
  return true
}
function startOver() { chat.value = []; start(null).then(() => { changed.value = !!props.entry.items }) }

// A small model an admin chose for this is loaded while you type; the usual one
// is loaded anyway.
let warmed = false
function warm() {
  if (warmed || !canChat.value) return
  warmed = true
  api.readyMealChat(me.value.id).catch(() => {})
}

async function send() {
  const text = message.value.trim()
  if (!text || busy.value) return
  const n = ++asked
  const before = chat.value
  problem.value = ''
  busy.value = 'asking'
  chat.value = [...before, { role: 'user', text }]
  message.value = ''
  toEnd()
  try {
    const got = await api.adjustMeal(me.value.id, { ...body(), message: text, conversation: before })
    if (!take(got, n)) return
    chat.value = [...chat.value, { role: 'assistant', text: got.said }]
    changed.value = true
    toEnd()
  } catch (e) {
    if (n !== asked) return
    chat.value = before
    message.value = text
    problem.value = e.response ? errorText(e) : 'No signal. You can still change the ingredients by hand.'
  } finally {
    if (n === asked) busy.value = ''
  }
}
const toEnd = () => nextTick(() => talk.value?.lastElementChild?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }))

// --- by hand ------------------------------------------------------------------
const picking = ref(false)
const editing = ref(null)
const uncounted = (i) => i.state === 'missing' || i.state === 'none'
function edit(i) {
  // One that is not counted has no amount to change: choose what it is.
  editing.value = i && !uncounted(i) ? i : null
  replacing.value = i && uncounted(i) ? i : null
  picking.value = true
}
const replacing = ref(null)
function picked(x) {
  const at = items.value.findIndex(i => i.key === (editing.value || replacing.value)?.key)
  const { state, as, ...was } = at < 0 ? {} : items.value[at]
  const now = editing.value ? { ...items.value[at], ...x } : { ...x, key: was.key || newID() }
  if (at < 0) items.value.push(now)
  else items.value[at] = now
  changed.value = true
}
function drop(i) {
  items.value = items.value.filter(x => x.key !== i.key)
  changed.value = true
}

const note = (i) => {
  if (i.state === 'missing') return 'not counted · tap to choose the food'
  if (i.state === 'none') return 'no amount'
  const many = i.measure === '1 piece' ? `${Math.round(i.amount * 100) / 100} of them` : quantity(i)
  const how = i.measure === 'g' ? `${amount(i.grams)} g` : `${many} · ${amount(i.grams)} g`
  return `${how}${i.as && i.as !== i.name ? ` · ${i.as}` : ''}${i.state === 'guess' ? ' · best guess' : ''}`
}

// A preview; what counts is worked out by the server when it is saved.
const grams = computed(() => items.value.reduce((n, i) => n + (i.grams || 0), 0))
const total = computed(() => {
  const out = {}
  for (const k of ['energy', 'protein', 'carbs', 'fat']) {
    let v = 0
    let least = false
    for (const i of items.value) {
      if (i.state === 'none') continue
      const x = scaled(i.per_100g, i.grams)[k]
      if (x == null || i.partial?.includes(k)) least = true
      v += x || 0
    }
    out[k] = { v, least }
  }
  return out
})

function log() {
  const { facts, waiting, refused, ...was } = props.entry
  save({
    ...was, amount: servings.value, measure: 'servings', grams: grams.value, items: strip(items.value), adjusted: true,
    per_100g: Object.fromEntries(Object.entries(total.value).map(([k, x]) => [k, x.v * 100 / grams.value])),
    partial: Object.keys(total.value).filter(k => total.value[k].least),
  })
  open.value = false
}
</script>

<template>
  <v-dialog v-model="open" :fullscreen="mobile" max-width="560" scrollable>
    <v-card v-if="entry">
      <v-card-title class="d-flex align-center ga-2">
        <span class="text-truncate">{{ entry.name }}</span>
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" aria-label="Close" @click="open = false" />
      </v-card-title>

      <v-card-text class="px-4">
        <div v-if="busy === 'loading' && !items.length" class="text-center py-8"><v-progress-circular indeterminate /></div>
        <template v-if="items.length">
          <div class="d-flex align-center">
            <span class="text-caption text-medium-emphasis">What you ate, {{ quantity({ amount: servings, measure: 'servings' }) }} in all</span>
            <v-spacer />
            <v-btn v-if="changed || entry.items" variant="text" height="44" class="px-1" :disabled="!!busy" @click="startOver">As the recipe</v-btn>
          </div>
          <div v-for="i in items" :key="i.key" class="item">
            <button type="button" class="what" :disabled="!!busy" @click="edit(i)">
              <span class="d-block">{{ i.name }}</span>
              <span class="d-block text-caption" :class="i.state === 'missing' ? 'text-error' : i.state === 'guess' ? 'text-warning' : 'text-medium-emphasis'">{{ note(i) }}</span>
            </button>
            <span class="mono">{{ uncounted(i) ? '—' : amount(scaled(i.per_100g, i.grams).energy) }}</span>
            <v-btn icon="mdi-close" variant="text" size="44" density="comfortable" class="drop" :aria-label="`Leave out ${i.name}`" :disabled="!!busy" @click="drop(i)" />
          </div>
        </template>
        <v-btn v-if="busy !== 'loading'" variant="text" height="44" color="primary" prepend-icon="mdi-plus" class="px-1" :disabled="!!busy" @click="edit(null)">Add ingredient</v-btn>

        <div v-if="chat.length" ref="talk" class="mt-2" aria-live="polite">
          <div v-for="(m, n) in chat" :key="n" class="said text-body-2" :class="m.role">{{ m.text }}</div>
          <div v-if="busy === 'asking'" class="said assistant"><v-progress-circular indeterminate size="16" width="2" aria-label="Reading what you wrote" /></div>
        </div>
      </v-card-text>

      <v-divider />
      <div class="px-4 pt-3 pb-4">
        <v-alert v-if="problem" type="info" variant="tonal" density="compact" class="mb-3">{{ problem }}</v-alert>
        <div v-if="canChat" class="d-flex align-end ga-2 mb-3">
          <v-textarea
            v-model="message" label="What was different?" placeholder="2 tortillas, no pico de gallo" rows="1" max-rows="4" auto-grow
            maxlength="1000" variant="outlined" density="comfortable" hide-details enterkeyhint="send" :disabled="!!busy || !items.length"
            @focus="warm" @keydown.enter.exact.prevent="send"
          />
          <v-btn icon="mdi-send" color="primary" variant="flat" size="48" aria-label="Send" :loading="busy === 'asking'" :disabled="!message.trim() || !items.length" @click="send" />
        </div>
        <div v-else class="text-caption text-medium-emphasis mb-3">Tap an ingredient to change it. With a model connected you could say it in words.</div>
        <div class="d-flex align-center ga-3">
          <div class="flex-grow-1">
            <div class="text-h6 mono">{{ total.energy.least ? '≥ ' : '' }}{{ amount(total.energy.v) }}<span class="text-body-2"> kcal</span></div>
            <div class="text-caption text-medium-emphasis">
              {{ amount(total.protein.v) }} g protein · {{ amount(total.carbs.v) }} g carbs · {{ amount(total.fat.v) }} g fat
            </div>
          </div>
          <v-btn color="primary" variant="flat" height="48" :disabled="!!busy || !(grams > 0)" @click="log">{{ entry.id ? 'Save' : 'I ate this' }}</v-btn>
        </div>
      </div>
    </v-card>
    <FoodPicker
      v-model="picking" ingredient :title="replacing ? `What is “${replacing.name}”?` : 'Add ingredient'" :start="replacing?.name || ''"
      :entry="editing" @pick="picked" @remove="drop"
    />
  </v-dialog>
</template>

<style scoped>
.item { display: flex; align-items: center; gap: 8px; min-height: 48px; border-bottom: 1px solid rgba(255, 255, 255, .07); }
.what { flex: 1; min-width: 0; min-height: 48px; padding: 6px 0; text-align: left; overflow-wrap: anywhere; color: inherit; }
.drop { margin-right: -10px; }
.said { width: fit-content; max-width: 88%; margin-top: 8px; padding: 8px 12px; border-radius: 12px; background: rgba(255, 255, 255, .06); overflow-wrap: anywhere; }
.said.user { margin-left: auto; background: rgba(var(--v-theme-primary), .18); }
</style>
