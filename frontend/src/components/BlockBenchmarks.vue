<script setup>
// What the active block predicted its tests would show, and what they did.
// Computed by the API (benchmarks.go): a prediction is frozen when its
// baseline is known, and each later result is judged against the
// prediction prorated to its date, beside how much of the plan was done.
import { computed } from 'vue'

const props = defineProps({
  block: { type: Object, required: true },
})

const STATUS = {
  ahead: { label: 'ahead', color: 'success' },
  on_track: { label: 'on track', color: 'primary' },
  behind: { label: 'behind', color: 'warning' },
  not_tested: { label: 'test missed', color: 'warning' },
  baseline_only: { label: 'baseline set', color: 'secondary' },
  waiting_baseline: { label: 'needs baseline', color: 'secondary' },
}

const rows = computed(() => {
  const progress = props.block.progress?.benchmarks || []
  return (props.block.benchmarks || []).map((bm) => {
    const p = progress.find(x => x.kind === bm.kind) || {}
    return { ...bm, progress: p, status: STATUS[p.status] || STATUS.waiting_baseline }
  })
})

const adherence = computed(() => {
  const p = props.block.progress
  if (!p || !p.weeks_done) return null
  return `${p.done_hours} of ${p.planned_hours} planned hours done over ${p.weeks_done} week(s)`
})
</script>

<template>
  <div v-if="rows.length" class="mt-3">
    <div class="text-caption text-medium-emphasis mb-1">
      Benchmarks
      <span v-if="adherence"> · {{ adherence }}</span>
    </div>
    <div v-for="r in rows" :key="r.kind" class="bm py-1">
      <div class="d-flex align-center ga-2 flex-wrap">
        <span class="text-body-2">{{ r.label }}<template v-if="r.lift"> ({{ r.lift }})</template></span>
        <v-chip size="x-small" variant="tonal" :color="r.status.color">{{ r.status.label }}</v-chip>
        <span class="text-caption text-disabled">
          {{ r.name }}<template v-if="r.weeks?.length"> in week {{ r.weeks.join(', ') }}</template>
        </span>
      </div>
      <div class="text-caption text-medium-emphasis">
        <template v-if="r.baseline">
          from <span class="mono">{{ r.baseline.display }}</span>
          <template v-if="r.expected">
            · expected <span class="mono">{{ r.expected.display }}</span> by {{ r.expected.by }}
          </template>
          <template v-if="r.progress.latest">
            · latest <span class="mono">{{ r.progress.latest.display }}</span>
          </template>
        </template>
        <div v-if="r.expected?.fit" class="text-disabled">{{ r.expected.basis }}</div>
        <template v-if="!r.baseline">{{ r.progress.detail || 'The first test sets the baseline.' }}</template>
      </div>
      <div
        v-if="r.progress.detail && r.baseline && r.progress.status !== 'baseline_only'"
        class="text-caption text-disabled"
      >{{ r.progress.detail }}</div>
    </div>
  </div>
</template>

<style scoped>
.bm + .bm { border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity)); }
</style>
