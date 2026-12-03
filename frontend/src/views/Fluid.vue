<script setup>
import { ref, computed, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { api, currentUser } from '../lib/api'
import FluidChart from '../components/FluidChart.vue'
import InfoTip from '../components/InfoTip.vue'

// Water and caffeine, from the smart coaster.
//
// Two numbers for today and a daily series behind them. The two are kept
// visually distinct throughout because they are not the same kind of fact:
// water is a volume the coaster measured, caffeine is an estimate derived
// from that volume and an assumed strength.

const { mobile } = useDisplay()

const data = ref(null)
const loading = ref(false)
const days = ref(30)

// A common enough default to be useful, round enough not to look like a
// clinical recommendation. Nothing computes against it — it is a line on the
// chart and a progress bar, not a target the planner reads.
const WATER_GOAL_ML = 2500

async function load() {
  loading.value = true
  try {
    data.value = await api.fluid(days.value)
  } finally {
    loading.value = false
  }
}

watch([currentUser, days], load, { immediate: true })

const today = computed(() => data.value?.today || {})
const waterML = computed(() => Math.round(today.value.water_ml || 0))
const caffeineMG = computed(() => Math.round(today.value.caffeine_mg || 0))
const coffeeML = computed(() => Math.round(today.value.coffee_ml || 0))

const waterPct = computed(() =>
  Math.min(100, Math.round((waterML.value / WATER_GOAL_ML) * 100)))

// Litres reads better than four digits of millilitres once past a litre.
const waterLabel = computed(() =>
  waterML.value >= 1000 ? `${(waterML.value / 1000).toFixed(1)} L` : `${waterML.value} ml`)

const drinks = computed(() => data.value?.drinks || [])
const unsynced = computed(() => data.value?.unsynced || 0)
const pendingPush = computed(() => data.value?.pending_push || 0)
const garminEnabled = computed(() => data.value?.garmin_enabled)

// Whether the water figure came from Garmin or is our own fallback. The
// distinction matters: the coaster's number excludes anything logged by hand
// in the Garmin app, so showing it unlabelled would quietly understate the day.
const waterFromGarmin = computed(() => !!today.value.water_from_garmin)

// --- manual entry --------------------------------------------------------
//
// Mostly here to exercise the chain end to end without waiting on hardware:
// a manual water entry takes the same path to Postgres and on to Garmin that
// a coaster session does.
const entry = ref({ kind: 'water', volume: null })
const saving = ref(false)
const snack = ref({ show: false, text: '', color: 'success' })

// Common pours, so the usual case is one tap rather than typing.
const PRESETS = {
  water: [250, 500, 750],
  caffeine: [120, 240, 350],
}
const presets = computed(() => PRESETS[entry.value.kind] || [])

async function logDrink(ml) {
  const volume = ml ?? Number(entry.value.volume)
  if (!volume || volume <= 0) return
  saving.value = true
  try {
    const res = await api.logIntake({ kind: entry.value.kind, volume_ml: volume })
    entry.value.volume = null

    // Water reports what Garmin did with it. Saying "saved" when the Garmin
    // write failed is the one outcome worth never printing — that is exactly
    // the failure this page exists to make visible.
    let text = `Logged ${volume} ml of ${entry.value.kind}.`
    let color = 'success'
    if (res.garmin_error) {
      text = `Saved locally, but Garmin rejected it: ${res.garmin_error}`
      color = 'warning'
    } else if (res.garmin?.pushed) {
      text += ' Pushed to Garmin.'
    } else if (res.garmin?.reconciled) {
      text += ' Garmin already had it.'
    }
    snack.value = { show: true, text, color }
    await load()
  } catch (e) {
    snack.value = {
      show: true, color: 'error',
      text: e.response?.data?.error || 'Could not log that.',
    }
  } finally {
    saving.value = false
  }
}

const pushing = ref(false)
async function pushNow() {
  pushing.value = true
  try {
    const res = await api.pushHydration(false)
    snack.value = {
      show: true,
      color: res.error ? 'error' : 'success',
      text: res.error
        ? `Push failed: ${res.error}`
        : `${res.pushed} pushed, ${res.reconciled} already in Garmin.`,
    }
    await load()
  } finally {
    pushing.value = false
  }
}

// Averages over the window, excluding today — a partial day would drag the
// mean down all morning and make the comparison meaningless.
const average = computed(() => {
  const s = (data.value?.series || []).slice(0, -1)
  if (!s.length) return null
  const water = s.reduce((t, d) => t + (d.water_ml || 0), 0) / s.length
  const caff = s.reduce((t, d) => t + (d.caffeine_mg || 0), 0) / s.length
  return { water: Math.round(water), caffeine: Math.round(caff) }
})

const timeOf = (iso) => {
  if (!iso) return ''
  const d = new Date(iso)
  return isNaN(d) ? '' : d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })
}

const RANGES = [
  { label: '7d', value: 7 },
  { label: '30d', value: 30 },
  { label: '90d', value: 90 },
]
</script>

<template>
  <div>
    <div class="d-flex align-center mb-4">
      <h1 class="text-h5">Fluid intake</h1>
      <v-spacer />
      <v-btn-toggle v-model="days" density="compact" variant="outlined" mandatory>
        <v-btn v-for="r in RANGES" :key="r.value" :value="r.value" size="small">
          {{ r.label }}
        </v-btn>
      </v-btn-toggle>
    </div>

    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-3" />

    <!-- Today -->
    <v-row class="mb-2">
      <v-col cols="12" md="6">
        <v-card variant="tonal" color="info">
          <v-card-text>
            <div class="text-caption text-medium-emphasis">Water today</div>
            <div class="text-h3 mt-1">{{ waterLabel }}</div>
            <v-progress-linear
              :model-value="waterPct" color="info" height="6"
              rounded class="mt-3"
            />
            <div class="text-caption text-medium-emphasis mt-1">
              {{ waterPct }}% of {{ (WATER_GOAL_ML / 1000).toFixed(1) }} L
            </div>
            <div v-if="waterFromGarmin" class="text-caption text-medium-emphasis mt-1">
              <v-icon icon="mdi-check-circle-outline" size="12" /> from Garmin —
              includes anything logged in the Garmin app
            </div>
            <div v-else class="text-caption text-warning mt-1">
              <v-icon icon="mdi-alert-outline" size="12" /> from the coaster —
              Garmin unreachable, so water logged in the Garmin app is not counted
            </div>
          </v-card-text>
        </v-card>
      </v-col>

      <v-col cols="12" md="6">
        <v-card variant="tonal" color="warning">
          <v-card-text>
            <div class="d-flex align-center">
              <div class="text-caption text-medium-emphasis">Caffeine today</div>
              <InfoTip title="Where this number comes from" :width="380">
                Estimated, not measured. The coaster weighs what you drank and
                multiplies by an assumed strength (about 0.4&nbsp;mg per ml for
                drip coffee), so it tracks how much coffee you drank rather
                than how strong it was. The raw grams are stored too, so a
                better figure can be applied to past days later.
              </InfoTip>
            </div>
            <div class="text-h3 mt-1">{{ caffeineMG }}<span class="text-h6"> mg</span></div>
            <div class="text-caption text-medium-emphasis mt-3">
              from {{ coffeeML }} ml of coffee
            </div>
          </v-card-text>
        </v-card>
      </v-col>
    </v-row>

    <v-alert
      v-if="unsynced" type="warning" variant="tonal" density="compact" class="mb-3"
    >
      {{ unsynced }} session(s) arrived without a synced clock and are not
      counted above — the coaster could not reach NTP, so there is no
      trustworthy time to file them under.
    </v-alert>

    <!-- Manual entry. Also the end-to-end test path for the Garmin push. -->
    <v-card class="mb-4">
      <v-card-text>
        <div class="d-flex align-center mb-3">
          <span class="text-subtitle-2">Log a drink</span>
          <InfoTip title="Where these go" :width="400">
            Both are stored here. Water is also pushed to Garmin straight
            away, by the same path a coaster session takes — so this is the
            quickest way to check the whole chain is working. Caffeine stays
            in this app: Garmin has no field for it.
          </InfoTip>
          <v-spacer />
          <span v-if="pendingPush" class="text-caption text-warning mr-2">
            {{ pendingPush }} waiting for Garmin
          </span>
          <v-btn
            v-if="garminEnabled"
            size="small" variant="text" :loading="pushing"
            prepend-icon="mdi-cloud-upload-outline" @click="pushNow"
          >Push to Garmin</v-btn>
        </div>

        <v-btn-toggle
          v-model="entry.kind" density="compact" variant="outlined"
          mandatory class="mb-3"
        >
          <v-btn value="water" size="small" prepend-icon="mdi-cup-water">Water</v-btn>
          <v-btn value="caffeine" size="small" prepend-icon="mdi-coffee">Coffee</v-btn>
        </v-btn-toggle>

        <div class="d-flex flex-wrap ga-2 align-center">
          <v-btn
            v-for="ml in presets" :key="ml"
            size="small" variant="tonal" :disabled="saving"
            :color="entry.kind === 'water' ? 'info' : 'warning'"
            @click="logDrink(ml)"
          >{{ ml }} ml</v-btn>

          <v-divider vertical class="mx-1" />

          <v-text-field
            v-model="entry.volume" type="number" density="compact"
            variant="outlined" hide-details label="ml" suffix="ml"
            style="max-width: 130px"
            @keyup.enter="logDrink()"
          />
          <v-btn
            size="small" variant="flat" :loading="saving"
            :color="entry.kind === 'water' ? 'info' : 'warning'"
            :disabled="!entry.volume" @click="logDrink()"
          >Log</v-btn>
        </div>
      </v-card-text>
    </v-card>

    <!-- Trend -->
    <v-card class="mb-4">
      <v-card-text>
        <div class="d-flex align-center mb-2">
          <span class="text-subtitle-2">Over time</span>
          <InfoTip title="Reading this chart" :width="420">
            Two scales: water in millilitres on the left, caffeine in
            milligrams on the right. They are unrelated units, so the bar
            heights are not comparable to each other — only each series
            against its own history.
          </InfoTip>
          <v-spacer />
          <span v-if="average" class="text-caption text-medium-emphasis">
            avg {{ average.water }} ml &middot; {{ average.caffeine }} mg
          </span>
        </div>
        <FluidChart
          :series="data?.series || []"
          :goal-m-l="WATER_GOAL_ML"
          :height="mobile ? 420 : 200"
        />
        <div class="d-flex ga-4 mt-2">
          <span class="text-caption"><span class="key water" /> Water</span>
          <span class="text-caption"><span class="key caffeine" /> Caffeine</span>
        </div>
      </v-card-text>
    </v-card>

    <!-- Today's drinks, so a surprising total can be traced. -->
    <v-card>
      <v-card-text>
        <div class="text-subtitle-2 mb-2">Today's drinks</div>
        <div v-if="!drinks.length" class="text-body-2 text-medium-emphasis">
          Nothing logged yet today.
        </div>
        <v-table v-else density="compact">
          <thead>
            <tr>
              <th>Time</th><th>Kind</th><th class="text-right">Volume</th>
              <th class="text-right">Caffeine</th><th class="text-right">Sips</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="d in drinks" :key="d.session_id">
              <td>{{ timeOf(d.ended_at) }}</td>
              <td>
                <v-chip
                  size="x-small" variant="tonal"
                  :color="d.kind === 'water' ? 'info' : 'warning'"
                >{{ d.kind }}</v-chip>
              </td>
              <td class="text-right">{{ Math.round(d.volume_ml) }} ml</td>
              <td class="text-right">
                {{ d.caffeine_mg ? Math.round(d.caffeine_mg) + ' mg' : '—' }}
              </td>
              <td class="text-right text-medium-emphasis">{{ d.sips || '—' }}</td>
            </tr>
          </tbody>
        </v-table>
        <div v-if="waterFromGarmin" class="text-caption text-medium-emphasis mt-2">
          Coaster and manual entries only. Water logged in the Garmin app
          counts toward the total above but has no per-drink breakdown to show.
        </div>
      </v-card-text>
    </v-card>

    <v-snackbar v-model="snack.show" :color="snack.color" timeout="5000"
                location="bottom right">
      {{ snack.text }}
    </v-snackbar>
  </div>
</template>

<style scoped>
.key {
  display: inline-block; width: 9px; height: 9px;
  border-radius: 2px; margin-right: 5px;
}
.key.water { background: #4f9cf9; }
.key.caffeine { background: #f5a623; }
</style>
