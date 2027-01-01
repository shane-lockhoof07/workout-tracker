import axios from 'axios'
import { ref, watch } from 'vue'

// Which user's data we're viewing. Everyone signed in can read the whole
// household's training; this picks whose. It defaults to yourself, and writes
// to someone else's data are refused by the server unless you are an admin.
//
// Persisted, because it survived neither a refresh nor following a link: you
// would switch users, reload, and silently be looking at someone else's
// numbers with their name nowhere on screen.
const USER_KEY = 'workout-tracker.currentUser'

function storedUser() {
  try {
    const v = parseInt(localStorage.getItem(USER_KEY), 10)
    return Number.isInteger(v) && v > 0 ? v : 0
  } catch {
    // Private browsing, or storage disabled. Default rather than break.
    return 0
  }
}

// The signed-in account ({ id, username, name, admin }), or null.
export const me = ref(null)
// Who was last signed in on this device, for opening the app with no signal.
// Only names the account: every request is still checked by the server.
const ME_KEY = 'workout-tracker.me'
watch(me, (v) => {
  try {
    if (v) localStorage.setItem(ME_KEY, JSON.stringify(v))
    else localStorage.removeItem(ME_KEY)
  } catch { /* not fatal */ }
})

// Set when the server answers 401: the app shows the sign-in page.
export const signedOut = ref(false)

export const currentUser = ref(storedUser())
export const users = ref([])

watch(currentUser, (v) => {
  try { localStorage.setItem(USER_KEY, String(v)) } catch { /* not fatal */ }
})

// Served under /workouts/ in production and at the root in dev, so the API
// path has to follow the same base. nginx rewrites /workouts/api/ back to
// /api/ before proxying.
// _api, not api: another app on this cluster owns /api on the same hostname,
// and the ingress routed some of our calls there. nginx maps _api back to api
// before proxying, so only the public path changes.
const http = axios.create({
  baseURL: `${import.meta.env.BASE_URL.replace(/\/$/, '')}/_api`,
  // Required on every state change: a cross-site form cannot send it.
  headers: { 'X-Requested-With': 'workout-tracker' },
})

// A 401 anywhere means the session ended (expired, signed out elsewhere,
// password changed): go to sign-in rather than show empty pages.
http.interceptors.response.use(
  r => r,
  (err) => {
    if (err.response?.status === 401 && !err.config?.url?.startsWith('/auth/login')) {
      me.value = null
      signedOut.value = true
    }
    return Promise.reject(err)
  },
)

// errorText is the server's message for a failed request, for display.
export function errorText(e, fallback = 'Something went wrong') {
  return e?.response?.data?.error || e?.message || fallback
}

function withUser(params = {}) {
  return { ...params, user: currentUser.value }
}

// Durable jobs for the slow, model-backed routes.
//
// A week proposal or block design takes a minute or more. Held open as one
// request, the answer was lost whenever the tab closed or the phone slept —
// though the model call still ran and was still billed. Started as a job, the
// server finishes it regardless and keeps the result; this polls for it, and
// a reopened dialog finds it again with latestJob(kind, key).

const sleep = (ms) => new Promise(r => setTimeout(r, ms))

// An error shaped like an axios one, so callers' existing
// `e.response?.data?.error` handling keeps working for job failures.
function jobError(job) {
  const err = new Error(job.error || 'The request did not finish.')
  err.job = job
  err.response = { status: job.http_status || 500, data: { error: err.message } }
  return err
}

// waitForJob polls until the job finishes and returns the handler's response.
//
// Network errors do not end it: a phone that slept, or lost signal, comes back
// to find the job still running or already done. Only the job's own outcome,
// or it no longer existing, does. `user` is fixed at start so switching the
// viewed athlete mid-job cannot point the poll at someone else's jobs.
export async function waitForJob(id, { user = currentUser.value, onUpdate, signal } = {}) {
  let delay = 1500
  let failures = 0
  for (;;) {
    if (signal?.aborted) throw new DOMException('Stopped waiting', 'AbortError')
    try {
      const { data: job } = await http.get(`/jobs/${id}`, { params: { user } })
      failures = 0
      onUpdate?.(job)
      if (job.status === 'done') return job.result
      if (job.status !== 'running') throw jobError(job)
    } catch (e) {
      if (e.job) throw e
      if (e.response?.status === 404) throw jobError({ error: 'That request is no longer available.' })
      failures++
    }
    await sleep(failures ? Math.min(delay * 2 ** failures, 15000) : delay)
    delay = Math.min(delay * 1.25, 5000)
  }
}

// startJob begins a durable request and returns the job record.
async function startJob(method, path, body, params = {}) {
  const config = { params: withUser({ ...params, async: 1 }) }
  const { data } = method === 'get'
    ? await http.get(path, config)
    : await http.post(path, body ?? {}, config)
  return data
}

export const api = {
  health: () => http.get('/health').then(r => r.data),

  // --- sign-in -----------------------------------------------------------
  async login(username, password) {
    const { data } = await http.post('/auth/login', { username, password })
    me.value = data
    signedOut.value = false
    if (!currentUser.value) currentUser.value = data.id
    return data
  },
  async loadMe() {
    try {
      const { data } = await http.get('/auth/me')
      me.value = data
      signedOut.value = false
      if (!currentUser.value) currentUser.value = data.id
      return data
    } catch (e) {
      if (e.response?.status === 401) {
        try { localStorage.removeItem(ME_KEY) } catch { /* not fatal */ }
        return null
      }
      // No answer at all, or no server behind the proxy: carry on as whoever
      // was signed in here, so a workout in progress can be reached.
      if (!e.response || e.response.status >= 502) {
        try { me.value = JSON.parse(localStorage.getItem(ME_KEY)) } catch { /* sign in */ }
        if (me.value) return me.value
      }
      throw e
    }
  },
  async logout() {
    try { await http.post('/auth/logout') } catch { /* already gone */ }
    me.value = null
    signedOut.value = true
    currentUser.value = 0
  },
  changePassword: (current, next) =>
    http.post('/auth/password', { current, new: next }).then(r => r.data),
  logoutEverywhere: () => http.post('/auth/logout-everywhere').then(r => r.data),

  // --- devices (the coaster) ----------------------------------------------
  // These take the user explicitly: the Account page is always about you,
  // whoever you happen to be viewing.
  devices: (user) => http.get('/devices', { params: { user } }).then(r => r.data),
  createDevice: (user, name) => http.post('/devices', { name }, { params: { user } }).then(r => r.data),
  deleteDevice: (user, id) => http.delete(`/devices/${id}`, { params: { user } }).then(r => r.data),

  // --- connected apps (the morning newspaper) -------------------------------
  appTokens: (user) => http.get('/app-tokens', { params: { user } }).then(r => r.data),
  createAppToken: (user, name) => http.post('/app-tokens', { name }, { params: { user } }).then(r => r.data),
  deleteAppToken: (user, id) => http.delete(`/app-tokens/${id}`, { params: { user } }).then(r => r.data),

  aiUsage: (user) => http.get('/ai/usage', { params: { user } }).then(r => r.data),

  // --- administration -----------------------------------------------------
  adminUsers: () => http.get('/admin/users').then(r => r.data),
  adminCreateUser: (u) => http.post('/admin/users', u).then(r => r.data),
  adminUpdateUser: (id, patch) => http.patch(`/admin/users/${id}`, patch).then(r => r.data),
  adminResetPassword: (id, password) =>
    http.post(`/admin/users/${id}/password`, { password }).then(r => r.data),
  adminAudit: (limit = 200) => http.get('/admin/audit', { params: { limit } }).then(r => r.data),
  updateStatus: () => http.get('/admin/update').then(r => r.data),
  startUpdate: (to) => http.post('/admin/update', { to }).then(r => r.data),
  aiSettings: () => http.get('/admin/ai').then(r => r.data),
  // The coach's workout library, offered to the week planner as examples.
  libraryList: () => http.get('/admin/library').then(r => r.data),
  libraryCreate: (w) => http.post('/admin/library', w).then(r => r.data),
  libraryUpdate: (id, w) => http.patch(`/admin/library/${id}`, w).then(r => r.data),
  libraryDelete: (id) => http.delete(`/admin/library/${id}`).then(r => r.data),
  aiCreateProvider: (p) => http.post('/admin/ai/providers', p).then(r => r.data),
  aiUpdateProvider: (id, p) => http.patch(`/admin/ai/providers/${id}`, p).then(r => r.data),
  aiDeleteProvider: (id) => http.delete(`/admin/ai/providers/${id}`).then(r => r.data),
  aiTestProvider: (id, model) =>
    http.post(`/admin/ai/providers/${id}/test`, { model }, { timeout: 120000 }).then(r => r.data),
  aiSaveRoute: (route, r) => http.put(`/admin/ai/routes/${route}`, r).then(x => x.data),
  aiSetDefaultLimit: (cents) => http.put('/admin/ai/limits/default', { cents }).then(r => r.data),
  aiSetUserLimit: (id, cents) => http.put(`/admin/ai/limits/users/${id}`, { cents }).then(r => r.data),

  // The latest job for a purpose — e.g. ('week', '2026-10-04') — or null.
  latestJob: (kind, key = '') =>
    http.get('/jobs', { params: withUser({ kind, key }) }).then(r => r.data.job),
  ackJob: (id, user = currentUser.value) =>
    http.post(`/jobs/${id}/ack`, {}, { params: { user } }).then(r => r.data),
  // answers: [{ question, answer }] replying to the planner's last questions.
  startProposeWeek: (weekStart, context, proposal, answers = [], adjust = null) =>
    startJob('post', '/plan/week',
      { week_start: weekStart, mode: 'propose', context, proposal, answers, adjust }),
  // What the planner understands from a request, before any week is written.
  readWeekRequest: (weekStart, context, proposal, answers = []) =>
    http.post('/plan/week',
      { week_start: weekStart, mode: 'read', context, proposal, answers },
      { params: withUser() }).then(r => r.data),
  // `intent` is what the athlete wants the plan to do, in their own words.
  startPreviewBlock: (eventId, peakHours, intent) =>
    startJob('get', '/blocks/preview', null,
      { event_id: eventId, peak_hours: peakHours, intent: intent || undefined }),
  startAssessment: () => startJob('post', '/assessment/run'),
  // Approving rewrites weeks (model calls), so it runs as a durable job;
  // dismissing is instant.
  startApproveRevision: () => startJob('post', '/plan/revision/decide', { approve: true }),
  dismissRevision: () =>
    http.post('/plan/revision/decide', { approve: false }, { params: withUser() }).then(r => r.data),
  // Archive or restore: { type: 'activity'|'session'|'test_result', id, archived }
  // or { type: 'test', kind, archived }. Archived items stay on record but
  // leave planning, compliance, trends and load.
  archive: (body) => http.post('/archive', body, { params: withUser() }).then(r => r.data),
  // Standing planning preferences: { sessions_per_week: {swim: {min, max}}, notes,
  // sport_weights: {run: 0-3}, focus_choices: [{between, choice, names}] }.
  preferences: () => http.get('/preferences', { params: withUser() }).then(r => r.data),
  savePreferences: (p) => http.put('/preferences', p, { params: withUser() }).then(r => r.data),
  // The goal timeline: { week: this week's split, outline: [windows] }.
  season: () => http.get('/plan/season', { params: withUser() }).then(r => r.data),
  planAudit: (eventId) =>
    http.get('/plan/audit', { params: withUser({ event_id: eventId }) }).then(r => r.data),
  // Grade an unsaved block ({ block }) or week ({ week_start, sessions })
  // with the same checks as the saved plan.
  auditCandidate: (candidate) =>
    http.post('/plan/audit', candidate, { params: withUser() }).then(r => r.data),
  async loadUsers() {
    const { data } = await http.get('/users')
    users.value = data
    // A stored id that no longer exists would leave every request scoped to a
    // user who is not there — empty dashboards with no explanation. Fall back
    // to the first real user instead.
    if (data.length && !data.some(u => u.id === currentUser.value)) {
      currentUser.value = me.value?.id || data[0].id
    }
    return data
  },
  dashboard: () => http.get('/dashboard', { params: withUser() }).then(r => r.data),
  activities: (params) => http.get('/activities', { params: withUser(params) }).then(r => r.data),
  // Slow the first time, when the server reads them from Garmin.
  setRidePower: (user, id, body) =>
    http.put(`/activities/${id}/power`, body, { params: { user } }).then(r => r.data),
  bikeSetup: (user) => http.get('/bike-setup', { params: { user } }).then(r => r.data),
  saveBikeSetup: (user, body) => http.put('/bike-setup', body, { params: { user } }).then(r => r.data),
  rideGuide: (id) => http.get(`/sessions/${id}/ride-guide`, { params: withUser() }).then(r => r.data),
  activityLaps: (user, id) =>
    http.get('/activities/laps', { params: { user, id }, timeout: 180000 }).then(r => r.data),
  activity: (id) => http.get(`/activities/${id}`, { params: withUser() }).then(r => r.data),
  patchActivity: (id, body) =>
    http.patch(`/activities/${id}`, body, { params: withUser() }).then(r => r.data),
  load: (days) => http.get('/load', { params: withUser({ days }) }).then(r => r.data),
  fitness: (days) => http.get('/fitness', { params: withUser({ days }) }).then(r => r.data),
  // Logging a workout on the phone: always about `user`, the person signed in.
  workouts: (user) => http.get('/workouts', { params: { user }, timeout: 15000 }).then(r => r.data),
  workoutPlan: (user, sessionID) =>
    http.get('/workouts/plan', { params: { user, session_id: sessionID || undefined }, timeout: 15000 }).then(r => r.data),
  saveWorkout: (user, w) => http.put(`/workouts/${w.id}`, w, { params: { user }, timeout: 20000 }).then(r => r.data),
  discardWorkout: (user, id) => http.delete(`/workouts/${id}`, { params: { user } }).then(r => r.data),
  matchWorkout: (user, id, activityID) =>
    http.post(`/workouts/${id}/match`, { activity_id: activityID }, { params: { user } }).then(r => r.data),
  decideMax: (user, id, lift, accept) =>
    http.post(`/workouts/${id}/max`, { lift, accept }, { params: { user } }).then(r => r.data),
  workoutFeedback: (user, id, f) =>
    http.put(`/workouts/${id}/feedback`, f, { params: { user }, timeout: 20000 }).then(r => r.data),
  undoSwap: (user, from) => http.post('/workouts/swaps/undo', { from }, { params: { user } }).then(r => r.data),
  schedule: (from, to, archived = false) =>
    http.get('/schedule', {
      params: withUser({ from, to, archived: archived ? 'include' : undefined }),
    }).then(r => r.data),
  moveSession: (body) => http.post('/sessions/move', body, { params: withUser() }).then(r => r.data),
  editSession: (body) => http.post('/sessions/edit', body, { params: withUser() }).then(r => r.data),
  venues: () => http.get('/venues').then(r => r.data),
  availability: (weekStart) =>
    http.get('/availability', { params: withUser({ week_start: weekStart }) }).then(r => r.data),
  reflow: (weekStart) =>
    http.post('/sessions/reflow', { week_start: weekStart }, { params: withUser() }).then(r => r.data),
  chat: (body) => http.post('/plan/chat', body, { params: withUser() }).then(r => r.data),
  combinedSchedule: (from, to) =>
    http.get('/schedule/combined', { params: { from, to } }).then(r => r.data),
  planRevision: () => http.get('/plan/revision', { params: withUser() }).then(r => r.data),
  fillPlan: () => http.post('/plan/fill', {}, { params: withUser() }).then(r => r.data),
  fillStatus: () => http.get('/plan/fill/status', { params: withUser() }).then(r => r.data),
  generateWeek: (weekStart, replace = false) =>
    http.post('/plan/week', { week_start: weekStart, replace },
      { params: withUser() }).then(r => r.data),
  // The generate-week dialog's three steps. One endpoint, three modes, so
  // the preview describes exactly the week that gets generated.
  previewWeek: (weekStart) =>
    http.post('/plan/week', { week_start: weekStart, mode: 'preview' },
      { params: withUser() }).then(r => r.data),
  proposeWeek: (weekStart, context, proposal) =>
    http.post('/plan/week',
      { week_start: weekStart, mode: 'propose', context, proposal },
      { params: withUser() }).then(r => r.data),
  commitWeek: (weekStart, proposal, summary, replace = true) =>
    http.post('/plan/week',
      { week_start: weekStart, mode: 'commit', replace,
        proposal, proposal_summary: summary },
      { params: withUser() }).then(r => r.data),
  applyPlan: (sessions) =>
    http.post('/plan/apply', { sessions }, { params: withUser() }).then(r => r.data),
  report: () => http.get('/report', { params: withUser() }).then(r => r.data),
  // Always your own, whoever you are viewing.
  notifyStatus: () => http.get('/notify').then(r => r.data),
  notifyCreate: (timezone, link) => http.post('/notify', { timezone, link }).then(r => r.data),
  notifyTest: () => http.post('/notify/test'),
  notifyOff: () => http.post('/notify/off'),
  readiness: () => http.get('/readiness', { params: withUser() }).then(r => r.data),
  fluid: (days, date) => http.get('/fluid', { params: withUser({ days, date }) }).then(r => r.data),
  logIntake: (user, body) =>
    http.post('/fluid/manual', body, { params: { user } }).then(r => r.data),
  deleteDrink: (id) => http.delete(`/fluid/drinks/${id}`, { params: withUser() }).then(r => r.data),
  saveDrinkStrengths: (body) =>
    http.put('/fluid/strengths', body, { params: withUser() }).then(r => r.data),
  saveFluidUnit: (unit) =>
    http.put('/fluid/unit', { unit }, { params: withUser() }).then(r => r.data),
  pushHydration: (dryRun = false) =>
    http.post('/fluid/push', {}, { params: withUser({ dry_run: dryRun }) })
      .then(r => r.data),
  reconcile: (days) => http.get('/reconcile', { params: withUser({ days }) }).then(r => r.data),
  applyReconcile: (days) =>
    http.post('/reconcile', {}, { params: withUser({ days }) }).then(r => r.data),
  link: (body) => http.post('/link', body, { params: withUser() }).then(r => r.data),
  compliance: (weeks) => http.get('/compliance', { params: withUser({ weeks }) }).then(r => r.data),
  assessments: () => http.get('/assessment', { params: withUser() }).then(r => r.data),
  protocols: () => http.get('/protocols').then(r => r.data),
  tests: () => http.get('/tests', { params: withUser() }).then(r => r.data),
  saveTest: (t) => http.post('/tests', t, { params: withUser() }).then(r => r.data),
  deleteTest: (id) => http.delete(`/tests/${id}`, { params: withUser() }).then(r => r.data),
  fitnessProfile: () => http.get('/fitness-profile', { params: withUser() }).then(r => r.data),
  wrapped: (year) => http.get('/wrapped', { params: withUser({ year }) }).then(r => r.data),
  // Equipment jobs. Every change answers with the whole list, worked out again.
  maintenance: () => http.get('/maintenance', { params: withUser() }).then(r => r.data),
  saveMaintenance: (m, id) => (id
    ? http.put(`/maintenance/${id}`, m, { params: withUser() })
    : http.post('/maintenance', m, { params: withUser() })).then(r => r.data),
  deleteMaintenance: (id) => http.delete(`/maintenance/${id}`, { params: withUser() }).then(r => r.data),
  maintenanceDone: (id, date = '') =>
    http.post(`/maintenance/${id}/done`, { date }, { params: withUser() }).then(r => r.data),
  undoMaintenance: (id) => http.delete(`/maintenance/${id}/done`, { params: withUser() }).then(r => r.data),
  prs: () => http.get('/prs', { params: withUser() }).then(r => r.data),
  hidePR: (key, hidden) => http.post('/prs/hide', { key, hidden }, { params: withUser() }).then(r => r.data),
  savePRResult: (r) => http.post('/prs/results', r, { params: withUser() }).then(res => res.data),
  deletePRResult: (id) => http.delete(`/prs/results/${id}`, { params: withUser() }).then(r => r.data),
  savePRTracker: (t, id) => (id
    ? http.put(`/prs/trackers/${id}`, t, { params: withUser() })
    : http.post('/prs/trackers', t, { params: withUser() })).then(r => r.data),
  deletePRTracker: (id) => http.delete(`/prs/trackers/${id}`, { params: withUser() }).then(r => r.data),
  customProtocols: () => http.get('/protocols/custom', { params: withUser() }).then(r => r.data),
  saveCustomProtocol: (c) =>
    http.post('/protocols/custom', c, { params: withUser() }).then(r => r.data),
  deleteCustomProtocol: (id) =>
    http.delete(`/protocols/custom/${id}`, { params: withUser() }).then(r => r.data),
  pinProtocol: (kind, pinned) =>
    http.post('/protocols/pin', { kind, pinned }, { params: withUser() }).then(r => r.data),
  plannerStatus: () => http.get('/planner/status', { params: withUser() }).then(r => r.data),
  onboardingState: () => http.get('/onboarding/state', { params: withUser() }).then(r => r.data),
  onboardingChat: (message, history) =>
    // Long, deliberately. The turn that produces the plan runs Opus over a
    // full training history with a 32k budget; three minutes cut it off and
    // the user silently got the fallback instead. Each layer below allows
    // more time than the one above it, so a slow call fails at the model
    // rather than at a proxy.
    http.post('/onboarding/chat', { message, history },
      { params: withUser(), timeout: 660000 }).then(r => r.data),
  // Training blocks: the arc between today and an event. Without one, every
  // week generates in maintenance mode regardless of what is on the calendar.
  blocks: () => http.get('/blocks', { params: withUser() }).then(r => r.data),
  previewBlock: (eventId, peakHours) =>
    http.get('/blocks/preview', {
      params: withUser({ event_id: eventId, peak_hours: peakHours }),
    }).then(r => r.data),
  // With `block`, saves exactly the previewed block rather than designing a
  // new one — the athlete keeps what they read, and no second model call.
  buildBlock: (eventId, peakHours, reason, block) =>
    http.post('/blocks/restart',
      { event_id: String(eventId ?? ''), peak_hours: peakHours, reason, block },
      { params: withUser() }).then(r => r.data),
  // Changes what the active plan is for, without replacing the plan.
  saveBlockIntent: (intent) =>
    http.put('/blocks/intent', { intent }, { params: withUser() }).then(r => r.data),
  onboardingComplete: (sessions, summary, block, preferences) =>
    http.post('/onboarding/complete', { sessions, summary, block, preferences },
      { params: withUser() }).then(r => r.data),
  // So is a calendar.
  calendarStatus: (user) => http.get('/calendar/status', { params: { user } }).then(r => r.data),
  calendarStart: (user) => http.post('/calendar/start', {}, { params: { user } }).then(r => r.data),
  // Slow the first time: every planned workout is written one by one.
  calendarFinish: (user, code, state) =>
    http.post('/calendar/finish', { code, state }, { params: { user }, timeout: 180000 }).then(r => r.data),
  calendarSync: (user) => http.post('/calendar/sync', {}, { params: { user }, timeout: 180000 }).then(r => r.data),
  calendarList: (user) => http.get('/calendar/calendars', { params: { user } }).then(r => r.data.calendars),
  calendarChoose: (user, counted) =>
    http.post('/calendar/calendars', { counted }, { params: { user }, timeout: 180000 }).then(r => r.data),
  calendarDisconnect: (user) => http.post('/calendar/disconnect', {}, { params: { user } }).then(r => r.data),
  // Withings is always your own: the server refuses anyone else's.
  withingsStatus: (user) => http.get('/withings/status', { params: { user } }).then(r => r.data),
  withingsStart: (user) => http.post('/withings/start', {}, { params: { user } }).then(r => r.data),
  withingsFinish: (user, code, state) =>
    http.post('/withings/finish', { code, state }, { params: { user }, timeout: 60000 }).then(r => r.data),
  withingsSync: (user) => http.post('/withings/sync', {}, { params: { user }, timeout: 60000 }).then(r => r.data),
  withingsDisconnect: (user) => http.post('/withings/disconnect', {}, { params: { user } }).then(r => r.data),
  garminStatus: () => http.get('/garmin/status', { params: withUser() }).then(r => r.data),
  garminLogin: (email, password) =>
    http.post('/garmin/login', { email, password }, { params: withUser() }).then(r => r.data),
  garminMFA: (code) =>
    http.post('/garmin/mfa', { code }, { params: withUser() }).then(r => r.data),
  garminLogout: () => http.post('/garmin/logout', {}, { params: withUser() }).then(r => r.data),
  garminSync: (days) => http.post('/garmin/sync', {}, { params: withUser({ days }) }).then(r => r.data),
  garminBackfill: (years) =>
    http.post('/garmin/backfill', {}, { params: withUser({ years }) }).then(r => r.data),
  garminDrain: () => http.get('/garmin/backfill', { params: withUser() }).then(r => r.data),
  garminImport: (file) => {
    const fd = new FormData()
    fd.append('file', file)
    return http.post('/garmin/import', fd, {
      params: withUser(),
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 600000, // a full export archive takes a while to parse
    }).then(r => r.data)
  },
  // --- the food diary. Yours is private unless you share it.
  diary: (date) => http.get('/nutrition/diary', { params: withUser({ date }) }).then(r => r.data),
  diaryWeek: (date) => http.get('/nutrition/week', { params: withUser({ date }) }).then(r => r.data),
  diaryTrend: (date, days) => http.get('/nutrition/trend', { params: withUser({ date, days }) }).then(r => r.data),
  saveDiaryEntry: (user, e) => http.put(`/nutrition/diary/${e.id}`, e, { params: { user } }).then(r => r.data),
  plannedMeals: (user, date) => http.get('/nutrition/planned', { params: { user, date } }).then(r => r.data),
  // A planned meal or recipe as it was eaten; without a message, its ingredients
  // to start from. A busy model can take a while to get to it.
  adjustMeal: (user, m) => http.post('/nutrition/adjust', m, { params: { user }, timeout: 150000 }).then(r => r.data),
  readyMealChat: (user) => http.post('/nutrition/adjust/ready', {}, { params: { user }, timeout: 20000 }),
  // Without a question: the foods you ate lately.
  searchFoods: (q) => http.get('/nutrition/foods', { params: { q } }).then(r => r.data.foods),
  saveFood: (id, f) => http.put(`/nutrition/foods/${id}`, f).then(r => r.data),
  deleteFood: (id) => http.delete(`/nutrition/foods/${id}`),
  // Your own meals to log again, and the household's recipes in Mealie.
  savedMeal: (food) => http.get('/nutrition/meals', { params: { food } }).then(r => r.data),
  saveMeal: (id, m) => http.put(`/nutrition/meals/${id}`, m).then(r => r.data),
  findRecipes: (q) => http.get('/nutrition/recipes', { params: { q } }).then(r => r.data),
  recipeFood: (food) => http.get(`/nutrition/recipes/${food.slice('recipe:'.length)}`, { timeout: 30000 }).then(r => r.data),
  saveFoodMatch: (m) => http.put('/nutrition/matches', m).then(r => r.data),
  barcode: (code) => http.get(`/nutrition/barcode/${code}`, { timeout: 30000 }).then(r => r.data),
  nutritionProfile: (user) => http.get('/nutrition/profile', { params: { user } }).then(r => r.data.profile),
  saveNutritionProfile: (user, p) => http.put('/nutrition/profile', p, { params: { user } }).then(r => r.data.profile),
  runAssessment: () => http.post('/assessment/run', {}, { params: withUser() }).then(r => r.data),
  shifts: () => http.get('/shifts', { params: withUser() }).then(r => r.data),
  setShift: (date, shift_type) =>
    http.post('/shifts', { date, shift_type }, { params: withUser() }).then(r => r.data),
  // { weekday: ['17:30'], weekend: [], work_start, work_end, typical_weekly_hours }
  trainingTimes: () => http.get('/training-times', { params: withUser() }).then(r => r.data),
  saveTrainingTimes: (t) => http.put('/training-times', t, { params: withUser() }).then(r => r.data),
  events: () => http.get('/events', { params: withUser() }).then(r => r.data),
  createEvent: (e) => http.post('/events', e, { params: withUser() }).then(r => r.data),
  updateEvent: (id, e) => http.put(`/events/${id}`, e, { params: withUser() }).then(r => r.data),
  // How an event went. Empty means there is nothing to say.
  setEventGoal: (id, targets) =>
    http.put(`/events/${id}/goal`, { targets }, { params: withUser() }).then(r => r.data),
  // Puts one of a goal's suggestions away, or brings it back.
  dismissFix: (id, { do: what, test_kind }, dismissed) =>
    http.put(`/events/${id}/fixes`, { do: what, test_kind, dismissed }, { params: withUser() }).then(r => r.data),
  planGoalTest: (event_id, test_kind) =>
    http.post('/plan/tests', { event_id, test_kind }, { params: withUser() }).then(r => r.data),
  saveEventReview: (id, review) =>
    http.put(`/events/${id}/review`, { review }, { params: withUser() }).then(r => r.data),
  deleteEvent: (id) => http.delete(`/events/${id}`, { params: withUser() }).then(r => r.data),
  goals: () => http.get('/goals', { params: withUser() }).then(r => r.data),
  createGoal: (g) => http.post('/goals', g, { params: withUser() }).then(r => r.data),
  updateGoal: (id, g) => http.put(`/goals/${id}`, g, { params: withUser() }).then(r => r.data),
  deleteGoal: (id) => http.delete(`/goals/${id}`, { params: withUser() }).then(r => r.data),
}
