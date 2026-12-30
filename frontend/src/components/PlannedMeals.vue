<script setup>
import { ref, watch } from 'vue'
import { api, errorText, me } from '../lib/api'
import { amount, save, sent, waiting } from '../lib/diary'
import FoodPicker from './FoodPicker.vue'

// Lunch and dinner from the meal planner, waiting for "yes, I ate that, this
// much". Nothing counts before that.
const props = defineProps({ date: { type: String, required: true } })
const emit = defineEmits(['changed'])

const data = ref(null)
const servings = ref({})
const shown = ref(null) // the meal whose ingredients are open
const problem = ref('')

async function load() {
  const date = props.date
  try {
    const got = await api.plannedMeals(me.value.id, date)
    if (date !== props.date) return
    data.value = got
    for (const m of got.meals) servings.value[m.food] ??= 1
  } catch { /* no signal: the diary itself says so */ }
}
watch(() => props.date, () => { data.value = null; shown.value = null; load() }, { immediate: true })
watch(sent, load)

// An answer given here counts before the server has it.
const answer = (m) => Object.values(waiting.value).find(e => e.food === m.food && !e.refused)
const open = (m) => !m.entry && !answer(m)
const skipped = (m) => answer(m)?.skipped ?? m.skipped

const entryOf = (m) => ({ date: props.date, meal: m.type, food: m.food, name: m.name, measure: 'servings' })
const eat = (m) => save({ ...entryOf(m), amount: servings.value[m.food] })
const skip = (m) => save({ ...entryOf(m), amount: 0, skipped: true })

function step(m, by) {
  servings.value[m.food] = Math.min(20, Math.max(0.25, Math.round((servings.value[m.food] + by) * 4) / 4))
}

// --- correcting an ingredient --------------------------------------------------
const fixing = ref(null) // { line, grams }
const picking = ref(false)
const saving = ref(false)
const STATES = {
  sure: { icon: 'mdi-check', color: 'success', text: '' },
  guess: { icon: 'mdi-help', color: 'warning', text: 'best guess' },
  missing: { icon: 'mdi-alert-outline', color: 'error', text: 'not counted' },
  none: { icon: 'mdi-minus', color: undefined, text: 'left out' },
}

async function correct(change) {
  const l = fixing.value.line
  saving.value = true
  problem.value = ''
  try {
    const g = Number(fixing.value.grams)
    // A weight is kept per piece, or per ml, so it holds for other recipes.
    const grams = l.per && l.per !== 'g' && l.n > 0 && g > 0 ? { [l.per]: g / l.n } : undefined
    // The food as it is understood now goes along, or a weight alone would
    // undo an earlier correction of the food.
    await api.saveFoodMatch({ key: l.key, food: l.state === 'missing' && !l.food ? '' : l.food, grams, ...change })
    fixing.value = null
    await load()
    emit('changed')
  } catch (e) {
    problem.value = errorText(e)
  } finally {
    saving.value = false
  }
}
function fix(l) {
  if (!l.key) return
  problem.value = ''
  fixing.value = { line: l, grams: l.grams ? Math.round(l.grams) : null }
}
// Another food weighs something else, so the weight shown for the old one is
// kept only if it was typed in.
function another(f) {
  const { line, grams } = fixing.value
  const typed = Number(grams) > 0 && Number(grams) !== Math.round(line.grams)
  correct(typed ? { food: f.food } : { food: f.food, grams: undefined })
}
</script>

<template>
  <div v-if="data?.connected">
    <v-alert v-if="data.error" type="info" variant="tonal" density="compact" class="mb-3">
      {{ data.error }}, so planned meals are not shown. You can log everything else.
    </v-alert>
    <template v-for="m in data.meals" :key="m.food">
      <v-card v-if="open(m)" class="mb-3">
        <v-card-text>
          <div class="text-caption text-medium-emphasis">
            Planned {{ m.type }}<template v-if="m.leftovers"> · leftovers</template>
          </div>
          <div class="text-h6 mb-1">{{ m.name }}</div>
          <template v-if="m.serving_grams > 0">
            <div class="text-body-2 mono">
              {{ m.partial.includes('energy') ? 'At least ' : '' }}{{ amount(m.facts.energy) }} kcal · {{ amount(m.facts.protein) }} g protein ·
              {{ amount(m.facts.carbs) }} g carbs · {{ amount(m.facts.fat) }} g fat a serving
            </div>
            <div v-if="m.servings_guessed" class="text-caption text-warning">
              The recipe does not say how many it serves; this takes {{ m.servings }}.
            </div>
          </template>
          <div v-else class="text-body-2 text-warning">None of its ingredients could be worked out. Open them to say what they are.</div>

          <div class="d-flex flex-wrap align-center ga-2 mt-3">
            <template v-if="m.serving_grams > 0">
              <div class="d-flex align-center">
                <v-btn icon="mdi-minus" variant="tonal" size="44" aria-label="Less" @click="step(m, -0.25)" />
                <span class="mono text-h6 text-center count">{{ servings[m.food] }}</span>
                <v-btn icon="mdi-plus" variant="tonal" size="44" aria-label="More" @click="step(m, 0.25)" />
              </div>
              <v-btn color="primary" variant="flat" height="44" @click="eat(m)">I ate this</v-btn>
            </template>
            <v-btn variant="text" height="44" class="px-1" @click="skip(m)">Did not eat it</v-btn>
          </div>
          <v-btn
            variant="text" height="44" class="px-1 mt-1" :append-icon="shown === m.food ? 'mdi-chevron-up' : 'mdi-chevron-down'"
            @click="shown = shown === m.food ? null : m.food"
          >
            Ingredients<template v-if="m.lines.some(l => l.state === 'missing')">, {{ m.lines.filter(l => l.state === 'missing').length }} not counted</template>
          </v-btn>
          <v-list v-if="shown === m.food" class="bg-transparent" density="compact">
            <v-list-item v-for="(l, i) in m.lines" :key="i" class="px-0" min-height="48" :link="!!l.key" @click="fix(l)">
              <template #prepend><v-icon :icon="STATES[l.state].icon" :color="STATES[l.state].color" size="18" class="mr-3" /></template>
              <div class="text-body-2">{{ l.text }}</div>
              <div class="text-caption text-medium-emphasis">
                <template v-if="l.state === 'sure' || l.state === 'guess'">{{ l.name }}, {{ amount(l.grams) }} g</template>
                <template v-if="STATES[l.state].text"> {{ l.state === 'guess' ? '· ' : '' }}{{ STATES[l.state].text }}</template>
              </div>
            </v-list-item>
          </v-list>
        </v-card-text>
      </v-card>
      <div v-else-if="skipped(m)" class="d-flex align-center text-body-2 text-medium-emphasis mb-2">
        <span>{{ m.name }}: not eaten</span>
        <v-btn variant="text" height="44" size="small" @click="eat(m)">I did eat it</v-btn>
      </div>
    </template>

    <v-dialog :model-value="!!fixing" max-width="460" @update:model-value="v => { if (!v) fixing = null }">
      <v-card v-if="fixing">
        <v-card-title class="wrap">{{ fixing.line.text }}</v-card-title>
        <v-card-text>
          <v-alert v-if="problem" type="error" variant="tonal" density="compact" class="mb-3">{{ problem }}</v-alert>
          <div class="text-caption text-medium-emphasis">Counted as</div>
          <div class="text-body-1 mb-2">{{ fixing.line.name || 'nothing yet' }}</div>
          <v-btn variant="tonal" height="44" class="mb-4" :disabled="saving" @click="picking = true">Choose another food</v-btn>
          <v-text-field
            v-if="fixing.line.per && fixing.line.per !== 'g'" v-model="fixing.grams" label="It weighs" suffix="g"
            type="number" inputmode="decimal" min="0" step="any" variant="outlined" hide-details class="mb-2"
          />
          <div class="text-caption text-medium-emphasis">Remembered for every recipe with “{{ fixing.line.key }}”, for the whole household.</div>
        </v-card-text>
        <v-card-actions class="flex-wrap">
          <v-btn height="44" variant="text" :disabled="saving" @click="correct({ food: 'none', grams: undefined })">Leave it out</v-btn>
          <v-spacer />
          <v-btn height="44" color="primary" variant="flat" :loading="saving" :disabled="!fixing.line.food" @click="correct({})">Save</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
    <FoodPicker
      v-model="picking" food-only :title="`What is “${fixing?.line.key || ''}”?`" :start="fixing?.line.key || ''"
      @pick="another"
    />
  </div>
</template>

<style scoped>
.count { min-width: 56px; }
.wrap { white-space: normal; }
</style>
