export const SPORTS = {
  run: { color: '#4f9cf9', icon: 'mdi-run', label: 'Run' },
  bike: { color: '#3ecf8e', icon: 'mdi-bike', label: 'Bike' },
  swim: { color: '#22d3ee', icon: 'mdi-swim', label: 'Swim' },
  ruck: { color: '#f5a623', icon: 'mdi-bag-personal', label: 'Ruck' },
  strength: { color: '#a78bfa', icon: 'mdi-dumbbell', label: 'Strength' },
  hike: { color: '#84cc16', icon: 'mdi-hiking', label: 'Hike' },
  walk: { color: '#a3a380', icon: 'mdi-walk', label: 'Walk' },
  hunt: { color: '#f97316', icon: 'mdi-pine-tree', label: 'Hunt' },
  other: { color: '#8b95a7', icon: 'mdi-heart-pulse', label: 'Other' },
}

export const sport = (s) => SPORTS[s] || SPORTS.other

export function duration(seconds) {
  if (!seconds) return '—'
  const h = Math.floor(seconds / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  const s = seconds % 60
  if (h > 0) return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
  return `${m}:${String(s).padStart(2, '0')}`
}

export function mins(m) {
  if (!m) return '—'
  const h = Math.floor(m / 60)
  return h > 0 ? `${h}h ${m % 60}m` : `${m}m`
}

// Everything is stored metric and converted here — the training-science
// literature is metric, and mixing units in the model is how unit bugs happen.
const M_PER_MILE = 1609.344
const M_PER_YARD = 0.9144
const M_PER_FOOT = 0.3048
const KG_PER_LB = 0.45359237

export const toMiles = (m) => m / M_PER_MILE
export const toYards = (m) => m / M_PER_YARD
export const toFeet = (m) => m / M_PER_FOOT
export const toPounds = (kg) => kg / KG_PER_LB
export const fromMiles = (mi) => mi * M_PER_MILE
export const fromPounds = (lb) => lb * KG_PER_LB
export const fromFeet = (ft) => ft * M_PER_FOOT
export const fromYards = (yd) => yd * M_PER_YARD

// Swimmers count yards however far they go; everyone else counts miles.
export function distance(meters, sport) {
  if (!meters) return null
  if (sport === 'swim') return `${Math.round(toYards(meters))} yd`
  const mi = toMiles(meters)
  if (mi < 0.2) return `${Math.round(toYards(meters))} yd`
  return mi < 10 ? `${mi.toFixed(1)} mi` : `${Math.round(mi)} mi`
}

export function elevation(meters) {
  if (!meters) return null
  return `${Math.round(toFeet(meters)).toLocaleString()} ft`
}

export function weight(kg) {
  if (!kg) return null
  return `${Math.round(toPounds(kg))} lb`
}

// Fluids, in the unit chosen on the Fluid intake page. The same ounce as the
// server's (mlPerOz in api-go/internal/drinks.go).
export const ML_PER_OZ = 29.5735

export function volume(ml, unit) {
  if (unit === 'oz') return `${Math.round((ml || 0) / ML_PER_OZ * 10) / 10} oz`
  return `${Math.round(ml || 0)} ml`
}

// Pace in the units each sport actually uses.
export function pace(meters, seconds, sport) {
  if (!meters || !seconds) return null
  if (sport === 'swim') {
    const per100y = seconds / (toYards(meters) / 100)
    return `${Math.floor(per100y / 60)}:${String(Math.round(per100y % 60)).padStart(2, '0')} /100yd`
  }
  const perMile = seconds / toMiles(meters)
  return `${Math.floor(perMile / 60)}:${String(Math.round(perMile % 60)).padStart(2, '0')} /mi`
}

export function dateLabel(iso) {
  const d = new Date(iso + 'T00:00:00')
  return d.toLocaleDateString(undefined, { weekday: 'short', month: 'short', day: 'numeric' })
}

// weekdayName is the day on its own — "Saturday".
//
// Used where the date is already implied by context (a calendar column) and
// only the day of the week carries information: "planned for Saturday" on a
// session sitting in Sunday's column.
export function weekdayName(iso, short = false) {
  if (!iso) return ''
  const d = new Date(iso + 'T00:00:00')
  if (Number.isNaN(d.getTime())) return ''
  return d.toLocaleDateString(undefined, { weekday: short ? 'short' : 'long' })
}

export function relativeDay(iso, today) {
  const a = new Date(iso + 'T00:00:00')
  const b = new Date(today + 'T00:00:00')
  const diff = Math.round((a - b) / 86400000)
  if (diff === 0) return 'Today'
  if (diff === 1) return 'Tomorrow'
  if (diff === -1) return 'Yesterday'
  if (diff > 1 && diff < 7) return a.toLocaleDateString(undefined, { weekday: 'long' })
  return dateLabel(iso)
}

export function isoDate(d) {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

export function addDays(iso, n) {
  const d = new Date(iso + 'T00:00:00')
  d.setDate(d.getDate() + n)
  return isoDate(d)
}

// Monday-start week, matching the backend.
// Sunday opens the week, matching WeekBounds on the server. The two must
// agree: a calendar that groups days differently from the plan would show a
// session in the wrong week.
export function weekStart(iso) {
  const d = new Date(iso + 'T00:00:00')
  d.setDate(d.getDate() - d.getDay())
  return isoDate(d)
}

export function monthStart(iso) {
  const d = new Date(iso + 'T00:00:00')
  return isoDate(new Date(d.getFullYear(), d.getMonth(), 1))
}

export const SHIFTS = {
  day12: { label: 'Day 12h', color: '#f5a623', short: 'D' },
  night12: { label: 'Night 12h', color: '#7c5cff', short: 'N' },
  pto: { label: 'PTO', color: '#3ecf8e', short: 'P' },
  off: { label: 'Off', color: '#3a4152', short: '' },
}

export const STATUS = {
  planned: { label: 'Planned', color: 'secondary' },
  completed: { label: 'Completed', color: 'success' },
  missed: { label: 'Missed', color: 'error' },
  modified: { label: 'Modified', color: 'warning' },
  substituted: { label: 'Substituted', color: 'info' },
}

// Event presets. Standard-distance races have known legs, so picking a kind
// fills them in — typing 1900/90000/21100 by hand is exactly the friction that
// stops people entering events at all.
export const EVENT_KINDS = {
  triathlon_sprint: {
    label: 'Sprint triathlon', icon: 'mdi-swim', multisport: true,
    legs: [
      { discipline: 'swim', distance_m: 750 },
      { discipline: 'bike', distance_m: 20000 },
      { discipline: 'run', distance_m: 5000 },
    ],
  },
  triathlon_olympic: {
    label: 'Olympic triathlon', icon: 'mdi-swim', multisport: true,
    legs: [
      { discipline: 'swim', distance_m: 1500 },
      { discipline: 'bike', distance_m: 40000 },
      { discipline: 'run', distance_m: 10000 },
    ],
  },
  'triathlon_70.3': {
    label: 'Half Ironman (70.3)', icon: 'mdi-swim', multisport: true,
    legs: [
      { discipline: 'swim', distance_m: 1900 },
      { discipline: 'bike', distance_m: 90000 },
      { discipline: 'run', distance_m: 21100 },
    ],
  },
  'triathlon_140.6': {
    label: 'Ironman (140.6)', icon: 'mdi-swim', multisport: true,
    legs: [
      { discipline: 'swim', distance_m: 3800 },
      { discipline: 'bike', distance_m: 180000 },
      { discipline: 'run', distance_m: 42200 },
    ],
  },
  run: {
    label: 'Running race', icon: 'mdi-run', multisport: false,
    legs: [{ discipline: 'run', distance_m: 10000 }],
    distancePresets: [
      { label: '5k', m: 5000 }, { label: '10k', m: 10000 },
      { label: 'Half', m: 21100 }, { label: 'Marathon', m: 42200 },
      { label: '50k', m: 50000 }, { label: '50 mile', m: 80500 },
    ],
  },
  hunt: {
    label: 'Hunt', icon: 'mdi-pine-tree', multisport: false, legs: [],
    multiDay: true,
    hint: 'Readiness is scored on rucking and strength rather than a finish time.',
  },
  strength: {
    label: 'Strength target', icon: 'mdi-dumbbell', multisport: false, legs: [],
  },
  other: { label: 'Other', icon: 'mdi-calendar-star', multisport: false, legs: [] },
}

export const GOAL_KINDS = {
  performance: { label: 'Performance', icon: 'mdi-trophy-outline' },
  skill: { label: 'Skill', icon: 'mdi-school-outline' },
  consistency: { label: 'Consistency', icon: 'mdi-calendar-check-outline' },
  health: { label: 'Health / durability', icon: 'mdi-heart-outline' },
  body_comp: { label: 'Body composition', icon: 'mdi-scale-bathroom' },
}

// Race times are entered as h:mm:ss — parsing that is friendlier than three
// number fields.
export function parseTime(str) {
  if (!str) return 0
  const parts = String(str).trim().split(':').map(Number)
  if (parts.some(isNaN)) return 0
  if (parts.length === 3) return parts[0] * 3600 + parts[1] * 60 + parts[2]
  if (parts.length === 2) return parts[0] * 60 + parts[1]
  return parts[0]
}

export function formatTime(seconds) {
  if (!seconds) return ''
  const h = Math.floor(seconds / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  const s = seconds % 60
  return h > 0
    ? `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
    : `${m}:${String(s).padStart(2, '0')}`
}

// Venues, mirrored from the backend catalog for labels and icons.
export const VENUES = {
  pool: { label: 'Pool', icon: 'mdi-pool' },
  reservoir: { label: 'Reservoir', icon: 'mdi-waves' },
  road: { label: 'Road', icon: 'mdi-bike' },
  trainer: { label: 'Indoor trainer', icon: 'mdi-bike-fast' },
  trail: { label: 'Mountain trail', icon: 'mdi-terrain' },
  bike_path: { label: 'Bike path', icon: 'mdi-road-variant' },
  track: { label: 'Track', icon: 'mdi-stadium-outline' },
  treadmill: { label: 'Treadmill', icon: 'mdi-run-fast' },
  trail_ruck: { label: 'Mountain trail', icon: 'mdi-terrain' },
  road_ruck: { label: 'Road', icon: 'mdi-road-variant' },
  gym: { label: 'Gym', icon: 'mdi-dumbbell' },
  home_gym: { label: 'Home', icon: 'mdi-home-outline' },
}
export const venue = (id) => VENUES[id] || null

export const INTENSITIES = [
  { value: 'easy', title: 'Easy — conversational' },
  { value: 'moderate', title: 'Moderate — steady' },
  { value: 'hard', title: 'Hard — threshold or above' },
  { value: 'max', title: 'Max — all out' },
]

export const BLOCK_KINDS = {
  straight: { label: 'Straight sets', short: 'Straight', icon: 'mdi-numeric-1-box-outline' },
  superset: { label: 'Superset', short: 'Superset', icon: 'mdi-swap-vertical-bold' },
  circuit: { label: 'Circuit', short: 'Circuit', icon: 'mdi-sync' },
}

// Why a session was missed: the answers offered, which the planner reads.
export const MISSED_REASONS = [
  'Ran out of time',
  'Work / shift ran over',
  'Ill or run down',
  'Sore or a niggle',
  'Weather or travel',
  'Not motivated', // the server knows this one by name (internal/linking.go)
  'Did something else instead',
]
