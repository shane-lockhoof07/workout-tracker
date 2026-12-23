<script setup>
import { useRoute } from 'vue-router'

// Tests and personal records are both measured results, and a PR can share its
// results with a test. They share one sidebar entry and switch with these
// tabs, each its own route (as GoalsTabs does).
const route = useRoute()
</script>

<template>
  <!-- Default density: compact tabs are 36px, under a comfortable tap. -->
  <v-tabs :model-value="route.path" color="primary" class="mb-4">
    <v-tab value="/testing" to="/testing" prepend-icon="mdi-clipboard-pulse-outline">Testing</v-tab>
    <v-tab value="/prs" to="/prs" prepend-icon="mdi-trophy-outline">PRs</v-tab>
  </v-tabs>
</template>
