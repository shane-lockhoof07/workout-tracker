<script setup>
// Equipment jobs that have come due, where the athlete already looks. Done is
// one tap, and can be taken back.
import { computed, ref, watch } from 'vue'
import { api, currentUser, me } from '../lib/api'

const items = ref([])
const last = ref(null) // the job just marked, so a slip can be put right
const saving = ref(false)
const error = ref('')

// Only the one who owns the bike is asked about it.
const mine = computed(() => !!me.value && currentUser.value === me.value.id)
const due = computed(() => items.value.filter(m => m.status === 'due' && m.id !== last.value?.id))

watch([currentUser, mine], async () => {
  items.value = []
  last.value = null
  error.value = ''
  if (!mine.value) return
  const uid = currentUser.value
  try {
    const got = await api.maintenance()
    if (uid === currentUser.value) items.value = got.items
  } catch { /* it can wait for the next visit */ }
}, { immediate: true })

async function act(run, after) {
  saving.value = true
  error.value = ''
  try {
    items.value = (await run()).items
    last.value = after
  } catch {
    error.value = 'That did not save. Try again.'
  } finally { saving.value = false }
}
</script>

<template>
  <v-card v-if="due.length || last" flat color="surface" border class="mb-3">
    <v-card-text class="py-3">
      <div v-for="m in due" :key="m.id" class="d-flex align-center ga-2">
        <v-icon icon="mdi-wrench-outline" color="warning" size="18" />
        <router-link to="/maintenance" class="flex-grow-1 py-1 job">
          <span class="d-block text-body-2 font-weight-medium">{{ m.name }}</span>
          <span class="d-block text-caption text-medium-emphasis">Due: {{ m.progress }}</span>
        </router-link>
        <v-btn
          height="44" variant="tonal" size="small" color="success" class="text-none" prepend-icon="mdi-check"
          :disabled="saving" :aria-label="`Done: ${m.name}`" @click="act(() => api.maintenanceDone(m.id), m)"
        >Done</v-btn>
      </div>
      <div v-if="last" class="d-flex align-center ga-2">
        <span class="text-caption text-medium-emphasis flex-grow-1">{{ last.name }}: done, counting again from zero.</span>
        <v-btn
          height="44" variant="text" size="small" :disabled="saving"
          @click="act(() => api.undoMaintenance(last.id), null)"
        >Undo</v-btn>
      </div>
      <div v-if="error" class="text-caption text-error mt-2" role="alert">{{ error }}</div>
    </v-card-text>
  </v-card>
</template>

<style scoped>
.job { min-width: 0; min-height: 44px; color: inherit; text-decoration: none; overflow-wrap: anywhere; }
</style>
