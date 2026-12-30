<script setup>
import { ref, watch } from 'vue'
import { api } from '../lib/api'

// A ride's watt targets as something to watch while riding without a power
// meter: speed on the trainer, heart rate on the road.
const props = defineProps({ session: { type: Object, required: true } })
const lines = ref([])

watch(() => [props.session.id, props.session.description], async ([id, text]) => {
  lines.value = []
  if (!/\d+–\d+ W/.test(text || '')) return
  // Without an answer the card still has the plan's own words.
  try {
    const got = await api.rideGuide(id)
    if (props.session.id === id) lines.value = got.lines.filter(l => l.trainer || l.road)
  } catch { /* optional */ }
}, { immediate: true })
</script>

<template>
  <div v-if="lines.length" class="guide text-caption mt-2">
    <div class="font-weight-medium">Without a power meter</div>
    <div v-for="l in lines" :key="l.watts" class="mt-1">
      <span class="text-medium-emphasis">{{ l.watts }}</span>
      <div v-if="l.trainer">Trainer: {{ l.trainer }}</div>
      <div v-if="l.road">Outdoors: {{ l.road }}</div>
    </div>
  </div>
</template>

<style scoped>
.guide { border-top: 1px solid rgba(255, 255, 255, .12); padding-top: 6px; }
</style>
