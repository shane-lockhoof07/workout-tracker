<script setup>
import { ref, computed, watch } from 'vue'
import { api, currentUser, errorText } from '../lib/api'
import { prIcon, dateWithYear, ageLabel, ordinal } from '../lib/prs'
import TestingTabs from '../components/TestingTabs.vue'
import TestTrendChart from '../components/TestTrendChart.vue'
import PrDetail from '../components/PrDetail.vue'
import PrEntry from '../components/PrEntry.vue'
import PrEditor from '../components/PrEditor.vue'

// Personal records. The API sends every PR with its results ranked and the
// latest compared with the rest; a card shows the overall value, and opening
// it shows every result with its parts.
const trackers = ref([])
const loading = ref(false)
const error = ref('')
const showHidden = ref(false)

async function load() {
  loading.value = true
  error.value = ''
  try {
    trackers.value = (await api.prs()).trackers
  } catch (e) {
    error.value = errorText(e, 'Could not load your PRs')
  } finally { loading.value = false }
}
watch(currentUser, load, { immediate: true })

const visible = computed(() => trackers.value.filter(t => !t.hidden))
const withResults = computed(() => visible.value.filter(t => t.results.length))
const empty = computed(() => visible.value.filter(t => !t.results.length))
const hidden = computed(() => trackers.value.filter(t => t.hidden))

async function setHidden(t, on) {
  error.value = ''
  try {
    await api.hidePR(t.key, on)
    await load()
  } catch (e) { error.value = errorText(e, 'Could not change it') }
}

// Dialogs keep the key, not the object, so they show what a reload brought.
const selectedKey = ref('')
const selected = computed(() => trackers.value.find(t => t.key === selectedKey.value) || null)
const showDetail = ref(false)
const showEntry = ref(false)
const showEditor = ref(false)
const editing = ref(null)

function openDetail(t) { selectedKey.value = t.key; showDetail.value = true }
function log(t) { selectedKey.value = t.key; showEntry.value = true }
function edit(t) { editing.value = t; showEditor.value = true }
async function deleted() { showDetail.value = false; await load() }

const isLatestBest = (t) => t.latest.rank === 1
const TREND = {
  improving: { color: 'success', icon: 'mdi-trending-up' },
  declining: { color: 'error', icon: 'mdi-trending-down' },
  flat: { color: 'secondary', icon: 'mdi-trending-neutral' },
}
</script>

<template>
  <div class="pa-4">
    <TestingTabs />
    <div class="d-flex align-center ga-2 mb-3">
      <span class="text-body-1 font-weight-medium">Personal records</span>
      <v-spacer />
      <v-btn variant="tonal" height="44" prepend-icon="mdi-plus" @click="edit(null)">Custom PR</v-btn>
    </div>
    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3">{{ error }}</v-alert>
    <v-progress-linear v-if="loading && !trackers.length" indeterminate color="primary" class="mb-3" />

    <v-row dense>
      <v-col v-for="t in withResults" :key="t.key" cols="12" sm="6" xl="4">
        <v-card
          flat color="surface" border class="h-100 pr-card" role="button" tabindex="0"
          :aria-label="`${t.label}: all results`"
          @click="openDetail(t)" @keydown.enter.self="openDetail(t)"
        >
          <div class="d-flex align-center ga-2 pl-4 pr-1 pt-1">
            <v-icon v-bind="prIcon(t.sport)" size="16" />
            <span class="text-body-2 font-weight-medium text-truncate flex-grow-1">{{ t.label }}</span>
            <v-icon v-if="t.link_label" icon="mdi-link-variant" size="14" color="secondary">
              <v-tooltip activator="parent" location="top">Shares results with {{ t.link_label }}</v-tooltip>
            </v-icon>
            <v-btn
              icon="mdi-plus" variant="text" size="small" width="44" height="44" :aria-label="`Log a ${t.label} result`"
              @click.stop="log(t)"
            />
            <v-btn
              icon="mdi-eye-off-outline" variant="text" size="small" width="44" height="44" class="ml-n2"
              :aria-label="`Hide ${t.label}`" @click.stop="setHidden(t, true)"
            />
          </div>
          <div class="px-4 pb-3">
            <div class="d-flex align-baseline ga-2 flex-wrap">
              <span class="text-h5 mono">{{ t.results[0].display }}</span>
              <v-chip
                v-if="t.trend && t.trend.points.length > 1" size="x-small" variant="tonal"
                :color="TREND[t.trend.direction].color" :prepend-icon="TREND[t.trend.direction].icon"
              >{{ t.trend.change_pct > 0 ? '+' : '' }}{{ t.trend.change_pct }}%</v-chip>
            </div>
            <div class="text-caption text-medium-emphasis">
              {{ t.results[0].estimated ? 'Estimated from' : 'Set' }}
              {{ t.results[0].estimated ? t.results[0].name + ',' : '' }}
              {{ ageLabel(t.best_age_days) }}
            </div>

            <!-- How the latest result compares, when there is one to compare -->
            <div v-if="t.results.length > 1" class="text-caption mt-2">
              <template v-if="isLatestBest(t)">Latest is your best</template>
              <template v-else>
                Latest <span class="mono">{{ t.latest.display }}</span>:
                {{ ordinal(t.latest.rank) }} of {{ t.results.length }}, {{ t.vs_best }} than your best
              </template>
              <template v-if="t.vs_last && (isLatestBest(t) || t.vs_last !== t.vs_best)">,
                {{ t.vs_last }} than the one before</template>
            </div>

            <TestTrendChart
              v-if="t.trend && t.trend.points.length > 1" :trend="t.trend" :height="100" class="mt-2"
            />

            <!-- The ranking, by overall -->
            <div v-if="t.results.length > 1" class="mt-2">
              <div
                v-for="r in t.results.slice(0, 3)" :key="`${r.from_test}-${r.id}`"
                class="d-flex ga-2 text-caption"
              >
                <span class="mono text-disabled" style="width: 14px">{{ r.rank }}</span>
                <span class="mono">{{ r.display }}</span>
                <span class="text-medium-emphasis text-truncate">
                  {{ dateWithYear(r.date) }}<template v-if="r.name"> · {{ r.name }}</template>
                </span>
              </div>
              <div v-if="t.results.length > 3" class="text-caption text-disabled">
                + {{ t.results.length - 3 }} more
              </div>
            </div>
          </div>
        </v-card>
      </v-col>
    </v-row>

    <template v-if="empty.length">
      <div class="text-caption font-weight-medium mt-5 mb-1">No results yet</div>
      <div class="tiles">
        <div v-for="t in empty" :key="t.key" class="tile">
          <button type="button" class="tile-main" :aria-label="`Log a ${t.label} result`" @click="log(t)">
            <v-icon v-bind="prIcon(t.sport)" size="16" />
            <span class="text-body-2 text-truncate">{{ t.label }}</span>
          </button>
          <v-btn
            v-if="t.custom" icon="mdi-pencil-outline" variant="text" size="small" width="44" height="44"
            :aria-label="`Edit ${t.label}`" @click="edit(t)"
          />
          <v-btn
            icon="mdi-eye-off-outline" variant="text" size="small" width="44" height="44"
            :aria-label="`Hide ${t.label}`" @click="setHidden(t, true)"
          />
        </div>
      </div>
    </template>

    <template v-if="hidden.length">
      <v-btn
        variant="text" height="44" class="mt-4 px-1" :aria-expanded="showHidden"
        :append-icon="showHidden ? 'mdi-chevron-up' : 'mdi-chevron-down'" @click="showHidden = !showHidden"
      >{{ hidden.length }} hidden</v-btn>
      <div v-if="showHidden" class="tiles">
        <div v-for="t in hidden" :key="t.key" class="tile">
          <button type="button" class="tile-main text-medium-emphasis" :aria-label="`${t.label}: all results`" @click="openDetail(t)">
            <v-icon v-bind="prIcon(t.sport)" size="16" />
            <span class="text-body-2 text-truncate">{{ t.label }}</span>
          </button>
          <v-btn
            icon="mdi-eye-outline" variant="text" size="small" width="44" height="44"
            :aria-label="`Show ${t.label}`" @click="setHidden(t, false)"
          />
        </div>
      </div>
    </template>

    <PrDetail v-model="showDetail" :tracker="selected" @log="log" @edit="edit" @changed="load" />
    <PrEntry v-model="showEntry" :tracker="selected" @saved="load" />
    <PrEditor v-model="showEditor" :tracker="editing" @saved="load" @deleted="deleted" />
  </div>
</template>

<style scoped>
.pr-card { cursor: pointer; transition: border-color .15s; }
.pr-card:hover { border-color: rgba(255, 255, 255, .22); }
.tiles { display: grid; gap: 8px; grid-template-columns: repeat(auto-fill, minmax(230px, 1fr)); }
.tile {
  display: flex; align-items: center; border-radius: 6px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.tile-main {
  display: flex; align-items: center; gap: 8px; flex: 1; min-width: 0; min-height: 44px;
  padding: 0 12px; text-align: left; color: inherit; cursor: pointer;
}
</style>
