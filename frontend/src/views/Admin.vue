<script setup>
import { computed, onMounted, ref } from 'vue'
import { api, errorText, me, users as householdUsers } from '../lib/api'
import WorkoutLibrary from '../components/WorkoutLibrary.vue'
import UpdatePanel from '../components/UpdatePanel.vue'

// Administration: accounts, AI settings, the workout library, and the audit log. The server
// refuses all of it to non-admins; the menu entry is hidden for them too.

const tab = ref('users')
const error = ref('')
const notice = ref('')

function fail(e) { error.value = errorText(e); notice.value = '' }
function ok(msg) { notice.value = msg; error.value = '' }

// --- users ------------------------------------------------------------------
const accounts = ref([])
const newUser = ref({ username: '', name: '', password: '', admin: false })

async function loadUsers() {
  try { accounts.value = await api.adminUsers() } catch (e) { fail(e) }
}
async function createUser() {
  try {
    await api.adminCreateUser({ ...newUser.value, username: newUser.value.username.trim().toLowerCase() })
    ok(`Created ${newUser.value.username}.`)
    newUser.value = { username: '', name: '', password: '', admin: false }
    loadUsers()
    api.loadUsers()
  } catch (e) { fail(e) }
}
async function patchUser(u, patch, msg) {
  try { await api.adminUpdateUser(u.id, patch); ok(msg); loadUsers() } catch (e) { fail(e) }
}
async function resetPassword(u) {
  const pw = prompt(`New password for ${u.username} (10 or more characters). Their sessions end.`)
  if (!pw) return
  try { await api.adminResetPassword(u.id, pw); ok(`Password reset for ${u.username}.`) } catch (e) { fail(e) }
}

// --- AI ---------------------------------------------------------------------
const ai = ref(null)
const providerForm = ref({ name: '', kind: 'ollama', base_url: '', api_key: '' })
const testModel = ref({})
const testResult = ref({})
const routeEdits = ref({})
const limitDollars = ref('')

const providerItems = computed(() => [
  { title: 'Default (local model)', value: null },
  ...(ai.value?.providers || []).map(p => ({ title: `${p.name} (${p.kind})`, value: p.id })),
])
const fallbackItems = [
  { title: 'Automatic', value: '' },
  { title: 'Off', value: 'off' },
]
// What an empty field means depends on where the route runs: a Claude model with
// no provider uses the server's key, any other route without one runs locally.
function routeDefault(r) {
  const e = routeEdits.value[r.route]
  const kind = ai.value.providers.find(p => p.id === e.provider_id)?.kind
  const local = kind ? kind === 'ollama' : !e.model.startsWith('claude-')
  return local ? { ...ai.value.local_default, model: r.local_model } : { model: r.default.Model, effort: r.default.Effort }
}
const testDefault = (p) => p.kind === 'ollama' ? ai.value.local_default.model : 'claude-haiku-5-5'
// 'none' turns a local model's thinking off (Ollama); the cloud ignores it.
const effortItems = ['', 'none', 'low', 'medium', 'high', 'xhigh', 'max']

async function loadAI() {
  try {
    ai.value = await api.aiSettings()
    limitDollars.value = (ai.value.default_limit_cents / 100).toFixed(2)
    const edits = {}
    for (const r of ai.value.routes) {
      edits[r.route] = {
        provider_id: r.provider_id ?? null, model: r.model || '', effort: r.effort || '',
        fallback: r.fallback || '', backup_provider_id: r.backup_provider_id ?? null,
        backup_model: r.backup_model || '', backup_effort: r.backup_effort || '',
      }
    }
    routeEdits.value = edits
  } catch (e) { fail(e) }
}
async function addProvider() {
  const f = providerForm.value
  try {
    await api.aiCreateProvider({ name: f.name.trim(), kind: f.kind, base_url: f.base_url.trim(),
      api_key: f.api_key.trim() || undefined })
    ok(`Added ${f.name}.`)
    providerForm.value = { name: '', kind: 'ollama', base_url: '', api_key: '' }
    loadAI()
  } catch (e) { fail(e) }
}
async function replaceKey(p) {
  const key = prompt(`New API key for ${p.name} (empty removes it)`)
  if (key === null) return
  try { await api.aiUpdateProvider(p.id, { api_key: key.trim() }); ok(`Key updated for ${p.name}.`); loadAI() } catch (e) { fail(e) }
}
async function deleteProvider(p) {
  if (!confirm(`Delete ${p.name}? Routes using it fall back to the defaults.`)) return
  try { await api.aiDeleteProvider(p.id); ok(`Deleted ${p.name}.`); loadAI() } catch (e) { fail(e) }
}
async function testProvider(p) {
  testResult.value = { ...testResult.value, [p.id]: 'Testing…' }
  try {
    const r = await api.aiTestProvider(p.id, testModel.value[p.id] || testDefault(p))
    testResult.value = { ...testResult.value, [p.id]: r.ok ? `Works (${r.model}, ${r.latency_ms} ms)` : `Failed: ${r.error}` }
  } catch (e) {
    testResult.value = { ...testResult.value, [p.id]: `Failed: ${errorText(e)}` }
  }
}
async function saveRoute(name) {
  const r = routeEdits.value[name]
  try { await api.aiSaveRoute(name, r); ok(`Saved ${name}.`); loadAI() } catch (e) { fail(e) }
}
async function saveDefaultLimit() {
  const c = Math.round(parseFloat(limitDollars.value) * 100)
  if (!(c >= 0)) return fail({ message: 'Enter an amount in dollars' })
  try { await api.aiSetDefaultLimit(c); ok('Default limit saved.'); loadAI() } catch (e) { fail(e) }
}
async function setUserLimit(u) {
  const v = prompt(`Monthly AI limit for ${nameOf(u.user_id)} in dollars (empty = the default)`, u.own_limit ? u.limit_usd.toFixed(2) : '')
  if (v === null) return
  const cents = v.trim() === '' ? -1 : Math.round(parseFloat(v) * 100)
  if (!(cents >= -1)) return fail({ message: 'Enter an amount in dollars' })
  try { await api.aiSetUserLimit(u.user_id, cents); ok('Limit saved.'); loadAI() } catch (e) { fail(e) }
}
const nameOf = (id) => householdUsers.value.find(u => u.id === id)?.name || `User ${id}`

// --- audit --------------------------------------------------------------
const audit = ref([])
async function loadAudit() {
  try { audit.value = await api.adminAudit(300) } catch (e) { fail(e) }
}

onMounted(() => { loadUsers(); loadAI(); loadAudit() })
const fmt = (d) => d ? new Date(d).toLocaleString() : '—'
</script>

<template>
  <v-container class="py-6" style="max-width: 1100px">
    <h1 class="text-h5 mb-4">Administration</h1>
    <v-alert v-if="!me?.admin" type="warning" variant="tonal">Administrators only.</v-alert>
    <template v-else>
      <v-tabs v-model="tab" class="mb-4" color="primary">
        <v-tab value="users">Users</v-tab>
        <v-tab value="ai">AI</v-tab>
        <v-tab value="library">Workout library</v-tab>
        <v-tab value="audit" @click="loadAudit">Audit log</v-tab>
        <v-tab value="update">Updates</v-tab>
      </v-tabs>
      <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4" closable
        @click:close="error = ''">{{ error }}</v-alert>
      <v-alert v-if="notice" type="success" variant="tonal" density="compact" class="mb-4" closable
        @click:close="notice = ''">{{ notice }}</v-alert>

      <v-window v-model="tab">
        <!-- Users -->
        <v-window-item value="users">
          <v-card color="surface" border class="mb-6">
            <v-table density="comfortable">
              <thead><tr><th>User</th><th>Role</th><th>Status</th><th>Last sign-in</th><th /></tr></thead>
              <tbody>
                <tr v-for="u in accounts" :key="u.id">
                  <td><strong>{{ u.name }}</strong> <span class="text-medium-emphasis">{{ u.username }}</span></td>
                  <td>{{ u.admin ? 'Admin' : 'Member' }}</td>
                  <td>
                    <span v-if="!u.active" class="text-error">Deactivated</span>
                    <span v-else-if="!u.password_set" class="text-warning">No password yet</span>
                    <span v-else>Active</span>
                  </td>
                  <td>{{ fmt(u.last_login) }}</td>
                  <td class="text-right text-no-wrap">
                    <v-btn size="small" variant="text" @click="resetPassword(u)">Set password</v-btn>
                    <v-btn size="small" variant="text"
                      @click="patchUser(u, { admin: !u.admin }, `${u.username} is now ${u.admin ? 'a member' : 'an admin'}.`)">
                      {{ u.admin ? 'Make member' : 'Make admin' }}
                    </v-btn>
                    <v-btn v-if="u.id !== me.id" size="small" variant="text" :color="u.active ? 'error' : undefined"
                      @click="patchUser(u, { active: !u.active }, `${u.username} ${u.active ? 'deactivated' : 'reactivated'}.`)">
                      {{ u.active ? 'Deactivate' : 'Reactivate' }}
                    </v-btn>
                  </td>
                </tr>
              </tbody>
            </v-table>
          </v-card>
          <v-card color="surface" border class="pa-4">
            <h2 class="text-subtitle-1 mb-3">Add a user</h2>
            <form class="d-flex flex-wrap ga-3 align-center" @submit.prevent="createUser">
              <v-text-field v-model="newUser.username" label="Username" density="compact" variant="outlined"
                hide-details autocomplete="off" style="max-width: 180px" />
              <v-text-field v-model="newUser.name" label="Name" density="compact" variant="outlined"
                hide-details style="max-width: 200px" />
              <v-text-field v-model="newUser.password" label="Password" type="password" density="compact"
                variant="outlined" hide-details autocomplete="new-password" style="max-width: 200px" />
              <v-checkbox v-model="newUser.admin" label="Admin" density="compact" hide-details />
              <v-btn type="submit" color="primary" variant="flat"
                :disabled="!newUser.username || !newUser.name || newUser.password.length < 10">Add</v-btn>
            </form>
          </v-card>
        </v-window-item>

        <!-- AI -->
        <v-window-item value="ai">
          <template v-if="ai">
            <v-alert v-if="!ai.keys_can_be_saved" type="warning" variant="tonal" density="compact" class="mb-4">
              Keys cannot be saved here until WT_MASTER_KEYS is set on the server.
            </v-alert>
            <v-alert v-if="ai.environment_key" type="info" variant="tonal" density="compact" class="mb-4">
              The server has an Anthropic key. It is used only by a route with no provider whose
              model you set to a Claude one; everything else runs locally.
            </v-alert>

            <v-card color="surface" border class="mb-6 pa-4">
              <h2 class="text-subtitle-1 mb-3">Providers</h2>
              <v-table v-if="ai.providers.length" density="compact" class="mb-4">
                <thead><tr><th>Name</th><th>Kind</th><th>Key</th><th>Test with model</th><th /></tr></thead>
                <tbody>
                  <tr v-for="p in ai.providers" :key="p.id">
                    <td>{{ p.name }}<div v-if="p.base_url" class="text-caption text-medium-emphasis">{{ p.base_url }}</div></td>
                    <td>{{ p.kind }}</td>
                    <td>{{ p.has_key ? `…${p.key_last4}` : 'none' }}</td>
                    <td style="min-width: 220px">
                      <v-text-field v-model="testModel[p.id]" :placeholder="testDefault(p)" density="compact"
                        variant="outlined" hide-details />
                      <div v-if="testResult[p.id]" class="text-caption mt-1">{{ testResult[p.id] }}</div>
                    </td>
                    <td class="text-right text-no-wrap">
                      <v-btn size="small" variant="text" @click="testProvider(p)">Test</v-btn>
                      <v-btn size="small" variant="text" @click="replaceKey(p)">Key</v-btn>
                      <v-btn size="small" variant="text" color="error" @click="deleteProvider(p)">Delete</v-btn>
                    </td>
                  </tr>
                </tbody>
              </v-table>
              <form class="d-flex flex-wrap ga-3 align-center" @submit.prevent="addProvider">
                <v-text-field v-model="providerForm.name" label="Name" density="compact" variant="outlined"
                  hide-details style="max-width: 160px" />
                <v-select v-model="providerForm.kind" :items="ai.kinds" label="Kind" density="compact"
                  variant="outlined" hide-details style="max-width: 200px" />
                <v-text-field v-if="providerForm.kind === 'openai_compatible' || (providerForm.kind === 'ollama' && !ai.model_hub)"
                  v-model="providerForm.base_url" :label="providerForm.kind === 'ollama' ? 'Ollama URL' : 'Base URL'"
                  :placeholder="providerForm.kind === 'ollama' ? 'http://192.168.1.20:11434' : ''"
                  density="compact" variant="outlined" hide-details style="max-width: 240px" />
                <span v-if="providerForm.kind === 'ollama' && ai.model_hub" class="text-caption text-medium-emphasis">
                  Calls go through model-hub's GPU queue.
                </span>
                <v-text-field v-if="providerForm.kind !== 'ollama'" v-model="providerForm.api_key" label="API key" type="password" density="compact"
                  variant="outlined" hide-details autocomplete="off" style="max-width: 240px" />
                <v-btn type="submit" color="primary" variant="flat" :disabled="!providerForm.name">Add provider</v-btn>
              </form>
            </v-card>

            <v-card color="surface" border class="mb-6 pa-4">
              <h2 class="text-subtitle-1 mb-1">Routes</h2>
              <p class="text-body-2 text-medium-emphasis mb-3">
                Which model answers each kind of request. Everything runs on your local model
                unless you choose otherwise here. Empty fields use the default shown.
              </p>
              <div v-for="r in ai.routes" :key="r.route" class="route pa-3 mb-3 rounded">
                <div class="d-flex justify-space-between flex-wrap mb-2">
                  <div>
                    <strong>{{ r.route }}</strong>
                    <span class="text-caption text-medium-emphasis ml-2">{{ r.description }}</span>
                  </div>
                  <div class="text-caption" :class="r.problem ? 'text-warning' : 'text-medium-emphasis'">
                    {{ r.problem || (r.effective || []).join(' → ') }}
                  </div>
                </div>
                <div v-if="routeEdits[r.route]" class="d-flex flex-wrap ga-2 align-center">
                  <v-select v-model="routeEdits[r.route].provider_id" :items="providerItems" label="Provider"
                    density="compact" variant="outlined" hide-details style="max-width: 230px" />
                  <v-text-field v-model="routeEdits[r.route].model" :label="`Model (default ${routeDefault(r).model})`"
                    density="compact" variant="outlined" hide-details style="max-width: 260px" />
                  <v-select v-model="routeEdits[r.route].effort" :items="effortItems"
                    :label="`Effort (default ${routeDefault(r).effort})`" density="compact" variant="outlined" hide-details style="max-width: 190px" />
                  <v-select v-model="routeEdits[r.route].fallback" :items="fallbackItems" label="Refusal fallback"
                    density="compact" variant="outlined" hide-details style="max-width: 160px" />
                  <v-select v-model="routeEdits[r.route].backup_provider_id" :items="providerItems.slice(1)"
                    label="Backup provider" clearable density="compact" variant="outlined" hide-details
                    style="max-width: 200px" />
                  <v-text-field v-if="routeEdits[r.route].backup_provider_id" v-model="routeEdits[r.route].backup_model"
                    label="Backup model" density="compact" variant="outlined" hide-details style="max-width: 190px" />
                  <v-btn size="small" variant="tonal" @click="saveRoute(r.route)">Save</v-btn>
                </div>
              </div>
            </v-card>

            <v-card color="surface" border class="pa-4">
              <h2 class="text-subtitle-1 mb-3">Monthly limits</h2>
              <div class="d-flex ga-2 align-center mb-4">
                <v-text-field v-model="limitDollars" label="Default per user ($)" density="compact"
                  variant="outlined" hide-details style="max-width: 200px" />
                <v-btn variant="tonal" @click="saveDefaultLimit">Save</v-btn>
              </div>
              <v-table density="compact">
                <thead><tr><th>User</th><th>This month</th><th>Limit</th><th /></tr></thead>
                <tbody>
                  <tr v-for="u in ai.users" :key="u.user_id">
                    <td>{{ nameOf(u.user_id) }}</td>
                    <td>${{ u.spent_usd.toFixed(2) }} ({{ u.calls }} calls)</td>
                    <td>${{ u.limit_usd.toFixed(2) }}{{ u.own_limit ? '' : ' (default)' }}</td>
                    <td class="text-right"><v-btn size="small" variant="text" @click="setUserLimit(u)">Change</v-btn></td>
                  </tr>
                </tbody>
              </v-table>
            </v-card>
          </template>
        </v-window-item>

        <!-- Workout library -->
        <v-window-item value="library">
          <WorkoutLibrary @error="error = $event; notice = ''" @notice="ok" />
        </v-window-item>

        <!-- Audit -->
        <v-window-item value="audit">
          <v-card color="surface" border>
            <v-table density="compact">
              <thead><tr><th>When</th><th>Who</th><th>What</th><th>Target</th><th>From</th><th>Detail</th></tr></thead>
              <tbody>
                <tr v-for="e in audit" :key="e.id">
                  <td class="text-no-wrap">{{ fmt(e.at) }}</td>
                  <td>{{ e.actor_id ? nameOf(e.actor_id) : '—' }}</td>
                  <td>{{ e.action }}</td>
                  <td>{{ e.target_type }} {{ e.target_id }}</td>
                  <td>{{ e.ip }}</td>
                  <td class="text-caption">{{ e.detail ? JSON.stringify(e.detail) : '' }}</td>
                </tr>
              </tbody>
            </v-table>
          </v-card>
        </v-window-item>

        <!-- Updates -->
        <v-window-item value="update">
          <UpdatePanel />
        </v-window-item>
      </v-window>
    </template>
  </v-container>
</template>

<style scoped>
.route { border: 1px solid rgba(255, 255, 255, 0.08); }
</style>
