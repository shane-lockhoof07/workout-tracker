// Which pages a change shows up on.
//
//   node select.mjs <repo root> <changed file>...   prints a JSON list of page names
//
// A view's page is taken when the view or anything it imports (components,
// lib files, any depth) changed. A change to a file every page uses, or to
// these tools, takes the default pages. Nothing in frontend/ changed: [].
import { readFileSync, readdirSync, existsSync, statSync } from 'node:fs'
import { join, dirname, resolve, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const [root, ...changed] = process.argv.slice(2)
const here = dirname(fileURLToPath(import.meta.url))
const cfg = JSON.parse(readFileSync(join(here, 'pages.json'), 'utf8'))
const src = join(root, 'frontend', 'src')
const rel = (p) => relative(root, p).split('\\').join('/')

// Every .vue and .js file under src, and what it imports by relative path.
function files(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap(d =>
    d.isDirectory() ? files(join(dir, d.name)) : /\.(vue|js)$/.test(d.name) ? [join(dir, d.name)] : [])
}
const importedBy = new Map() // file -> files that import it
for (const f of files(src)) {
  const text = readFileSync(f, 'utf8')
  for (const [, spec] of text.matchAll(/(?:import|from)\s*\(?\s*['"](\.{1,2}\/[^'"]+)['"]/g)) {
    const base = resolve(dirname(f), spec)
    const target = [base, `${base}.js`, `${base}.vue`, join(base, 'index.js')].find(p => existsSync(p) && statSync(p).isFile())
    if (!target) continue
    const key = rel(target)
    if (!importedBy.has(key)) importedBy.set(key, new Set())
    importedBy.get(key).add(rel(f))
  }
}

const isGlobal = (f) =>
  /^frontend\/(src\/(App\.vue|main\.js|style\.css)|index\.html|package(-lock)?\.json|vite\.config\.js|nginx\.conf|public\/)/.test(f) ||
  f.startsWith('.github/screenshots/') || f === '.github/workflows/screenshots.yml'

const views = new Set()
let global = false
for (const f of changed) {
  if (isGlobal(f)) { global = true; continue }
  if (!f.startsWith('frontend/src/')) continue
  // Walk up the importers until views are reached.
  const seen = new Set([f])
  const queue = [f]
  while (queue.length) {
    const cur = queue.shift()
    if (/^frontend\/src\/views\/[^/]+\.vue$/.test(cur)) views.add(cur.split('/').pop())
    for (const up of importedBy.get(cur) || []) if (!seen.has(up)) { seen.add(up); queue.push(up) }
  }
  // A component no view imports (App.vue does): every page might show it.
  if (![...seen].some(s => s.startsWith('frontend/src/views/'))) global = true
}

// The pages of the views the change is about come first: with the cap, the
// default pages must not crowd them out.
let pages = cfg.pages.filter(p => views.has(p.view)).map(p => p.name)
if (global) pages = [...new Set([...pages, ...cfg.default])]
console.log(JSON.stringify(pages.slice(0, cfg.max)))
