<script setup>
// How far a number is from your own average, which is the line in the middle.
// The shaded stretch is where to be; the dot is where you are.
defineProps({ gauge: { type: Object, required: true }, color: { type: String, default: 'info' } })
</script>

<template>
  <div class="gauge" tabindex="0">
    <div class="d-flex align-baseline ga-2">
      <span class="text-body-2">{{ gauge.label }}</span>
      <span class="text-caption flex-grow-1 text-right" :class="`text-${color}`">{{ gauge.level }}</span>
      <span class="mono text-body-2 value">{{ gauge.value }}</span>
    </div>
    <div class="scale">
      <div
        v-if="gauge.good_to" class="good"
        :style="{ left: `${gauge.good_from * 100}%`, right: `${(1 - gauge.good_to) * 100}%` }"
      />
      <div class="middle" />
      <div
        class="change"
        :style="{ left: `${Math.min(gauge.at, 0.5) * 100}%`, width: `${Math.abs(gauge.at - 0.5) * 100}%`, background: `rgb(var(--v-theme-${color}))` }"
      />
      <div class="dot" :style="{ left: `${gauge.at * 100}%`, background: `rgb(var(--v-theme-${color}))` }" />
    </div>
    <div class="note">{{ gauge.note }}</div>
    <v-tooltip activator="parent" location="top" max-width="320" open-delay="80" open-on-focus>
      <span class="text-caption">{{ gauge.meaning }}</span>
    </v-tooltip>
  </div>
</template>

<style scoped>
.gauge { padding: 5px 0 9px; cursor: help; }
.value { min-width: 48px; text-align: right; }
.scale { position: relative; height: 6px; margin: 4px 5px 0; border-radius: 3px; background: rgba(255, 255, 255, .1); }
.good { position: absolute; top: 0; bottom: 0; border-radius: 3px; background: rgba(62, 207, 142, .28); }
.middle { position: absolute; left: 50%; top: -5px; bottom: -5px; width: 2px; margin-left: -1px; background: rgba(255, 255, 255, .75); }
.change { position: absolute; top: 1px; bottom: 1px; }
.dot { position: absolute; top: -3px; width: 12px; height: 12px; margin-left: -6px; border-radius: 50%; border: 2px solid #15181f; }
.note { margin-top: 5px; font-size: 11px; line-height: 1.35; color: rgba(255, 255, 255, .6); }
</style>
