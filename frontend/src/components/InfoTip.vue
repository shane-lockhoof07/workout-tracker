<script setup>
// A small explainer attached to a chart or metric. Charts like CTL/ATL are only
// legible if you already know the convention; this says so in place rather than
// assuming it.
defineProps({
  title: { type: String, default: '' },
  width: { type: Number, default: 380 },
})
</script>

<template>
  <v-menu :close-on-content-click="false" location="bottom end">
    <template #activator="{ props }">
      <v-btn
        v-bind="props" icon="mdi-information-outline" size="x-small"
        variant="text" color="secondary"
      />
    </template>
    <v-card color="surface" border :width="width" class="pa-3">
      <div v-if="title" class="text-caption font-weight-medium mb-2">{{ title }}</div>
      <div class="text-caption info-body"><slot /></div>
    </v-card>
  </v-menu>
</template>

<style scoped>
.info-body :deep(p) { margin-bottom: 8px; line-height: 1.55; }
.info-body :deep(p:last-child) { margin-bottom: 0; }
.info-body :deep(strong) { color: rgba(255, 255, 255, .92); }
.info-body :deep(.k) {
  display: inline-block; width: 10px; height: 3px;
  border-radius: 2px; margin-right: 5px; vertical-align: middle;
}
.info-body :deep(ul) { margin: 0 0 8px 0; padding-left: 16px; }
.info-body :deep(li) { margin-bottom: 4px; }
</style>
