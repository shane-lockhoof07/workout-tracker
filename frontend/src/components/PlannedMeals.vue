<script setup>
import { ref, watch } from 'vue'
import { api, me } from '../lib/api'
import { amount, save, sent, waiting } from '../lib/diary'
import RecipeLines from './RecipeLines.vue'

// Lunch and dinner from the meal planner, waiting for "yes, I ate that, this
// much". Nothing counts before that.
const props = defineProps({ date: { type: String, required: true } })
const emit = defineEmits(['changed', 'adjust'])

const data = ref(null)
const servings = ref({})
const shown = ref(null) // the meal whose ingredients are open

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

async function corrected() {
  await load()
  emit('changed')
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
            <v-btn
              v-if="m.lines.length" variant="text" height="44" class="px-1" prepend-icon="mdi-message-text-outline"
              @click="emit('adjust', { ...entryOf(m), amount: servings[m.food] })"
            >Ate it differently</v-btn>
          </div>
          <v-btn
            variant="text" height="44" class="px-1 mt-1" :append-icon="shown === m.food ? 'mdi-chevron-up' : 'mdi-chevron-down'"
            @click="shown = shown === m.food ? null : m.food"
          >
            Ingredients<template v-if="m.lines.some(l => l.state === 'missing')">, {{ m.lines.filter(l => l.state === 'missing').length }} not counted</template>
          </v-btn>
          <RecipeLines v-if="shown === m.food" :lines="m.lines" @changed="corrected" />
        </v-card-text>
      </v-card>
      <div v-else-if="skipped(m)" class="d-flex align-center text-body-2 text-medium-emphasis mb-2">
        <span>{{ m.name }}: not eaten</span>
        <v-btn variant="text" height="44" size="small" @click="eat(m)">I did eat it</v-btn>
      </div>
    </template>
  </div>
</template>

<style scoped>
.count { min-width: 56px; }
</style>
