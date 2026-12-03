<script setup>
import { ref, computed, onMounted, watch } from 'vue'
import { api, currentUser, me, users } from '../lib/api'

// Garmin connection state, in the top bar because it is the one thing that
// silently stops working — a token expires, the service restarts, and the data
// just quietly stops arriving.
const status = ref(null)
const loading = ref(false)
const dialog = ref(false)
const email = ref('')
const password = ref('')
const showPassword = ref(false)
const busy = ref(false)
const error = ref('')
const message = ref('')
const backfillYears = ref(3)

// Activities fetched from Garmin but not yet saved. Until these are pulled
// they exist only in the sync service's memory: the dashboard shows nothing,
// and a pod restart loses them.
const buffered = computed(() => status.value?.sync?.buffered || 0)
const disconnecting = ref(false)
// A login paused waiting for a two-factor code.
const needsMFA = ref(false)
const mfaCode = ref('')

// Each user connects their own Garmin account, so every label says whose it
// is. Without the name it is far too easy to connect one person's account while
// viewing another's data and not notice until the activities look wrong.
const userName = computed(() =>
  users.value.find(u => u.id === currentUser.value)?.name || `User ${currentUser.value}`)
const importing = ref(false)
const fileInput = ref(null)

async function refresh() {
  loading.value = true
  try {
    status.value = await api.garminStatus()
    // A stored token that needs re-verification: prompt for the code rather
    // than for the password, which would read as having lost the connection.
    if (status.value?.auth?.mfa_required) needsMFA.value = true
  } catch { status.value = { configured: false, unreachable: true } }
  finally { loading.value = false }
}
onMounted(refresh)
// Only the account's owner can connect or disconnect its Garmin account
// (the server enforces it; this keeps the controls honest).
const isSelf = computed(() => me.value?.id === currentUser.value)

watch(currentUser, () => {
  // Never carry one user's typed credentials or result message into the
  // other's dialog.
  email.value = ''
  password.value = ''
  error.value = ''
  message.value = ''
  needsMFA.value = false
  mfaCode.value = ''
  refresh()
})

const state = computed(() => {
  const s = status.value
  if (!s) return { color: 'secondary', icon: 'mdi-help-circle-outline', label: '…' }
  if (!s.configured) return { color: 'secondary', icon: 'mdi-database-outline', label: 'Demo data' }
  if (!s.reachable) return { color: 'error', icon: 'mdi-lan-disconnect', label: 'Unreachable' }
  if (!s.auth?.authenticated) return { color: 'warning', icon: 'mdi-account-alert-outline', label: 'Not connected' }
  // Authenticated but with nothing on disk: this connection works right now
  // and disappears at the next restart. Worth showing before a deploy rather
  // than discovering it afterwards.
  if (s.auth?.token_persisted === false) {
    return { color: 'warning', icon: 'mdi-content-save-alert-outline', label: 'Not saved' }
  }
  if (s.sync?.running) return { color: 'info', icon: 'mdi-sync', label: 'Syncing' }
  return { color: 'success', icon: 'mdi-check-circle-outline', label: 'Connected' }
})

async function connect() {
  error.value = ''
  message.value = ''
  busy.value = true
  try {
    const res = await api.garminLogin(email.value, password.value)
    // Credentials are exchanged for a token by the service; nothing keeps them
    // here once that has happened.
    password.value = ''

    // An account with two-factor enabled pauses here. The service holds the
    // half-finished login in memory and waits for the code.
    if (res?.mfa_required) {
      needsMFA.value = true
      message.value = ''
      return
    }
    message.value = 'Connected. Tokens are stored by the sync service and last about a year.'
    await refresh()
  } catch (e) {
    error.value = e.response?.data?.error || e.message || 'Login failed'
  } finally { busy.value = false }
}

async function submitMFA() {
  error.value = ''
  busy.value = true
  try {
    await api.garminMFA(mfaCode.value)
    mfaCode.value = ''
    needsMFA.value = false
    message.value = 'Connected. Tokens are stored by the sync service and last about a year.'
    await refresh()
  } catch (e) {
    // A rejected code discards the pending login, so say to start again
    // rather than leaving the user retyping into a dead state.
    error.value = (e.response?.data?.error || 'That code was not accepted.') +
      ' Enter your password again to restart.'
    needsMFA.value = false
    mfaCode.value = ''
  } finally { busy.value = false }
}

async function disconnect() {
  error.value = ''
  message.value = ''
  disconnecting.value = true
  try {
    await api.garminLogout()
    message.value = `Disconnected ${userName.value}. Synced activities are kept.`
    await refresh()
  } catch (e) {
    error.value = e.response?.data?.error || e.message || 'Disconnect failed'
  } finally { disconnecting.value = false }
}

async function sync(days = 30) {
  error.value = ''
  message.value = ''
  busy.value = true
  try {
    const r = await api.garminSync(days)
    message.value =
      `Added ${r.added}, updated ${r.updated} activities · ` +
      `${r.metrics} days of metrics · ` +
      `${r.reconciled.linked} linked to planned sessions`
    await refresh()
  } catch (e) {
    error.value = e.response?.data?.error || e.message || 'Sync failed'
  } finally { busy.value = false }
}

async function startBackfill() {
  error.value = ''
  busy.value = true
  try {
    await api.garminBackfill(Number(backfillYears.value))
    message.value =
      'Backfill started. Garmin rate-limits hard, so expect hours — ' +
      'it drains as it goes, so progress is not lost if it stops.'
    await refresh()
  } catch (e) {
    error.value = e.response?.data?.error || e.message || 'Could not start'
  } finally { busy.value = false }
}

// The import path needs no authentication, so it is offered whether or not the
// API connection is working — that is the point of having it.
async function onFile(ev) {
  const file = ev.target.files?.[0]
  if (!file) return
  error.value = ''
  message.value = ''
  importing.value = true
  try {
    const r = await api.garminImport(file)
    const parts = []
    if (r.parsed.fit_files) parts.push(`${r.parsed.fit_files} .fit file(s)`)
    if (r.parsed.csv_rows) parts.push(`${r.parsed.csv_rows} CSV row(s)`)
    message.value =
      `Imported ${r.added} activities from ${parts.join(' and ') || 'the file'}` +
      (r.duplicates ? ` · skipped ${r.duplicates} already present` : '') +
      (r.reconciled ? ` · ${r.reconciled} matched to planned sessions` : '')
  } catch (e) {
    error.value = e.response?.data?.error || e.message || 'Import failed'
  } finally {
    importing.value = false
    ev.target.value = ''
  }
}

async function drain() {
  busy.value = true
  try {
    const r = await api.garminDrain()
    message.value = `Pulled ${r.added} more (${r.total_activities} total)` +
      (r.more ? ' — still running' : ' — complete')
    await refresh()
  } catch (e) {
    error.value = e.response?.data?.error || e.message
  } finally { busy.value = false }
}
</script>

<template>
  <v-btn
    variant="text" size="small" class="text-none"
    :prepend-icon="state.icon" :color="state.color"
    @click="dialog = true; refresh()"
  >
    Garmin
    <v-tooltip activator="parent" location="bottom">
      {{ userName }}: {{ state.label }}
    </v-tooltip>
  </v-btn>

  <v-dialog v-model="dialog" max-width="560" scrollable>
    <v-card color="surface">
      <v-card-title class="d-flex align-center ga-2 py-3">
        <v-icon :icon="state.icon" :color="state.color" size="20" />
        <span class="text-body-1">Garmin Connect — {{ userName }}</span>
        <v-chip size="x-small" variant="tonal" :color="state.color">{{ state.label }}</v-chip>
        <v-spacer />
        <v-btn
          icon="mdi-refresh" size="x-small" variant="text"
          :loading="loading" @click="refresh"
        />
      </v-card-title>
      <v-divider />

      <v-card-text>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3">
          {{ error }}
        </v-alert>
        <v-alert v-if="message" type="success" variant="tonal" density="compact" class="mb-3">
          {{ message }}
        </v-alert>

        <!-- Demo mode -->
        <template v-if="!status?.configured">
          <v-alert type="info" variant="tonal" density="compact" class="text-caption">
            Running on generated demo data. To connect a real account, start the
            sync service:
            <code class="d-block mt-2">docker compose --profile garmin up</code>
          </v-alert>
        </template>

        <!-- Service down -->
        <template v-else-if="!status.reachable">
          <v-alert type="error" variant="tonal" density="compact" class="text-caption">
            The sync service is configured but not responding.
            <div class="mt-1 text-disabled">{{ status.error }}</div>
          </v-alert>
        </template>

        <!-- Waiting on a two-factor code -->
        <template v-else-if="needsMFA">
          <v-alert type="info" variant="tonal" density="compact" class="mb-3 text-caption">
            <strong>{{ userName }}</strong>'s Garmin account has two-factor
            authentication. Garmin has sent a code — enter it below.
          </v-alert>
          <v-text-field
            v-model="mfaCode" label="Verification code"
            density="compact" variant="outlined" autocomplete="one-time-code"
            inputmode="numeric" autofocus
            @keydown.enter="submitMFA"
          />
          <div class="d-flex ga-2">
            <v-btn
              color="primary" variant="flat" size="small" :loading="busy"
              :disabled="!mfaCode.trim()" @click="submitMFA"
            >Verify</v-btn>
            <v-btn
              variant="text" size="small" :disabled="busy"
              @click="needsMFA = false; mfaCode = ''"
            >Cancel</v-btn>
          </div>
          <p class="text-caption text-disabled mt-2 mb-0">
            Codes expire quickly. If this one is rejected you will need to
            enter your password again.
          </p>
        </template>

        <!-- Someone else's, not connected: only they can connect it -->
        <template v-else-if="!status.auth?.authenticated && !isSelf">
          <p class="text-caption text-medium-emphasis mb-0">
            {{ userName }}'s Garmin account is not connected. Only {{ userName }}
            can connect it, signed in as themselves.
          </p>
        </template>

        <!-- Needs credentials -->
        <template v-else-if="!status.auth?.authenticated">
          <v-alert
            type="info" variant="tonal" density="compact" class="mb-3 text-caption"
          >
            Connecting <strong>{{ userName }}</strong>'s Garmin account. Each user
            connects their own; this does not affect the other.
          </v-alert>
          <p class="text-caption text-medium-emphasis mb-3">
            {{ userName }}'s Garmin credentials are sent to the sync service, which
            exchanges them for an access token and stores that. The password is not
            kept — after this, syncing uses the token, which lasts about a year.
          </p>
          <v-text-field
            v-model="email" label="Garmin email" density="compact"
            variant="outlined" autocomplete="username" class="mb-2"
          />
          <v-text-field
            v-model="password" label="Password"
            :type="showPassword ? 'text' : 'password'"
            :append-inner-icon="showPassword ? 'mdi-eye-off' : 'mdi-eye'"
            density="compact" variant="outlined" autocomplete="current-password"
            @click:append-inner="showPassword = !showPassword"
            @keydown.enter="connect"
          />
          <v-btn
            color="primary" variant="flat" size="small" :loading="busy"
            :disabled="!email || !password" @click="connect"
          >Connect</v-btn>
        </template>

        <!-- Connected -->
        <template v-else>
          <!-- Connected, but the token never reached disk. Everything works
               until the service restarts, at which point the connection is
               gone — which reads as a deploy breaking Garmin. Say it here,
               while it can still be fixed. -->
          <v-alert
            v-if="status.auth?.token_persisted === false"
            type="warning" variant="tonal" density="compact"
            class="mb-3 text-caption"
          >
            <strong>This connection will not survive a restart.</strong>
            The login worked, but no token was saved to disk — the token
            volume is probably not writable. Deploying now would disconnect
            {{ userName }} again.
            <div class="mt-1 text-disabled">
              kubectl logs -n workout-tracker deployment/garmin-service
            </div>
          </v-alert>

          <div class="d-flex ga-6 mb-4 flex-wrap">
            <div>
              <div class="text-caption text-medium-emphasis">
                Garmin account for {{ userName }}
              </div>
              <div class="text-body-2">{{ status.auth.username }}</div>
            </div>
            <div v-if="status.auth.expires_at">
              <div class="text-caption text-medium-emphasis">Token expires</div>
              <div class="text-body-2 mono">{{ status.auth.expires_at.slice(0, 10) }}</div>
            </div>
          </div>

          <div class="text-caption font-weight-medium mb-2">Sync</div>
          <div class="d-flex ga-2 mb-4 flex-wrap">
            <v-btn size="small" variant="tonal" :loading="busy" @click="sync(30)">
              Last 30 days
            </v-btn>
            <v-btn size="small" variant="text" :loading="busy" @click="sync(90)">
              Last 90 days
            </v-btn>
          </div>

          <v-divider class="mb-3" />

          <div class="text-caption font-weight-medium mb-1">Historical backfill</div>
          <p class="text-caption text-medium-emphasis mb-2">
            Garmin rate-limits aggressively, so this paces itself at about one
            request a second and takes a while for a few years. Fetched
            activities are held until you pull them — drain as it goes rather
            than waiting for the end, since anything unpulled is lost if the
            sync service restarts.
          </p>
          <div class="d-flex align-center ga-2 mb-2">
            <v-text-field
              v-model.number="backfillYears" label="Years" type="number"
              density="compact" variant="outlined" hide-details style="max-width: 100px"
            />
            <v-btn
              size="small" variant="tonal" color="primary" :loading="busy"
              :disabled="status.sync?.running" @click="startBackfill"
            >Start backfill</v-btn>
            <!-- Emphasised while anything is waiting. Fetched activities sit
                 in the sync service's memory until they are pulled, so a
                 finished backfill with a full buffer looks identical to no
                 data at all on the dashboard — which is exactly the state
                 someone gets stuck in. -->
            <v-btn
              size="small"
              :variant="buffered ? 'flat' : 'text'"
              :color="buffered ? 'primary' : undefined"
              :loading="busy" @click="drain"
            >
              {{ buffered ? `Pull ${buffered} waiting` : 'Pull ready batch' }}
            </v-btn>
          </div>

          <div v-if="isSelf" class="d-flex justify-end mb-3">
            <v-btn
              size="x-small" variant="text" color="warning"
              :loading="disconnecting" @click="disconnect"
            >Disconnect {{ userName }}</v-btn>
          </div>

          <template v-if="status.sync">
            <div class="progress pa-2 rounded">
              <div class="d-flex justify-space-between text-caption mb-1">
                <span class="text-medium-emphasis">
                  {{ status.sync.running ? 'Running' : 'Idle' }}
                </span>
                <span class="mono">{{ status.sync.fetched || 0 }} fetched</span>
              </div>
              <v-progress-linear
                v-if="status.sync.running" indeterminate color="info" height="3" rounded
              />
              <div class="d-flex justify-space-between text-caption text-disabled mt-1">
                <span v-if="status.sync.oldest_seen">
                  back to {{ status.sync.oldest_seen }}
                </span>
                <span v-if="buffered" class="text-warning">
                  {{ buffered }} waiting to be saved
                </span>
              </div>
              <!-- The state someone gets stuck in: the backfill finished, the
                   numbers look right, and the dashboard is still empty. -->
              <div v-if="buffered && !status.sync.running" class="text-caption text-warning mt-1">
                Fetched but not saved yet. Pull them now — they are held in
                memory and lost if the sync service restarts.
              </div>
              <div v-if="status.sync.rate_limited" class="text-caption text-warning mt-1">
                Rate limited {{ status.sync.rate_limited }}× — backing off, this is normal.
              </div>
              <div v-if="status.sync.error" class="text-caption text-error mt-1">
                {{ status.sync.error }}
              </div>
            </div>
          </template>
        </template>
        <!-- Always available: this is the path that keeps working when the
             API breaks, so it must not be hidden behind being connected. -->
        <v-divider class="my-4" />
        <div class="text-caption font-weight-medium mb-1">
          Import from a file
        </div>
        <p class="text-caption text-medium-emphasis mb-2">
          Garmin Connect can export your full history, and <code>.fit</code>
          files come off the watch directly. Neither needs a working API
          connection — this is the fallback if the sync route stops working.
        </p>
        <input
          ref="fileInput" type="file" accept=".fit,.csv,.zip"
          style="display: none" @change="onFile"
        />
        <v-btn
          size="small" variant="tonal" prepend-icon="mdi-upload"
          :loading="importing" @click="fileInput?.click()"
        >Choose .fit, .csv or .zip</v-btn>
        <p class="text-caption text-disabled mt-2 mb-0">
          Export from Garmin Connect → Account Settings → Data Management →
          Export All. Duplicates are skipped, so re-importing is safe.
        </p>
      </v-card-text>

      <v-divider />
      <v-card-actions class="py-3">
        <span class="text-caption text-medium-emphasis ml-2">
          A re-sync never overwrites your edits.
        </span>
        <v-spacer />
        <v-btn variant="text" size="small" @click="dialog = false">Close</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.progress { background: rgba(255, 255, 255, .03); }
code {
  background: rgba(255, 255, 255, .06);
  padding: 3px 6px; border-radius: 4px; font-size: 11px;
}
</style>
