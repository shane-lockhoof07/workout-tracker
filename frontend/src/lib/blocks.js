// How long a strength workout's blocks take. Supersets share their rest, so the
// estimate has to follow the structure: that time saving is most of why people
// superset at all. Mirrors EstimateBlockMinutes in api-go/internal/units.go.
export function estimateMinutes(blocks) {
  if (!blocks?.length) return 0
  let total = 0
  for (const b of blocks) {
    const rounds = b.rounds || 1
    let work = 0
    for (const e of b.exercises || []) {
      const n = parseInt(String(e.reps).match(/\d+/)?.[0] ?? '8', 10)
      work += (isNaN(n) || n > 50 ? 8 : n) * 3
    }
    const rest = b.rest_s || (b.kind === 'straight' ? 120 : 90)
    total += b.kind === 'straight'
      ? rounds * (work + rest * (b.exercises?.length || 1))
      : rounds * (work + Math.max(0, ((b.exercises?.length || 1) - 1) * 15) + rest)
  }
  return Math.round((total + 600) / 60)
}
