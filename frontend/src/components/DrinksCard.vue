<script setup>
import { computed, ref, watch } from 'vue'
import { api, currentUser, errorText, me } from '../lib/api'
import { today } from '../lib/diary'
import { WATER_GOAL_ML, answer, drop, keepUnit, keptUnit, load as loadWaiting, log, offline, sent, waiting } from '../lib/drinks'
import { ML_PER_OZ, volume } from '../lib/format'
import InfoTip from './InfoTip.vue'

// A day's water and caffeine, from the smart coaster, a phone's widget and the
// buttons here. It reads on its own rather than with the diary: drinks are
// open to the household, and stay so when the diary is private.
//
// Water is a volume and caffeine an estimate, from the drink and an assumed
// strength, so the two are never one number.
const props = defineProps({ date: { type: String, required: true } })
const emit = defineEmits(['changed'])

const data = ref(null)
const loading = ref(false)
const snack = ref({ show: false, text: '', color: 'success' })
const say = (text, color = 'success') => { snack.value = { show: true, text, color } }
const failed = (e) => say(e.response ? errorText(e) : 'No signal. Try again later.', 'error')
const mayChange = computed(() => currentUser.value === me.value?.id || !!me.value?.admin)

loadWaiting()

let asked = 0
async function load() {
  const n = ++asked
  loading.value = true
  try {
    const got = await api.fluid(1, props.date)
    if (n !== asked) return
    data.value = got
    keepUnit(currentUser.value, got.unit)
  } catch (e) {
    // Without signal the page says so itself, and a drink can still be logged.
    if (n === asked && e.response) failed(e)
  } finally {
    if (n === asked) loading.value = false
  }
}
watch([() => props.date, currentUser], () => { data.value = null; panel.value = ''; all.value = false; load() })
watch(sent, () => {
  const r = answer.value
  // Without Garmin set up there is nothing it failed to take.
  if (r.garmin_error && data.value?.garmin_enabled !== false) say(`${r.name} is saved here. Garmin did not take it yet: ${r.garmin_error}`, 'warning')
  else say(`Logged ${r.name}.${r.garmin?.pushed || r.garmin?.reconciled ? ' Sent to Garmin.' : ''}`)
  load()
  emit('changed')
})

const unit = computed(() => data.value?.unit || keptUnit(currentUser.value))
const day = computed(() => data.value?.day || {})
const pct = computed(() => Math.min(100, Math.round((day.value.water_ml || 0) / WATER_GOAL_ML * 100)))
// Litres reads better than four digits of millilitres once past a litre.
const big = (ml) => unit.value === 'ml' && ml >= 1000 ? `${(ml / 1000).toFixed(1)} L` : volume(ml, unit.value)
const timeOf = (iso) => {
  const d = new Date(iso)
  return !iso || isNaN(d) ? '' : d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })
}

const held = computed(() => waiting.value.filter(d => d.user === currentUser.value && d.date === props.date))
const list = computed(() => data.value?.drinks || [])
// A day's worth would push the meals off the screen.
const FEW = 3
const all = ref(false)
const listed = computed(() => all.value ? list.value : list.value.slice(0, FEW))
const nameOf = (d) => d.label || (d.kind === 'water' ? 'Water' : 'Coffee')
const detail = (d) => [timeOf(d.ended_at), volume(d.volume_ml, unit.value), d.caffeine_mg ? `${Math.round(d.caffeine_mg)} mg caffeine` : '', d.sips ? `${d.sips} sips` : ''].filter(Boolean).join(' · ')

// --- logging --------------------------------------------------------------
const PRESETS = { ml: [250, 500, 750], oz: [8, 16, 24] }
const panel = ref('') // '', 'water' or 'coffee'
const own = ref(null)
const cups = ref(1)
const dripName = computed(() => `Drip coffee ${cups.value} ${cups.value > 1 ? 'cups' : 'cup'}`)
const past = computed(() => props.date !== today())
const time = ref('12:00') // for an earlier day; today it is now
function toggle(p) { panel.value = panel.value === p ? '' : p; own.value = null; cups.value = 1 }

function add(body, name, ml) {
  const at = past.value ? new Date(`${props.date}T${time.value || '12:00'}:00`) : new Date()
  log(currentUser.value, { body: { ...body, at: at.toISOString() }, date: props.date, name, volume_ml: ml })
  own.value = null
  panel.value = ''
}
// n is in the unit shown.
function water(n) {
  if (!(n > 0)) return
  add({ drink: `Water ${n} ${unit.value}` }, `Water ${n} ${unit.value}`, unit.value === 'oz' ? n * ML_PER_OZ : n)
}
function coffee(n) {
  if (!(n > 0)) return
  const ml = unit.value === 'oz' ? n * ML_PER_OZ : n
  add({ kind: 'caffeine', volume_ml: ml }, `Coffee ${n} ${unit.value}`, ml)
}

const deleting = ref(0)
async function remove(d) {
  if (!confirm(`Delete ${nameOf(d)} from ${timeOf(d.ended_at)}?`)) return
  deleting.value = d.id
  try {
    const res = await api.deleteDrink(d.id)
    if (res.garmin_waiting) say('Deleted here. It leaves Garmin once Garmin can be reached.', 'warning')
    else say(`Deleted ${nameOf(d)}.`)
    await load()
    emit('changed')
  } catch (e) { failed(e) } finally { deleting.value = 0 }
}

// --- settings ---------------------------------------------------------------
const settings = ref(false)
const strengths = ref({})
const busy = ref('')
function openSettings() { strengths.value = { ...data.value?.strengths }; settings.value = true }
async function run(what, fn) {
  busy.value = what
  try { await fn() } catch (e) { failed(e) } finally { busy.value = '' }
}
const setUnit = (u) => u !== unit.value && run('unit', async () => {
  await api.saveFluidUnit(u)
  own.value = null // means something else in the other unit
  await load()
  emit('changed')
})
const saveStrengths = () => run('strengths', async () => {
  await api.saveDrinkStrengths({ drip_mg_per_cup: Number(strengths.value.drip_mg_per_cup), espresso_mg_per_shot: Number(strengths.value.espresso_mg_per_shot) })
  say('Saved. Coffees from now on use this.')
  await load()
})
const sync = () => run('sync', async () => {
  const res = await api.pushHydration(false)
  say(res.error ? `Sync failed: ${res.error}` : `Synced with Garmin. ${res.pushed} sent.`, res.error ? 'error' : 'success')
  await load()
  emit('changed')
})

load()
</script>

<template>
  <v-card class="mb-3">
    <v-card-text class="pb-2">
      <div class="d-flex align-center ga-2">
        <v-icon icon="mdi-cup-water" size="20" />
        <span class="text-subtitle-1">Drinks</span>
        <v-spacer />
        <v-btn v-if="mayChange && data" icon="mdi-tune-variant" variant="text" size="44" aria-label="Drink settings" @click="openSettings" />
      </div>

      <template v-if="data">
        <div class="d-flex text-body-2 ga-1"><span>Water</span><v-spacer />
          <span class="mono">{{ big(day.water_ml || 0) }}<span class="text-medium-emphasis"> / {{ big(WATER_GOAL_ML) }}</span></span>
        </div>
        <v-progress-linear :model-value="pct" color="info" height="8" rounded class="my-1" />
        <div v-if="day.water_ml || day.water_from_garmin" class="text-caption text-medium-emphasis">
          <template v-if="day.water_from_garmin">From Garmin, with anything logged there<template v-if="day.water_waiting_ml">, plus {{ volume(day.water_waiting_ml, unit) }} on its way</template>.</template>
          <template v-else-if="data.garmin_enabled">Logged in this app only; Garmin's total for the day has not been read.</template>
        </div>
        <div class="d-flex align-center text-body-2 mt-1">
          <span>Caffeine</span>
          <InfoTip title="Where this number comes from" :width="380">
            Estimated, not measured. Drip coffee counts by the 8&nbsp;oz cup and espresso by the
            shot, at the strengths in the drink settings. The coaster, and a coffee entered by
            volume, use about 12&nbsp;mg per oz (0.4&nbsp;mg per ml).
          </InfoTip>
          <v-spacer />
          <span class="mono">{{ Math.round(day.caffeine_mg || 0) }} mg<span v-if="day.coffee_ml" class="text-medium-emphasis"> from {{ volume(day.coffee_ml, unit) }}</span></span>
        </div>
        <div v-if="data.unsynced" class="text-caption text-warning">
          {{ data.unsynced }} {{ data.unsynced === 1 ? 'drink' : 'drinks' }} from the coaster came without a time and {{ data.unsynced === 1 ? 'is' : 'are' }} not counted.
        </div>
      </template>
      <v-progress-linear v-else-if="loading" indeterminate color="info" class="my-3" />

      <template v-if="mayChange">
        <div class="d-flex flex-wrap ga-2 mt-3">
          <v-btn v-for="n in PRESETS[unit]" :key="n" height="44" min-width="0" variant="tonal" color="info" class="px-3 text-none" :aria-label="`Log ${n} ${unit} of water`" @click="water(n)">{{ n }} {{ unit }}</v-btn>
        </div>
        <div class="d-flex flex-wrap ga-2 mt-2">
          <v-btn height="44" variant="tonal" color="warning" class="px-3" prepend-icon="mdi-coffee" :aria-expanded="panel === 'coffee'" @click="toggle('coffee')">Coffee</v-btn>
          <v-btn height="44" variant="text" class="px-3" :aria-expanded="panel === 'water'" @click="toggle('water')">Other amount</v-btn>
        </div>
        <div v-if="past" class="d-flex align-center ga-2 mt-2">
          <span class="text-body-2">Drunk at</span>
          <v-text-field v-model="time" type="time" aria-label="Drunk at" variant="outlined" density="compact" hide-details style="max-width: 140px" />
        </div>

        <div v-if="panel" class="panel mt-3">
          <template v-if="panel === 'coffee'">
            <div class="d-flex flex-wrap ga-2 align-center">
              <v-btn icon="mdi-minus" variant="tonal" size="44" aria-label="Half a cup less" :disabled="cups <= 0.5" @click="cups -= 0.5" />
              <span class="text-center" style="min-width: 60px" aria-live="polite">{{ cups }} {{ cups > 1 ? 'cups' : 'cup' }}</span>
              <v-btn icon="mdi-plus" variant="tonal" size="44" aria-label="Half a cup more" :disabled="cups >= 10" @click="cups += 0.5" />
              <v-btn color="warning" variant="flat" height="44" @click="add({ drink: dripName }, dripName, cups * 8 * ML_PER_OZ)">Log drip</v-btn>
            </div>
            <div class="d-flex flex-wrap ga-2 my-2">
              <v-btn v-for="(name, k) in { single: 'Single shot', double: 'Double shot' }" :key="k" color="warning" variant="tonal" height="44" class="px-3"
                @click="add({ drink: `Espresso ${k}` }, `Espresso ${k}`, (k === 'double' ? 2 : 1) * ML_PER_OZ)">{{ name }}</v-btn>
            </div>
          </template>
          <form class="d-flex ga-2 align-center" @submit.prevent="panel === 'coffee' ? coffee(Number(own)) : water(Number(own))">
            <v-text-field v-model="own" type="number" step="any" inputmode="decimal" :label="panel === 'coffee' ? 'Coffee' : 'Water'" :suffix="unit" variant="outlined" density="compact" hide-details style="max-width: 150px" />
            <v-btn type="submit" height="44" variant="flat" :color="panel === 'coffee' ? 'warning' : 'info'" :disabled="!(Number(own) > 0)">Log</v-btn>
          </form>
        </div>
      </template>

      <div v-for="d in held" :key="d.body.id" class="drink">
        <span class="what"><span class="d-block">{{ d.name }}</span>
          <span class="d-block text-caption" :class="d.refused ? 'text-error' : 'text-medium-emphasis'">{{ d.refused ? `Not saved: ${d.refused}` : offline ? 'On this phone, not counted yet' : 'Saving…' }}</span>
        </span>
        <v-btn v-if="d.refused || offline" icon="mdi-delete-outline" variant="text" size="44" :aria-label="`Drop ${d.name}`" @click="drop(d.body.id)" />
      </div>
      <div v-for="d in listed" :key="d.id" class="drink">
        <span class="what"><span class="d-block">{{ nameOf(d) }}</span><span class="d-block text-caption text-medium-emphasis">{{ detail(d) }}</span></span>
        <v-btn v-if="mayChange" icon="mdi-delete-outline" variant="text" size="44" :loading="deleting === d.id" :disabled="!!deleting" :aria-label="`Delete ${nameOf(d)}`" @click="remove(d)" />
      </div>
      <v-btn v-if="list.length > FEW" variant="text" height="44" class="px-1" :append-icon="all ? 'mdi-chevron-up' : 'mdi-chevron-down'" :aria-expanded="all" @click="all = !all">{{ all ? 'Fewer' : `All ${list.length} drinks` }}</v-btn>
      <div v-if="data && !list.length && !held.length" class="text-body-2 text-medium-emphasis py-2">Nothing logged.</div>
    </v-card-text>

    <v-dialog v-model="settings" max-width="440">
      <v-card>
        <v-card-title class="d-flex align-center">Drink settings<v-spacer />
          <v-btn icon="mdi-close" variant="text" aria-label="Close drink settings" @click="settings = false" />
        </v-card-title>
        <v-card-text>
          <div class="text-subtitle-2 mb-2">Show fluids in</div>
          <v-btn-toggle :model-value="unit" mandatory variant="outlined" divided aria-label="Unit for fluids" :disabled="!!busy" @update:model-value="setUnit">
            <v-btn value="oz" height="44">oz</v-btn>
            <v-btn value="ml" height="44">ml</v-btn>
          </v-btn-toggle>
          <form class="mt-5" @submit.prevent="saveStrengths">
            <div class="text-subtitle-2 mb-2">Caffeine per drink</div>
            <v-row dense>
              <v-col cols="6"><v-text-field v-model="strengths.drip_mg_per_cup" type="number" step="any" label="Drip, 8 oz cup" suffix="mg" variant="outlined" density="comfortable" hide-details /></v-col>
              <v-col cols="6"><v-text-field v-model="strengths.espresso_mg_per_shot" type="number" step="any" label="Espresso shot" suffix="mg" variant="outlined" density="comfortable" hide-details /></v-col>
            </v-row>
            <v-btn type="submit" variant="tonal" height="44" class="mt-2" :loading="busy === 'strengths'" :disabled="!!busy">Save strengths</v-btn>
          </form>
          <template v-if="data?.garmin_enabled">
            <div class="text-subtitle-2 mt-5">Garmin</div>
            <div class="text-caption text-medium-emphasis mb-2">Water goes to Garmin by itself, and water logged there comes back with every sync. Caffeine stays in this app.</div>
            <v-btn variant="tonal" height="44" prepend-icon="mdi-sync" :loading="busy === 'sync'" :disabled="!!busy" @click="sync">Sync Garmin</v-btn>
            <span v-if="data.pending_push" class="text-caption text-warning ml-3">{{ data.pending_push }} waiting</span>
          </template>
        </v-card-text>
      </v-card>
    </v-dialog>
    <v-snackbar v-model="snack.show" :color="snack.color" timeout="4000">{{ snack.text }}</v-snackbar>
  </v-card>
</template>

<style scoped>
.panel { padding: 12px 0; border-top: 1px solid rgba(255, 255, 255, .12); }
.drink { display: flex; align-items: center; gap: 12px; min-height: 48px; padding: 2px 0 2px 4px; border-bottom: 1px solid rgba(255, 255, 255, .07); }
.drink:last-child { border-bottom: 0; }
.what { flex: 1; min-width: 0; overflow-wrap: anywhere; }
</style>
