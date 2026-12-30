<script setup>
import { computed, ref, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { api, errorText } from '../lib/api'
import { amount, newID, recentFoods, scaled } from '../lib/diary'
import BarcodeScanner from './BarcodeScanner.vue'

// Finds a food and how much of it: a search, the foods eaten lately, a barcode,
// a label typed in, or just the calories. Emits what an entry needs.
//
// With `foodOnly` it stops at the food: that is for saying what an ingredient
// of a recipe is.
const open = defineModel({ type: Boolean })
const props = defineProps({
  title: { type: String, default: 'Add food' },
  foodOnly: Boolean,
  // An entry to change the amount of, rather than a new one.
  entry: { type: Object, default: null },
  start: { type: String, default: '' }, // a first search
})
const emit = defineEmits(['pick', 'remove'])
const { mobile } = useDisplay()

const step = ref('search') // search | scan | label | quick | amount
const q = ref('')
const foods = ref([])
const recent = ref(true)
const busy = ref(false)
const problem = ref('')
const food = ref(null)

watch(open, (v) => {
  if (!v) { step.value = 'closed'; return } // also stops the camera
  problem.value = ''
  foods.value = []
  q.value = props.start
  if (props.entry) editAmount(props.entry)
  else { step.value = 'search'; search() }
}, { immediate: true })

let timer = null
let asked = 0
watch(q, () => { clearTimeout(timer); timer = setTimeout(search, 250) })

async function search() {
  clearTimeout(timer)
  const n = ++asked
  const text = q.value?.trim() || ''
  busy.value = true
  try {
    const got = text ? await api.searchFoods(text) : await recentFoods()
    if (n !== asked) return
    foods.value = got
    recent.value = !text
    problem.value = ''
  } catch (e) {
    if (n !== asked) return
    foods.value = []
    problem.value = e.response ? errorText(e) : 'No signal. Clear the search for foods you ate lately, or use Quick add.'
  } finally {
    if (n === asked) busy.value = false
  }
}

function choose(f) {
  problem.value = ''
  if (props.foodOnly) return done({ food: f.food, name: f.name })
  food.value = f
  const m = measures(f)
  measure.value = m.find(x => x.label === f.last?.measure) || (f.portions?.length ? m[1] : m[0])
  count.value = f.last && measure.value.label === f.last.measure ? f.last.amount : measure.value.label === 'g' ? 100 : 1
  step.value = 'amount'
}

// --- how much -------------------------------------------------------------
const count = ref(1)
const measure = ref({ label: 'g', grams: 1 })
const measures = (f) => [{ label: 'g', grams: 1 }, { label: 'oz', grams: 28.3495 }].concat(f?.portions || [])
  .sort((a, b) => (a.label === 'g' ? -2 : a.label === 'oz' ? 1 : 0) - (b.label === 'g' ? -2 : b.label === 'oz' ? 1 : 0))
const isMeal = computed(() => food.value?.food?.startsWith('meal:'))
const grams = computed(() => (Number(count.value) || 0) * measure.value.grams)
const preview = computed(() => scaled(food.value?.per_100g, grams.value))

function editAmount(e) {
  const per = e.amount > 0 ? e.grams / e.amount : 1
  const now = { label: e.measure || 'g', grams: per }
  food.value = { food: e.food, name: e.name, per_100g: e.per_100g, portions: ['g', 'oz'].includes(now.label) ? [] : [now] }
  measure.value = now
  count.value = Math.round(e.amount * 100) / 100
  step.value = 'amount'
}
function setMeasure(m) {
  // Keep the weight when changing to grams, else start from one.
  count.value = m.label === 'g' ? Math.round(grams.value) || 100 : 1
  measure.value = m
}
function addAmount() {
  if (!(grams.value > 0)) return
  done({ food: food.value.food, name: food.value.name, amount: Number(count.value), measure: measure.value.label,
    grams: grams.value, per_100g: food.value.per_100g })
}

// --- barcodes and labels ----------------------------------------------------
const FIELDS = [
  ['energy', 'Calories', 'kcal'], ['fat', 'Total fat', 'g'], ['saturated', 'Saturated fat', 'g'], ['trans', 'Trans fat', 'g'],
  ['cholesterol', 'Cholesterol', 'mg'], ['sodium', 'Sodium', 'mg'], ['carbs', 'Carbohydrate', 'g'], ['fiber', 'Fiber', 'g'],
  ['sugar', 'Total sugars', 'g'], ['added_sugar', 'Added sugars', 'g'], ['protein', 'Protein', 'g'],
  ['vitamin_d', 'Vitamin D', 'µg'], ['calcium', 'Calcium', 'mg'], ['iron', 'Iron', 'mg'], ['potassium', 'Potassium', 'mg'],
]
const label = ref(null)
const source = ref('')

function newLabel(from = {}) {
  source.value = ''
  label.value = { id: newID(), name: '', brand: '', barcode: '', serving: '', grams: null, ...from, facts: { ...from.facts } }
  problem.value = ''
  step.value = 'label'
}
async function scanned(code) {
  busy.value = true
  problem.value = ''
  step.value = 'looking'
  try {
    const got = await api.barcode(code)
    if (step.value !== 'looking') return
    if (got.food) return choose(got.food)
    newLabel(got.label || { barcode: code })
    if (got.label) source.value = got.source
    else problem.value = 'Nobody has listed this product yet. Fill it in from the label and it is there next time.'
  } catch (e) {
    if (step.value !== 'looking') return
    newLabel({ barcode: code })
    problem.value = errorText(e)
  } finally {
    busy.value = false
  }
}
const numbers = (o) => Object.fromEntries(Object.entries(o).filter(([, v]) => v !== '' && v != null).map(([k, v]) => [k, Number(v)]))
async function saveLabel() {
  busy.value = true
  problem.value = ''
  try {
    const { id, ...f } = label.value
    choose(await api.saveFood(id, { ...f, grams: Number(f.grams), facts: numbers(f.facts) }))
  } catch (e) {
    problem.value = errorText(e)
  } finally {
    busy.value = false
  }
}

// --- just the figures ---------------------------------------------------------
const quick = ref({})
function addQuick() {
  const { name, ...facts } = quick.value
  done({ food: 'quick', name: name?.trim() || 'Quick add', amount: 1, measure: 'serving', grams: 100, per_100g: numbers(facts) })
}
function startQuick() { quick.value = { name: q.value || '' }; problem.value = ''; step.value = 'quick' }

function done(x) {
  emit('pick', x)
  open.value = false
}
const back = () => { problem.value = ''; if (props.entry) open.value = false; else { step.value = 'search'; search() } }
</script>

<template>
  <v-dialog v-model="open" :fullscreen="mobile" max-width="560" scrollable>
    <v-card>
      <v-card-title class="d-flex align-center ga-2">
        <v-btn v-if="step !== 'search' && !entry" icon="mdi-arrow-left" variant="text" aria-label="Back" @click="back" />
        <span class="text-truncate">{{ entry ? 'Change amount' : title }}</span>
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" aria-label="Close" @click="open = false" />
      </v-card-title>

      <v-card-text class="px-4">
        <v-alert v-if="problem" type="info" variant="tonal" density="compact" class="mb-3">{{ problem }}</v-alert>

        <template v-if="step === 'search'">
          <v-text-field
            v-model="q" label="Search foods" prepend-inner-icon="mdi-magnify" variant="outlined"
            clearable hide-details autocomplete="off" :loading="busy" class="mb-3"
          />
          <div class="d-flex flex-wrap ga-2 mb-3">
            <v-btn height="44" variant="tonal" prepend-icon="mdi-barcode-scan" @click="step = 'scan'">Scan</v-btn>
            <v-btn height="44" variant="tonal" prepend-icon="mdi-label-outline" @click="newLabel({ name: q || '' })">From a label</v-btn>
            <v-btn v-if="!foodOnly" height="44" variant="tonal" prepend-icon="mdi-lightning-bolt-outline" @click="startQuick">Quick add</v-btn>
          </div>
          <div v-if="recent && foods.length" class="text-caption text-medium-emphasis">Eaten lately</div>
          <v-list lines="two" class="bg-transparent">
            <v-list-item v-for="f in foods" :key="f.food" class="px-1" min-height="52" @click="choose(f)">
              <v-list-item-title class="wrap">{{ f.name }}</v-list-item-title>
              <v-list-item-subtitle>
                {{ amount(f.per_100g.energy) }} kcal in 100 g<template v-if="f.brand"> · {{ f.brand }}</template>
                <template v-if="f.food.startsWith('food:')"> · {{ f.mine ? 'yours' : 'household' }}</template>
              </v-list-item-subtitle>
            </v-list-item>
          </v-list>
          <div v-if="!busy && !foods.length && !problem" class="text-body-2 text-medium-emphasis py-4">
            {{ recent ? 'Search for a food, or scan its barcode. What you eat often will show up here.' : 'Nothing found. Try fewer words, or enter it from its label.' }}
          </div>
        </template>

        <BarcodeScanner v-else-if="step === 'scan'" @code="scanned" />
        <div v-else-if="step === 'looking'" class="text-center py-8"><v-progress-circular indeterminate /></div>

        <template v-else-if="step === 'label'">
          <div v-if="source" class="text-body-2 text-medium-emphasis mb-3">
            From {{ source }}, where anyone can edit. Check it against the packet.
          </div>
          <v-text-field v-model="label.name" label="Name" variant="outlined" density="comfortable" />
          <v-text-field v-model="label.brand" label="Brand (optional)" variant="outlined" density="comfortable" />
          <v-row dense>
            <v-col cols="6"><v-text-field v-model="label.serving" label="Serving" placeholder="1 bar" variant="outlined" density="comfortable" /></v-col>
            <v-col cols="6"><v-text-field v-model="label.grams" label="It weighs" suffix="g" type="number" inputmode="decimal" min="0" step="any" variant="outlined" density="comfortable" /></v-col>
          </v-row>
          <div class="text-caption text-medium-emphasis mb-2">In one serving. Leave empty what the label does not say.</div>
          <v-row dense>
            <v-col v-for="[k, name, unit] in FIELDS" :key="k" cols="6">
              <v-text-field v-model="label.facts[k]" :label="name" :suffix="unit" type="number" inputmode="decimal" min="0" step="any" variant="outlined" density="comfortable" hide-details />
            </v-col>
          </v-row>
        </template>

        <template v-else-if="step === 'quick'">
          <v-text-field v-model="quick.name" label="What was it? (optional)" variant="outlined" density="comfortable" />
          <v-row dense>
            <v-col v-for="[k, name, unit] in [['energy', 'Calories', 'kcal'], ['protein', 'Protein', 'g'], ['carbs', 'Carbohydrate', 'g'], ['fat', 'Fat', 'g']]" :key="k" cols="6">
              <v-text-field v-model="quick[k]" :label="name" :suffix="unit" type="number" inputmode="decimal" min="0" step="any" variant="outlined" density="comfortable" />
            </v-col>
          </v-row>
        </template>

        <template v-else-if="step === 'amount' && food">
          <div class="text-body-1 mb-3">{{ food.name }}</div>
          <v-text-field
            v-model="count" :label="isMeal ? 'Servings' : 'Amount'" type="number" inputmode="decimal" min="0" step="any"
            variant="outlined" hide-details class="mb-3" @keyup.enter="addAmount"
          />
          <div v-if="!isMeal" class="d-flex flex-wrap ga-2 mb-4">
            <v-btn
              v-for="m in measures(food)" :key="m.label" min-height="44" class="measure" size="small"
              :variant="m.label === measure.label ? 'flat' : 'tonal'" :color="m.label === measure.label ? 'primary' : undefined"
              @click="setMeasure(m)"
            >{{ m.label }}</v-btn>
          </div>
          <div class="d-flex justify-space-between text-center">
            <div v-for="[k, name, unit] in [['energy', 'Energy', 'kcal'], ['protein', 'Protein', 'g'], ['carbs', 'Carbs', 'g'], ['fat', 'Fat', 'g']]" :key="k">
              <div class="text-h6 mono">{{ amount(preview[k]) }}</div>
              <div class="text-caption text-medium-emphasis">{{ name }}, {{ unit }}</div>
            </div>
          </div>
          <div class="text-caption text-medium-emphasis mt-2">{{ amount(grams) }} g</div>
        </template>
      </v-card-text>

      <v-card-actions v-if="['label', 'quick', 'amount'].includes(step)" class="px-4 pb-4">
        <v-btn v-if="entry" color="error" variant="text" height="48" @click="emit('remove', entry); open = false">Delete</v-btn>
        <v-spacer />
        <v-btn v-if="step === 'label'" color="primary" variant="flat" height="48" :loading="busy" :disabled="!label.name || !(label.grams > 0) || label.facts.energy == null || label.facts.energy === ''" @click="saveLabel">Save food</v-btn>
        <v-btn v-else-if="step === 'quick'" color="primary" variant="flat" height="48" :disabled="!(Number(quick.energy) >= 0) || quick.energy === '' || quick.energy == null" @click="addQuick">Add</v-btn>
        <v-btn v-else color="primary" variant="flat" height="48" :disabled="!(grams > 0)" @click="addAmount">{{ entry ? 'Save' : 'Add' }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.wrap { white-space: normal; }
/* USDA's household measures can be long. */
.measure { height: auto !important; max-width: 100%; text-transform: none; }
.measure :deep(.v-btn__content) { white-space: normal; padding: 6px 0; }
</style>
