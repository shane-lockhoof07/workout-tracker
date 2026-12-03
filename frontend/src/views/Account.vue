<script setup>
import { onMounted, ref } from 'vue'
import { api, errorText, me } from '../lib/api'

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

const usage = ref(null)
onMounted(async () => {
  loadDevices()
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

    <v-card class="mb-6 pa-4" color="surface" border>
      <h2 class="text-subtitle-1 mb-2">Sessions</h2>
      <p class="text-body-2 text-medium-emphasis mb-3">
        Signs out every other browser and phone, keeping this one.
      </p>
      <v-btn variant="tonal" @click="logoutEverywhere">Sign out everywhere else</v-btn>
      <span v-if="everywhereMsg" class="ml-3 text-body-2">{{ everywhereMsg }}</span>
    </v-card>

    <v-card class="mb-6 pa-4" color="surface" border>
      <h2 class="text-subtitle-1 mb-2">Devices</h2>
      <p class="text-body-2 text-medium-emphasis mb-3">
        A device such as the smart coaster logs drinks for you with its own token.
        The token is shown once; put it in the device's settings.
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
</style>
