// node --test select.test.mjs: which pages a change gets, on a small made-up
// frontend with the real pages.json, so that new pages don't break the tests.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, rmSync } from 'node:fs'
import { execFileSync } from 'node:child_process'
import { tmpdir } from 'node:os'
import { join, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const cfg = JSON.parse(readFileSync(join(here, 'pages.json'), 'utf8'))
const views = ['Dashboard', 'Schedule', 'Workout', 'Goals', 'Testing', 'Shifts']
const page = (v) => cfg.pages.filter(p => p.view === `${v}.vue`).map(p => p.name)

const root = mkdtempSync(join(tmpdir(), 'select-'))
process.on('exit', () => rmSync(root, { recursive: true, force: true }))
const put = (name, ...imports) => {
  const f = join(root, 'frontend/src', name)
  mkdirSync(dirname(f), { recursive: true })
  writeFileSync(f, imports.map((i, n) => `import x${n} from '${i}'\n`).join(''))
}
put('lib/api.js')
put('lib/workout.js')
put('components/Races.vue', '../lib/api')
put('components/Tip.vue')
put('components/Card.vue', './Tip.vue')
put('components/Banner.vue')
for (const v of views) {
  put(`views/${v}.vue`, '../lib/api',
    ...(v === 'Testing' ? ['../components/Races.vue'] : []),
    ...(v === 'Workout' ? ['../lib/workout'] : []),
    ...(v === 'Shifts' ? ['../components/Tip.vue'] : ['../components/Card.vue']))
}
put('App.vue', './components/Banner.vue')
put('main.js', './App.vue', ...views.map(v => `./views/${v}.vue`))

const pick = (...changed) => JSON.parse(execFileSync(process.execPath,
  [join(here, 'select.mjs'), root, ...changed.map(f => f.startsWith('.') || f.startsWith('api-go') ? f : `frontend/src/${f}`)], { encoding: 'utf8' }))

test('a page that changed is taken, not every page that shares api.js', () => {
  assert.deepEqual(pick('components/Races.vue', 'lib/api.js', 'views/Testing.vue'), page('Testing'))
  assert.deepEqual(pick('components/Races.vue', 'lib/api.js'), page('Testing'))
})

test('a lib file of one page counts next to another page', () => {
  const got = pick('lib/workout.js', 'views/Testing.vue')
  assert.equal(got[0], 'testing')
  assert.ok(got.includes('workout'), got.join())
})

test('a component on many pages counts, after the page that changed itself', () => {
  const got = pick('components/Card.vue', 'views/Goals.vue')
  assert.equal(got[0], 'goals')
  assert.equal(got.length, cfg.max)
})

test('the page that uses a component itself comes before those that use it through another', () => {
  assert.equal(pick('components/Tip.vue')[0], 'shifts')
})

test('only api.js changed: some pages that use it', () => {
  assert.equal(pick('lib/api.js').length, cfg.max)
})

test('App.vue, or a component only it uses, adds the default pages after the changed one', () => {
  assert.deepEqual(pick('App.vue'), cfg.default)
  assert.deepEqual(pick('components/Banner.vue'), cfg.default)
  assert.deepEqual(pick('App.vue', 'views/Goals.vue'), ['goals', ...cfg.default].slice(0, cfg.max))
})

test('the screenshot tools take the default pages only when no page changed', () => {
  assert.deepEqual(pick('.github/screenshots/shoot.mjs'), cfg.default)
  assert.deepEqual(pick('.github/screenshots/shoot.mjs', 'views/Goals.vue'), ['goals'])
})

test('a deleted component does not bring in the default pages', () => {
  assert.deepEqual(pick('components/Gone.vue', 'views/Goals.vue'), ['goals'])
})

test('nothing in the frontend changed: no pages', () => {
  assert.deepEqual(pick('api-go/main.go'), [])
})
