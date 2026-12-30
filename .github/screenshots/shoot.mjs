// Screenshots of the demo, for the pages a change shows up on.
//
//   node shoot.mjs <app url> <before|after> <out dir> <page>...
//   node shoot.mjs http://localhost:8080/workouts after out workout dashboard
//
// Signs in with the demo account the server publishes, then saves each page as
// <side>-<page>-phone.webp (390 wide), and <side>-<page>-wide.webp (1280) for
// pages marked wide. Long pages are cut at 2000 px.
import { readFileSync, mkdirSync, writeFileSync } from 'node:fs'
import { join, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright'
import sharp from 'sharp'

const [url, side, out, ...names] = process.argv.slice(2)
if (!url || !/^(before|after)$/.test(side || '') || !out) {
  console.error('usage: node shoot.mjs <app url> <before|after> <out dir> <page>...')
  process.exit(2)
}
const here = dirname(fileURLToPath(import.meta.url))
const cfg = JSON.parse(readFileSync(join(here, 'pages.json'), 'utf8'))
const base = url.replace(/\/$/, '')
const viewports = {
  phone: { viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true },
  wide: { viewport: { width: 1280, height: 800 }, deviceScaleFactor: 1 },
}
const MAX_HEIGHT = 2000
mkdirSync(out, { recursive: true })

const browser = await chromium.launch()
try {
  for (const [vp, opts] of Object.entries(viewports)) {
    const pages = names.map(n => cfg.pages.find(p => p.name === n)).filter(p => p && (vp === 'phone' || p.wide))
    if (!pages.length) continue
    // Dark scheme and a fixed time zone, so before and after match.
    const context = await browser.newContext({ ...opts, colorScheme: 'dark', timezoneId: 'America/Denver', locale: 'en-US' })
    const health = await (await context.request.get(`${base}/_api/health`)).json()
    if (!health.demo?.accounts?.length) throw new Error('the server is not the demo (no demo accounts in /health)')
    const login = await context.request.post(`${base}/_api/auth/login`,
      { data: { username: health.demo.accounts[0], password: health.demo.password },
        headers: { 'X-Requested-With': 'workout-tracker' } }) // the app's CSRF header
    if (!login.ok()) throw new Error(`demo sign-in: ${login.status()}`)

    const page = await context.newPage()
    // A page taken earlier may have left something open, such as a started
    // workout, and the app then asks before replacing it. This is the demo's
    // throwaway data, so the answer is always yes.
    page.on('dialog', d => d.accept())
    shots: for (const p of pages) {
      await page.goto(`${base}${p.route}`, { waitUntil: 'networkidle' })
      for (const name of [p.click || []].flat()) {
        const button = page.getByRole('button', { name, exact: true }).first()
        // What a PR adds isn't on the base branch: that picture has no "before".
        if (side === 'before' && !await button.waitFor({ timeout: 5000 }).then(() => true, () => false)) {
          console.log(`${p.name}: no "${name}" on the base branch, left out`)
          continue shots
        }
        await button.click()
        await page.waitForLoadState('networkidle')
      }
      // Let transitions and charts settle.
      await page.waitForTimeout(800)
      const height = await page.evaluate(() => document.documentElement.scrollHeight)
      const png = await page.screenshot({
        fullPage: true,
        clip: { x: 0, y: 0, width: opts.viewport.width, height: Math.min(height, MAX_HEIGHT) },
        animations: 'disabled',
      })
      const file = join(out, `${side}-${p.name}-${vp}.webp`)
      writeFileSync(file, await sharp(png).webp({ quality: 70 }).toBuffer())
      console.log(file)
    }
    await context.close()
  }
} finally {
  await browser.close()
}
