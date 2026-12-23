<script setup>
// What the active plan is for, in the athlete's words, and a way to change
// it without replacing the plan. Priorities shift mid-plan ("the swim is
// fine now, it's the bike"), and rebuilding the plan to say so cleared every
// planned session. The next week written reads the new words.
import { ref, watch } from 'vue'
import { api } from '../lib/api'

const props = defineProps({
  block: { type: Object, required: true },
})
const emit = defineEmits(['saved'])

const MAX = 1000
const editing = ref(false)
const text = ref('')
const saving = ref(false)
const error = ref('')

watch(() => props.block, () => { editing.value = false }, { immediate: true })

function edit() {
  text.value = props.block.intent || ''
  error.value = ''
  editing.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  try {
    const saved = await api.saveBlockIntent(text.value)
    editing.value = false
    emit('saved', saved)
  } catch (e) {
    error.value = e.response?.data?.error || 'Could not save the focus.'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="mt-3">
    <template v-if="!editing">
      <div class="d-flex align-start ga-2">
        <div class="flex-grow-1 text-caption" style="min-width: 0">
          <span class="text-medium-emphasis">Focus: </span>
          <span v-if="block.intent" class="intent">{{ block.intent }}</span>
          <span v-else class="text-disabled">
            none set. Say what you most want from this plan, such as "get much faster on the bike".
          </span>
        </div>
        <v-btn
          size="small" variant="text" :prepend-icon="block.intent ? 'mdi-pencil' : 'mdi-plus'"
          class="flex-shrink-0" @click="edit"
        >{{ block.intent ? 'Edit' : 'Add' }}</v-btn>
      </div>
    </template>
    <template v-else>
      <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-2 text-caption">
        {{ error }}
      </v-alert>
      <v-textarea
        v-model="text" label="What should this plan focus on?"
        placeholder="e.g. get much faster on the bike for the triathlons"
        rows="2" auto-grow density="compact" variant="outlined"
        :counter="MAX" :error="text.length > MAX" autofocus
      />
      <p class="text-caption text-disabled mb-2">
        Weeks written from now on are told this. Weeks already written stay as
        they are until you generate them again.
      </p>
      <div class="d-flex justify-end ga-2">
        <v-btn size="small" variant="text" :disabled="saving" @click="editing = false">Cancel</v-btn>
        <v-btn
          size="small" color="primary" variant="flat" :loading="saving"
          :disabled="text.length > MAX" @click="save"
        >Save</v-btn>
      </div>
    </template>
  </div>
</template>

<style scoped>
.intent { white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
