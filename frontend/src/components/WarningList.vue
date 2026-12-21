<script setup>
defineProps({ warnings: { type: Array, default: () => [] } })

// Warnings are ADVISORY. The wording here matters: nothing was blocked, and
// the user is being informed, not corrected. See docs/training-model.md §3.
const tone = { strong: 'warning', moderate: 'info', mild: 'secondary' }
</script>

<template>
  <v-card flat color="surface" border>
    <v-card-text class="py-2">
      <div class="d-flex align-center ga-2 mb-1">
        <v-icon icon="mdi-information-outline" size="15" color="warning" />
        <span class="text-caption font-weight-medium">
          Sequencing notes — advisory, nothing is blocked
        </span>
      </div>
      <div v-for="(w, i) in warnings" :key="i" class="d-flex align-start ga-2 py-1">
        <v-chip size="x-small" variant="tonal" :color="tone[w.severity]" density="compact">
          {{ w.severity }}
        </v-chip>
        <span class="text-caption text-medium-emphasis">{{ w.message }}</span>
        <span v-if="w.date" class="text-caption text-disabled ml-auto mono">{{ w.date }}</span>
      </div>
    </v-card-text>
  </v-card>
</template>
