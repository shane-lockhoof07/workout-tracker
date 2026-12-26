<script setup>
import { computed, ref, watch } from 'vue'
import { api, errorText } from '../lib/api'

// A ride's average power, where it comes from, and a way to put it right: the
// trainer level for that ride, or the watts from somewhere else.
const props = defineProps({ activity: { type: Object, required: true } })
const emit = defineEmits(['changed'])
const p = computed(() => props.activity.power)
const indoor = computed(() => ['indoor_cycling', 'virtual_ride'].includes(props.activity.sub_sport))
const editing = ref(false)
const busy = ref(false)
const error = ref('')
const level = ref(null)
const watts = ref('')

watch(() => props.activity.id, () => { editing.value = false; error.value = '' })

function open() {
  level.value = p.value?.level || null
  watts.value = p.value?.source === 'you' ? p.value.watts : ''
  editing.value = true
}
async function save(body) {
  busy.value = true
  error.value = ''
  try {
    const got = await api.setRidePower(props.activity.user_id, props.activity.id, body)
    emit('changed', got.power)
    editing.value = false
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div>
    <div class="d-flex align-center ga-2">
      <div class="flex-grow-1">
        <div class="text-body-2">
          Average power:
          <strong v-if="p">{{ ['meter', 'you'].includes(p.source) ? '' : '≈ ' }}{{ p.watts }} W</strong>
          <span v-else class="text-medium-emphasis">not known</span>
        </div>
        <div v-if="p" class="text-caption text-medium-emphasis">{{ p.note }}</div>
        <div v-else-if="indoor" class="text-caption text-medium-emphasis">
          Choose this ride's level under Edit. That needs your
          <router-link to="/account" class="text-primary">trainer set up</router-link> first.
        </div>
      </div>
      <v-btn variant="text" min-height="44" @click="editing ? (editing = false) : open()">{{ editing ? 'Close' : 'Edit' }}</v-btn>
    </div>
    <form v-if="editing" class="d-flex flex-wrap align-center ga-2 mt-2" @submit.prevent="save({ level: level || 0, watts: Number(watts) || 0 })">
      <v-select
        v-if="indoor" v-model="level" :items="[1, 2, 3, 4, 5, 6, 7, 8, 9, 10]" label="Level this ride"
        variant="outlined" density="compact" hide-details style="min-width: 130px; max-width: 160px"
      />
      <v-text-field
        v-model="watts" type="number" inputmode="numeric" min="0" max="600" :label="indoor ? 'Or enter watts' : 'Average watts'"
        variant="outlined" density="compact" hide-details style="min-width: 130px; max-width: 160px"
      />
      <v-btn type="submit" color="primary" variant="tonal" min-height="44" :loading="busy">Save</v-btn>
      <v-btn variant="text" min-height="44" :disabled="busy" @click="save({ level: 0, watts: 0 })">Reset</v-btn>
    </form>
    <div v-if="error" class="text-caption text-error mt-1" role="alert">{{ error }}</div>
  </div>
</template>
