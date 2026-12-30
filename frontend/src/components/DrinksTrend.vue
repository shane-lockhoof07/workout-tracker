<script setup>
import { computed, ref, watch } from 'vue'
import { api, currentUser, errorText } from '../lib/api'
import { today } from '../lib/diary'
import { WATER_GOAL_ML } from '../lib/drinks'
import { volume } from '../lib/format'
import FluidChart from './FluidChart.vue'
import InfoTip from './InfoTip.vue'

// Water and caffeine over the same days as the food above it.
const props = defineProps({ days: { type: Number, required: true }, end: { type: String, required: true } })

const data = ref(null)
const problem = ref('')
let asked = 0
watch([() => props.days, () => props.end, currentUser], async () => {
  const n = ++asked
  try {
    const got = await api.fluid(props.days, props.end)
    if (n !== asked) return
    data.value = got
    problem.value = ''
  } catch (e) {
    if (n !== asked) return
    data.value = null
    // The food above already says when there is no signal.
    problem.value = e.response ? errorText(e) : ''
  }
}, { immediate: true })

const unit = computed(() => data.value?.unit || 'ml')
// Without today: a partial day would drag the mean down all morning.
const average = computed(() => {
  const s = (data.value?.series || []).filter(d => d.date !== today())
  if (!s.length) return null
  const mean = (k) => s.reduce((t, d) => t + (d[k] || 0), 0) / s.length
  return { water: mean('water_ml'), caffeine: Math.round(mean('caffeine_mg')) }
})
</script>

<template>
  <v-card v-if="data || problem" class="mb-3">
    <v-card-text>
      <v-alert v-if="problem" type="info" variant="tonal" density="compact">{{ problem }}</v-alert>
      <template v-else>
        <div class="d-flex align-center mb-1">
          <v-icon icon="mdi-cup-water" size="20" class="mr-2" />
          <span class="text-subtitle-1">Drinks</span>
          <InfoTip title="Reading this chart" :width="420">
            Two scales: water in {{ unit === 'oz' ? 'ounces' : 'millilitres' }} on the left,
            caffeine in milligrams on the right. The units are unrelated, so compare each only
            with its own other days.
          </InfoTip>
        </div>
        <div v-if="average" class="text-caption text-medium-emphasis mb-2">Average {{ volume(average.water, unit) }} of water and {{ average.caffeine }} mg caffeine a day</div>
        <FluidChart :series="data.series" :goal-m-l="WATER_GOAL_ML" :unit="unit" />
        <div class="d-flex ga-4 mt-2 text-caption">
          <span><i class="water" />Water</span><span><i class="caffeine" />Caffeine</span>
        </div>
      </template>
    </v-card-text>
  </v-card>
</template>

<style scoped>
i { display: inline-block; width: 9px; height: 9px; border-radius: 2px; margin-right: 5px; }
.water { background: #4f9cf9; }
.caffeine { background: #f5a623; }
</style>
