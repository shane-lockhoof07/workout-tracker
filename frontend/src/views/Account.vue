<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, errorText, me } from '../lib/api'
import { dateLabel, toPounds } from '../lib/format'
import BikeSetup from '../components/BikeSetup.vue'

// Your own account: password, sessions, devices, and this month's AI spend.
// Devices and usage here are always your own, whoever you are viewing.

const current = ref('')
const next = ref('')
const again = ref('')
const pwBusy = ref(false)
const pwMsg = ref(null)

async function changePassword() {
  pwMsg.value = null
  if (next.value !== again.value) {
    pwMsg.value = { type: 'error', text: 'The new passwords do not match' }
    return
  }
  pwBusy.value = true
  try {
    await api.changePassword(current.value, next.value)
    current.value = next.value = again.value = ''
    pwMsg.value = { type: 'success', text: 'Password changed. Your other sessions were signed out.' }
  } catch (e) {
    pwMsg.value = { type: 'error', text: errorText(e) }
  } finally {
    pwBusy.value = false
  }
}

const everywhereMsg = ref('')
async function logoutEverywhere() {
  try {
    await api.logoutEverywhere()
    everywhereMsg.value = 'Every other session is signed out.'
  } catch (e) {
    everywhereMsg.value = errorText(e)
  }
}

const devices = ref([])
const deviceName = ref('')
const newToken = ref('')
const devMsg = ref('')

async function loadDevices() {
  try { devices.value = await api.devices(me.value.id) } catch (e) { devMsg.value = errorText(e) }
}
async function addDevice() {
  devMsg.value = ''
  try {
    const d = await api.createDevice(me.value.id, deviceName.value.trim())
    newToken.value = d.token
    deviceName.value = ''
    loadDevices()
  } catch (e) { devMsg.value = errorText(e) }
}
async function removeDevice(d) {
  if (!confirm(`Remove "${d.name}"? It will stop being able to log drinks.`)) return
  try { await api.deleteDevice(me.value.id, d.id); loadDevices() } catch (e) { devMsg.value = errorText(e) }
}

// Other apps that may read today's plan.
const apps = ref([])
const appName = ref('')
const newAppToken = ref('')
const appMsg = ref('')

async function loadApps() {
  try { apps.value = await api.appTokens(me.value.id) } catch (e) { appMsg.value = errorText(e) }
}
async function addApp() {
  appMsg.value = ''
  newAppToken.value = ''
  try {
    const t = await api.createAppToken(me.value.id, appName.value.trim())
    newAppToken.value = t.token
    appName.value = ''
    loadApps()
  } catch (e) { appMsg.value = errorText(e) }
}
async function removeApp(t) {
  if (!confirm(`Disconnect "${t.name}"? It will stop being able to read your plan.`)) return
  try { await api.deleteAppToken(me.value.id, t.id); loadApps() } catch (e) { appMsg.value = errorText(e) }
}

// The scale. Connecting leaves for Withings' own page and comes back here with
// a code in the address, which works once and for seconds.
const route = useRoute()
const router = useRouter()
const scale = ref(null)
const scaleBusy = ref(false)
const scaleMsg = ref(null)

async function loadScale() {
  try { scale.value = await api.withingsStatus(me.value.id) } catch { /* the card stays hidden */ }
}
async function onScale(work, done) {
  scaleBusy.value = true
  scaleMsg.value = null
  try {
    const r = await work()
    if (done) scaleMsg.value = { type: 'success', text: done(r) }
  } catch (e) {
    scaleMsg.value = { type: 'error', text: errorText(e) }
  } finally { scaleBusy.value = false }
  loadScale()
}
const weighIns = (r) => r.days ? `Read ${r.days} ${r.days === 1 ? 'day' : 'days'} of weigh-ins.` : 'No weigh-ins found yet.'
const connectScale = () => onScale(async () => {
  window.location.assign((await api.withingsStart(me.value.id)).url)
})
const syncScale = () => onScale(() => api.withingsSync(me.value.id), weighIns)
function disconnectScale() {
  if (!confirm('Disconnect Withings? Weights already here are kept.')) return
  onScale(() => api.withingsDisconnect(me.value.id))
}
async function finishScale() {
  const { withings_code: code, withings_state: state, withings_error: refused } = route.query
  if (!code && !refused) return loadScale()
  router.replace({ path: '/account' })
  if (refused) {
    scaleMsg.value = { type: 'info', text: 'Withings was not connected.' }
    return loadScale()
  }
  await onScale(() => api.withingsFinish(me.value.id, code, state), r => `Connected. ${weighIns(r)}`)
}
const weight = (kg) => me.value?.units === 'metric' ? `${kg.toFixed(1)} kg` : `${toPounds(kg).toFixed(1)} lb`

// Google Calendar, connected the same way.
const cal = ref(null)
const calBusy = ref(false)
const calMsg = ref(null)
// Google sends the browser back to one address. Started from another, they
// would arrive there signed out.
const calElsewhere = computed(() => !!cal.value?.host && cal.value.host !== window.location.host)

async function loadCal() {
  try { cal.value = await api.calendarStatus(me.value.id) } catch { /* the card stays hidden */ }
  loadCalendars()
}
// Which calendars count as busy. Listed by Google, so it comes after the card.
const calendars = ref([])
const counted = ref([])
const calListFailed = ref(false)
async function loadCalendars() {
  calListFailed.value = false
  if (!cal.value?.connected || cal.value.signed_out) { calendars.value = []; return }
  try {
    calendars.value = await api.calendarList(me.value.id)
    counted.value = calendars.value.filter(c => c.counted).map(c => c.id)
  } catch { calListFailed.value = true }
}
const calChanges = computed(() => Object.fromEntries(calendars.value
  .filter(c => c.counted !== counted.value.includes(c.id))
  .map(c => [c.id, !c.counted])))
const saveCalendars = () => onCal(() => api.calendarChoose(me.value.id, calChanges.value), calDone)
async function onCal(work, done) {
  calBusy.value = true
  calMsg.value = null
  try {
    const r = await work()
    if (done) calMsg.value = { type: 'success', text: done(r) }
  } catch (e) {
    calMsg.value = { type: 'error', text: errorText(e) }
  } finally { calBusy.value = false }
  loadCal()
}
const calDone = (r) =>
  `Up to date: ${r.changed} ${r.changed === 1 ? 'workout' : 'workouts'} changed on your calendar, `
  + `${r.busy_days} of the next 56 days have something on.`
const connectCal = () => onCal(async () => {
  window.location.assign((await api.calendarStart(me.value.id)).url)
})
const syncCal = () => onCal(() => api.calendarSync(me.value.id), calDone)
function disconnectCal() {
  if (!confirm('Disconnect Google Calendar? Plans stop working around your busy times. The Training calendar stays in Google until you delete it there.')) return
  onCal(() => api.calendarDisconnect(me.value.id))
}
async function finishCal() {
  const { calendar_code: code, calendar_state: state, calendar_error: refused } = route.query
  if (!code && !refused) return loadCal()
  router.replace({ path: '/account' })
  if (refused) {
    calMsg.value = { type: 'info', text: 'Google Calendar was not connected.' }
    return loadCal()
  }
  await onCal(() => api.calendarFinish(me.value.id, code, state), r => `Connected. ${calDone(r)}`)
}

const usage = ref(null)
onMounted(async () => {
  finishScale()
  finishCal()
  loadDevices()
  loadApps()
  try { usage.value = await api.aiUsage(me.value.id) } catch { /* optional */ }
})

const fmt = (d) => d ? new Date(d).toLocaleString() : 'never'
</script>

<template>
  <v-container class="py-6" style="max-width: 760px">
    <h1 class="text-h5 mb-1">Account</h1>
    <p class="text-medium-emphasis mb-6">
      Signed in as <strong>{{ me?.name }}</strong> ({{ me?.username }}){{ me?.admin ? ', administrator' : '' }}.
    </p>

    <v-card class="mb-6 pa-4" color="surface" border>
      <h2 class="text-subtitle-1 mb-3">Change password</h2>
      <form @submit.prevent="changePassword">
        <v-text-field v-model="current" label="Current password" type="password"
          autocomplete="current-password" variant="outlined" density="compact" />
        <v-text-field v-model="next" label="New password (10 or more characters)" type="password"
          autocomplete="new-password" variant="outlined" density="compact" />
        <v-text-field v-model="again" label="New password again" type="password"
          autocomplete="new-password" variant="outlined" density="compact" />
        <v-alert v-if="pwMsg" :type="pwMsg.type" variant="tonal" density="compact" class="mb-3">
          {{ pwMsg.text }}
        </v-alert>
        <v-btn type="submit" color="primary" variant="flat" :loading="pwBusy"
          :disabled="!current || next.length < 10">Change password</v-btn>
      </form>
    </v-card>

    <BikeSetup v-if="me" :user="me.id" />

    <v-card class="mb-6 pa-4" color="surface" border>
      <h2 class="text-subtitle-1 mb-2">Sessions</h2>
      <p class="text-body-2 text-medium-emphasis mb-3">
        Signs out every other browser and phone, keeping this one.
      </p>
      <v-btn variant="tonal" @click="logoutEverywhere">Sign out everywhere else</v-btn>
      <span v-if="everywhereMsg" class="ml-3 text-body-2">{{ everywhereMsg }}</span>
    </v-card>

    <v-card v-if="scale?.configured || scaleMsg" class="mb-6 pa-4" color="surface" border>
      <h2 class="text-subtitle-1 mb-2">Withings scale</h2>
      <p class="text-body-2 text-medium-emphasis mb-3">
        <template v-if="scale?.signed_out">Withings has signed you out, so new weigh-ins are not arriving.</template>
        <template v-else-if="scale?.connected">
          Connected. Your weight is read every hour during the day.
          <template v-if="scale.last_date">Latest: {{ weight(scale.last_weight_kg) }}, {{ dateLabel(scale.last_date) }}.</template>
        </template>
        <template v-else>Uses your weigh-ins for ruck load and power-to-weight.</template>
      </p>
      <div class="d-flex ga-2 flex-wrap">
        <v-btn v-if="!scale?.connected || scale?.signed_out" color="primary" variant="flat" :loading="scaleBusy"
          @click="connectScale">Connect Withings</v-btn>
        <v-btn v-else variant="tonal" :loading="scaleBusy" @click="syncScale">Sync now</v-btn>
        <v-btn v-if="scale?.connected" variant="text" :disabled="scaleBusy" @click="disconnectScale">Disconnect</v-btn>
      </div>
      <v-alert v-if="scaleMsg" :type="scaleMsg.type" variant="tonal" density="compact" class="mt-3">{{ scaleMsg.text }}</v-alert>
    </v-card>

    <v-card v-if="cal?.configured || calMsg" class="mb-6 pa-4" color="surface" border>
      <h2 class="text-subtitle-1 mb-2">Google Calendar</h2>
      <p class="text-body-2 text-medium-emphasis mb-3">
        <template v-if="cal?.signed_out">Google has signed you out, so your calendar is not being read or updated.</template>
        <template v-else-if="cal?.connected">
          Connected, and updated every 15 minutes. Plans work around whatever is marked Busy. Move workouts
          here rather than in Google, where they are put back.
        </template>
        <template v-else>
          Plans around whatever is marked Busy, and puts your workouts on a "Training" calendar. The app sees
          when you are busy, never what with. All-day events start as Free in Google: mark a trip Busy.
        </template>
      </p>
      <p v-if="calElsewhere && (!cal?.connected || cal?.signed_out)" class="text-body-2 mb-3">
        To connect, open the app at <strong>{{ cal.host }}</strong> and sign in there.
      </p>
      <fieldset v-if="calendars.length" class="calendars mb-3" :disabled="calBusy">
        <legend class="text-body-2">Count as busy</legend>
        <v-checkbox v-for="c in calendars" :key="c.id" v-model="counted" :value="c.id" :disabled="calBusy"
          :label="c.main ? `${c.name} (main)` : c.name" color="primary" hide-details />
        <v-btn v-if="Object.keys(calChanges).length" class="mt-1" color="primary" variant="flat" min-height="44"
          :loading="calBusy" @click="saveCalendars">Save calendars</v-btn>
      </fieldset>
      <p v-else-if="calListFailed" class="text-body-2 mb-3">Your calendars could not be listed. Try again later.</p>
      <div class="d-flex ga-2 flex-wrap">
        <v-btn v-if="!cal?.connected || cal?.signed_out" color="primary" variant="flat" :loading="calBusy"
          :disabled="calElsewhere" @click="connectCal">Connect Google Calendar</v-btn>
        <v-btn v-else variant="tonal" :loading="calBusy" @click="syncCal">Sync now</v-btn>
        <v-btn v-if="cal?.connected" variant="text" :disabled="calBusy" @click="disconnectCal">Disconnect</v-btn>
      </div>
      <v-alert v-if="calMsg" :type="calMsg.type" variant="tonal" density="compact" class="mt-3">{{ calMsg.text }}</v-alert>
    </v-card>

    <v-card class="mb-6 pa-4" color="surface" border>
      <h2 class="text-subtitle-1 mb-2">Devices</h2>
      <p class="text-body-2 text-medium-emphasis mb-3">
        A device such as the smart coaster logs drinks for you with its own token.
        The token is shown once; put it in the device's settings.
        A phone can log drinks from its home screen the same way:
        <a href="https://github.com/shane-lockhoof07/workout-tracker/blob/main/docs/phone-widget.md"
          target="_blank" rel="noopener">set up the widget</a>.
      </p>
      <v-table v-if="devices.length" density="compact" class="mb-3">
        <thead><tr><th>Name</th><th>Added</th><th>Last seen</th><th /></tr></thead>
        <tbody>
          <tr v-for="d in devices" :key="d.id">
            <td>{{ d.name }}</td>
            <td>{{ fmt(d.created_at) }}</td>
            <td>{{ fmt(d.last_seen) }}</td>
            <td class="text-right">
              <v-btn size="small" variant="text" color="error" @click="removeDevice(d)">Remove</v-btn>
            </td>
          </tr>
        </tbody>
      </v-table>
      <div class="d-flex ga-2 align-center">
        <v-text-field v-model="deviceName" label="Device name" variant="outlined"
          density="compact" hide-details style="max-width: 260px" />
        <v-btn variant="tonal" :disabled="!deviceName.trim()" @click="addDevice">Add device</v-btn>
      </div>
      <v-alert v-if="newToken" type="success" variant="tonal" density="compact" class="mt-3">
        Device token (shown once): <code class="token">{{ newToken }}</code>
      </v-alert>
      <v-alert v-if="devMsg" type="error" variant="tonal" density="compact" class="mt-3">{{ devMsg }}</v-alert>
    </v-card>

    <v-card class="mb-6 pa-4" color="surface" border>
      <h2 class="text-subtitle-1 mb-2">Connected apps</h2>
      <p class="text-body-2 text-medium-emphasis mb-3">
        Lets another app, such as your morning newspaper, read the sessions planned for you today.
        It can't change anything or see the rest of your training. The token is shown once; paste it into that app.
      </p>
      <v-table v-if="apps.length" density="compact" class="mb-3">
        <thead><tr><th>Name</th><th>Added</th><th>Last used</th><th /></tr></thead>
        <tbody>
          <tr v-for="t in apps" :key="t.id">
            <td>{{ t.name }}</td>
            <td>{{ fmt(t.created_at) }}</td>
            <td>{{ fmt(t.last_used) }}</td>
            <td class="text-right">
              <v-btn size="small" variant="text" color="error" @click="removeApp(t)">Disconnect</v-btn>
            </td>
          </tr>
        </tbody>
      </v-table>
      <div class="d-flex ga-2 align-center">
        <v-text-field v-model="appName" label="App name" variant="outlined"
          density="compact" hide-details style="max-width: 260px" />
        <v-btn variant="tonal" :disabled="!appName.trim()" @click="addApp">Connect app</v-btn>
      </div>
      <v-alert v-if="newAppToken" type="success" variant="tonal" density="compact" class="mt-3">
        App token (shown once): <code class="token">{{ newAppToken }}</code>
      </v-alert>
      <v-alert v-if="appMsg" type="error" variant="tonal" density="compact" class="mt-3">{{ appMsg }}</v-alert>
    </v-card>

    <v-card v-if="usage && usage.enabled !== false" class="pa-4" color="surface" border>
      <h2 class="text-subtitle-1 mb-2">AI this month</h2>
      <p class="text-body-2">
        ${{ usage.spent_usd.toFixed(2) }} of ${{ usage.limit_usd.toFixed(2) }}
        ({{ usage.calls }} calls). Past the limit, planning uses the built-in
        planner until next month.
      </p>
      <v-progress-linear :model-value="Math.min(100, 100 * usage.spent_usd / (usage.limit_usd || 1))"
        color="primary" height="6" rounded />
    </v-card>
  </v-container>
</template>

<style scoped>
.token { word-break: break-all; user-select: all; }
.calendars { border: 0; padding: 0; min-width: 0; }
</style>
