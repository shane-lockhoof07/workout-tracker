// Shared by the PR page and its dialogs. The API ranks and compares; this is
// only how a value is typed and which icon goes with it.
import { sport, parseTime, formatTime } from './format'

export const PR_SPORTS = [
  { value: '', title: 'General' },
  { value: 'run', title: 'Run' }, { value: 'bike', title: 'Bike' },
  { value: 'swim', title: 'Swim' }, { value: 'triathlon', title: 'Triathlon' },
  { value: 'strength', title: 'Strength' }, { value: 'ruck', title: 'Ruck' },
  { value: 'hike', title: 'Hike' }, { value: 'other', title: 'Other' },
]

export function prIcon(s) {
  if (s === 'triathlon') return { icon: 'mdi-medal-outline', color: sport('swim').color }
  if (!s) return { icon: 'mdi-trophy-outline', color: 'warning' }
  return { icon: sport(s).icon, color: sport(s).color }
}

const isClock = (type) => type === 'time' || type === 'pace'

export const prPlaceholder = (type) => (type === 'time' ? 'h:mm:ss' : type === 'pace' ? 'mm:ss' : '')
export const prUnit = (t) => (t.value_type === 'reps' ? 'reps' : isClock(t.value_type) ? '' : t.unit)

// readPR turns what was typed into the number the API takes. Blank is 0; a
// clock without a colon is refused, since 2210 would be read as seconds.
export function readPR(type, raw) {
  const s = String(raw ?? '').trim()
  if (!s) return 0
  if (isClock(type)) {
    const v = s.includes(':') ? parseTime(s) : 0
    if (!(v > 0)) throw new Error(`enter it as ${prPlaceholder(type)}`)
    return v
  }
  const v = Number(s)
  if (!(v > 0)) throw new Error('enter a number above 0')
  return v
}

export const clock = (s) => formatTime(Math.round(s))

// The year matters here: a PR is often years old.
export function dateWithYear(iso) {
  return new Date(iso + 'T00:00:00')
    .toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' })
}

export function ageLabel(days) {
  if (days < 1) return 'today'
  if (days < 60) return `${days} day${days === 1 ? '' : 's'} ago`
  if (days < 730) return `${Math.round(days / 30.4)} months ago`
  return `${(days / 365.25).toFixed(1)} years ago`
}

export function ordinal(n) {
  const t = n % 100
  if (t >= 11 && t <= 13) return `${n}th`
  return `${n}${{ 1: 'st', 2: 'nd', 3: 'rd' }[n % 10] || 'th'}`
}
