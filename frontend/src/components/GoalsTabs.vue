<script setup>
import { useRoute } from 'vue-router'

// Goals & Events and Readiness are one subject seen two ways: what you are
// aiming at, and how ready you are for it. They share one sidebar entry and
// switch with these tabs. Each tab is still its own route, so links to
// /readiness and bookmarks keep working.
const route = useRoute()
</script>

<template>
  <!-- Default density: compact tabs are 36px, under a comfortable tap. -->
  <v-tabs :model-value="route.path" color="primary" class="mb-4">
    <v-tab value="/goals" to="/goals" prepend-icon="mdi-target">Goals &amp; events</v-tab>
    <v-tab value="/readiness" to="/readiness" prepend-icon="mdi-chart-arc">Readiness</v-tab>
  </v-tabs>
</template>
