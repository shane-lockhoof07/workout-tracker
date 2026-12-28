<script setup>
import { ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api, currentUser, errorText, me } from '../lib/api'
import { dateLabel, isoDate, sport } from '../lib/format'
import MaintenanceEditor from '../components/MaintenanceEditor.vue'

// Equipment jobs and how close each is to being due. The server adds up the
// use (internal/maintenance.go) and answers every change with the new list.
const data = ref(null)
const error = ref('')
const busy = ref(0)
const open = ref({}) // whose details are showing
const doneOn = ref({}) // a day other than today, by job

// A notification is about the owner of the phone, whoever was looked at last.
if (useRoute().query.mine !== undefined && me.value) currentUser.value = me.value.id

async function load() {
  error.value = ''
  data.value = null
  const uid = currentUser.value
  try {
    const got = await api.maintenance()
    if (uid === currentUser.value) data.value = got
  } catch (e) { error.value = errorText(e, 'Could not load maintenance') }
}
watch(currentUser, load, { immediate: true })

async function act(id, run) {
  busy.value = id
  error.value = ''
  try {
    data.value = await run()
    delete doneOn.value[id]
  } catch (e) {
    error.value = errorText(e, 'That did not save. Try again.')
  } finally { busy.value = 0 }
}

const editing = ref(null)
const showEditor = ref(false)
function edit(m) { editing.value = m; showEditor.value = true }

const STATUS = {
  due: { color: 'error', label: 'Due' },
  soon: { color: 'warning', label: 'Soon' },
  ok: { color: 'success', label: '' },
}
function counting(m) {
  if (m.measure === 'days') return 'By the calendar'
  let what = 'Every session'
  if (m.gear_id) what = m.gear_name || 'Gear no longer in Garmin'
  else if (m.sport) what = `All ${sport(m.sport).label.toLowerCase()} sessions`
  return m.indoor ? what : `${what}, outdoors only`
}
</script>

<template>
  <div class="pa-4" style="max-width: 760px">
    <div class="d-flex align-center ga-2 mb-3">
      <span class="text-body-1 font-weight-medium">Maintenance</span>
      <v-spacer />
      <v-btn v-if="data" variant="tonal" height="44" prepend-icon="mdi-plus" @click="edit(null)">New job</v-btn>
    </div>
    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3">{{ error }}</v-alert>
    <v-progress-linear v-if="!data && !error" indeterminate color="primary" />

    <template v-if="data">
      <v-card v-if="!data.items.length" flat color="surface" border>
        <v-card-text class="text-body-2 text-medium-emphasis">
          Nothing to look after yet. Add a job, such as greasing your chain every 150 miles or
          defogging your goggles every second swim, and it will tell you when it is due.
        </v-card-text>
      </v-card>

      <v-card v-for="m in data.items" :key="m.id" flat color="surface" border class="mb-3">
        <v-card-text class="py-3">
          <div class="d-flex align-center ga-2">
            <div class="flex-grow-1" style="min-width: 0">
              <div class="text-body-1 font-weight-medium name">{{ m.name }}</div>
              <div class="text-caption text-medium-emphasis">{{ counting(m) }}</div>
            </div>
            <v-chip v-if="STATUS[m.status].label" size="small" variant="tonal" :color="STATUS[m.status].color">
              {{ STATUS[m.status].label }}
            </v-chip>
            <v-btn
              icon="mdi-pencil-outline" variant="text" size="small" width="44" height="44" :aria-label="`Edit: ${m.name}`"
              @click="edit(m)"
            />
          </div>
          <v-progress-linear
            :model-value="Math.min(100, m.percent)" :color="STATUS[m.status].color" height="8" rounded class="my-2"
            :aria-label="m.progress"
          />
          <div class="d-flex flex-wrap justify-space-between text-caption" style="column-gap: 12px">
            <span class="mono">{{ m.progress }}</span>
            <span class="text-medium-emphasis">
              {{ m.last_done ? 'Last done' : 'Counting since' }} {{ dateLabel(m.last_done || m.since) }}
            </span>
          </div>
          <v-alert v-if="m.gear_missing" type="warning" variant="tonal" density="compact" class="text-caption mt-2">
            Garmin no longer lists this gear, so nothing is being counted. Edit the job to pick another.
          </v-alert>
          <div v-if="m.notes" class="text-body-2 mt-2 name" style="white-space: pre-line">{{ m.notes }}</div>

          <div class="d-flex align-center ga-2 mt-2">
            <v-btn
              height="44" color="success" :variant="m.status === 'due' ? 'flat' : 'tonal'" class="text-none"
              prepend-icon="mdi-check" :loading="busy === m.id" :disabled="!!busy"
              @click="act(m.id, () => api.maintenanceDone(m.id))"
            >Done today</v-btn>
            <v-spacer />
            <v-btn
              height="44" variant="text" class="text-none" :aria-expanded="!!open[m.id]"
              :append-icon="open[m.id] ? 'mdi-chevron-up' : 'mdi-chevron-down'" @click="open[m.id] = !open[m.id]"
            >More</v-btn>
          </div>

          <div v-if="open[m.id]" class="mt-3">
            <div class="d-flex align-center ga-2">
              <v-text-field
                v-model="doneOn[m.id]" label="Done on another day" type="date" :min="m.since" :max="isoDate(new Date())"
                variant="outlined" density="comfortable" hide-details
              />
              <v-btn
                height="44" variant="tonal" class="text-none" :disabled="!doneOn[m.id] || !!busy"
                @click="act(m.id, () => api.maintenanceDone(m.id, doneOn[m.id]))"
              >Save</v-btn>
            </div>
            <template v-if="m.history.length">
              <div class="d-flex align-center mt-3">
                <span class="text-caption font-weight-medium">History</span>
                <v-spacer />
                <v-btn
                  height="44" variant="text" size="small" class="text-none" :disabled="!!busy"
                  @click="act(m.id, () => api.undoMaintenance(m.id))"
                >Undo the last one</v-btn>
              </div>
              <div v-for="(h, i) in m.history" :key="i" class="d-flex justify-space-between text-caption py-1">
                <span>{{ dateLabel(h.date) }}</span>
                <span class="mono text-medium-emphasis">after {{ h.used }}</span>
              </div>
            </template>
          </div>
        </v-card-text>
      </v-card>
      <p class="text-caption text-medium-emphasis">
        Jobs that are due show on the dashboard. For a message on your phone, turn on notifications
        under <router-link to="/report" class="text-primary">Weekly report</router-link>.
      </p>
      <MaintenanceEditor
        v-model="showEditor" :item="editing" :gear="data.gear" :distance-unit="data.distance_unit" @saved="data = $event"
      />
    </template>
  </div>
</template>

<style scoped>
.name { overflow-wrap: anywhere; }
</style>
