<script setup>
import { computed } from 'vue'
import { sport, mins, distance } from '../lib/format'
import WarningList from './WarningList.vue'

// Every AI path proposes; the user applies. Nothing writes to the plan without
// this review step — that is what makes the model's output reviewable rather
// than automatic. See docs/training-model.md §3.
const props = defineProps({ proposal: { type: Object, required: true } })
defineEmits(['apply', 'dismiss', 'escalate'])

const kindMeta = {
  reflow: { icon: 'mdi-auto-fix', color: 'secondary', label: 'Solver · free · ~1ms' },
  adjust: { icon: 'mdi-tune', color: 'info', label: 'Adjustment' },
  replan: { icon: 'mdi-brain', color: 'primary', label: 'Agentic replan' },
}
const meta = computed(() => kindMeta[props.proposal.kind] || kindMeta.adjust)

const changeIcon = {
  moved: 'mdi-arrow-right', swapped: 'mdi-swap-horizontal',
  shortened: 'mdi-arrow-collapse-horizontal', dropped: 'mdi-close',
  added: 'mdi-plus',
}

const scorePct = computed(() => Math.round((props.proposal.quality_score ?? 0) * 100))
const scoreColor = computed(() =>
  scorePct.value >= 95 ? 'success' : scorePct.value >= 70 ? 'warning' : 'error'
)
</script>

<template>
  <v-dialog :model-value="true" max-width="760" scrollable persistent>
    <v-card color="surface">
      <v-card-title class="d-flex align-center ga-2 py-3">
        <v-icon :icon="meta.icon" :color="meta.color" size="20" />
        <span class="text-body-1">{{ proposal.title }}</span>
        <v-chip size="x-small" variant="tonal" :color="meta.color">{{ meta.label }}</v-chip>
        <v-spacer />
        <v-chip v-if="proposal.stubbed" size="x-small" variant="tonal" color="warning">
          stubbed
        </v-chip>
      </v-card-title>
      <v-divider />

      <v-card-text class="py-4">
        <!-- Provider / cost transparency: worth seeing during evaluation. -->
        <div v-if="proposal.model" class="d-flex ga-4 mb-4 text-caption text-medium-emphasis">
          <span><v-icon icon="mdi-chip" size="13" /> {{ proposal.provider }}/{{ proposal.model }}</span>
          <span><v-icon icon="mdi-currency-usd" size="13" />{{ proposal.cost_usd?.toFixed(4) }}</span>
          <span><v-icon icon="mdi-timer-outline" size="13" /> {{ (proposal.latency_ms / 1000).toFixed(1) }}s</span>
        </div>

        <p class="text-body-2 mb-4">{{ proposal.summary || proposal.explanation }}</p>

        <!-- Escalation offer: the solver found something, but says a model
             could do better. Offered, never forced. -->
        <v-alert
          v-if="proposal.suggest_escalate"
          type="info" variant="tonal" density="compact" class="mb-4"
        >
          <div class="text-caption mb-2">{{ proposal.escalate_reason }}</div>
          <v-btn size="x-small" color="primary" variant="flat" @click="$emit('escalate')">
            Run full replan instead
          </v-btn>
        </v-alert>

        <div v-if="proposal.quality_score != null" class="d-flex align-center ga-2 mb-4">
          <span class="text-caption text-medium-emphasis">Sequence quality</span>
          <v-progress-linear
            :model-value="scorePct" :color="scoreColor"
            height="6" rounded style="max-width: 180px"
          />
          <span class="text-caption mono">{{ scorePct }}%</span>
        </div>

        <template v-if="proposal.reasoning?.length">
          <div class="text-caption font-weight-medium mb-2">Reasoning</div>
          <div v-for="(r, i) in proposal.reasoning" :key="i" class="d-flex ga-2 mb-1">
            <v-icon icon="mdi-circle-small" size="16" color="secondary" />
            <span class="text-caption text-medium-emphasis">{{ r }}</span>
          </div>
          <v-divider class="my-4" />
        </template>

        <template v-if="proposal.changes?.length">
          <div class="text-caption font-weight-medium mb-2">
            Changes ({{ proposal.changes.length }})
          </div>
          <div v-for="(c, i) in proposal.changes" :key="i" class="change mb-2">
            <div class="d-flex align-center ga-2">
              <v-icon :icon="changeIcon[c.kind]" size="14" color="primary" />
              <span class="text-caption font-weight-medium">{{ c.session }}</span>
              <template v-if="c.from">
                <span class="text-caption text-medium-emphasis mono">{{ c.from }}</span>
                <v-icon icon="mdi-arrow-right" size="12" color="secondary" />
                <span class="text-caption mono">{{ c.to }}</span>
              </template>
            </div>
            <div class="text-caption text-medium-emphasis ml-6">{{ c.why }}</div>
          </div>
          <v-divider class="my-4" />
        </template>

        <div class="text-caption font-weight-medium mb-2">Resulting week</div>
        <div
          v-for="s in proposal.sessions" :key="s.id"
          class="d-flex align-center ga-2 py-1 px-2 rounded row-hover"
        >
          <v-icon :icon="sport(s.sport).icon" :color="sport(s.sport).color" size="14" />
          <span class="text-caption mono text-medium-emphasis" style="width: 96px">
            {{ new Date(s.date + 'T00:00:00').toLocaleDateString(undefined, { weekday: 'short', day: 'numeric' }) }}
            {{ s.start_time }}
          </span>
          <span class="text-caption flex-grow-1">{{ s.title }}</span>
          <v-icon v-if="s.key" icon="mdi-star" size="11" color="warning" />
          <span class="text-caption text-medium-emphasis">
            {{ mins(s.duration_min) }}<template v-if="s.distance_m"> · {{ distance(s.distance_m, s.sport) }}</template>
          </span>
        </div>

        <WarningList v-if="proposal.warnings?.length" :warnings="proposal.warnings" class="mt-4" />
      </v-card-text>

      <v-divider />
      <v-card-actions class="py-3">
        <span class="text-caption text-medium-emphasis ml-2">
          Nothing is saved until you apply.
        </span>
        <v-spacer />
        <v-btn variant="text" size="small" @click="$emit('dismiss')">Discard</v-btn>
        <v-btn color="primary" variant="flat" size="small" @click="$emit('apply')">
          Apply plan
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.change {
  background: rgba(255, 255, 255, 0.03);
  border-radius: 5px;
  padding: 7px 9px;
}
.row-hover:hover { background: rgba(255, 255, 255, 0.03); }
</style>
