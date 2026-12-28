// Logs drinks to the workout app straight from the widget's buttons.
// For the Scriptable app; docs/phone-widget.md has the setup.
// The token and any unsent drinks are kept in the iPhone's keychain.
const APP = "https://YOUR-HOST/workouts/_api/drinks"
const CONNECT = "Connect Tailscale" // shortcut, used only when run in Scriptable
const BLUE = new Color("#1F6FD6"), BROWN = new Color("#8A5A2B")
const ROWS = [
  [["Water 1 cup", "Water 8 oz", BLUE]],
  [["8", "Drip coffee 1 cup", BROWN], ["12", "Drip coffee 1.5 cups", BROWN], ["16", "Drip coffee 2 cups", BROWN]],
  [["Single", "Espresso single", BROWN], ["Double", "Espresso double", BROWN]],
]
const WIDTH = 136, HEIGHT = 36, GAP = 5

const load = (key, or) => Keychain.contains(key) ? JSON.parse(Keychain.get(key)) : or
const save = (key, value) => Keychain.set(key, JSON.stringify(value))
const waiting = () => load("drinks-waiting", [])
const today = () => new Date().toDateString()

function add(drink) {
  save("drinks-waiting", [...waiting(), new Date().toISOString() + " | " + drink])
}

// Sends every unsent drink, one "time | drink" per line. The app recognizes
// repeats, so sending one twice is safe. Returns what to tell the user.
async function sendAll() {
  const lines = waiting()
  if (!lines.length) return ""
  if (!Keychain.contains("drinks-token")) return say("Add token")
  const r = new Request(APP)
  r.method = "POST"
  r.headers = {
    "Authorization": "Bearer " + Keychain.get("drinks-token"),
    "X-Requested-With": "workout-tracker",
    "Content-Type": "text/plain",
  }
  r.body = lines.join("\n")
  r.timeoutInterval = 8
  let text
  try { text = await r.loadString() } catch { return say("Offline") }
  // "Logged" is the app's word for "you can forget these".
  if (text.includes("Logged")) {
    save("drinks-waiting", waiting().filter(l => !lines.includes(l)))
    const m = text.match(/Today: (\d+) oz water, (\d+) mg/)
    if (m) save("drinks-today", { day: today(), text: m[1] + " oz · " + m[2] + " mg" })
    say("")
  } else if (r.response.statusCode === 401) {
    Keychain.remove("drinks-token")
    say("Add token")
  } else {
    say("Not sent")
  }
  return text
}

function say(problem) {
  save("drinks-problem", problem)
  return problem
}

function status() {
  const n = waiting().length
  if (n) return (load("drinks-problem", "") || "Not sent") + " · " + n + " waiting"
  const t = load("drinks-today", null)
  return t && t.day === today() ? t.text : "Nothing logged yet"
}

function build() {
  const w = new ListWidget()
  w.backgroundColor = new Color("#16181D")
  w.setPadding(0, 0, 0, 0)
  for (const row of ROWS) {
    const line = w.addStack()
    line.addSpacer()
    row.forEach(([label, drink, color], j) => {
      if (j) line.addSpacer(GAP)
      const b = line.addStack()
      b.size = new Size((WIDTH - GAP * (row.length - 1)) / row.length, HEIGHT)
      b.backgroundColor = color
      b.cornerRadius = 10
      b.centerAlignContent()
      b.setAction("Log " + drink, { id: drink })
      const t = b.addText(label)
      t.font = Font.semiboldSystemFont(15)
      t.textColor = Color.white()
      t.lineLimit = 1
    })
    line.addSpacer()
    w.addSpacer(GAP)
  }
  const s = w.addText(status())
  s.font = Font.mediumSystemFont(12)
  s.textColor = waiting().length ? new Color("#F5A623") : new Color("#B8BEC9")
  s.centerAlignText()
  s.lineLimit = 1
  s.minimumScaleFactor = 0.8
  return w
}

async function askToken() {
  const a = new Alert()
  a.title = "Device token"
  a.message = "From Account > Devices in the workout app"
  a.addSecureTextField("wtd_...", "")
  a.addAction("Save")
  a.addCancelAction("Cancel")
  if (await a.presentAlert() < 0) return
  const token = a.textFieldValue(0).trim()
  if (token) Keychain.set("drinks-token", token)
}

async function runInApp() {
  if (!Keychain.contains("drinks-token")) await askToken()
  const all = ROWS.flat(), a = new Alert()
  a.title = "Log a drink"
  a.message = status()
  all.forEach(([label]) => a.addAction(/^\d/.test(label) ? "Coffee " + label + " oz" : label))
  a.addCancelAction("Cancel")
  const i = await a.presentSheet()
  if (i >= 0) add(all[i][1])
  let text = await sendAll()
  if (text === "Offline") {
    try {
      const c = new CallbackURL("shortcuts://x-callback-url/run-shortcut")
      c.addParameter("name", CONNECT)
      await c.open()
      text = await sendAll()
    } catch {}
  }
  if (!text) return
  const done = new Alert()
  done.title = "Drinks"
  done.message = waiting().length ? text + "\n" + waiting().length + " waiting on this phone" : text
  done.addAction("OK")
  await done.presentAlert()
}

if (args.widgetAction) add(args.widgetAction.id)
if (config.runsInWidget || args.widgetAction) {
  await sendAll()
  Script.setWidget(build())
} else {
  await runInApp()
}
Script.complete()
