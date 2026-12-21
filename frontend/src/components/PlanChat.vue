<script setup>
import { ref, nextTick, watch, computed, onBeforeUnmount } from 'vue'
import { api } from '../lib/api'
import { sport, mins } from '../lib/format'
import WarningList from './WarningList.vue'

// Conversational replan. The conversation holds a working set of sessions that
// each turn refines; nothing touches the saved plan until Apply.
const props = defineProps({
  modelValue: { type: Boolean, default: false },
  weekStart: { type: String, required: true },
})
const emit = defineEmits(['update:modelValue', 'applied'])

const messages = ref([])
const sessions = ref([])
const suggestions = ref([])
const input = ref('')
const busy = ref(false)
const applying = ref(false)
const scroller = ref(null)
const showThinking = ref({})
// What the planner understood from the last message, waiting for a yes:
// { adjust, message }. Nothing in the week moves until then.
const pending = ref(null)
// The changed sessions' text is still being written.
const writing = ref(false)

// Seconds the current planner call has been running, so a slow (local) model
// reads as still working rather than stuck.
const elapsed = ref(0)
let ticker = null
watch(() => busy.value || writing.value, (on) => {
  clearInterval(ticker)
  elapsed.value = 0
  if (on) ticker = setInterval(() => { elapsed.value++ }, 1000)
})
onBeforeUnmount(() => clearInterval(ticker))

const latestProposal = computed(() => {
  for (let i = messages.value.length - 1; i >= 0; i--) {
    if (messages.value[i].proposal) return messages.value[i].proposal
  }
  return null
})

const totalCost = computed(() =>
  messages.value.reduce((sum, m) => sum + (m.proposal?.cost_usd || 0), 0)
)

// Whether the latest reply came from the deterministic fallback rather than a
// model. Read from the reply itself, so the badge tracks what actually
// happened on the last turn rather than a build-time assumption.
const stubbed = computed(() => {
  const last = [...messages.value].reverse()
    .find(m => m.role === 'assistant' && m.proposal)
  return last?.proposal?.stubbed === true
})

watch(() => props.modelValue, (open) => {
  if (!open) return
  if (!messages.value.length) {
    messages.value = [{
      role: 'assistant',
      text: "What's on your mind about this week? I can shift the emphasis between " +
        "disciplines, take the volume up or down, build in recovery, add a session or a test, or swap what is in a " +
        "workout — just say it " +
        "in your own words.",
    }]
    suggestions.value = [
      "I'm confident in the swim but worried about the bike",
      'My left achilles is sore',
      'I got called in on Thursday',
      "I'm feeling run down",
      'Why is the week built this way?',
    ]
  }
})

const YES = /^(yes|yep|yeah|ok|okay|sure|please do|do it|go ahead|looks right|correct)[\s.!]*$/i

async function send(text) {
  const msg = (text ?? input.value).trim()
  if (!msg || busy.value || writing.value) return
  input.value = ''
  messages.value.push({ role: 'user', text: msg })
  scroll()
  if (pending.value && YES.test(msg)) return confirm()
  // A reply that is not a yes corrects what was understood, so it is read
  // together with the message it corrects.
  const full = pending.value
    ? `${pending.value.message}\nCorrection: ${msg}` : msg
  pending.value = null
  busy.value = true
  try {
    const res = await api.chat({
      message: full,
      week_start: props.weekStart,
      history: messages.value.slice(0, -1),
      sessions: sessions.value,
    })
    messages.value.push({ ...res.reply, understood: res.understood })
    sessions.value = res.sessions
    suggestions.value = res.suggestions || []
    if (res.adjust) pending.value = { adjust: res.adjust, message: full }
  } catch (e) {
    messages.value.push({
      role: 'assistant',
      text: 'Something went wrong reaching the planner. Nothing was changed.',
    })
  } finally {
    busy.value = false
    scroll()
  }
}

// Make the change that was read back. The new week shows at once; the text of
// the sessions that changed follows.
async function confirm() {
  const { adjust, message } = pending.value
  pending.value = null
  busy.value = true
  let write = []
  try {
    const res = await api.chat({
      message, adjust, week_start: props.weekStart, history: [], sessions: sessions.value,
    })
    messages.value.push(res.reply)
    sessions.value = res.sessions
    write = res.write || []
  } catch (e) {
    messages.value.push({
      role: 'assistant', text: 'That change could not be made. Nothing was changed.',
    })
  } finally {
    busy.value = false
    scroll()
  }
  if (!write.length) return
  const proposal = latestProposal.value
  writing.value = true
  try {
    const res = await api.chat({
      message, write, week_start: props.weekStart, history: [], sessions: sessions.value,
    })
    // Discarded while it was being written: there is nothing to update.
    if (latestProposal.value !== proposal) return
    sessions.value = res.sessions
    proposal.sessions = res.sessions
  } catch (e) {
    // The sessions keep their built-in text, which is complete.
  } finally {
    writing.value = false
  }
}

function decline() {
  pending.value = null
  messages.value.push({
    role: 'assistant', text: 'Nothing was changed. Tell me what you meant instead.',
  })
  scroll()
}

function scroll() {
  nextTick(() => {
    const el = scroller.value
    if (el) el.scrollTop = el.scrollHeight
  })
}

// One line that always says whose turn it is and whether it is safe to close,
// so the dialog never leaves the user guessing if the planner is still
// working or finished. tone drives the colour; done means closing is fine.
const status = computed(() => {
  const n = latestProposal.value?.changes?.length || 0
  const t = elapsed.value >= 5 ? ` (${elapsed.value}s)` : ''
  if (busy.value) {
    return { tone: 'working', icon: 'progress', text: `The planner is working on a reply${t}. Keep this open.` }
  }
  if (writing.value) {
    return { tone: 'working', icon: 'progress',
      text: `Writing out the changed workouts${t}. Apply turns on when this finishes.` }
  }
  if (pending.value) {
    return { tone: 'you', icon: 'mdi-account-question-outline',
      text: 'Your turn: confirm the change above with "Make this change", or say what you meant.' }
  }
  if (latestProposal.value) {
    return { tone: 'done', icon: 'mdi-check-circle-outline',
      text: n
        ? `Done. ${n} change${n > 1 ? 's' : ''} ready. Apply to save them to your week, or keep talking to refine.`
        : 'Done. Apply to save this week, or keep talking to refine.' }
  }
  if (messages.value.some(m => m.role === 'user')) {
    return { tone: 'done', icon: 'mdi-check-circle-outline',
      text: 'Done. Nothing in your week was changed, so you can close this, or ask for a change.' }
  }
  return { tone: 'idle', icon: 'mdi-message-text-outline',
    text: 'Tell the planner what you want changed. Nothing is saved until you apply.' }
})

async function apply() {
  if (!latestProposal.value) return
  applying.value = true
  try {
    await api.applyPlan(latestProposal.value.sessions)
    emit('applied')
    emit('update:modelValue', false)
    reset()
  } finally { applying.value = false }
}

function reset() {
  messages.value = []
  sessions.value = []
  suggestions.value = []
  pending.value = null
}

function close() {
  emit('update:modelValue', false)
}

const changeIcon = {
  moved: 'mdi-arrow-right', swapped: 'mdi-swap-horizontal',
  shortened: 'mdi-arrow-collapse-horizontal', lengthened: 'mdi-arrow-expand-horizontal',
  dropped: 'mdi-close', added: 'mdi-plus', scaled: 'mdi-resize', eased: 'mdi-trending-down',
  changed: 'mdi-swap-horizontal',
}
</script>

<template>
  <v-dialog
    :model-value="modelValue" max-width="820" scrollable persistent
    @update:model-value="$emit('update:modelValue', $event)"
  >
    <v-card color="surface" class="chat-card">
      <v-card-title class="d-flex align-center ga-2 py-3">
        <v-icon icon="mdi-message-text-outline" color="primary" size="20" />
        <span class="text-body-1">Replan — conversation</span>
        <!-- Only when the reply actually came from the fallback. This chip
             used to be unconditional, so a real (billed) model call was
             labelled stubbed — exactly backwards from what it is for. -->
        <v-chip
          v-if="stubbed" size="x-small" variant="tonal" color="warning"
        >stubbed</v-chip>
        <v-spacer />
        <span v-if="totalCost" class="text-caption text-medium-emphasis mono">
          ${{ totalCost.toFixed(3) }}
        </span>
        <v-btn icon="mdi-close" size="small" variant="text" @click="close">
          <v-icon icon="mdi-close" />
          <v-tooltip activator="parent" location="bottom">
            Hide. The conversation is kept until you apply or discard.
          </v-tooltip>
        </v-btn>
      </v-card-title>
      <v-divider />

      <div ref="scroller" class="messages">
        <div v-for="(m, i) in messages" :key="i" class="mb-4">
          <!-- User turn -->
          <div v-if="m.role === 'user'" class="d-flex justify-end">
            <div class="bubble user">{{ m.text }}</div>
          </div>

          <!-- Assistant turn -->
          <div v-else>
            <div class="d-flex ga-2">
              <v-icon icon="mdi-lightning-bolt" color="primary" size="16" class="mt-1" />
              <div class="flex-grow-1">
                <div class="bubble assistant">{{ m.text }}</div>

                <!-- What was understood, before anything changes -->
                <div v-if="m.understood?.length" class="proposal mt-2">
                  <div v-for="u in m.understood" :key="u" class="d-flex align-center ga-2 py-1">
                    <v-icon icon="mdi-check" size="14" color="primary" />
                    <span class="text-body-2">{{ u }}</span>
                  </div>
                  <div v-if="pending && i === messages.length - 1" class="d-flex ga-2 mt-2">
                    <v-btn size="small" variant="flat" color="primary" @click="confirm">
                      Make this change
                    </v-btn>
                    <v-btn size="small" variant="text" @click="decline">Not what I meant</v-btn>
                  </div>
                </div>

                <!-- Reasoning, collapsed by default -->
                <div v-if="m.thinking?.length" class="mt-1">
                  <v-btn
                    size="x-small" variant="text" density="compact"
                    :prepend-icon="showThinking[i] ? 'mdi-chevron-up' : 'mdi-chevron-down'"
                    @click="showThinking[i] = !showThinking[i]"
                  >{{ showThinking[i] ? 'Hide' : 'Show' }} reasoning</v-btn>
                  <div v-if="showThinking[i]" class="thinking mt-1">
                    <div v-for="(t, j) in m.thinking" :key="j" class="d-flex ga-1 mb-1">
                      <v-icon icon="mdi-circle-small" size="14" color="secondary" />
                      <span class="text-caption text-medium-emphasis">{{ t }}</span>
                    </div>
                  </div>
                </div>

                <!-- Inline diff for turns that changed the plan -->
                <div v-if="m.proposal?.changes?.length" class="proposal mt-2">
                  <div class="d-flex align-center ga-2 mb-2">
                    <span class="text-caption font-weight-medium">
                      {{ m.proposal.changes.length }} change(s)
                    </span>
                    <v-chip
                      size="x-small" variant="tonal"
                      :color="m.proposal.quality_score >= 0.95 ? 'success'
                        : m.proposal.quality_score >= 0.7 ? 'warning' : 'error'"
                    >sequence {{ Math.round(m.proposal.quality_score * 100) }}%</v-chip>
                    <v-spacer />
                    <span class="text-caption text-disabled mono">
                      {{ m.proposal.provider }}/{{ m.proposal.model }}
                    </span>
                  </div>
                  <div
                    v-for="(c, j) in m.proposal.changes" :key="j"
                    class="d-flex align-center ga-2 py-1"
                  >
                    <v-icon :icon="changeIcon[c.kind] || 'mdi-pencil'" size="13" color="primary" />
                    <span class="text-caption">{{ c.session }}</span>
                    <template v-if="c.from">
                      <span class="text-caption text-disabled mono">{{ c.from }}</span>
                      <v-icon icon="mdi-arrow-right" size="11" color="secondary" />
                      <span class="text-caption mono">{{ c.to }}</span>
                    </template>
                    <span v-else-if="c.to" class="text-caption mono">{{ c.to }}</span>
                  </div>
                  <WarningList
                    v-if="m.proposal.warnings?.length"
                    :warnings="m.proposal.warnings" class="mt-2"
                  />
                </div>
              </div>
            </div>
          </div>
        </div>

        <div v-if="busy" class="d-flex ga-2 align-center">
          <v-icon icon="mdi-lightning-bolt" color="primary" size="16" />
          <v-progress-circular indeterminate size="14" width="2" color="primary" />
          <span class="text-caption text-medium-emphasis">
            Thinking…<template v-if="elapsed >= 5"> {{ elapsed }}s</template>
          </span>
        </div>
      </div>

      <!-- Live preview of the working week -->
      <template v-if="sessions.length">
        <v-divider />
        <div class="preview">
          <div class="text-caption text-medium-emphasis mb-1">
            Working week — not saved yet
            <span v-if="writing">
              · <v-progress-circular indeterminate size="10" width="1" /> writing the changed workouts…
            </span>
          </div>
          <div class="d-flex ga-1 flex-wrap">
            <v-chip
              v-for="s in [...sessions].sort((a, b) => (a.date + a.start_time).localeCompare(b.date + b.start_time))"
              :key="s.id" size="x-small" variant="tonal"
              :color="sport(s.sport).color"
            >
              <v-icon :icon="sport(s.sport).icon" size="10" start />
              {{ new Date(s.date + 'T00:00:00').toLocaleDateString(undefined, { weekday: 'short' }) }}
              {{ s.duration_min }}m
              <v-icon v-if="s.key" icon="mdi-star" size="9" end />
            </v-chip>
          </div>
        </div>
      </template>

      <!-- Suggested replies -->
      <div v-if="suggestions.length && !busy" class="suggestions">
        <v-chip
          v-for="s in suggestions" :key="s"
          size="small" variant="outlined" class="mr-1 mb-1"
          @click="send(s)"
        >{{ s }}</v-chip>
      </div>

      <v-divider />
      <div class="composer">
        <v-textarea
          v-model="input" rows="1" auto-grow max-rows="4" density="compact"
          variant="outlined" hide-details placeholder="Tell me what's on your mind…"
          :disabled="busy" @keydown.enter.exact.prevent="send()"
        />
        <v-btn
          icon="mdi-send" color="primary" variant="flat" size="small"
          :disabled="!input.trim() || busy || writing" @click="send()"
        />
      </div>

      <v-divider />
      <div class="status" :class="status.tone" role="status" aria-live="polite">
        <v-progress-circular
          v-if="status.icon === 'progress'" indeterminate size="14" width="2" color="primary"
        />
        <v-icon v-else :icon="status.icon" size="16" />
        <span class="text-caption">{{ status.text }}</span>
      </div>
      <v-card-actions class="py-3">
        <v-spacer />
        <v-btn variant="text" size="small" :disabled="busy" @click="reset(); close()">
          {{ latestProposal ? 'Discard changes' : 'Close' }}
        </v-btn>
        <v-btn
          color="primary" variant="flat" size="small"
          :disabled="!latestProposal || writing || !!pending" :loading="applying" @click="apply"
        >Apply changes</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.chat-card { display: flex; flex-direction: column; max-height: 86vh; }
.messages { flex: 1; overflow-y: auto; padding: 16px; min-height: 260px; }
.bubble {
  padding: 9px 13px;
  border-radius: 10px;
  font-size: 13px;
  line-height: 1.55;
  white-space: pre-wrap;
}
.bubble.user {
  background: rgb(var(--v-theme-primary));
  color: #0d0f14;
  max-width: 78%;
}
.bubble.assistant { background: rgba(255, 255, 255, 0.05); }
.thinking {
  background: rgba(255, 255, 255, 0.02);
  border-left: 2px solid rgba(255, 255, 255, 0.1);
  border-radius: 4px;
  padding: 7px 9px;
}
.proposal {
  background: rgba(79, 156, 249, 0.07);
  border: 1px solid rgba(79, 156, 249, 0.2);
  border-radius: 8px;
  padding: 10px 12px;
}
.preview { padding: 10px 16px; background: rgba(255, 255, 255, 0.02); }
.suggestions { padding: 8px 16px 4px; }
.status {
  display: flex; align-items: center; gap: 8px;
  padding: 8px 16px;
  color: rgba(var(--v-theme-on-surface), 0.7);
}
.status.working { background: rgba(79, 156, 249, 0.08); }
.status.you { background: rgba(var(--v-theme-warning), 0.10); color: rgb(var(--v-theme-warning)); }
.status.done { background: rgba(var(--v-theme-success), 0.08); color: rgb(var(--v-theme-success)); }
.composer { display: flex; align-items: flex-end; gap: 8px; padding: 10px 16px; }
</style>
