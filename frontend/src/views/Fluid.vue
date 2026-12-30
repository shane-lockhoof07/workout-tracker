<script setup>
import { ref, computed, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { api, currentUser } from '../lib/api'
import { ML_PER_OZ, volume } from '../lib/format'
import FluidChart from '../components/FluidChart.vue'
import InfoTip from '../components/InfoTip.vue'

// Water and caffeine, from the smart coaster, a phone's widget and this page.
//
// Two numbers for today and a daily series behind them. The two are kept
// visually distinct throughout because they are not the same kind of fact:
// water is a volume, caffeine is an estimate from the drink and an assumed
// strength.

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

// How fluids read here, kept with the athlete so every device agrees.
const unit = computed(() => data.value?.unit || 'ml')
const savingUnit = ref(false)
async function setUnit(u) {
  if (!data.value || u === unit.value) return
  const was = unit.value
  data.value.unit = u
  // A number typed for one unit means something else in the other.
  entry.value.volume = null
  savingUnit.value = true
  try {
    await api.saveFluidUnit(u)
  } catch (e) {
    data.value.unit = was
    snack.value = { show: true, color: 'error', text: e.response?.data?.error || 'Could not save the unit.' }
  } finally {
    savingUnit.value = false
  }
}

const today = computed(() => data.value?.today || {})
const waterML = computed(() => Math.round(today.value.water_ml || 0))
const caffeineMG = computed(() => Math.round(today.value.caffeine_mg || 0))

const waterPct = computed(() =>
  Math.min(100, Math.round((waterML.value / WATER_GOAL_ML) * 100)))

// Litres reads better than four digits of millilitres once past a litre.
const big = (ml) =>
  unit.value === 'ml' && ml >= 1000 ? `${(ml / 1000).toFixed(1)} L` : volume(ml, unit.value)
const waterLabel = computed(() => big(today.value.water_ml || 0))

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
const PRESETS = { ml: [250, 500, 750], oz: [8, 16, 24] }
const presets = computed(() => (entry.value.kind === 'water' ? PRESETS[unit.value] : []))

// Drip coffee goes by the half cup. The server knows what a cup holds.
const cups = ref(1)
const dripName = computed(() => `Drip coffee ${cups.value} ${cups.value > 1 ? 'cups' : 'cup'}`)

// n is in the unit shown.
function logDrink(n) {
  const amount = n ?? Number(entry.value.volume)
  if (!amount || amount <= 0) return
  const { kind } = entry.value
  const what = `${amount} ${unit.value} of ${kind === 'water' ? 'water' : 'coffee'}`
  if (unit.value === 'oz' && kind === 'water') return send({ drink: `Water ${amount} oz` }, what)
  return send({ kind, volume_ml: unit.value === 'oz' ? amount * ML_PER_OZ : amount }, what)
}

async function send(body, what) {
  saving.value = true
  try {
    const res = await api.logIntake(body)
    entry.value.volume = null
    cups.value = 1

    // Water reports what Garmin did with it. Saying "saved" when the Garmin
    // write failed is the one outcome worth never printing — that is exactly
    // the failure this page exists to make visible.
    let text = `Logged ${what}.`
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

const deleting = ref(0)
async function remove(d) {
  const name = d.label || `${volume(d.volume_ml, unit.value)} of ${d.kind === 'water' ? 'water' : 'coffee'}`
  if (!confirm(`Delete ${name} from ${timeOf(d.ended_at)}?`)) return
  deleting.value = d.id
  try {
    const res = await api.deleteDrink(d.id)
    snack.value = res.garmin_waiting
      ? { show: true, color: 'warning', text: 'Deleted here. It leaves Garmin once Garmin can be reached.' }
      : { show: true, color: 'success', text: `Deleted ${name}.` }
    await load()
  } catch (e) {
    snack.value = { show: true, color: 'error', text: e.response?.data?.error || 'Could not delete that.' }
  } finally {
    deleting.value = 0
  }
}

// --- caffeine per drink --------------------------------------------------
const strengths = ref({ drip_mg_per_cup: null, espresso_mg_per_shot: null })
const savingStrengths = ref(false)
const showStrengths = ref(false)
watch(data, d => { if (d?.strengths && !showStrengths.value) strengths.value = { ...d.strengths } })

async function saveStrengths() {
  savingStrengths.value = true
  try {
    await api.saveDrinkStrengths({
      drip_mg_per_cup: Number(strengths.value.drip_mg_per_cup),
      espresso_mg_per_shot: Number(strengths.value.espresso_mg_per_shot),
    })
    showStrengths.value = false
    snack.value = { show: true, color: 'success', text: 'Saved. Coffees from now on use this.' }
    await load()
  } catch (e) {
    snack.value = { show: true, color: 'error', text: e.response?.data?.error || 'Could not save that.' }
  } finally {
    savingStrengths.value = false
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
        ? `Sync failed: ${res.error}`
        : `Synced with Garmin. ${res.pushed} sent.`,
    }
    await load()
  } catch (e) {
    snack.value = { show: true, color: 'error', text: e.response?.data?.error || 'Could not sync.' }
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
  return { water, caffeine: Math.round(caff) }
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
            <div class="d-flex align-center">
              <div class="text-caption text-medium-emphasis">Water today</div>
              <v-spacer />
              <v-btn-toggle :model-value="unit" mandatory variant="outlined" aria-label="Unit for fluids"
                :disabled="!data || savingUnit" style="height: 44px" @update:model-value="setUnit">
                <v-btn value="oz" class="text-none" min-width="52">oz</v-btn>
                <v-btn value="ml" class="text-none" min-width="52">ml</v-btn>
              </v-btn-toggle>
            </div>
            <div class="text-h3 mt-1">{{ waterLabel }}</div>
            <v-progress-linear
              :model-value="waterPct" color="info" height="6"
              rounded class="mt-3"
            />
            <div class="text-caption text-medium-emphasis mt-1">
              {{ waterPct }}% of {{ big(WATER_GOAL_ML) }}
            </div>
            <div v-if="waterFromGarmin" class="text-caption text-medium-emphasis mt-1">
              <v-icon icon="mdi-check-circle-outline" size="12" /> from Garmin —
              includes anything logged in the Garmin app<template v-if="today.water_waiting_ml">,
              plus {{ volume(today.water_waiting_ml, unit) }} on its way there</template>
            </div>
            <div v-else class="text-caption text-warning mt-1">
              <v-icon icon="mdi-alert-outline" size="12" /> logged in this app only —
              Garmin's total for today has not been read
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
                Estimated, not measured. Drip coffee counts by the 8&nbsp;oz cup
                and espresso by the shot, at the strengths set under Caffeine
                per drink. The coaster, and a coffee entered by volume, use
                about 12&nbsp;mg per oz (0.4&nbsp;mg per ml).
              </InfoTip>
            </div>
            <div class="text-h3 mt-1">{{ caffeineMG }}<span class="text-h6"> mg</span></div>
            <div class="text-caption text-medium-emphasis mt-3">
              from {{ volume(today.coffee_ml, unit) }} of coffee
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
            Both are stored here. Water is also sent to Garmin straight
            away, and water logged in Garmin comes back with every sync.
            Caffeine stays in this app.
          </InfoTip>
          <v-spacer />
          <span v-if="pendingPush" class="text-caption text-warning mr-2">
            {{ pendingPush }} waiting for Garmin
          </span>
          <v-btn
            v-if="garminEnabled"
            variant="text" min-height="44" :loading="pushing"
            prepend-icon="mdi-sync" @click="pushNow"
          >Sync Garmin</v-btn>
        </div>

        <v-btn-toggle
          v-model="entry.kind" variant="outlined"
          mandatory class="mb-3"
        >
          <v-btn value="water" size="small" prepend-icon="mdi-cup-water">Water</v-btn>
          <v-btn value="caffeine" size="small" prepend-icon="mdi-coffee">Coffee</v-btn>
        </v-btn-toggle>

        <div v-if="entry.kind === 'caffeine'" class="mb-4">
          <div class="d-flex flex-wrap ga-2 align-center mb-3">
            <v-btn icon="mdi-minus" variant="tonal" size="44" aria-label="Half a cup less"
              :disabled="cups <= 0.5" @click="cups -= 0.5" />
            <span class="text-center" style="min-width: 64px" aria-live="polite">
              {{ cups }} {{ cups > 1 ? 'cups' : 'cup' }}
            </span>
            <v-btn icon="mdi-plus" variant="tonal" size="44" aria-label="Half a cup more"
              :disabled="cups >= 10" @click="cups += 0.5" />
            <v-btn color="warning" variant="flat" min-height="44" :disabled="saving"
              @click="send({ drink: dripName }, dripName)">Log drip</v-btn>
          </div>
          <div class="d-flex flex-wrap ga-2 align-center">
            <v-btn v-for="s in ['single', 'double']" :key="s" color="warning" variant="tonal"
              min-height="44" :disabled="saving"
              @click="send({ drink: `Espresso ${s}` }, `Espresso ${s}`)">{{ s }} shot</v-btn>
          </div>
          <v-btn variant="text" min-height="44" class="px-0 mt-1"
            :append-icon="showStrengths ? 'mdi-chevron-up' : 'mdi-chevron-down'"
            @click="showStrengths = !showStrengths">Caffeine per drink</v-btn>
          <form v-if="showStrengths" class="d-flex flex-wrap ga-2 align-center mt-2"
            @submit.prevent="saveStrengths">
            <v-text-field v-model="strengths.drip_mg_per_cup" type="number" step="any" label="Drip, 8 oz cup"
              suffix="mg" variant="outlined" density="compact" hide-details style="min-width: 140px; max-width: 170px" />
            <v-text-field v-model="strengths.espresso_mg_per_shot" type="number" step="any" label="Espresso shot"
              suffix="mg" variant="outlined" density="compact" hide-details style="min-width: 140px; max-width: 170px" />
            <v-btn type="submit" variant="tonal" min-height="44" :loading="savingStrengths">Save</v-btn>
          </form>
        </div>

        <div class="d-flex flex-wrap ga-2 align-center">
          <v-btn
            v-for="n in presets" :key="n"
            min-height="44" variant="tonal" :disabled="saving"
            :color="entry.kind === 'water' ? 'info' : 'warning'"
            @click="logDrink(n)"
          >{{ n }} {{ unit }}</v-btn>

          <v-divider v-if="presets.length" vertical class="mx-1" />

          <v-text-field
            v-model="entry.volume" type="number" density="compact"
            variant="outlined" hide-details :label="unit" :suffix="unit"
            step="any" inputmode="decimal"
            style="max-width: 130px"
            @keyup.enter="logDrink()"
          />
          <v-btn
            min-height="44" variant="flat" :loading="saving"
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
            Two scales: water in {{ unit === 'oz' ? 'ounces' : 'millilitres' }} on the left, caffeine in
            milligrams on the right. They are unrelated units, so the bar
            heights are not comparable to each other — only each series
            against its own history.
          </InfoTip>
          <v-spacer />
          <span v-if="average" class="text-caption text-medium-emphasis">
            avg {{ volume(average.water, unit) }} &middot; {{ average.caffeine }} mg
          </span>
        </div>
        <FluidChart
          :series="data?.series || []"
          :goal-m-l="WATER_GOAL_ML"
          :unit="unit"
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
        <v-table v-else density="compact" :class="{ narrow: mobile }">
          <thead>
            <tr>
              <th>Time</th><th>Kind</th><th v-if="!mobile" class="text-right">Volume</th>
              <th class="text-right">Caffeine</th><th v-if="!mobile" class="text-right">Sips</th>
              <th><span class="d-sr-only">Delete</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="d in drinks" :key="d.session_id">
              <td>{{ timeOf(d.ended_at) }}</td>
              <td>
                <v-chip
                  size="x-small" variant="tonal"
                  :color="d.kind === 'water' ? 'info' : 'warning'"
                >{{ d.label || d.kind }}</v-chip>
                <div v-if="mobile" class="text-caption text-medium-emphasis">{{ volume(d.volume_ml, unit) }}</div>
              </td>
              <td v-if="!mobile" class="text-right">{{ volume(d.volume_ml, unit) }}</td>
              <td class="text-right">
                {{ d.caffeine_mg ? Math.round(d.caffeine_mg) + ' mg' : '—' }}
              </td>
              <td v-if="!mobile" class="text-right text-medium-emphasis">{{ d.sips || '—' }}</td>
              <td class="text-right">
                <v-btn icon="mdi-delete-outline" variant="text" size="44" :loading="deleting === d.id"
                  :disabled="!!deleting" :aria-label="`Delete ${d.label || d.kind}`" @click="remove(d)" />
              </td>
            </tr>
          </tbody>
        </v-table>
        <div v-if="waterFromGarmin" class="text-caption text-medium-emphasis mt-2">
          Drinks logged through this app only. Water logged in the Garmin app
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
/* Time, name, caffeine and delete side by side at 360px. */
.narrow :deep(th), .narrow :deep(td) { padding: 0 4px !important; white-space: nowrap; }
.key.water { background: #4f9cf9; }
.key.caffeine { background: #f5a623; }
</style>
