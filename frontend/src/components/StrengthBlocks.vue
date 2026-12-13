<script setup>
import { computed } from 'vue'
import { BLOCK_KINDS } from '../lib/format'
import { estimateMinutes } from '../lib/blocks'

// The sets of a strength workout, edited in place. A planned session has
// weights in pounds; a library workout, used by everyone, has shares of each
// person's own max.
const props = defineProps({
  blocks: { type: Array, required: true },
  weight: { type: String, default: 'lb' }, // lb | share
})
const estimatedMinutes = computed(() => estimateMinutes(props.blocks))
const noWeight = () => (props.weight === 'lb' ? { weight_lb: null } : {})

function addBlock(kind) {
  const n = props.blocks.length
  const label = String.fromCharCode(65 + n)
  props.blocks.push({
    id: -Date.now(), kind, rounds: 3,
    rest_s: kind === 'straight' ? 120 : 90,
    label: kind === 'straight' ? label : `${label}1/${label}2`,
    exercises: kind === 'straight'
      ? [{ name: '', reps: '8', ...noWeight() }]
      : [{ name: '', reps: '8', ...noWeight() }, { name: '', reps: '10', ...noWeight() }],
  })
}

function addExercise(b) {
  b.exercises.push({ name: '', reps: '10', ...noWeight() })
  relabel(b)
}
function removeExercise(b, i) {
  b.exercises.splice(i, 1)
  if (!b.exercises.length) props.blocks.splice(props.blocks.indexOf(b), 1)
  else relabel(b)
}
function removeBlock(i) { props.blocks.splice(i, 1) }

// A block's label reflects how many exercises it pairs — B1/B2 becomes
// B1/B2/B3 when a third is added.
function relabel(b) {
  const base = b.label.replace(/\d.*$/, '').charAt(0) || 'A'
  b.label = b.exercises.length === 1
    ? base
    : b.exercises.map((_, i) => `${base}${i + 1}`).join('/')
  if (b.exercises.length > 1 && b.kind === 'straight') b.kind = 'superset'
  if (b.exercises.length === 1) b.kind = 'straight'
}

function changeKind(b, kind) {
  b.kind = kind
  if (kind === 'straight' && b.exercises.length > 1) {
    b.exercises = b.exercises.slice(0, 1)
  }
  if (kind !== 'straight' && b.exercises.length === 1) {
    b.exercises.push({ name: '', reps: '10', ...noWeight() })
  }
  relabel(b)
}
</script>

<template>
  <div>
    <div class="d-flex align-center ga-2 mb-2">
      <span class="text-caption font-weight-medium">Structure</span>
      <v-chip v-if="estimatedMinutes" size="x-small" variant="tonal">
        ~{{ estimatedMinutes }} min
      </v-chip>
      <v-spacer />
      <v-btn
        size="x-small" variant="tonal" prepend-icon="mdi-plus"
        @click="addBlock('superset')"
      >Superset</v-btn>
      <v-btn
        size="x-small" variant="text" prepend-icon="mdi-plus"
        @click="addBlock('straight')"
      >Straight set</v-btn>
    </div>

    <div v-for="(b, bi) in blocks" :key="b.id" class="block mb-3">
      <div class="d-flex align-center ga-2 mb-2">
        <v-chip
          size="small" variant="flat"
          :color="b.kind === 'straight' ? 'secondary' : 'primary'"
          class="font-weight-bold"
        >{{ b.label }}</v-chip>

        <v-btn-toggle
          :model-value="b.kind" density="compact" variant="outlined" divided mandatory
          @update:model-value="k => changeKind(b, k)"
        >
          <v-btn
            v-for="(k, key) in BLOCK_KINDS" :key="key" :value="key"
            size="x-small"
          >{{ k.short }}</v-btn>
        </v-btn-toggle>

        <v-spacer />
        <v-text-field
          v-model.number="b.rounds" label="rounds" type="number"
          density="compact" variant="outlined" hide-details style="max-width: 84px"
        />
        <v-text-field
          v-model.number="b.rest_s" label="rest (s)" type="number"
          density="compact" variant="outlined" hide-details style="max-width: 92px"
        />
        <v-btn icon="mdi-delete-outline" size="x-small" variant="text" @click="removeBlock(bi)" />
      </div>

      <!-- Exercises. The bracket on the left is what makes a superset
           read as one unit rather than a list. -->
      <div class="d-flex">
        <div v-if="b.exercises.length > 1" class="bracket" />
        <div class="flex-grow-1">
          <div
            v-for="(e, ei) in b.exercises" :key="ei"
            class="d-flex align-center ga-2 mb-1"
          >
            <span class="ex-label mono">
              {{ b.exercises.length > 1 ? `${b.label.split('/')[ei] || ''}` : b.label }}
            </span>
            <v-text-field
              v-model="e.name" placeholder="Exercise" density="compact"
              variant="outlined" hide-details
            />
            <v-text-field
              v-model="e.reps" label="reps" density="compact"
              variant="outlined" hide-details style="max-width: 84px"
            />
            <v-text-field
              v-if="weight === 'lb'"
              v-model.number="e.weight_lb" label="lb" type="number"
              density="compact" variant="outlined" hide-details style="max-width: 84px"
            />
            <v-text-field
              v-else label="% of max" type="number" min="30" max="100"
              :model-value="e.share ? Math.round(e.share * 100) : null"
              density="compact" variant="outlined" hide-details style="max-width: 104px"
              @update:model-value="v => e.share = Number(v) ? Number(v) / 100 : undefined"
            />
            <v-btn
              icon="mdi-close" size="x-small" variant="text"
              @click="removeExercise(b, ei)"
            />
          </div>
        </div>
      </div>

      <div class="d-flex align-center ga-2 mt-1">
        <v-btn size="x-small" variant="text" prepend-icon="mdi-plus" @click="addExercise(b)">
          Add exercise
        </v-btn>
        <span v-if="b.kind !== 'straight'" class="text-caption text-disabled">
          No rest between exercises · {{ b.rest_s }}s after each round
        </span>
      </div>
    </div>

    <div v-if="!blocks.length" class="text-caption text-medium-emphasis py-2">
      No structure yet. Add a superset or a straight set.
    </div>
  </div>
</template>

<style scoped>
.block {
  background: rgba(255, 255, 255, 0.03);
  border: 1px solid rgba(255, 255, 255, 0.07);
  border-radius: 8px;
  padding: 10px 12px;
}
/* The bracket is what visually binds a superset into one unit. */
.bracket {
  width: 10px;
  margin-right: 8px;
  border-left: 2px solid rgb(var(--v-theme-primary));
  border-top: 2px solid rgb(var(--v-theme-primary));
  border-bottom: 2px solid rgb(var(--v-theme-primary));
  border-radius: 4px 0 0 4px;
  opacity: 0.55;
}
.ex-label {
  width: 26px;
  font-size: 11px;
  color: rgba(255, 255, 255, 0.5);
}
</style>
