# Architecture

How the system fits together. How it reasons about training (the load model,
readiness, how plans adapt) is in [training-model.md](training-model.md); what
it defends against is in [threat-model.md](threat-model.md).

## Components

```
browser ── ingress ── web (nginx) ──/workouts/_api/──► api (Go) ──► postgres
                                                         │
                                         ┌───────────────┼────────────────┐
                                         ▼                                ▼
                                 garmin (Python)                   planner (Python)
                                 Garmin Connect                    model providers
device (coaster) ──► api :8081 (intake port, device tokens)
```

| Component | What it does | State |
|---|---|---|
| **web** | Vue 3 + Vuetify single-page app, served by unprivileged nginx with a strict CSP; proxies `/workouts/_api/` to the API | none |
| **api** | Go, standard library HTTP. Every number the app shows: load, fitness, readiness, predictions, the solver, linking. Sign-in, access control, AI settings and spend, the daily scheduler | Postgres |
| **postgres** | The app's own Postgres 17. The app connects as a role that owns its database, never as the superuser | its volume |
| **garmin** | Python (`garminconnect`): signs in per user, pulls activities, sleep, HRV and hydration; parses `.fit`, CSV and export archives | token files, one directory per user |
| **planner** | Python: calls Anthropic, Google, an OpenAI-compatible server or Ollama with structured output, and returns schema-valid JSON | none |

Go owns everything that must be reproducible; models supply judgment on top
(is this target realistic, what is limiting you, how to restructure a
disrupted week). Every model output is validated by Go before it is stored,
and with no model at all the app falls back to a deterministic planner: less
good, never broken.

## Data

One database, one schema, migrations embedded in the API binary and applied
at start, each in a transaction with a ledger row. Everything is keyed by
`(user_id, id)`, so per-user scoping is structural rather than a convention.

Re-syncing is cheap: list writes diff against the stored rows inside the same
transaction and write only what changed (the hourly Garmin poll usually
writes nothing).

`api verify` compares two databases table by table (row counts and a
checksum of every row), for moving the data between servers.

## Sign-in and access

- Accounts with argon2id passwords; server-side sessions (only the token's
  hash is stored) in an HttpOnly, Secure, SameSite cookie scoped to the app's
  path.
- Roles: `admin` (users, AI settings, the schedule) and `member`.
- **The household sees everything**: every signed-in user can read every
  user's training (the app is built for people who train together). Writes
  are to your own data, unless you are an admin. Connecting a Garmin account
  is always the owner's alone.
- **The food diary is the exception**: only its owner reads it, administrators
  included, until they share it, and only they ever write it.
- Every route is declared in one table with a policy (`Public`, `AnyUser`,
  `Data`, `Self`, `Private`, `Admin`) and enforced by one guard; handlers read the user
  a request is about only from the guard. A test generated from the table
  checks every route, method and kind of caller.
- Accounts are created with `api create-user` or the admin page; there is no
  self sign-up.

## AI

Providers (with encrypted keys), the model, effort and refusal fallback for
each route, a backup provider, and a monthly spend limit per user are set in
the admin page and stored in Postgres. The planner service holds no keys or
settings: the API sends the attempts to make with every request. Costs are
computed by the API from token counts and checked against the limit before
every call.

**Everything runs locally by default.** A route nobody has changed uses
`gemma4:26b` with thinking off, through model-hub when it is connected, else
the first Ollama provider. With neither, the built-in planner does the work. A
failed local call also falls to the built-in planner, never to a paid model. A
cloud model runs only where an admin picks one for a route: as its provider or
its backup, or by naming a Claude model, which uses `ANTHROPIC_API_KEY` if
the server has one. Local calls cost nothing and the spend limit does not stop
them.

A route given a cloud provider but no model uses:

| Route | Cloud model | Why |
|---|---|---|
| assessment, block, onboard, revision | Opus 5.5 | rare calls whose answer sets weeks or months of direction |
| week, chat, prediction | Sonnet 5.5 | frequent, inside an envelope the formulas already fixed |
| meal | Haiku 5.5 | one short message, read as changes |
| adjust | Haiku 5.5 | not used at present |

In the split planner, writing and choosing a week's workouts (`/write`,
`/choose`) run on the `week` route; reading a Replan message and picking a
changed workout (`/adjust`, `/repick`) run on `chat`.

Names and contact details are stripped before anything leaves for a provider
(`internal/redact.go` says what it removes and what it deliberately keeps).

**Local models** use the `ollama` provider kind: Ollama's native API, which
takes a context size per request (its OpenAI-compatible endpoint loads models
with a 4k window, too small for a week prompt) and can turn a model's thinking
off (effort `none`). With `MODELHUB_URL` and `MODELHUB_TOKEN` set, Ollama calls
go through model-hub, the household GPU queue: it runs them one at a time,
keeps big models to their nightly window, wakes the GPU machine and logs each
call as a job. The athlete's routes (week, chat, onboard, block, meal) queue as
`interactive`, the unattended ones as `bulk`. A call still waiting after ten
minutes is withdrawn and the app uses its built-in planner. An `interactive`
call to a model held for its nightly window is withdrawn at once. A `meal` call
waits two minutes at most. If an admin gives that route a smaller model than the
one model-hub keeps loaded, model-hub is asked to load it in the usual one's
place for five minutes when someone starts to type (`PUT /api/stand-in`).

**Call log.** Every attempt at a model call is kept in `model_calls`
(`internal/call_log.go`): the prompt as sent (names already removed), the raw
reply, the error if it failed, the model and its settings, tokens and time.
System prompts are stored once each in `model_prompts`; the hash tells one
version from the next. `trace_id` ties together the calls one request made, and
is the job's id (`ai_jobs.id`) when it ran as a job. Rows are deleted after 180
days unless pinned. Admins read it through the API; there is no page for it yet:

- `GET /api/admin/ai/calls?user=&route=&status=&trace=&before=&limit=` lists
  calls, without prompts or replies
- `GET /api/admin/ai/calls/{id}` is one call in full
- the prompts and replies of `meal` calls are left out unless the athlete shares
  their food diary, since admins may not read it otherwise
- `PUT /api/admin/ai/calls/{id}/pin` with `{"pinned": true}` keeps it

`model_usage` remains the accounting that spend limits use.

**Who does what in a week.** Go lays out the week and the model coaches it
(the split planner, on unless `PLANNER_MODE=full`):

1. `structure.go` fixes each session's day, start, sport, length and
   intensity from the hours, the sports split, the windows and the sequence
   rules. The same brief always gives the same week. In the build and peak of
   a multi-sport race, one ride a week ends in a run (a brick). Sessions start
   at 6:00, 12:00 or 17:30 on weekdays and 7:00 or 16:00 at weekends, unless the
   athlete gives their usual times on the Shifts page (`training_times.go`).
   Those are then preferred. The nearest other time is used when a day is busy,
   the week is full or a strong sequence rule would be broken.
2. `sets.go` fills each part of a session: intervals and recoveries that
   exactly fit the time, paces and watts from the athlete's zones, weights from
   their maxes. This is already a complete workout, and it is what the athlete
   gets when no model answers. Swims (`swim.go`) are sets of repeats in yards
   (metres for a metric athlete) at a pace from CSS, with rest between reps
   and between sets, sized to fill the minutes; their total is the session's
   distance, so the swim is matched on distance.
3. `menu.go` lists what else would fit each session: interval sets, ways to do
   an easy or long hour, the heavy day's lift, strength movements with the
   equipment they need, and library workouts of the same
   sport and effort that are as long or slightly shorter. The model picks from
   the list (`/choose`), by the athlete's request, notes, goals, phase and last
   week, and what they said after last week's workouts. A pick that is not on the
   list is ignored. Without one, options take
   turns, and nothing from the last two weeks, or from the days of this week
   already done, comes back while there is something else. The picks are stored
   on the session (`recipe`), so working it out again gives the same workout. A
   strength workout from the
   library needs its sets entered (`blocks`) to be on the list, since the
   workout screen counts them off. Its weights are shares of a max, worked out
   for each athlete, and exercises the athlete always swaps are swapped. One
   written as free text is only shown to the model as an example.
4. `write.go` has the model add a title, a cue for each part and the reason
   for the session. A title or cue with a number the session does not have is
   dropped, so the model cannot change the work.

Filling a block goes through the same path, week by week.

What the lifting is for (`strength_style` in the preferences) sets its reps and
loads (`schemeFor` in `sets.go`): muscle gets more reps nearer failure, a max gets
fewer with longer rests, heaviest on its heavy days, and the default leaves the legs fresh for other sports.
A max also changes the week (`lifting_days.go`): two heavy days, with the tested
lifts taking turns, as [training-model.md](training-model.md) describes. The lifts
are Go's to share out, so the model's menu for a heavy day leaves the other lifts
off, and offers a way round the barbell only when the athlete has written a
request or standing notes.
Setup saves it, and the general mix, when the athlete picks a focus there.

**Progression.** `progress.go` reads the workouts logged on the phone. Nothing is
stored: it is worked out from the logs each time, so a corrected test or log
corrects what follows.

- Each tested lift has a working max, which the plan's percentages are of. Every
  planned rep made in a heavy session (70% or more) raises it 2.5%, more if the
  athlete went heavier; missed reps hold it, and twice running lowers it 5%. It
  stays within 80–115% of the tested max.
- Finishing a workout brings the strength sessions ahead up to date, weights and
  text. A weight the athlete typed is left alone.
- Other exercises go up 5 lb (2.5 kg) after two sessions running with every rep
  made.
- Until the logs say something, the main lift climbs 2% of the max a week for the
  first three loading weeks of a base or build phase.
- A set of up to 8 reps that estimates a higher max than the working one is
  offered on the workout screen. Accepted, it is saved as a test result.
- An exercise swapped on the phone the last two times it was planned is replaced
  by the athlete's choice in new weeks. The workout screen lists these, with an
  undo.

**Blocks.** A block is the weeks from now to the last date that matters most
(`season_block.go`). It builds toward each event or goal that leads on the way,
tapers into it, and recovers from a race before building again. Go lays it out;
with `PLANNER_MODE=full` a model designs it from the same dates.

Within six weeks of an A or B race, volume is planned from the weeks before its
taper, not from the taper and rest after it. A block built then opens with the
recovery weeks the race still owes, climbs back to the athlete's usual week, and
builds to the peak from there, by no more than 10% a week.

**Keeping next week written.** After the 04:00 sync on Friday, the scheduler
writes next week if there is an active block and the week is empty
(`upkeep.go`). On Saturday it works the week out again and rewrites it only if
it would come out different. It never touches a week the athlete planned or
edited, nor the current one. A week of low HRV, a load spike or mostly missed
sessions (other than for want of motivation) brings next week's hours down by 15%; when the athlete set the plan's
peak, that waits for their approval. "Write next week for me" in Planning
preferences turns it off. These calls queue as `bulk`.

The Sunday assessment and the revision after it get the goal timeline too, so
an event that is secondary for now is not judged as neglected.

**Changing a week.** In the week dialog and the Replan chat, the model only
reads the message, as a small set of changes (`adjust.go`): days off, a sport
to avoid, more or less, a move. If it asks for something else inside a workout
("swap the squats for lunges"), the model names the sessions, and a second
short call (`/repick`) picks the replacement from each one's full menu, so only
exercises and sets the app knows can come back. A session or a field test can be
added by naming its day (`additions.go`): Go builds it and adds it; a
planned session is only replaced if the athlete says to swap it. When the words
fit several sessions ("move my swim", with three swims planned) Go asks which
one is meant, whatever the model chose (`which_session.go`). `fit.go` then
weighs the week as a whole: a session sharing its day with a test in the same
sport moves if another day suits it, hard work beside a test moves or is eased,
and easy time is trimmed when the week outgrows its target. The model also sees
the last few messages, so "those changes" can be understood. If nothing can be
changed the app says so, whatever the model's reply claims. The athlete sees the
changes in plain words and agrees before anything moves. Go then makes the
change, and the model rewrites just the sessions whose work changed
(`plan_chat.go`).

This is a fixed pipeline on purpose, not an agent with tools: Go decides what
the week becomes, so the reply can say truthfully what changed, and each step is
one model call that a local model answers in seconds. The older chat
(`chat.go`: the planner's `/chat`, or regex matching with no planner) answers
with `PLANNER_MODE=full` or when the pipeline cannot take a turn.

**Checking a week.** With `PLANNER_MODE=full` the model writes whole weeks, and
Go checks them. After a model writes a week, Go measures it against what
it computed beforehand: hours against the target, start times against the
windows, time by sport against the `priorities` split, and the rules' strong
warnings. A week that is plainly off goes back to the model once, with what is
wrong in numbers (`corrections` in the brief), and Go keeps whichever version
measures better (`internal/corrections.go`). Whether the week honours the
athlete's own words stays the model's to judge. A week that comes back with no
sessions and nothing asked is requested once more, then written by the built-in
planner.

**Benchmarks: does the plan work?** When a block is saved, Go schedules field
tests for the sports with at least 15% of its hours, and any the athlete has set
to "a lot" in the general mix, using the existing
protocols (FTP, swim CSS, run threshold, 1RM, ruck time trial; three at most).
The schedule is:

- a baseline in the first week with days left, unless a result from the last
  four weeks already serves;
- then a test in each recovery week at least four weeks after the last test;
- then one in the last training week, if no recovery week is left;
- never in the taper, and at most two tests in a week.

Once a baseline exists, the block records a prediction for its last test: a
range from rates per training week, scaled by experience and by the block's
hours against the athlete's habit. The prediction is frozen when it is made,
so it can be checked.

The week brief lists that week's tests (`benchmarks`) and the model writes
each as a session with `test_kind`. If it doesn't, Go puts the test in place
of the week's quality session in that sport, or on a free day, or in place of
the shortest ordinary session.

Each later result is judged ahead, on track or behind, against the
prediction prorated to its date. Beside it is how much of the planned
training was done, because "behind on 60% of the hours" means the plan was
not tested as written. The Goals page shows this under the active block
(`internal/benchmarks.go`). The rates start as the app's opinion and move
towards the athlete's own as predictions meet results
(`internal/benchmark_fit.go`); the prediction says when they have.

The week prompt is assembled per brief rather than sent whole
(`service-planner/app/prompts.py`, `WEEK_SECTIONS`): each rule carries the
condition under which it applies (bricks only for a multi-sport event, shift
rules only for shift days, strength rules only when strength is in play), so
a simple athlete gets roughly a third of the full rulebook. The response's
`prompt_rules` lists the sections that were sent.

How a week divides between the athlete's goals is computed in Go, not left to
the model. Every current event and goal becomes an objective with a phase and a
share of the week from its date and priority, and the brief's `priorities`
section carries the split. When two A goals compete for the same weeks, the week
dialog asks the athlete which leads and saves the answer. The design, including
the plan for local models, is in [multi-goal-planning.md](multi-goal-planning.md).

Admins keep a workout library (Admin > Workout library, table
`workout_library`). For each week the API picks up to four entries whose
sport is in play, whose phases include the week's, and whose tags best match
the athlete's goals (`internal/library.go`), and sends them as
`reference_workouts`: models of how to write a session. The split planner can
also use one whole, from a session's menu (above).

## Garmin

Each athlete connects their own account in the app; the password is exchanged
for a token and never stored. The API syncs every user daily at 04:00 and
polls through the day; the weekly readiness assessment runs only after that
day's sync, so it never judges yesterday's data. A file import (`.fit`, CSV,
or a full export `.zip`) is the fallback when Garmin's sign-in changes.

A race recorded as one multisport activity is split: `service-garmin` looks up its
legs (`add_legs`), each is stored as a swim, ride or run of its own, and the whole
is archived so its hours are not counted twice. Transitions are left out.

**Laps.** An activity's laps are read from Garmin the first time someone opens
it, or by the sync if it is linked to a session with sets to compare and less
than two days old, then kept in `activity_laps`: they are one request each, and
most are never looked at. Go finds which laps were the planned repeats and how each compares
with its target (`internal/laps.go`), reading the sets back from the session's
description. If the laps do not show them, it reads the activity's recording
(pace, heart rate and power over time) and looks there; that is one more
request, kept in `activity_recordings`. The remark on the session's card is worked out
from them whenever it is shown, and not stored. Nothing else uses them: not
load, matching or plans.

**Withings.** `service-garmin` also reads body weight from Withings scales
(`app/withings.py`), since it is the service with internet access and the token
volume. Its client secret and tokens stay there. Weights are read after each
Garmin sync and merged into the same daily metrics, one a day, skipping
readings the scale could not place with one person.

**Google Calendar.** `service-garmin` holds this sign-in too
(`app/google_calendar.py`). On every scheduler tick (15 minutes) Go sends the
next eight weeks of sessions and gets back when the person is busy. Busy times
are Google's free/busy answer, with no titles, and are stored as
`calendar_blocks`, which availability already works around. A person's own
calendars count and ones shared with them do not, until they choose otherwise
under Account; the choice is kept with the sign-in. Workouts go on a
"Training" calendar the app makes, the only one it may write to; it is put back
to match the app on each pass, so moving an event there does nothing.

## Weekly report

The page is worked out by Go when opened (`internal/report.go`): last week's
training (a session not recorded yet counts as not done, and is said to be),
health against the eight weeks before, and each event's readiness. At 09:00 on
Sunday in the athlete's time zone, those who turned it on are told through
[ntfy](https://ntfy.sh) (`internal/notify.go`); turning it on sets the zone from
the browser's. `service-garmin` makes the request, since the API cannot reach the
internet. A failure is tried again every hour that day. `NTFY_URL` names another
ntfy server; the network policy allows only public ones, on 443.

## Logging a workout on the phone

Strength workouts are logged on the phone (`views/Workout.vue`) while the watch
records time and heart rate. The planned sets are filled in from the session's
blocks; where the plan has no weight, last time's is offered.

- **Saving.** Every tap is kept in the browser's storage, then sent
  (`lib/workout.js`). The phone picks the workout's id and counts its changes,
  so a repeated or late save is harmless. `public/sw.js` keeps the page itself,
  never API data, so the app opens without signal.
- **One workout, two recordings.** A finished log becomes an activity. It joins
  the watch's strength recording if the two overlap for half of the shorter or
  start within 20 minutes, whichever arrives first (`internal/workouts.go`).
  The phone's sets always win, over re-syncs too; time, heart rate and load are
  the watch's. If it could be more than one, or none is close, the app asks.
- **Against the plan.** The session is completed, or modified when too few of
  the planned sets were done.

`trainingLock` serialises whatever replaces an athlete's list of activities, so
a workout finished during a sync is not lost.

## Food diary

`internal/diary.go`, `internal/planned_meals.go`, `internal/nutrition/`. How the
targets are worked out is in [training-model.md](training-model.md#nutrition-targets).

- **Foods.** USDA's SR Legacy and Foundation foods are built into the API
  (`internal/nutrition/usda.json.gz`, written by `cmd/fooddata` from USDA's
  downloads). Foods from a label belong to whoever entered them and are found by
  the whole household. Logging one copies its nutrients into the entry, so a
  later correction does not rewrite what was eaten.
- **Not known is not zero.** Many foods have no figure for some nutrients. A
  total counts how many of its foods lack one, and the page then shows "≥".
- **Barcodes** are read on the phone (`BarcodeScanner.vue`, with `zxing-wasm`:
  iPhones give pages no reader). The API looks among the household's foods, then
  asks Open Food Facts through `service-garmin`. The athlete checks the answer
  before it is saved. Figures Open Food Facts estimated are left out.
- **Planned meals** come from the meal planner's `GET /api/meals` when
  `MEALPLANNER_URL` and `MEALPLANNER_TOKEN` are set. `nutrition/recipe.go`
  matches each ingredient to a food and a weight by rules, no model, and says
  which are guesses and which are not counted. A correction is kept by the
  ingredient's name for every recipe of the household. A meal counts once the
  athlete confirms it, with their servings. Ingredients are counted raw, as
  recipes list them.
- **Eaten differently** (`internal/meal_chat.go`, `MealChat.vue`). A planned meal
  or recipe can be changed for one entry, in words ("2 tortillas, no pico de
  gallo") or by hand. The model only names lines, foods and the amounts that were
  said; Go finds each food, weighs it, adds up and says what it changed. Something
  without an amount is asked about, not guessed. The outcome is shown first and
  sent as a normal diary entry with its `items`, so saving needs no model. The
  recipe, and what the household said its ingredients are, stay as they were.
- **Saved meals** (`internal/saved_meals.go`) are foods someone put together once,
  such as a smoothie. One is kept as a custom food with its list of ingredients,
  so it is searched, logged and offered without signal like any food. Its
  nutrients are worked out when it is saved, and what was logged before stays as
  it was. The household finds each other's meals; changing one that is not yours
  makes a copy.
- **Recipes** that were not planned come from Mealie through the meal planner
  (`GET /api/meals/recipes`, from its v0.10.0), which has the sign-in to it. The
  API keeps the names for five minutes and reads a recipe's ingredients only when
  it is chosen. The search asks for them apart from foods, so a planner that is
  slow or down holds nothing up.
- **Drinks** are read from the fluid log and added to the day's water and caffeine.
  They are logged on the same page but read on their own (`GET /api/fluid?date=`), since
  drinks are open to the household while a diary can be private. One tapped without
  signal waits on the phone with its own id, like an entry (`lib/drinks.js`).
- **Calories burned** come with Garmin's daily summary, which the sync reads anyway
  (`daily_metrics.total_kcal`, `active_kcal`). The targets follow them.
- **Weeks and months** (`GET /api/nutrition/trend`) hold each day against its goal
  and what was burned. Days without food are gaps, and today is left out of the
  average. The chart has calories on the left and grams on the right. The home page
  shows it too, unless the diary is private or empty.
- **Saving** is phone first, as for a workout (`lib/diary.js`): the phone picks an
  entry's id and counts its changes. Recent foods are kept on the phone, so they
  can be logged without signal. Only the server adds up a day.
- **The evening reminder** is optional, goes through ntfy, and says only that
  something is left to fill in.

## Personal records

The PRs tab holds the best result at each event or lift (`internal/prs.go`).
The usual PRs are in the code (`PRDefaults`) and can be hidden; an athlete adds
their own, with parts such as a triathlon's legs. The record, ranks and
comparisons are worked out when read.

A PR can be linked to a test: the runs to the time trial at their distance, the
lifts to the 1RM test, and a custom PR to a custom test, a lift or a distance.
A result is stored once, where it was logged, and is read into the other card
through the link (`allTests`, `prEntries`), so it can only be deleted where it
was logged and unlinking loses nothing. A race logged on a PR feeds race
predictions only if the athlete says so when logging it.

## Maintenance

Jobs on equipment that come due by distance, sessions, hours or days
(`internal/maintenance.go`), such as greasing a chain or defogging goggles. How
much has been used is added up when read, from the activities that started after
the job was last done, so there is no counter for a late sync or an undo to
leave wrong. A job counts a sport or one piece of Garmin gear. The sync reads
gear when an activity is new, and otherwise every six hours: a request for the
list and one for each piece in use. A job coming due shows on the dashboard and,
between 8:00 and 21:00, goes to the phone once, without saying which job.

## Wrapped

A calendar year on a page (`internal/wrapped.go`), worked out when read and
never stored. Walks are counted apart from workouts. A year still running is
compared with the same part of the one before, and each health metric's first
30 days of readings with its last 30.

## Devices

The smart water coaster (a load-cell coaster that logs drinks) posts to a
separate intake port that the ingress never routes, with a per-device token
created in the app. A device logs for its owner only.

A phone widget logs drinks by name with the same kind of token
([phone-widget.md](phone-widget.md)), to `POST /api/drinks` on the main port
because a phone comes in through the ingress. It sends its whole queue each time
and a repeated drink is recognised, so a lost answer loses nothing.

Water goes both ways with Garmin (`internal/fluid_push.go`): ours is sent every 15
minutes, and Garmin's daily totals are read with each sync, so water logged on the
watch counts too. Caffeine stays here.

A deleted drink moves to `deleted_drinks`: a phone that sends it again must not bring
it back, and water already in Garmin is taken out by the same push, retried until
Garmin confirms.

## Connected apps

Another app of the athlete's, such as a morning newspaper, can read
`GET /api/feed/today` on that same port with a read-only token created under
Account > Connected apps. It returns the token owner's sessions planned for
today (title, sport, time, duration, distance, description, exercises) and
nothing else (`internal/feed.go`).

## Deployment

Kubernetes (written for k3s with Traefik): a kustomize base in
[`deploy/k8s/base`](../deploy/k8s/base) plus an overlay for your host and
storage. Every pod runs non-root with a read-only root filesystem under Pod
Security `restricted`; images are pinned by digest; NetworkPolicies deny
everything except the paths drawn above, and only the two Python services
reach the internet (public addresses on 443). A nightly job dumps the
database next to the Garmin tokens. See [deploy/README.md](../deploy/README.md).
