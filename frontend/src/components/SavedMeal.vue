<script setup>
import { computed, ref, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { api, errorText } from '../lib/api'
import { amount, mealDraft, newID, quantity, scaled } from '../lib/diary'
import FoodPicker from './FoodPicker.vue'

// A meal put together once from its ingredients, to log again and again. What
// is typed stays on the phone until it is saved or thrown away.
const open = defineModel({ type: Boolean })
const props = defineProps({
  food: { type: String, default: '' }, // the saved meal to change; '' for a new one
  name: { type: String, default: '' }, // to start a new one with
})
const emit = defineEmits(['saved', 'deleted'])
const { mobile } = useDisplay()

const meal = ref(null) // { from, id, mine, name, servings, items }
const resumed = ref(false)
const busy = ref(false)
const problem = ref('')
const sure = ref(false) // asked before deleting

watch(open, (v) => {
  if (!v) return
  problem.value = ''
  sure.value = false
  const kept = mealDraft.read()
  resumed.value = kept?.from === props.food
  if (resumed.value) meal.value = kept
  else start()
}, { immediate: true })

async function start() {
  resumed.value = false
  problem.value = ''
  meal.value = null
  const from = props.food
  if (!from) { meal.value = { from, id: newID(), mine: true, name: props.name, servings: 1, items: [] }; return }
  busy.value = true
  try {
    const m = await api.savedMeal(from)
    if (from !== props.food) return
    // Someone else's becomes a meal of your own.
    meal.value = { from, id: m.mine ? from.split(':')[2] : newID(), mine: m.mine, name: m.name, servings: m.servings,
      items: m.items.map(i => ({ ...i, key: newID() })) }
  } catch (e) {
    problem.value = e.response ? errorText(e) : 'No signal, so this meal cannot be opened.'
  } finally {
    busy.value = false
  }
}
function changed() { mealDraft.write(meal.value) }
function startOver() { mealDraft.write(null); start() }

// --- ingredients ------------------------------------------------------------
const picking = ref(false)
const editing = ref(null)
function add() { editing.value = null; picking.value = true }
function edit(i) { editing.value = i; picking.value = true }
function picked(x) {
  if (editing.value) Object.assign(meal.value.items.find(i => i.key === editing.value.key), x)
  else meal.value.items.push({ ...x, key: newID() })
  changed()
}
function drop(x) {
  meal.value.items = meal.value.items.filter(i => i.key !== x.key)
  changed()
}

// A preview; what counts is worked out by the server when it is saved.
const servings = computed(() => Number(meal.value?.servings) || 0)
const each = computed(() => {
  const out = {}
  for (const k of ['energy', 'protein', 'carbs', 'fat']) {
    let v = 0
    let least = false
    for (const i of meal.value?.items || []) {
      const x = scaled(i.per_100g, i.grams)[k]
      if (x == null || i.partial?.includes(k)) least = true
      v += x || 0
    }
    out[k] = { v: servings.value > 0 ? v / servings.value : 0, least }
  }
  return out
})

async function save() {
  busy.value = true
  problem.value = ''
  const m = meal.value
  try {
    const hit = await api.saveMeal(m.id, {
      name: m.name.trim(), servings: servings.value,
      items: m.items.map(({ food, name, amount, measure, grams, per_100g }) =>
        ({ food, name, amount, measure, grams, ...(food === 'quick' ? { per_100g } : {}) })),
    })
    mealDraft.write(null)
    emit('saved', hit)
    open.value = false
  } catch (e) {
    problem.value = e.response ? errorText(e) : 'No signal. What you entered is kept on this phone: save it once there is.'
  } finally {
    busy.value = false
  }
}
async function erase() {
  if (!sure.value) { sure.value = true; return }
  busy.value = true
  try {
    await api.deleteFood(meal.value.id)
    mealDraft.write(null)
    emit('deleted')
    open.value = false
  } catch (e) {
    problem.value = e.response ? errorText(e) : 'No signal, so it cannot be deleted now.'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <v-dialog v-model="open" :fullscreen="mobile" max-width="560" scrollable>
    <v-card>
      <v-card-title class="d-flex align-center ga-2">
        <span class="text-truncate">{{ !food ? 'New meal' : meal && !meal.mine ? 'Your own copy' : 'Change meal' }}</span>
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" aria-label="Close meal" @click="open = false" />
      </v-card-title>

      <v-card-text class="px-4">
        <v-alert v-if="problem" type="info" variant="tonal" density="compact" class="mb-3">{{ problem }}</v-alert>
        <v-alert v-if="resumed" type="info" variant="tonal" density="compact" class="mb-3">
          You had not saved this yet.
          <template #append><v-btn variant="text" height="44" @click="startOver">Start over</v-btn></template>
        </v-alert>
        <div v-if="!meal && busy" class="text-center py-8"><v-progress-circular indeterminate /></div>

        <template v-if="meal">
          <v-text-field v-model="meal.name" label="Name" placeholder="Protein smoothie" maxlength="100" variant="outlined" density="comfortable" @update:model-value="changed" />
          <v-text-field
            v-model="meal.servings" label="It makes" suffix="servings" type="number" inputmode="decimal" min="0" step="any"
            variant="outlined" density="comfortable" hide-details class="mb-3" @update:model-value="changed"
          />
          <div class="text-subtitle-2">Ingredients</div>
          <button v-for="i in meal.items" :key="i.key" type="button" class="item" @click="edit(i)">
            <span class="what">
              <span class="d-block">{{ i.name }}</span>
              <span class="d-block text-caption text-medium-emphasis">{{ quantity(i) }}</span>
            </span>
            <span class="mono">{{ amount(scaled(i.per_100g, i.grams).energy) }}</span>
          </button>
          <div v-if="!meal.items.length" class="text-body-2 text-medium-emphasis py-2">Add what goes in it, each with its amount.</div>
          <v-btn variant="text" height="44" color="primary" prepend-icon="mdi-plus" class="px-1" @click="add">Add ingredient</v-btn>

          <div v-if="meal.items.length" class="mt-3">
            <div class="text-caption text-medium-emphasis mb-1">In one serving</div>
            <div class="d-flex justify-space-between text-center">
              <div v-for="[k, name, unit] in [['energy', 'Energy', 'kcal'], ['protein', 'Protein', 'g'], ['carbs', 'Carbs', 'g'], ['fat', 'Fat', 'g']]" :key="k">
                <div class="text-h6 mono">{{ each[k].least ? '≥ ' : '' }}{{ amount(each[k].v) }}</div>
                <div class="text-caption text-medium-emphasis">{{ name }}, {{ unit }}</div>
              </div>
            </div>
          </div>
        </template>
      </v-card-text>

      <v-card-actions v-if="meal" class="px-4 pb-4">
        <v-btn v-if="food && meal.mine" color="error" variant="text" height="48" :disabled="busy" @click="erase">{{ sure ? 'Really delete?' : 'Delete' }}</v-btn>
        <v-spacer />
        <v-btn color="primary" variant="flat" height="48" :loading="busy" :disabled="!meal.name?.trim() || !(servings > 0) || !meal.items.length" @click="save">Save meal</v-btn>
      </v-card-actions>
    </v-card>
    <FoodPicker v-model="picking" ingredient title="Add ingredient" :entry="editing" @pick="picked" @remove="drop" />
  </v-dialog>
</template>

<style scoped>
.item {
  display: flex; align-items: center; gap: 12px; width: 100%; min-height: 48px; padding: 6px 4px; text-align: left;
  border-bottom: 1px solid rgba(255, 255, 255, .07); color: inherit;
}
.what { flex: 1; min-width: 0; overflow-wrap: anywhere; }
</style>
