<script setup>
import { ref } from 'vue'
import { api, errorText } from '../lib/api'
import { amount } from '../lib/diary'
import FoodPicker from './FoodPicker.vue'

// A recipe's ingredients as the app understood them, and a way to put one right.
defineProps({ lines: { type: Array, required: true } })
const emit = defineEmits(['changed'])

const fixing = ref(null) // { line, grams }
const picking = ref(false)
const saving = ref(false)
const problem = ref('')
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
  <div>
    <v-list class="bg-transparent" density="compact">
      <v-list-item v-for="(l, i) in lines" :key="i" class="px-0" min-height="48" :link="!!l.key" @click="fix(l)">
        <template #prepend><v-icon :icon="STATES[l.state].icon" :color="STATES[l.state].color" size="18" class="mr-3" /></template>
        <div class="text-body-2">{{ l.text }}</div>
        <div class="text-caption text-medium-emphasis">
          <template v-if="l.state === 'sure' || l.state === 'guess'">{{ l.name }}, {{ amount(l.grams) }} g</template>
          <template v-if="STATES[l.state].text"> {{ l.state === 'guess' ? '· ' : '' }}{{ STATES[l.state].text }}</template>
        </div>
      </v-list-item>
    </v-list>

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
.wrap { white-space: normal; }
</style>
