// How long a strength workout's blocks take. Supersets share their rest, so the
// estimate has to follow the structure: that time saving is most of why people
// superset at all. Mirrors EstimateBlockMinutes in api-go/internal/units.go.
export function estimateMinutes(blocks) {
  if (!blocks?.length) return 0
  let total = 0
  for (const b of blocks) {
    const rounds = b.rounds || 1
    let work = 0
    for (const e of b.exercises || []) work += setSeconds(e.reps)
    const rest = b.rest_s || (b.kind === 'straight' ? 120 : 90)
    total += b.kind === 'straight'
      ? rounds * (work + rest * (b.exercises?.length || 1))
      : rounds * (work + Math.max(0, ((b.exercises?.length || 1) - 1) * 15) + rest)
  }
  return Math.round((total + 600) / 60)
}

// About 3 s a rep or as long as it is held, and twice that for each side.
function setSeconds(reps) {
  const { count, unit } = splitReps(reps)
  const n = parseInt(count.match(/^\s*\d+/)?.[0] ?? '0', 10)
  const held = isHeld(unit)
  const usable = n > 0 && n <= (held ? 600 : 50)
  return (usable ? (held ? n : n * 3) : 24) * (unit.endsWith('ea') ? 2 : 1)
}

// The ways a set is counted, as the workout logger has them. "Ea" is per
// side, for single-arm or single-leg work and side holds.
export const REP_UNITS = [
  { title: 'reps', value: '' },
  { title: 'reps ea', value: ' ea' },
  { title: 'sec', value: 's' },
  { title: 'sec ea', value: 's ea' },
]
const isHeld = (unit) => unit.startsWith('s')

// A plan keeps both parts in one text: "8", "8-10", "10 ea", "30s", "30s ea".
// Anything else ("AMRAP") is all count, so it is left as it was written.
const REPS = /^\s*(\d+(?:\s*-\s*\d+)?)\s*(s|secs?|seconds?)?\s*(ea|each(?:\s+(?:side|leg|arm))?|(?:\/|per)\s*side)?\s*$/i
export function splitReps(text) {
  const m = REPS.exec(text ?? '')
  if (!m) return { count: String(text ?? ''), unit: '' }
  return { count: m[1], unit: (m[2] ? 's' : '') + (m[3] ? ' ea' : '') }
}

// A typed count keeps the unit chosen, unless one was typed with it. Words
// take none.
export function withCount(text, typed) {
  const now = splitReps(typed)
  if (!/^\d/.test(now.count) || now.unit) return now.count.trim() + now.unit
  return now.count + splitReps(text).unit
}

// As in the logger, a switch between reps and seconds starts from a usual
// number, as a count of one is no guide to the other.
export function withUnit(text, unit) {
  const { count, unit: was } = splitReps(text)
  const keep = isHeld(was) === isHeld(unit) && /^\d/.test(count)
  return (keep ? count : isHeld(unit) ? '30' : '8') + unit
}
