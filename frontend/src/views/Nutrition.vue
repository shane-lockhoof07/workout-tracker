<script setup>
import { computed, ref, watch } from 'vue'
import { api, currentUser, errorText, me } from '../lib/api'
import { MEALS, amount, forget, load as loadWaiting, offline, quantity, remove, save, scaled, sent, shift, today, waiting } from '../lib/diary'
import DrinksCard from '../components/DrinksCard.vue'
import DrinksTrend from '../components/DrinksTrend.vue'
import IntakeTrend from '../components/IntakeTrend.vue'
import MealChat from '../components/MealChat.vue'
import FoodPicker from '../components/FoodPicker.vue'
import NutrientTable from '../components/NutrientTable.vue'
import NutritionSetup from '../components/NutritionSetup.vue'
import PlannedMeals from '../components/PlannedMeals.vue'

// The food diary: a day's meals against its targets, its drinks, and its weeks
// and months.

const view = ref('day')
const DAYS = { day: 1, week: 7, month: 30 }
const move = (by) => { date.value = shift(date.value, by * DAYS[view.value]); if (view.value !== 'day' && date.value > today()) date.value = today() }
function show(v) { view.value = v; if (v !== 'day' && date.value > today()) date.value = today() }

const date = ref(today())
const data = ref(null)
const loading = ref(false)
const problem = ref('')
const mine = computed(() => currentUser.value === me.value?.id)

loadWaiting()

let asked = 0
async function load() {
  const n = ++asked
  loading.value = true
  try {
    const got = await api.diary(date.value)
    if (n !== asked) return
    data.value = got
    problem.value = ''
  } catch (e) {
    if (n !== asked) return
    // Losing signal is no reason to take the day off the screen.
    if (e.response) data.value = null
    problem.value = e.response ? errorText(e) : 'No signal. What you add is kept on this phone and counted later.'
  } finally {
    if (n === asked) loading.value = false
  }
}
watch([date, currentUser], () => { data.value = null; load() }, { immediate: true })
watch(sent, load)

const spanLabel = computed(() => {
  const say = (d) => new Date(`${d}T12:00:00`).toLocaleDateString(undefined, { month: 'short', day: 'numeric' })
  return `${say(shift(date.value, 1 - DAYS[view.value]))} – ${say(date.value)}`
})
const dateLabel = computed(() => {
  if (date.value === today()) return 'Today'
  if (date.value === shift(today(), -1)) return 'Yesterday'
  return new Date(`${date.value}T12:00:00`).toLocaleDateString(undefined, { weekday: 'short', month: 'short', day: 'numeric' })
})

// The server's entries with what this phone has not sent yet laid over them.
const entries = computed(() => {
  const own = mine.value ? waiting.value : {}
  const out = (data.value?.entries || []).filter(e => !own[e.id])
  for (const e of Object.values(own)) {
    if (e.date === date.value && !e.deleted && !e.skipped) out.push({ ...e, facts: scaled(e.per_100g, e.grams), waiting: true })
  }
  return out
})
const uncounted = computed(() => mine.value ? Object.values(waiting.value).filter(e => e.date === date.value).length : 0)
const refused = computed(() => mine.value ? Object.values(waiting.value).filter(e => e.refused) : [])
const of = (meal) => entries.value.filter(e => e.meal === meal)

// --- the day against its targets ---------------------------------------------
const target = computed(() => data.value?.target)
const facts = computed(() => data.value?.total?.facts || {})
const partly = (k) => data.value?.total?.unknown?.[k] > 0
const bars = computed(() => [
  { key: 'protein', name: 'Protein', of: target.value?.protein },
  { key: 'carbs', name: 'Carbs', of: target.value?.carbs },
  { key: 'fat', name: 'Fat', of: target.value?.fat },
  { key: 'fiber', name: 'Fiber', of: target.value?.references?.fiber?.need },
])
const BURNED = { garmin: ', measured by Garmin,', usual: ' as Garmin usually measures it', so_far: ', going by Garmin so far today,' , estimate: '' }
const left = computed(() => target.value ? target.value.energy - (facts.value.energy || 0) : 0)

// --- adding and changing ------------------------------------------------------
const picker = ref(false)
const meal = ref('breakfast')
const editing = ref(null)
function add(m) { meal.value = m; editing.value = null; picker.value = true }
function edit(e) { if (mine.value) { editing.value = e; picker.value = true } }
function picked(x) {
  const { facts: _f, waiting: _w, partial: _p, ...was } = editing.value || {}
  // The server scales the ingredients of a meal eaten differently; one it has not
  // got yet still says what they are.
  if (was.adjusted) {
    const by = x.amount / was.amount
    was.items = was.items.map(i => ({ ...i, amount: i.amount * by, grams: i.grams * by }))
  }
  save(editing.value ? { ...was, ...x } : { ...x, date: date.value, meal: meal.value })
}

// A meal from the planner or a recipe that was eaten another way than written.
const adjusting = ref(false)
const adjusted = ref(null)
function adjust(e) { adjusted.value = e; adjusting.value = true }

const copying = ref('')
const note = ref({ show: false, text: '' })
async function copyYesterday(m) {
  copying.value = m
  try {
    const from = await api.diary(shift(date.value, -1))
    const had = from.entries.filter(e => e.meal === m)
    for (const e of had) {
      save({ date: date.value, meal: m, food: e.food, name: e.name, amount: e.amount, measure: e.measure, grams: e.grams, per_100g: e.per_100g,
        ...(e.items ? { items: e.items, adjusted: true } : {}) })
    }
    if (!had.length) note.value = { show: true, text: 'Nothing was logged for it the day before.' }
  } catch (e) {
    note.value = { show: true, text: e.response ? errorText(e) : 'No signal, so the day before cannot be read.' }
  } finally {
    copying.value = ''
  }
}

// --- all nutrients --------------------------------------------------------------
const details = ref(false)
const span = ref('day')
const week = ref(null)
watch([details, span, data], async () => {
  if (!details.value || span.value !== 'week') return
  const d = date.value
  try {
    const got = await api.diaryWeek(d)
    if (d === date.value) week.value = got
  } catch (e) { note.value = { show: true, text: errorText(e) } }
})
watch([date, currentUser], () => { week.value = null })
const shownTotal = computed(() => span.value === 'week' ? week.value?.total : data.value?.total)

const settings = ref(false)
</script>

<template>
  <div class="pa-4 page">
    <div class="d-flex align-center mb-3">
      <h1 class="text-h5">Nutrition</h1>
      <v-spacer />
      <v-btn v-if="mine" icon="mdi-cog-outline" variant="text" aria-label="Nutrition settings" @click="settings = true" />
    </div>
    <v-btn-toggle :model-value="view" mandatory variant="outlined" divided class="d-flex mb-2 views" aria-label="How long" @update:model-value="show">
      <v-btn value="day" height="44">Day</v-btn>
      <v-btn value="week" height="44">Week</v-btn>
      <v-btn value="month" height="44">Month</v-btn>
    </v-btn-toggle>
    <div class="d-flex align-center justify-space-between mb-3">
      <v-btn icon="mdi-chevron-left" variant="text" :aria-label="view === 'day' ? 'Day before' : 'Earlier'" @click="move(-1)" />
      <v-btn variant="text" height="44" :disabled="date === today()" class="day" @click="date = today()">{{ view === 'day' ? dateLabel : spanLabel }}</v-btn>
      <v-btn icon="mdi-chevron-right" variant="text" :disabled="view !== 'day' && date >= today()" :aria-label="view === 'day' ? 'Day after' : 'Later'" @click="move(1)" />
    </div>
    <v-progress-linear :active="loading" indeterminate color="primary" class="mb-2" />

    <v-alert v-if="problem" type="info" variant="tonal" density="compact" class="mb-3">{{ problem }}</v-alert>
    <v-alert v-for="e in refused" :key="e.id" type="error" variant="tonal" density="compact" class="mb-3">
      {{ e.name || 'An entry' }} was not saved: {{ e.refused }}
      <template #append><v-btn variant="text" height="44" @click="forget(e.id)">Drop it</v-btn></template>
    </v-alert>

    <IntakeTrend v-if="view !== 'day'" :days="DAYS[view]" :end="date" @open="(d) => { date = d; view = 'day' }" />
    <DrinksTrend v-if="view !== 'day'" :days="DAYS[view]" :end="date" />

    <template v-if="view === 'day'">
    <v-card v-if="data" class="mb-3">
      <v-card-text>
        <template v-if="target">
          <div class="d-flex align-end">
            <div>
              <div class="text-h4 mono">{{ partly('energy') ? '≥ ' : '' }}{{ amount(facts.energy || 0) }}</div>
              <div class="text-caption text-medium-emphasis">of {{ amount(target.energy) }} kcal</div>
            </div>
            <v-spacer />
            <div class="text-right">
              <div class="text-h6 mono">{{ amount(Math.abs(left)) }}</div>
              <div class="text-caption text-medium-emphasis">{{ left >= 0 ? 'left' : 'over' }}</div>
            </div>
          </div>
          <v-progress-linear :model-value="Math.min(100, (facts.energy || 0) / target.energy * 100)" height="8" rounded color="primary" class="my-3" />
          <div class="bars">
            <div v-for="b in bars" :key="b.key">
              <div class="d-flex text-body-2 ga-1"><span>{{ b.name }}</span><v-spacer />
                <span class="mono">{{ partly(b.key) ? '≥ ' : '' }}{{ amount(facts[b.key] || 0) }}<span class="text-medium-emphasis"> / {{ amount(b.of) }} g</span></span>
              </div>
              <v-progress-linear :model-value="b.of ? Math.min(100, (facts[b.key] || 0) / b.of * 100) : 0" height="5" rounded color="secondary" />
            </div>
          </div>
          <div class="text-caption text-medium-emphasis mt-3">
            <template v-if="target.own.includes('energy')">Your own energy target.</template>
            <template v-else>
              {{ amount(target.living) }} for the day{{ BURNED[target.burned_from] }}<template v-if="target.training > 0"> + {{ amount(target.training) }} for training</template><template v-if="target.change">{{ ' ' }}{{ target.change < 0 ? '−' : '+' }} {{ amount(Math.abs(target.change)) }} for your weight goal</template>.
            </template>
          </div>
        </template>
        <template v-else>
          <div class="text-h4 mono">{{ amount(facts.energy || 0) }}<span class="text-body-1"> kcal</span></div>
          <template v-if="mine">
            <div class="text-body-2 my-2">Set up your targets and they will follow your training: more on long and hard days, less on easy ones.</div>
            <v-btn color="primary" variant="flat" height="44" @click="settings = true">Set up targets</v-btn>
          </template>
        </template>
        <div v-if="uncounted" class="text-caption text-warning mt-1">
          {{ uncounted }} {{ uncounted === 1 ? 'change' : 'changes' }} not counted yet{{ offline ? ': waiting for signal' : '' }}.
        </div>
      </v-card-text>
    </v-card>

    <DrinksCard v-if="date <= today()" :date="date" @changed="load" />

    <PlannedMeals v-if="mine" :date="date" @changed="load" @adjust="adjust" />

    <template v-if="data || mine">
      <v-card v-for="m in MEALS" :key="m.key" class="mb-3">
        <v-card-text class="pb-2">
          <div class="d-flex align-center ga-2">
            <v-icon :icon="m.icon" size="20" />
            <span class="text-subtitle-1">{{ m.label }}</span>
          </div>
          <button v-for="e in of(m.key)" :key="e.id" type="button" class="entry" :disabled="!mine" @click="edit(e)">
            <span class="what">
              <span class="d-block">{{ e.name }}</span>
              <span class="d-block text-caption text-medium-emphasis">
                {{ quantity(e) }}<template v-if="e.items"> · eaten differently</template><template v-if="e.waiting"> · {{ e.refused ? 'refused' : 'on this phone' }}</template>
              </span>
            </span>
            <span class="mono">{{ e.partial?.includes('energy') ? '≥ ' : '' }}{{ e.facts.energy == null ? '' : amount(e.facts.energy) }}</span>
          </button>
          <div v-if="mine" class="d-flex flex-wrap">
            <v-btn variant="text" height="44" color="primary" prepend-icon="mdi-plus" class="px-1" @click="add(m.key)">Add to {{ m.label.toLowerCase() }}</v-btn>
            <v-spacer />
            <v-btn v-if="!of(m.key).length" variant="text" height="44" class="px-1" :loading="copying === m.key" @click="copyYesterday(m.key)">Copy day before</v-btn>
          </div>
          <div v-else-if="!of(m.key).length" class="text-body-2 text-medium-emphasis py-2">Nothing logged.</div>
        </v-card-text>
      </v-card>
    </template>

    <v-card v-if="data" class="mb-3">
      <v-card-text>
        <v-btn variant="text" height="44" class="px-1" :append-icon="details ? 'mdi-chevron-up' : 'mdi-chevron-down'" @click="details = !details">All nutrients</v-btn>
        <template v-if="details">
          <v-btn-toggle v-model="span" mandatory variant="outlined" divided class="d-flex my-3">
            <v-btn value="day" height="44">{{ dateLabel }}</v-btn>
            <v-btn value="week" height="44">7-day average</v-btn>
          </v-btn-toggle>
          <div v-if="span === 'week' && week" class="text-caption text-medium-emphasis mb-3">
            {{ week.days ? `Over the ${week.days} ${week.days === 1 ? 'day' : 'days'} with food logged. Recommended amounts are this day's.` : 'Nothing logged in these seven days.' }}
          </div>
          <NutrientTable v-if="shownTotal" :nutrients="data.nutrients" :total="shownTotal" :target="target" :unit="span === 'week' ? 'day' : 'food'" />
        </template>
      </v-card-text>
    </v-card>
    </template>
    <div class="text-caption text-medium-emphasis">
      Whole foods: USDA FoodData Central. Packaged foods:
      <a href="https://openfoodfacts.org" target="_blank" rel="noopener">Open Food Facts</a>, under the Open Database License.
    </div>

    <FoodPicker v-model="picker" :title="`Add to ${MEALS.find(m => m.key === meal).label.toLowerCase()}`" :entry="editing" @pick="picked" @remove="remove" @adjust="adjust" />
    <MealChat v-model="adjusting" :entry="adjusted" />
    <NutritionSetup v-model="settings" @saved="load" />
    <v-snackbar v-model="note.show" timeout="5000">{{ note.text }}</v-snackbar>
  </div>
</template>

<style scoped>
.page { max-width: 1000px; margin: 0 auto; }
.views > * { flex: 1; }
.day { text-transform: none; font-size: 1rem; opacity: 1 !important; }
.bars { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 12px 24px; }
.entry {
  display: flex; align-items: center; gap: 12px; width: 100%; min-height: 48px; padding: 6px 4px; text-align: left;
  border-bottom: 1px solid rgba(255, 255, 255, .07); color: inherit;
}
.what { flex: 1; min-width: 0; overflow-wrap: anywhere; }
</style>
