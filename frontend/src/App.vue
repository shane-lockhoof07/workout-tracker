<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useDisplay } from 'vuetify'
import { api, currentUser, me, signedOut, users } from './lib/api'
import GarminStatus from './components/GarminStatus.vue'

const route = useRoute()
const router = useRouter()
const { mobile } = useDisplay()

// Whether this deployment is running on generated demo data. The badge used to
// be unconditional, so a live deployment with real Garmin data and a real
// database still announced itself as a demo.
const health = ref(null)
const isDemo = computed(() => health.value ? health.value.mode === 'demo' : false)

const baseNav = [
  { to: '/dashboard', icon: 'mdi-view-dashboard-outline', label: 'Dashboard' },
  { to: '/report', icon: 'mdi-newspaper-variant-outline', label: 'Weekly report' },
  { to: '/schedule', icon: 'mdi-calendar-month-outline', label: 'Schedule' },
  { to: '/workout', icon: 'mdi-dumbbell', label: 'Workout' },
  { to: '/combined', icon: 'mdi-account-multiple-outline', label: 'Both users' },
  { to: '/activities', icon: 'mdi-format-list-bulleted', label: 'Activities' },
  // One entry for both: Readiness is a tab beside Goals & Events (GoalsTabs),
  // so the entry stays lit on either route.
  { to: '/goals', icon: 'mdi-target', label: 'Goals & Readiness', also: ['/readiness'] },
  { to: '/testing', icon: 'mdi-clipboard-pulse-outline', label: 'Testing & PRs', also: ['/prs'] },
  { to: '/wrapped', icon: 'mdi-party-popper', label: 'Wrapped' },
  { to: '/shifts', icon: 'mdi-briefcase-clock-outline', label: 'Shifts' },
  { to: '/nutrition', icon: 'mdi-food-apple-outline', label: 'Nutrition' },
  { to: '/fluid', icon: 'mdi-cup-water', label: 'Fluid intake' },
  { to: '/maintenance', icon: 'mdi-wrench-outline', label: 'Maintenance' },
]

// Setup appears only while it is unfinished, or while you are on it. Once
// done it drops out of the sidebar rather than sitting there permanently —
// the route stays reachable from the dashboard if a step needs redoing.
const nav = computed(() => needsSetup.value || route.path === '/setup'
  ? [{ to: '/setup', icon: 'mdi-rocket-launch-outline', label: 'Setup' }, ...baseNav]
  : [...baseNav])

// Account and Admin are about the app rather than training, so they sit apart
// at the bottom of the sidebar instead of at the end of the training pages.
const bottomNav = computed(() => {
  const items = [{ to: '/account', icon: 'mdi-account-cog-outline', label: 'Account' }]
  if (me.value?.admin) items.push({ to: '/admin', icon: 'mdi-shield-account-outline', label: 'Admin' })
  return items
})

// Viewing someone else's data: readable by the whole household, but only an
// admin can change it. Say so, so a refused save is not a surprise.
const viewingOther = computed(() => me.value && currentUser.value && currentUser.value !== me.value.id)
const viewedName = computed(() => users.value.find(u => u.id === currentUser.value)?.name || 'another user')

async function signOut() {
  await api.logout()
  router.replace('/login')
}
// The session ended underneath us (expired, signed out elsewhere).
watch(signedOut, (v) => {
  if (v && route.name !== 'Login') router.replace({ path: '/login', query: { next: route.fullPath } })
})

const needsSetup = ref(false)

async function checkSetup() {
  try {
    const st = await api.onboardingState()
    needsSetup.value = !st.complete
  } catch { needsSetup.value = false }
}

async function start() {
  if (!me.value) return
  await api.loadUsers()
  checkSetup()
}
onMounted(() => {
  // Health first and independently: if the API is unreachable, the badge
  // should stay hidden rather than defaulting to a wrong claim either way.
  api.health().then(h => { health.value = h }).catch(() => {})
  start()
})
// Signing in (or switching account) loads the household afresh.
watch(() => me.value?.id, (id, old) => { if (id && id !== old) start() })
watch(currentUser, () => { if (me.value) checkSetup() })
watch(() => route.path, (to, from) => {
  if (from === '/setup' && to !== '/setup') checkSetup()
})

function switchUser(id) {
  currentUser.value = id
  // Views watch currentUser and refetch; a reload would lose demo mutations.
}

// --- navigation drawer -------------------------------------------------
//
// Two different components behind one button, because a sidebar means
// different things on the two devices:
//
//   Laptop  — the drawer is always there, and collapsing it to a rail of
//             icons buys back 128px for the calendar without losing
//             navigation. The choice is remembered.
//   Phone   — there is no room for a permanent drawer at all. It becomes an
//             overlay that covers the page and closes when you pick
//             something, which is the only behaviour that works at 390px.
//
// `mobile` is Vuetify's breakpoint (< 960px), so a narrow laptop window gets
// the phone treatment too — which is right, since the constraint is width
// rather than the actual device.
const RAIL_KEY = 'wt.nav.rail'

// Reading localStorage can throw outright in a locked-down browser, so every
// access is guarded; a failure just means the default.
function storedRail() {
  try { return localStorage.getItem(RAIL_KEY) === '1' } catch { return false }
}

const rail = ref(storedRail())
const mobileOpen = ref(false)

watch(rail, (v) => {
  try { localStorage.setItem(RAIL_KEY, v ? '1' : '0') } catch { /* not fatal */ }
})

// One button, two meanings: open the overlay on a phone, collapse the rail on
// a laptop.
function toggleNav() {
  if (mobile.value) mobileOpen.value = !mobileOpen.value
  else rail.value = !rail.value
}

// A tap that navigates must also dismiss the overlay, or the new page is
// hidden behind the drawer that opened it.
watch(() => route.path, () => { mobileOpen.value = false })
</script>

<template>
  <v-app>
    <template v-if="!me || route.meta.public">
      <v-main><router-view /></v-main>
    </template>
    <template v-else>
    <v-app-bar flat density="comfortable" color="surface" border>
      <v-app-bar-nav-icon :aria-label="mobile ? 'Menu' : 'Sidebar'" @click="toggleNav">
        <!-- In the slot: the tooltip beside it replaces an `icon` prop. -->
        <v-icon :icon="mobile || rail ? 'mdi-menu' : 'mdi-menu-open'" />
        <v-tooltip v-if="!mobile" activator="parent" location="bottom">
          {{ rail ? 'Expand sidebar' : 'Collapse sidebar' }}
        </v-tooltip>
      </v-app-bar-nav-icon>

      <!-- The wordmark is the first thing to go on a phone: the icon still
           identifies the app, and the space buys room for the user switch,
           which is the control that actually gets used. -->
      <v-app-bar-title class="d-flex align-center ga-2 app-title">
        <v-icon icon="mdi-lightning-bolt" color="primary" />
        <span v-if="!mobile" class="text-body-1 font-weight-medium">Workout Tracker</span>
        <v-chip
          v-if="isDemo" size="x-small" variant="tonal" color="warning" class="ml-1"
        >
          demo
          <v-tooltip activator="parent" location="bottom">
            Generated data, not persisted. Set DATABASE_URL to run live.
          </v-tooltip>
        </v-chip>
        <GarminStatus :class="mobile ? '' : 'ml-2'" />
      </v-app-bar-title>

      <v-spacer />

      <!-- Which user you are looking at matters on every page, so this stays
           visible at every width. On a phone the shift-worker icon is dropped
           and the names carry it alone. -->
      <v-btn-toggle
        :model-value="currentUser"
        density="compact"
        variant="outlined"
        divided
        mandatory
        :class="mobile ? 'mr-1' : 'mr-3'"
        @update:model-value="switchUser"
      >
        <v-btn v-for="u in users" :key="u.id" :value="u.id" size="small">
          {{ u.name }}
          <v-icon
            v-if="u.shift_worker && !mobile"
            icon="mdi-briefcase-clock-outline" size="14" class="ml-1"
          />
        </v-btn>
      </v-btn-toggle>
      <v-btn icon="mdi-logout" variant="text" size="small" class="mr-1" @click="signOut">
        <v-icon icon="mdi-logout" />
        <v-tooltip activator="parent" location="bottom">Sign out {{ me?.username }}</v-tooltip>
      </v-btn>
    </v-app-bar>

    <!-- Permanent and collapsible on a laptop; a temporary overlay on a
         phone, where 200px of the viewport is a fifth of the screen. -->
    <!-- The model is bound only on a phone. A v-model of false closes the
         drawer even when permanent — which slid the whole sidebar off-screen
         on a laptop and left v-main with no offset — so on a laptop the open
         state is left to `permanent` and the model is pinned true. -->
    <v-navigation-drawer
      :model-value="mobile ? mobileOpen : true"
      :permanent="!mobile"
      :temporary="mobile"
      :rail="!mobile && rail"
      rail-width="72"
      width="200"
      color="surface"
      border
      @update:model-value="v => { if (mobile) mobileOpen = v }"
    >
      <v-list density="compact" nav>
        <v-list-item
          v-for="n in nav"
          :key="n.to"
          :to="n.to"
          :prepend-icon="n.icon"
          :title="n.label"
          :active="route.path === n.to || !!n.also?.includes(route.path)"
          color="primary"
          rounded="lg"
        >
          <!-- In rail mode the title is hidden, so an inline badge would have
               nothing to sit beside; the dot moves onto the icon instead. -->
          <template v-if="n.to === '/setup' && needsSetup" #append>
            <v-badge v-if="!rail || mobile" dot color="warning" inline />
          </template>
          <v-tooltip v-if="!mobile && rail" activator="parent" location="right">
            {{ n.label }}
          </v-tooltip>
        </v-list-item>
      </v-list>
      <template #append>
        <v-list density="compact" nav>
          <v-list-item
            v-for="n in bottomNav"
            :key="n.to"
            :to="n.to"
            :prepend-icon="n.icon"
            :title="n.label"
            :active="route.path === n.to"
            color="primary"
            rounded="lg"
          >
            <v-tooltip v-if="!mobile && rail" activator="parent" location="right">
              {{ n.label }}
            </v-tooltip>
          </v-list-item>
        </v-list>
      </template>
    </v-navigation-drawer>

    <v-main>
      <v-alert
        v-if="viewingOther" density="compact" variant="tonal" rounded="0"
        :type="me.admin ? 'warning' : 'info'" class="viewing-banner"
      >
        Viewing <strong>{{ viewedName }}</strong>'s data.
        {{ me.admin ? 'As an administrator, changes you make apply to their data.'
                     : 'You can look, but only they can change it.' }}
        <a href="#" class="ml-2" @click.prevent="switchUser(me.id)">Back to mine</a>
      </v-alert>
      <router-view />
    </v-main>
    </template>
  </v-app>
</template>

<style scoped>
/* v-app-bar-title reserves a wide min-width and will not shrink, which on a
   phone pushes the user switch off the right edge. The title is the part that
   can afford to give up space here. */
.app-title {
  min-width: 0;
  flex: 0 1 auto;
}
</style>
