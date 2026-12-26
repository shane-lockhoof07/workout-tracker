<script setup>
import { computed, ref } from 'vue'
import { sport, mins, isoDate, STATUS } from '../lib/format'
import { currentUser, me } from '../lib/api'
import SessionCard from './SessionCard.vue'
import SessionEditor from './SessionEditor.vue'

// Today and the days after it, side by side: what is coming, at a glance. A
// click opens that workout here, over the page.
const props = defineProps({
  days: { type: Array, default: () => [] },
  recovery: { type: Object, default: null },
  tone: { type: Function, required: true },
})
const emit = defineEmits(['changed'])
const today = isoDate(new Date())
const open = ref(false)
const editing = ref(false)
const picked = ref(null)
const actual = computed(() => props.days.flatMap(d => d.activities)
  .find(a => a.id === picked.value?.linked_activity_id) || null)
function show(s) {
  picked.value = s
  open.value = true
}
function edit() {
  open.value = false
  editing.value = true
}
const name = (iso, i) => (i === 0 ? 'Today' : i === 1 ? 'Tomorrow'
  : new Date(iso + 'T00:00:00').toLocaleDateString(undefined, { weekday: 'long' }))
const short = (iso) => new Date(iso + 'T00:00:00').toLocaleDateString(undefined, { month: 'short', day: 'numeric' })
const done = (s) => ['completed', 'modified', 'substituted'].includes(s.status)
// The lifting still to do today, for the person signed in.
const canStart = (s) => s.sport === 'strength' && s.date === today && s.status === 'planned' &&
  currentUser.value === me.value?.id
</script>

<template>
  <v-card flat color="surface" border class="mb-3">
    <v-card-text class="pa-3">
      <div class="strip">
        <div v-for="(d, i) in days" :key="d.date" class="day" :class="{ today: i === 0 }">
          <div class="d-flex align-baseline ga-2 mb-2">
            <span class="text-body-2 font-weight-medium">{{ name(d.date, i) }}</span>
            <span class="text-caption text-medium-emphasis">{{ short(d.date) }}</span>
          </div>
          <div v-if="!d.sessions.length" class="text-caption text-disabled">Rest day</div>
          <button
            v-for="s in d.sessions" :key="s.id" type="button" aria-haspopup="dialog"
            class="tile" :class="{ done: done(s) }" :style="{ borderLeftColor: sport(s.sport).color }"
            @click="show(s)"
          >
            <span class="d-flex align-start ga-1">
              <v-icon :icon="sport(s.sport).icon" :color="sport(s.sport).color" size="14" class="mt-1 flex-shrink-0" />
              <span class="title">{{ s.title }}</span>
            </span>
            <span class="d-flex align-center ga-1 text-caption text-medium-emphasis">
              <span class="mono">{{ s.start_time }}</span> · {{ mins(s.duration_min) }}
              <v-icon v-if="s.key" icon="mdi-star" color="warning" size="12" aria-label="Key session" />
              <v-icon
                v-if="s.status !== 'planned'" size="13" :color="(STATUS[s.status] || STATUS.planned).color"
                :icon="done(s) ? 'mdi-check-circle' : 'mdi-close-circle-outline'"
                :aria-label="(STATUS[s.status] || STATUS.planned).label"
              />
            </span>
          </button>
          <v-btn
            v-for="s in i === 0 ? d.sessions.filter(canStart) : []" :key="'go' + s.id"
            :to="`/workout?session=${s.id}`" size="small" variant="tonal" color="primary" block
            prepend-icon="mdi-play"
          >Start</v-btn>
        </div>
      </div>

      <div class="d-flex align-center flex-wrap ga-2 mt-2">
        <template v-if="recovery">
          <v-icon :icon="tone(recovery.tone).icon" :color="tone(recovery.tone).color" size="16" />
          <span class="text-caption foot">
            <span class="font-weight-medium mr-1">{{ recovery.headline }}.</span>
            <span class="text-medium-emphasis">{{ recovery.detail }}</span>
          </span>
        </template>
        <v-spacer />
        <v-btn to="/schedule" variant="text" size="small" color="primary">Schedule →</v-btn>
      </div>
    </v-card-text>
  </v-card>

  <v-dialog v-model="open" max-width="680" scrollable>
    <v-card v-if="picked" color="surface">
      <v-card-title class="d-flex align-center text-body-1">
        {{ new Date(picked.date + 'T00:00:00').toLocaleDateString(undefined, { weekday: 'long', month: 'long', day: 'numeric' }) }}
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" size="small" aria-label="Close" @click="open = false" />
      </v-card-title>
      <v-card-text class="pt-0 opened"><SessionCard :session="picked" :actual="actual" expanded /></v-card-text>
      <v-card-actions>
        <v-btn to="/schedule" variant="text">Open schedule</v-btn>
        <v-spacer />
        <v-btn variant="tonal" color="primary" @click="edit">Edit</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
  <SessionEditor
    v-model="editing" :session="picked" :actual="actual" @saved="emit('changed')" @deleted="emit('changed')"
  />
</template>

<style scoped>
.strip { display: grid; grid-template-columns: 1.35fr repeat(5, minmax(0, 1fr)); gap: 8px; }
.day { min-width: 0; padding: 8px; border-radius: 8px; }
.day.today { background: rgba(var(--v-theme-primary), .09); outline: 1px solid rgba(var(--v-theme-primary), .35); }
.tile {
  display: block; width: 100%; text-align: left; color: inherit; text-decoration: none; cursor: pointer;
  background: rgba(255, 255, 255, .04); border: 0; border-left: 3px solid; border-radius: 5px;
  padding: 5px 7px; margin-bottom: 6px;
}
.tile:hover { background: rgba(255, 255, 255, .08); }
.tile.done { opacity: .55; }
.title {
  font-size: 13px; line-height: 1.35;
  display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden;
}
/* Opened to be read, so a finished workout is not greyed out here. */
.opened :deep(.session) { opacity: 1; }
.foot { flex: 1 1 300px; }
/* Narrow screens: the same strip, swiped sideways. */
@media (max-width: 959px) {
  .strip { grid-template-columns: none; grid-auto-flow: column; grid-auto-columns: 150px; overflow-x: auto; padding: 1px; }
}
</style>
