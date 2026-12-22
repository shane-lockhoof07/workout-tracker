// Which pages a change shows up on.
//
//   node select.mjs <repo root> <changed file>...   prints a JSON list of page names
//
// A view's page is taken when the view or anything it imports (components,
// lib files, any depth) changed, the closest to the change first. A lib file
// that many views import (api.js) says nothing about which page looks
// different, so it only counts when nothing else does. A change to what is
// round every page (App.vue) adds the default pages; one to these tools takes
// them only when no page changed. Nothing in frontend/ changed: [].
// Tests: select.test.mjs.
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
  /^frontend\/(src\/(App\.vue|main\.js|style\.css)|index\.html|package(-lock)?\.json|vite\.config\.js|nginx\.conf|public\/)/.test(f)
const isTool = (f) => f.startsWith('.github/screenshots/') || f === '.github/workflows/screenshots.yml'

// The views a file is part of, and how many imports away each is. The walk
// stops at a view: what imports that (the router) is not part of it.
function viewsOf(file) {
  const steps = new Map([[file, 0]])
  const found = new Map()
  for (const cur of steps.keys()) { // a Map also visits what is added on the way
    if (/^frontend\/src\/views\/[^/]+\.vue$/.test(cur)) { found.set(cur.split('/').pop(), steps.get(cur)); continue }
    for (const up of importedBy.get(cur) || []) if (!steps.has(up)) steps.set(up, steps.get(cur) + 1)
  }
  return found
}

const near = new Map() // view -> fewest imports from a change
const shared = new Map() // the same, through lib files that many views import
let everyPage = false
let tools = false
for (const f of changed) {
  if (isGlobal(f)) { everyPage = true; continue }
  if (isTool(f)) { tools = true; continue }
  if (!f.startsWith('frontend/src/')) continue
  if (!existsSync(join(root, f))) continue // deleted: what used it changed too
  const views = viewsOf(f)
  // A component no view imports (App.vue does): every page might show it.
  if (!views.size) everyPage = true
  const into = f.endsWith('.js') && views.size > cfg.max ? shared : near
  for (const [v, n] of views) into.set(v, Math.min(n, into.get(v) ?? n))
}

// The sort is stable: pages equally close stay in the order of pages.json.
const pagesOf = (views) => cfg.pages.filter(p => views.has(p.view))
  .sort((a, b) => views.get(a.view) - views.get(b.view)).map(p => p.name)

// The pages the change is about come first: with the cap, the default pages
// must not crowd them out.
let pages = pagesOf(near)
if (everyPage) pages = [...new Set([...pages, ...cfg.default])]
if (!pages.length) pages = pagesOf(shared)
if (!pages.length && tools) pages = cfg.default
console.log(JSON.stringify(pages.slice(0, cfg.max)))
