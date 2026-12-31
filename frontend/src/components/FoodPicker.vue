<script setup>
import { computed, ref, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { api, errorText } from '../lib/api'
import { amount, newID, perServing, recentFoods, scaled } from '../lib/diary'
import BarcodeScanner from './BarcodeScanner.vue'
import RecipeLines from './RecipeLines.vue'
import SavedMeal from './SavedMeal.vue'

// Finds a food and how much of it: a search, saved meals, the household's
// recipes, the foods eaten lately, a barcode, a label typed in, or just the
// calories. Emits what an entry needs.
//
// With `foodOnly` it stops at the food: that is for saying what an ingredient
// of a recipe is.
const open = defineModel({ type: Boolean })
const props = defineProps({
  title: { type: String, default: 'Add food' },
  foodOnly: Boolean,
  ingredient: Boolean, // for a saved meal, so not the place to start another
  // An entry to change the amount of, rather than a new one.
  entry: { type: Object, default: null },
  start: { type: String, default: '' }, // a first search
})
const emit = defineEmits(['pick', 'remove', 'adjust'])
const { mobile } = useDisplay()

const step = ref('search') // search | scan | label | quick | amount
const q = ref('')
const foods = ref([])
const recent = ref(true)
const busy = ref(false)
const problem = ref('')
const food = ref(null)
const recipes = ref([])
const recipeProblem = ref('')
const recipesBusy = ref(false)
const all = ref({}) // the sections shown in full

watch(open, (v) => {
  if (!v) { step.value = 'closed'; return } // also stops the camera
  problem.value = ''
  foods.value = []
  recipes.value = []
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
  all.value = {}
  findRecipes(text, n)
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

// Apart from the foods, which must not wait for the meal planner.
async function findRecipes(text, n) {
  recipeProblem.value = ''
  recipesBusy.value = false
  if (!text || props.foodOnly) { recipes.value = []; return }
  recipesBusy.value = true
  try {
    const got = await api.findRecipes(text)
    if (n !== asked) return
    recipes.value = got.recipes
    recipeProblem.value = got.error || ''
  } catch {
    if (n === asked) recipes.value = [] // no signal: the foods say so
  } finally {
    if (n === asked) recipesBusy.value = false
  }
}

const sections = computed(() => {
  const list = props.foodOnly ? foods.value.filter(f => !perServing(f.food)) : foods.value
  const own = (f) => recent.value ? f.saved && f.mine : f.food.startsWith('food:')
  return [
    { key: 'own', title: recent.value ? 'Your saved meals' : 'Yours and the household’s', items: list.filter(own), few: 5 },
    { key: 'recipes', title: 'Recipes', items: recipes.value, few: 3 },
    { key: 'foods', title: recent.value ? 'Eaten lately' : 'Foods', items: list.filter(f => !own(f)), few: 100 },
  ].filter(s => s.items.length).map(s => ({ ...s, shown: all.value[s.key] ? s.items : s.items.slice(0, s.few) }))
})
const atLeast = (f, k) => f.partial?.includes(k) ? '≥ ' : ''
const each = (f) => scaled(f.per_100g, f.portions[0].grams).energy
const about = (f) => {
  const recipe = f.food.startsWith('recipe:')
  if (!f.per_100g) return f.servings ? `Serves ${f.servings}` : 'Recipe'
  const parts = [recipe || f.saved ? `${atLeast(f, 'energy')}${amount(each(f))} kcal a serving` : `${amount(f.per_100g.energy)} kcal in 100 g`]
  if (f.brand) parts.push(f.brand)
  if (recipe) parts.push('recipe')
  else if (f.food.startsWith('food:')) parts.push(f.mine ? 'yours' : 'household')
  return parts.join(' · ')
}

// --- a recipe -----------------------------------------------------------------
const lines = ref(false)
async function chooseRecipe(f) {
  problem.value = ''
  lines.value = false
  step.value = 'looking'
  let got = f
  try {
    const r = await api.recipeFood(f.food)
    got = { ...f, ...r, portions: [{ label: 'servings', grams: r.serving_grams }] }
  } catch (e) {
    if (step.value !== 'looking') return
    // One eaten lately is known well enough to log.
    if (!f.per_100g) {
      step.value = 'search'
      problem.value = e.response ? errorText(e) : 'No signal, so this recipe cannot be read.'
      return
    }
  }
  if (step.value === 'looking') choose(got)
}
async function recipeCorrected() {
  const n = count.value
  await chooseRecipe(food.value)
  count.value = n
  lines.value = true
}

// --- a saved meal ---------------------------------------------------------------
const building = ref(false)
const changing = ref('') // the meal to change, '' for a new one
function build(which = '') { changing.value = which; building.value = true }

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
const isMeal = computed(() => perServing(food.value?.food))
const grams = computed(() => (Number(count.value) || 0) * measure.value.grams)
const preview = computed(() => scaled(food.value?.per_100g, grams.value))

function editAmount(e) {
  const per = e.amount > 0 ? e.grams / e.amount : 1
  const now = { label: e.measure || 'g', grams: per }
  food.value = { food: e.food, name: e.name, per_100g: e.per_100g, partial: e.partial, portions: ['g', 'oz'].includes(now.label) ? [] : [now] }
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
    grams: grams.value, per_100g: food.value.per_100g, partial: food.value.partial })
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
            v-model="q" :label="foodOnly ? 'Search foods' : 'Search foods and recipes'" prepend-inner-icon="mdi-magnify" variant="outlined"
            clearable hide-details autocomplete="off" :loading="busy" class="mb-3"
          />
          <div class="d-flex flex-wrap ga-2 mb-3">
            <v-btn height="44" variant="tonal" prepend-icon="mdi-barcode-scan" @click="step = 'scan'">Scan</v-btn>
            <v-btn height="44" variant="tonal" prepend-icon="mdi-label-outline" @click="newLabel({ name: q || '' })">From a label</v-btn>
            <v-btn v-if="!foodOnly" height="44" variant="tonal" prepend-icon="mdi-lightning-bolt-outline" @click="startQuick">Quick add</v-btn>
            <v-btn v-if="!foodOnly && !ingredient" height="44" variant="tonal" prepend-icon="mdi-blender-outline" @click="build()">New meal</v-btn>
          </div>
          <div v-if="recipeProblem" class="text-caption text-medium-emphasis mb-2">{{ recipeProblem }}.</div>
          <template v-for="s in sections" :key="s.key">
            <div v-if="recent || sections.length > 1" class="text-caption text-medium-emphasis">{{ s.title }}</div>
            <v-list lines="two" class="bg-transparent">
              <v-list-item v-for="f in s.shown" :key="f.food" class="px-1" min-height="52" @click="f.food.startsWith('recipe:') ? chooseRecipe(f) : choose(f)">
                <v-list-item-title class="wrap">{{ f.name }}</v-list-item-title>
                <v-list-item-subtitle>{{ about(f) }}</v-list-item-subtitle>
              </v-list-item>
            </v-list>
            <v-btn v-if="s.shown.length < s.items.length" variant="text" height="44" class="px-1 mb-2" @click="all = { ...all, [s.key]: true }">All {{ s.items.length }}</v-btn>
          </template>
          <div v-if="!busy && !recipesBusy && !sections.length && !problem" class="text-body-2 text-medium-emphasis py-4">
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
          <div v-if="food.servings_guessed" class="text-caption text-warning mb-3">
            The recipe does not say how many it serves; this takes {{ food.servings }}.
          </div>
          <div v-if="food.lines && !(food.serving_grams > 0)" class="text-body-2 text-warning mb-3">
            None of its ingredients could be worked out. Say what they are below.
          </div>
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
              <div class="text-h6 mono">{{ atLeast(food, k) }}{{ amount(preview[k]) }}</div>
              <div class="text-caption text-medium-emphasis">{{ name }}, {{ unit }}</div>
            </div>
          </div>
          <div class="text-caption text-medium-emphasis mt-2">{{ amount(grams) }} g</div>
          <template v-if="food.lines">
            <v-btn variant="text" height="44" class="px-1 mt-1" :append-icon="lines ? 'mdi-chevron-up' : 'mdi-chevron-down'" @click="lines = !lines">
              Ingredients<template v-if="food.lines.some(l => l.state === 'missing')">, {{ food.lines.filter(l => l.state === 'missing').length }} not counted</template>
            </v-btn>
            <RecipeLines v-if="lines" :lines="food.lines" @changed="recipeCorrected" />
          </template>
          <v-btn
            v-if="entry && isMeal && !ingredient" variant="text" height="44" class="px-1 mt-1" prepend-icon="mdi-message-text-outline"
            @click="emit('adjust', entry); open = false"
          >Ate it differently</v-btn>
          <v-btn v-if="food.saved && !ingredient" variant="text" height="44" class="px-1 mt-1" prepend-icon="mdi-pencil-outline" @click="build(food.food)">
            {{ food.mine ? 'Change this meal' : 'Make my own copy' }}
          </v-btn>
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
    <SavedMeal v-if="!foodOnly && !ingredient" v-model="building" :food="changing" :name="changing ? '' : q || ''" @saved="choose" @deleted="back" />
  </v-dialog>
</template>

<style scoped>
.wrap { white-space: normal; }
/* USDA's household measures can be long. */
.measure { height: auto !important; max-width: 100%; text-transform: none; }
.measure :deep(.v-btn__content) { white-space: normal; padding: 6px 0; }
</style>
