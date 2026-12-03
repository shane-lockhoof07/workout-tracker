// Parsing a session description into steps.
//
// Descriptions are a constrained markdown subset the model is asked to
// produce: "- " lines for what the athlete does, two-space indented "- " lines
// for a qualifier on the step above, and an optional closing "*italic*" line
// saying why the session exists.
//
// Written by hand rather than pulling in a markdown library: the grammar is
// three rules, and a general parser would render arbitrary HTML from model
// output into the page, which is a bigger surface than this needs.

// parseSteps turns a description into { steps, note }.
//
// Anything that is not in the expected shape comes back as a single plain
// step, so an older description written as a paragraph still renders — just
// without structure. Never throws.
export function parseSteps(text) {
  if (!text || typeof text !== 'string') return { steps: [], note: '' }

  const lines = text.split('\n')
  const steps = []
  let note = ''
  let sawList = false

  for (const raw of lines) {
    const line = raw.trimEnd()
    if (!line.trim()) continue

    // A closing italic line: *why this session is here*
    const italic = line.trim().match(/^\*(.+?)\*$/)
    if (italic) {
      note = italic[1].trim()
      continue
    }

    // Indented sub-item: a qualifier on the step above it.
    const sub = line.match(/^\s{2,}[-*]\s+(.*)$/)
    if (sub && steps.length) {
      steps[steps.length - 1].detail.push(sub[1].trim())
      sawList = true
      continue
    }

    // Top-level step.
    const top = line.match(/^[-*]\s+(.*)$/)
    if (top) {
      steps.push({ text: top[1].trim(), detail: [] })
      sawList = true
      continue
    }

    // Prose. Older descriptions are a single paragraph; keep them readable
    // rather than dropping them on the floor.
    steps.push({ text: line.trim(), detail: [], plain: true })
  }

  return { steps, note, structured: sawList }
}

// splitProse turns a legacy paragraph description into steps.
//
// Sessions written before descriptions became structured are stored as prose,
// and they do not regenerate on their own — so without this the old plan reads
// as a wall of text next to newly written weeks that read as checklists.
//
// Sentence-splitting is a heuristic, not a parser. It is applied only for
// display: the stored text is untouched, and anything that does not split
// cleanly falls back to the original paragraph.
export function proseToSteps(text) {
  if (!text) return []

  // Split on sentence ends, keeping decimals and abbreviations intact.
  const sentences = text
    .split(/(?<![0-9])\.\s+(?=[A-Z0-9])/)
    .map(s => s.trim().replace(/\.$/, ''))
    .filter(Boolean)

  if (sentences.length < 2) return []

  // The last sentence is usually rationale rather than instruction — "This is
  // your first real 70.3-specific stimulus." Treat it as the note when it
  // reads like one.
  const isRationale = (s) =>
    /^(this|the point|first week|focus|goal|purpose|remember|nothing hard)\b/i.test(s)

  const steps = []
  let note = ''
  sentences.forEach((s, i) => {
    if (i === sentences.length - 1 && isRationale(s) && steps.length) {
      note = s
    } else {
      steps.push({ text: s, detail: [] })
    }
  })
  return { steps, note, structured: false, derived: true }
}
