// Making and breaking supersets during a workout.
//
// Exercises next to each other with the same `group` are done in rotation.
// Linking an exercise to the next one, or splitting them, changes only the
// groups on either side of that link. The plan's labels ("A", "B1") are kept
// everywhere else; only exercises whose grouping changed are labelled again.

// runs are the exercises as they are drawn: each superset is one run.
export function runs(exercises) {
  const out = []
  for (const e of exercises) {
    const last = out.at(-1)
    if (e.group && last?.[0].group === e.group) last.push(e)
    else out.push([e])
  }
  return out
}

// linkedToNext is whether exercise i is done in rotation with the one after it.
export function linkedToNext(exercises, i) {
  const a = exercises[i]
  const b = exercises[i + 1]
  return !!(a?.group && b && a.group === b.group)
}

function freshGroup(exercises) {
  const used = new Set(exercises.map(e => e.group))
  let n = 1
  while (used.has(`s${n}`)) n++
  return `s${n}`
}

// setLinked links exercise i to the next one, or splits them.
export function setLinked(exercises, i, on) {
  if (i < 0 || i + 1 >= exercises.length || linkedToNext(exercises, i) === on) return
  const before = runs(exercises)
  const runOf = (e) => before.find(r => r.includes(e))
  const a = exercises[i]
  const b = exercises[i + 1]
  if (on) {
    const group = a.group || b.group || freshGroup(exercises)
    for (const e of [...runOf(a), ...runOf(b)]) e.group = group
  } else {
    const run = runOf(a)
    const at = run.indexOf(a) + 1
    const head = run.slice(0, at)
    const tail = run.slice(at)
    if (head.length === 1) delete head[0].group
    if (tail.length === 1) delete tail[0].group
    else {
      const group = freshGroup(exercises)
      for (const e of tail) e.group = group
    }
  }
  relabel(exercises, before)
}

// The letter of a plan's label: "B" of "B2". Labels in any other style are
// left alone, but give no letter to build on.
const letterOf = (tag) => /^([A-Z])\d*$/.exec(tag || '')?.[1]

// relabel labels the runs that are not as they were, with a letter no other
// run uses: the first one their exercises already had that is free.
function relabel(exercises, before) {
  const after = runs(exercises)
  const same = (r) => before.some(b => b.length === r.length && b.every((e, k) => e === r[k]))
  const changed = after.filter(r => !same(r))
  const used = new Set()
  for (const r of after) {
    if (changed.includes(r)) continue
    for (const e of r) if (letterOf(e.tag)) used.add(letterOf(e.tag))
  }
  for (const r of changed) {
    let letter = r.map(e => letterOf(e.tag)).find(l => l && !used.has(l))
    for (let c = 65; !letter && c <= 90; c++) {
      if (!used.has(String.fromCharCode(c))) letter = String.fromCharCode(c)
    }
    if (!letter) { // every letter taken: no label rather than a wrong one
      for (const e of r) delete e.tag
      continue
    }
    used.add(letter)
    r.forEach((e, k) => { e.tag = r.length > 1 ? `${letter}${k + 1}` : letter })
  }
}
