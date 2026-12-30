<script setup>
import { computed } from 'vue'
import { amount } from '../lib/diary'

// Every nutrient beside what is recommended. A food without a figure for one
// makes the total a "≥": not knowing is not the same as none.
const props = defineProps({
  nutrients: { type: Array, required: true },
  total: { type: Object, required: true },
  target: { type: Object, default: null },
  // What `unknown` counts: foods for a day, days for an average.
  unit: { type: String, default: 'food' },
})

const groups = computed(() => {
  const out = []
  for (const n of props.nutrients) {
    if (n.group === 'Energy') continue
    const v = props.total.facts[n.key]
    const own = { protein: props.target?.protein, carbs: props.target?.carbs, fat: props.target?.fat }[n.key]
    const ref = props.target?.references?.[n.key] || {}
    const need = own || ref.need
    const row = {
      ...n, v, need, most: ref.most, unknown: props.total.unknown?.[n.key] || 0,
      pct: need ? Math.round((v || 0) / need * 100) : ref.most ? Math.round((v || 0) / ref.most * 100) : null,
      over: ref.most && v > ref.most, limitOnly: !need && !!ref.most,
    }
    let g = out.find(x => x.name === n.group)
    if (!g) out.push(g = { name: n.group, rows: [] })
    g.rows.push(row)
  }
  return out
})
</script>

<template>
  <div class="columns">
    <section v-for="g in groups" :key="g.name" class="mb-4">
      <div class="text-subtitle-2 mb-1">{{ g.name }}</div>
      <div v-for="r in g.rows" :key="r.key" class="py-1">
        <div class="d-flex text-body-2 ga-2">
          <span>{{ r.name }}</span>
          <v-spacer />
          <span class="mono text-right">
            {{ r.v != null && r.unknown ? '≥ ' : '' }}{{ amount(r.v, r.v == null ? '' : r.unit) }}
            <span v-if="r.need" class="text-medium-emphasis">/ {{ amount(r.need) }}</span>
            <span v-else-if="r.most" class="text-medium-emphasis">/ at most {{ amount(r.most) }}</span>
          </span>
        </div>
        <v-progress-linear
          v-if="r.pct != null" :model-value="Math.min(100, r.pct)" height="4" rounded
          :color="r.over ? 'error' : r.limitOnly ? 'secondary' : r.pct >= 100 ? 'success' : 'primary'"
        />
        <div v-if="r.over" class="text-caption text-error">Over the {{ amount(r.most, r.unit) }} limit</div>
      </div>
    </section>
  </div>
  <div class="text-caption text-medium-emphasis">
    ≥ means at least: {{ unit === 'day' ? 'on some days ' : '' }}not every food has a figure for that nutrient. — means none has.
    Recommended amounts are the US Dietary Reference Intakes for your age and sex.
  </div>
</template>

<style scoped>
.columns { columns: 300px 3; column-gap: 32px; }
section { break-inside: avoid; }
</style>
