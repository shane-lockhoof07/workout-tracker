<script setup>
import { ref, watch, computed } from 'vue'
import { api, currentUser } from '../lib/api'
import { sport } from '../lib/format'

// The goal timeline: how this week divides between everything the athlete is
// working toward, and which goal leads in each stretch of the season. It is
// computed from dates and priorities (api-go/internal/timeline.go), and it is
// what the planner is told to follow — so the athlete can see, and argue
// with, the same split.

const props = defineProps({ refreshKey: { type: Number, default: 0 } })

const PHASES = {
  prep: 'Base', base: 'Base', recovery: 'Recovery', build: 'Build', peak: 'Peak', taper: 'Taper', ongoing: 'Ongoing',
}
const ROLES = { primary: 'Leads', secondary: 'Alongside', shaping: 'Shapes sessions' }

const data = ref(null)
const error = ref('')

async function load() {
  error.value = ''
  try {
    data.value = await api.season()
  } catch {
    error.value = 'Could not load the season outline.'
  }
}
watch([currentUser, () => props.refreshKey], load, { immediate: true })

const week = computed(() => data.value?.week || null)
const outline = computed(() => data.value?.outline || [])
const shares = computed(() => Object.entries(week.value?.sport_shares || {})
  .filter(([, v]) => v > 0)
  .sort((a, b) => b[1] - a[1]))
const pct = v => `${Math.round(v * 100)}%`
const day = iso => new Date(iso + 'T00:00:00')
  .toLocaleDateString(undefined, { month: 'short', day: 'numeric' })
</script>

<template>
  <v-card v-if="week || error" flat color="surface" border class="mb-4">
    <v-card-text class="py-3">
      <div class="d-flex align-center ga-2 mb-1">
        <v-icon icon="mdi-timeline-outline" size="18" color="primary" />
        <span class="text-body-2 font-weight-medium">Season outline</span>
      </div>
      <p class="text-caption text-medium-emphasis mb-3">
        Worked out from your events' and goals' dates and priorities. Every week
        the planner writes follows this split.
      </p>

      <v-alert v-if="error" type="error" variant="tonal" density="compact" class="text-caption">
        {{ error }}
      </v-alert>

      <template v-if="week">
        <v-alert
          v-if="week.conflict" type="warning" variant="tonal" density="compact"
          class="mb-3 text-caption"
        >
          {{ week.conflict.names[0] }} and {{ week.conflict.names[1] }} are both A
          priority and need the same weeks. You'll be asked which leads the next
          time you generate a week; until then the sooner one leads.
        </v-alert>

        <div class="text-caption text-disabled mb-1">This week</div>
        <div class="d-flex flex-wrap ga-2 mb-2">
          <v-chip
            v-for="o in week.objectives" :key="o.key" size="small"
            :color="o.role === 'primary' ? 'primary' : undefined"
            :variant="o.role === 'primary' ? 'flat' : 'outlined'"
          >
            <span class="font-weight-medium">{{ o.name }}</span>
            <span class="ml-1 text-medium-emphasis">
              · {{ ROLES[o.role] || o.role }} · {{ PHASES[o.phase] || o.phase }}<template v-if="o.share"> · {{ pct(o.share) }}</template>
            </span>
          </v-chip>
        </div>

        <div v-if="shares.length" class="share-bar mb-1" role="img"
          :aria-label="shares.map(([s, v]) => `${sport(s).label} ${pct(v)}`).join(', ')">
          <div
            v-for="[s, v] in shares" :key="s" class="share-seg"
            :style="{ flexGrow: v, background: sport(s).color }"
            :title="`${sport(s).label} ${pct(v)}`"
          />
        </div>
        <div v-if="shares.length" class="d-flex flex-wrap ga-3 text-caption text-medium-emphasis mb-2">
          <span v-for="[s, v] in shares" :key="s">
            <v-icon :icon="sport(s).icon" size="14" :color="sport(s).color" /> {{ sport(s).label }} {{ pct(v) }}
          </span>
        </div>
        <ul v-if="week.guidance?.length" class="text-caption text-medium-emphasis mb-3 pl-4">
          <li v-for="g in week.guidance" :key="g">{{ g }}</li>
        </ul>

        <template v-if="outline.length > 1">
          <div class="text-caption text-disabled mb-1">Ahead</div>
          <div v-for="w in outline" :key="w.from" class="outline-row text-caption">
            <span class="text-medium-emphasis">{{ day(w.from) }} – {{ day(w.to) }}</span>
            <span>
              <span class="font-weight-medium">{{ w.primary || 'General training' }}</span>
              <span v-if="w.phase" class="text-medium-emphasis"> · {{ PHASES[w.phase] || w.phase }}</span>
              <span v-if="w.secondary?.length" class="text-medium-emphasis">
                · with {{ w.secondary.join(', ') }}
              </span>
              <v-icon v-if="w.conflict" icon="mdi-alert-outline" size="14" color="warning"
                class="ml-1" aria-label="Two A goals compete here" />
            </span>
            <span class="text-disabled text-right">{{ w.weeks }} wk</span>
          </div>
        </template>
      </template>
    </v-card-text>
  </v-card>
</template>

<style scoped>
.share-bar {
  display: flex;
  height: 8px;
  border-radius: 4px;
  overflow: hidden;
  gap: 2px;
  max-width: 480px;
}
.share-seg { min-width: 4px; }
.outline-row {
  display: grid;
  grid-template-columns: minmax(130px, 170px) 1fr 44px;
  gap: 8px;
  padding: 3px 0;
  border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
</style>
