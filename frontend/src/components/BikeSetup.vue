<script setup>
import { computed, onMounted, ref } from 'vue'
import { api, errorText, me } from '../lib/api'
import { dateLabel } from '../lib/format'

// The indoor trainer, so rides on it get their power from speed. The chart
// gives the shape; one speed with known watts sets how high it sits.
const props = defineProps({ user: { type: Number, required: true } })
const data = ref(null)
const trainer = ref('')
const level = ref(2)
const known = ref({ level: 2, speed: '', watts: '' })
const busy = ref(false)
const msg = ref(null)

const metric = computed(() => me.value?.units === 'metric')
const unit = computed(() => (metric.value ? 'km/h' : 'mph'))
const shown = (kmh) => (kmh ? Number((metric.value ? kmh : kmh / 1.609344).toFixed(1)) : '')
const trainers = computed(() => [{ key: '', name: 'None' }, ...(data.value?.trainers || [])])
const levels = computed(() => Array.from({ length: trainers.value.find(t => t.key === trainer.value)?.levels || 10 }, (_, i) => i + 1))

function show(d) {
  data.value = d
  trainer.value = d.setup.trainer
  level.value = d.setup.level || 2
  const k = d.setup.known
  known.value = { level: k.level || level.value, speed: shown(k.kmh), watts: k.watts || '' }
}
function fromTest() {
  const t = data.value.tested
  known.value = { level: t.level, speed: shown(t.kmh), watts: t.watts }
}
onMounted(async () => {
  try {
    show(await api.bikeSetup(props.user))
    if (!data.value.setup.trainer && data.value.tested) fromTest()
  } catch { /* the card stays hidden */ }
})
async function save() {
  busy.value = true
  msg.value = null
  try {
    const kmh = Number(known.value.speed) * (metric.value ? 1 : 1.609344)
    const has = kmh > 0 && Number(known.value.watts) > 0
    show(await api.saveBikeSetup(props.user, trainer.value
      ? { trainer: trainer.value, level: level.value,
          known: has ? { level: known.value.level, kmh, watts: Number(known.value.watts) } : { level: 0, kmh: 0, watts: 0 } }
      : { trainer: '', level: 0, known: { level: 0, kmh: 0, watts: 0 } }))
    msg.value = { type: 'success', text: trainer.value ? `Saved. Indoor rides from ${dateLabel(data.value.setup.levels.at(-1).from)} on count as level ${level.value}.` : 'Saved.' }
  } catch (e) {
    msg.value = { type: 'error', text: errorText(e) }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <v-card v-if="data" class="mb-6 pa-4" color="surface" border>
    <h2 class="text-subtitle-1 mb-2">Indoor trainer</h2>
    <p class="text-body-2 text-medium-emphasis mb-3">
      On a trainer you set by hand, your speed and the resistance level give your watts. Your usual level counts from
      the day you set it. Older rides, and rides on another level, can be given theirs one by one under Activities.
    </p>
    <form @submit.prevent="save">
      <div class="d-flex flex-wrap ga-3">
        <v-select v-model="trainer" :items="trainers" item-title="name" item-value="key" label="Trainer"
          variant="outlined" density="compact" style="min-width: 180px" />
        <v-select v-if="trainer" v-model="level" :items="levels" label="Level you usually use"
          variant="outlined" density="compact" style="min-width: 180px" />
      </div>
      <template v-if="trainer">
        <div class="text-body-2 font-weight-medium">A speed where you know the watts</div>
        <p class="text-caption text-medium-emphasis mb-2">
          The maker's chart can be far off, so this sets it right. Use the same source as your FTP, so your rides and your
          power zones agree.
        </p>
        <div class="d-flex flex-wrap ga-3">
          <v-select v-model="known.level" :items="levels" label="Level" variant="outlined" density="compact" style="min-width: 90px; max-width: 120px" />
          <v-text-field v-model="known.speed" type="number" step="0.1" inputmode="decimal" :label="`Speed (${unit})`"
            variant="outlined" density="compact" style="min-width: 120px; max-width: 150px" />
          <v-text-field v-model="known.watts" type="number" inputmode="numeric" label="Watts"
            variant="outlined" density="compact" style="min-width: 100px; max-width: 130px" />
        </div>
        <v-btn v-if="data.tested" variant="text" size="small" min-height="44" class="px-1 mb-2" @click="fromTest">
          Use my FTP test: {{ shown(data.tested.kmh) }} {{ unit }}, {{ data.tested.watts }} W
        </v-btn>
      </template>
      <div v-if="data.table && data.setup.trainer === trainer" class="text-caption text-medium-emphasis mb-3">
        At level {{ data.setup.level }}: {{ data.table.join(' · ') }}
      </div>
      <v-alert v-if="msg" :type="msg.type" variant="tonal" density="compact" class="mb-3">{{ msg.text }}</v-alert>
      <v-btn type="submit" color="primary" variant="flat" min-height="44" :loading="busy">Save</v-btn>
    </form>
  </v-card>
</template>
