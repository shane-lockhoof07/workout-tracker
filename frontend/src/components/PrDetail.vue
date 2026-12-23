<script setup>
import { ref, computed, watch } from 'vue'
import { api, errorText } from '../lib/api'
import { prIcon, dateWithYear } from '../lib/prs'
import TestTrendChart from './TestTrendChart.vue'

// Every result of one PR, sorted by the overall value, the date, or any part.
const open = defineModel({ type: Boolean })
const props = defineProps({ tracker: { type: Object, default: null } })
const emit = defineEmits(['log', 'edit', 'changed'])

const sortBy = ref('overall')
const error = ref('')
const confirming = ref(null)
watch(open, (v) => {
  if (v) { sortBy.value = 'overall'; error.value = ''; confirming.value = null }
})

const sorts = computed(() => [
  { value: 'overall', title: 'Overall' },
  ...(props.tracker?.parts || []).map(p => ({ value: p.key, title: p.name })),
  { value: 'date', title: 'Newest first' },
])

// The API ranks every column, so sorting is by rank. A result without the
// chosen part goes last rather than away.
const rows = computed(() => {
  const rs = [...(props.tracker?.results || [])]
  if (sortBy.value === 'date') return rs.sort((a, b) => b.date.localeCompare(a.date))
  if (sortBy.value === 'overall') return rs
  const rank = (r) => r.parts[sortBy.value]?.rank ?? Infinity
  return rs.sort((a, b) => (rank(a) === rank(b) ? a.rank - b.rank : rank(a) - rank(b)))
})
const rankOf = (r) => (['overall', 'date'].includes(sortBy.value) ? r.rank : r.parts[sortBy.value]?.rank)

async function remove(r) {
  error.value = ''
  try {
    await api.deletePRResult(r.id)
    confirming.value = null
    emit('changed')
  } catch (e) { error.value = errorText(e, 'Could not delete') }
}
</script>

<template>
  <v-dialog v-model="open" max-width="680" scrollable>
    <v-card v-if="tracker" color="surface">
      <v-card-title class="d-flex align-center ga-2 py-2">
        <v-icon v-bind="prIcon(tracker.sport)" size="20" />
        <span class="text-body-1 text-truncate flex-grow-1">{{ tracker.label }}</span>
        <v-btn
          v-if="tracker.custom" icon="mdi-pencil-outline" variant="text" size="small" width="44" height="44"
          aria-label="Edit this PR" @click="emit('edit', tracker)"
        />
        <v-btn icon="mdi-close" variant="text" size="small" width="44" height="44" aria-label="Close" @click="open = false" />
      </v-card-title>
      <v-divider />
      <v-card-text class="px-4">
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3">
          {{ error }}
        </v-alert>
        <div v-if="tracker.link_label" class="text-caption text-medium-emphasis mb-3">
          <v-icon icon="mdi-link-variant" size="14" /> Shares results with the test: {{ tracker.link_label }}
        </div>
        <TestTrendChart
          v-if="tracker.trend?.points.length > 1" :trend="tracker.trend" :height="150" class="mb-3"
        />
        <div v-if="!rows.length" class="text-body-2 text-medium-emphasis">
          No results yet. Add past ones too, with the date you did them.
        </div>
        <v-select
          v-if="rows.length > 1" v-model="sortBy" :items="sorts" label="Sort by"
          variant="outlined" hide-details class="mb-2" style="max-width: 240px"
        />

        <div v-for="r in rows" :key="`${r.from_test}-${r.id}`" class="res py-2">
          <div class="d-flex align-center ga-2">
            <span class="rank mono" :class="{ first: rankOf(r) === 1 }">{{ rankOf(r) ?? '–' }}</span>
            <div class="flex-grow-1" style="min-width: 0">
              <div class="d-flex align-center ga-2 flex-wrap">
                <span class="text-body-1 mono">{{ r.display }}</span>
                <v-chip v-if="r.rank === 1" size="x-small" variant="tonal" color="warning">PR</v-chip>
                <v-chip v-if="r.estimated" size="x-small" variant="tonal">estimated</v-chip>
                <v-chip v-if="r.from_test" size="x-small" variant="tonal">from Testing</v-chip>
              </div>
              <div class="text-caption text-medium-emphasis">
                {{ dateWithYear(r.date) }}<template v-if="r.name"> · {{ r.name }}</template>
              </div>
              <div v-if="r.notes" class="text-caption text-disabled">{{ r.notes }}</div>
            </div>
            <!-- A result logged as a test is deleted there, with the test. -->
            <v-btn
              v-if="!r.from_test" icon="mdi-delete-outline" variant="text" size="small" width="44" height="44"
              :aria-label="`Delete ${r.display} on ${r.date}`" @click="confirming = r.id"
            />
          </div>
          <div v-if="confirming === r.id" class="d-flex align-center ga-2 mt-1">
            <span class="text-caption flex-grow-1">Delete this result?</span>
            <v-btn variant="text" height="44" @click="confirming = null">Keep</v-btn>
            <v-btn variant="tonal" color="error" height="44" @click="remove(r)">Delete</v-btn>
          </div>
          <div v-if="tracker.parts.length && Object.keys(r.parts).length" class="parts mt-1">
            <div v-for="p in tracker.parts" :key="p.key" :class="{ on: sortBy === p.key }">
              <div class="text-caption text-medium-emphasis text-truncate">{{ p.name }}</div>
              <div class="text-caption mono" :class="{ 'text-warning': r.parts[p.key]?.rank === 1 }">
                {{ r.parts[p.key]?.display || '–' }}
              </div>
            </div>
          </div>
        </div>
        <div v-if="tracker.parts.length && rows.length > 1" class="text-caption text-disabled mt-2">
          Your best at each part is highlighted.
        </div>
      </v-card-text>
      <v-divider />
      <v-card-actions class="py-3">
        <v-spacer />
        <v-btn
          color="primary" variant="flat" height="44" prepend-icon="mdi-plus"
          @click="emit('log', tracker)"
        >Log result</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.res { border-bottom: 1px solid rgba(255, 255, 255, .06); }
.rank { width: 24px; flex-shrink: 0; text-align: center; color: rgba(var(--v-theme-on-surface), .5); }
.rank.first { color: rgb(var(--v-theme-warning)); font-weight: 600; }
.parts {
  display: grid; gap: 4px; padding-left: 32px;
  grid-template-columns: repeat(auto-fill, minmax(64px, 1fr));
}
.parts > div { padding: 2px 4px; border-radius: 4px; min-width: 0; }
.parts > .on { background: rgba(var(--v-theme-primary), .14); }
</style>
