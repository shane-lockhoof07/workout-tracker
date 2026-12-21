# Multi-goal planning and local models

Design for two changes that have to be made together: planning from every
current goal and event at once, for any sport, and running the planner on
medium-sized local models. [training-model.md](training-model.md) describes the
load model and the original single-event design; this document describes where
the planner is going from there and records what has been built.

---

## 1. The problem

This section describes the planner as it was when this work started. A training
block was built around **one event**. Everything else the
athlete wanted was described to the model in prose (upcoming events, goals,
preferences) and the model was left to weigh it. That had two failures:

- **The structure is the model's guess.** With a 500 lb deadlift goal on 31 March
  and a half Ironman on 31 August, which matters this week, and by how much? The
  answer follows from the dates and priorities, but no code computes it, so it
  changes from one model, one prompt and one run to the next.
- **It needs a large model.** Weighing several goals, sports and interference
  effects inside one prompt is the hardest reasoning the planner does. Medium
  local models are much worse at it than at writing a good session for a
  known sport.

The project's rule is that Go computes every number and models supply judgment.
"How much of this week belongs to each goal" is a number, so Go should compute it.

## 2. The goal timeline

### Objectives

Every current event and goal becomes an **objective**:

| Source | Date | Sports |
|---|---|---|
| Event | Its date (end date for multi-day events) | Its sub-event disciplines, or its kind's sports |
| Goal linked to an event | The event's date | Merged into that event's objective; it refines it rather than competing with it |
| Goal with a target date | Its target date | Its discipline, or the kind's default |
| Goal without a date | None ("ongoing") | Its discipline |
| General focus (preferences) | None | The sports the athlete chose |

Past events and goals are already excluded (`current.go`).

### Lead time and phase

Each objective has a **lead time**, the weeks it needs a focused build, and a
**taper**. They depend on what it is: a sprint triathlon needs about 8 weeks, a
70.3 about 20, an Ironman 26, a strength target 12, a hunt 12. For a given week,
with *n* weeks left until the objective's date:

| Weeks left | Phase |
|---|---|
| *n* > lead + 12 | not yet: too far off to train for, so it takes no hours |
| lead < *n* ≤ lead + 12 | `prep`: general base, low cost, keeps the objective alive |
| taper < *n* ≤ lead | `build`, then `peak` over the last third of the build |
| the last *taper* weeks, race week included | `taper` |
| Ongoing (no date) | `ongoing` |

The 12-week run-in is a base period. Before it an objective is left out of the
week entirely (the Season outline lists it under "Later" with the week it
joins), so a calendar with a race a year away does not spend part of every week
on it from today. The exception is an objective that leads: with nothing nearer
to train for, the far race is still what the base is for.

### Who leads

Each objective gets a score: **priority weight × urgency**. The weights are
A = 3, B = 2, C = 1. Urgency is 1 inside the lead time and falls off as
lead ÷ *n* before it (an ongoing goal is fixed at a low urgency). The highest
score is the week's **primary** objective. The others are **secondary** and share
what is left. The general focus is the lowest-weight objective: it takes the
whole week when nothing else exists and fills what is left over when something
does.

Shares of the week's hours:

- Primary: 55% in prep, 65% in build, 70% at peak, 60% in taper (of fewer hours).
- Secondary objectives split the rest in proportion to their scores, with a
  floor so nothing current drops to zero. A secondary still in `prep` is capped
  at 30% (it needs keeping alive, not a build of its own), and what it can't use
  goes back to the primary.
- A goal with no sport (body composition, a consistency habit) owns no hours.
  Its role is `shaping`: it changes how sessions are written.

Each objective's share is then split by its own sport mix (a 70.3 is roughly
20% swim, 50% bike, 30% run by time), giving the week's **sport shares**.

### Interference

The four fatigue vectors already say why sports interfere. The timeline turns
that into rules for the secondary work:

- **Strength primary, endurance secondary:** move half the running of any
  secondary still in its base to the bike (when the bike is in play), keep
  endurance intensity easy, and keep hard leg work away from heavy pulls and
  squats. A secondary race that is itself in its build keeps its running.
- **Endurance primary in build, peak or taper, strength secondary:** strength is
  maintenance only: one or two short sessions, no maximal attempts, nothing heavy
  within 48 hours of a key session.
- **Hunt primary:** rucking and hill work lead; running is the secondary aerobic
  work.

The rules are written in Go as structured guidance, so the deterministic planner
can follow them as well as the model can.

### Worked example

Today 10 Dec 2026. Goal "Deadlift 500 lb" (A, 31 Mar 2027). Event: half Ironman
(A, 31 Aug 2027).

This is what the code produces (weeks run Sunday to Saturday):

| Window | Primary | Secondary |
|---|---|---|
| 6 Dec – 2 Jan | Deadlift, prep | none (70.3 not yet) |
| 3 Jan – 16 Jan | Deadlift, build | none (70.3 not yet) |
| 17 Jan – 27 Feb | Deadlift, build | 70.3, prep |
| 28 Feb – 27 Mar | Deadlift, peak | 70.3, prep |
| 28 Mar – 3 Apr | Deadlift, taper | 70.3, prep |
| 4 Apr – 10 Apr | 70.3, prep | none |
| 11 Apr – 3 Jul | 70.3, build | none |
| 4 Jul – 21 Aug | 70.3, peak | none |
| 22 Aug – 4 Sep | 70.3, taper | none |

In December the 70.3 is 38 weeks off, past its 20-week lead and 12-week run-in,
so the deadlift has the week (plus the general focus, if one is set). From
17 January the deadlift gets 70% of the hours and the 70.3 30%. By sport that
is about 73% strength, 18% bike, 5% swim and 4% run. From April the 70.3 owns the
week: 45% bike, 27% run, 18% swim, 10% strength. Both are A priority, but their
build windows don't overlap, so the timeline needs no help from the athlete.

### When two goals compete: ask

When two A objectives are both inside their lead times in the same week and need
different main sports (a strength meet and a marathon six weeks apart), the dates
don't settle which one comes first. **The athlete decides.**

- The week dialog asks before any model is called. The question comes from Go
  with fixed options: put one first, put the other first, or balance them equally.
  A typed answer that names exactly one of them, or says to balance, counts too.
  One that names neither isn't asked again in that round: the sooner one leads,
  and the planner reads the athlete's words with the other answers.
- The answer is saved as a standing preference (`focus_choices`), so it is asked
  once, not every week. It can be cleared in Planning preferences.
- Unattended generation (filling a block, the weekly revision) can't ask. It
  leads with the nearer objective and states that assumption in the week's notes.

### General focus

With no events or goals, the athlete sets the kind of training they want in
Planning preferences: a weight per sport (none, a little, some, a lot). That
becomes the general-focus objective. With nothing set, the existing maintenance
rule still applies: hold what they have been doing.

### What the brief gets

The week brief gains a `priorities` section: the objectives with their role,
phase, weeks left and share, the week's sport shares, the interference guidance,
and the assumption made for any unresolved conflict. It also gains a short
`season_outline`, the timeline compressed into windows like the table above, so
the model can see where the week sits. The planner's `priorities` prompt section
tells the model to follow the split; it is sent only when the brief has one.

Go checks the returned week against the sport shares: a sport with at least 15%
of the target that gets under half of it is warned about, like every other
advisory rule. The built-in planner (no model) divides the week by the same
shares.

The same split is served at `GET /api/plan/season` and shown as the Season
outline on the Goals page, so the athlete sees what the planner is told.

## 3. Model architecture

*This was the plan; milestone 7 below says why it was dropped. What runs is the
split planner: Go fixes each week's structure and sets, and the model picks
workouts from a menu and writes the words ([architecture.md](architecture.md#ai),
"Who does what in a week").*

Requests were to be split into small, checkable steps, each matched to the cheapest
model that can do it well:

```
Go          goal timeline → this week's targets per sport (hours, key sessions, guidance)
Specialist  one call per sport in play: write that sport's sessions within its target
            (medium model, that sport's prompt sections, reference workouts from the library)
Go          place sessions onto days (existing solver), validate, score
Coordinator only when needed: resolve conflicts the validator flags, ask the athlete,
            write the summary; a failure goes back to the specialist that caused it
```

Why the router is code, not a model: the timeline already decides which sports
are in play and what each gets. A model doing that adds latency and variation to
a decision that has an exact answer.

Why specialists: one sport's sessions, at a given number of hours and phase, is a
narrow task that medium models do well, and a small prompt leaves room for that
sport's reference workouts. The difficult part, combining sports, stays in Go
(timeline, interference rules, validator) plus a single coordinator call.

**Specialisation, in order:**

1. Prompting and retrieval: per-sport prompt sections (already conditional, see
   `WEEK_SECTIONS`) and reference workouts from the library.
2. Fine-tuned adapters: one base model with a LoRA adapter per sport, served
   together (vLLM serves several adapters on one base and switches per request).
   This only fits in local memory because the base is shared. Fine-tune only
   where the evaluation set shows that sport's specialist is the weak point.
3. Training data comes from the app: weeks the athlete accepted, edited and then
   logged against, each paired with the brief that produced it.

## 4. Evaluation

Nothing above can be tuned without a fixed set of test cases:

- **Scenarios:** 20–30 athletes in fixed situations. They include the deadlift
  plus 70.3 case, hunt preparation, a runner with no events, competing A goals,
  an injury note, a shift worker, and a week already half done.
- **Scoring:** Go's own checks (validator, sequence rules, envelope, preference
  and focus-share warnings) produce a numeric score with no model involved. A
  short rubric, applied by a large model or by hand, covers what the code can't
  check (session quality, sensible progression).
- **Use:** run every candidate model, prompt change or adapter against the set
  and compare. The deterministic planner is the baseline everything must beat.

**Built:** 24 scenarios in `eval/scenarios`, the scorer in
`api-go/internal/eval.go`, and the runner in `api-go/cmd/planner-eval`. How to run
it, what each check measures and how to add a scenario are in
[eval/README.md](../eval/README.md). The built-in planner's baseline is **87.7**
(`eval/baseline-built-in.json`). The Go checks include three that look at quality
rather than validity: a long session for an endurance lead, a quality session in
a build, and sessions that are written out. They're there so the baseline
doesn't score near 100 just by being valid. The rubric layer (a large model or a
person judging session quality) is not built.

## 5. Milestones

| # | Milestone | Status |
|---|---|---|
| 1 | Goal timeline in Go: objectives, phases, roles, shares, interference, conflict detection | Done |
| 2 | General focus and saved conflict choices in preferences, with the question in the week dialog | Done |
| 3 | `priorities` and `season_outline` in the week brief, a prompt section for them, focus-share warnings | Done |
| 4 | Season outline shown on the Goals page | Done |
| 5 | Evaluation scenarios and scorer; built-in baseline | Done |
| 5a | Timeline in the block, assessment and revision prompts, not only the week | Done |
| 5b | First model runs on the evaluation set (local GPU); results in `eval/README.md` | Done |
| 5c | `ollama` provider kind, routed through model-hub's GPU queue when configured | Done |
| 5d | Go measures each model-written week and sends it back once when hours, windows or split are off | Done |
| 5e | Benchmarks: blocks schedule field tests and record a frozen prediction; results judged against it with adherence | Done |
| 5f | Multi-week evaluation: weeks written in a row, done as written, graded together (recovery, ramp, load, taper, race-day form) | Done |
| 5g | Nightly upkeep: next week written on Friday, checked and if need be rewritten on Saturday, its hours eased after a bad week | Done |
| 5i | Split planner: Go fixes the week and its sets, the model coaches it and reads changes, which the athlete confirms; on in the app and for block filling | Done |
| 5j | Adaptive training: weights follow the logged sets, the model picks each session's content from a menu, repeated swaps are learned | Done; four test weeks with gemma4:26b, about 15 s of choosing each |
| 5k | Library strength workouts entered as sets and used whole; chat changes what is inside a workout | Done; 8 of 8 messages right with gemma4:26b, about 10 s to show a change. Library workouts not yet picked by a real model |
| 5l | Replan adds sessions and field tests and fits the week round them; replaces only on "swap"; follows the conversation; never claims a change it did not make | Done; 10 of 10 messages right with gemma4:26b (`eval/chat-4.json`), 10-16 s to show a change |
| 5m | Blocks built just after a race plan from the weeks before its taper, owe its recovery weeks, then climb back to the usual week | Done |
| 5h | Fit the benchmark rates to each athlete from their predictions and results | Done; load model left as it is (below) |
| 6 | Blocks driven by the timeline instead of one event (hours and phases from the timeline) | Done |
| 7 | Specialist per-sport calls plus coordinator, behind a setting, compared on the evaluation set | Dropped: replaced by 5i |
| 8 | Per-sport adapters for local models, trained on accepted weeks | Not now: no training data yet |

**Blocks from the timeline (6).** A block is one or more legs
(`season_block.go`). A leg is the build toward one dated objective that leads
the week it falls in, with its own base, build, peak and taper. After a race the
next leg opens with the easy weeks it still owes, then climbs back to the
athlete's usual week at the full ramp before building evenly to the peak. The block ends at the last A objective, or the
last objective if none is an A, at most 26 weeks ahead, stretched by up to
three to finish a build. Recovery weeks land on a neighbouring week that is
short of time or holds a small race, and no week asks for more hours than the
calendar leaves. Inside a block the block names the phase, because it knows how
many weeks there are; the timeline's phase comes from the distance alone.

**Nightly upkeep (5g).** The design had a daily measure-and-revise pass. The
daily sync already measures; changing the plan daily would mean a plan nobody
can rely on, and the week being lived is never changed without the athlete. So
the work is on two days (`upkeep.go`). It calls the model only when the week
would come out different, and never touches a week the athlete planned or
edited. Three signs ease the coming week by rule: HRV 10% under the athlete's
baseline, a load spike (acute:chronic over 1.5), and a week less than half done.

**Fitting (5h).** One multiplier per test, learned from each block's frozen
prediction against its results, with the typical rate counting as two results
(`benchmark_fit.go`). Blocks less than 80% done teach nothing. The load model's
time constants stay as they are: a few tests a year cannot tell a 42-day decay
from a 35-day one, so a fit would only dress noise up as personalisation.

**Why 7 was dropped.** It was meant to keep each model call small enough for a
medium local model: a specialist per sport, and a coordinator to fit their
sessions together. The split planner got there another way. Go does the
coordinating and the structure, and the model's part is already a small call. The
single-week set scores 97.6 and the multi-week set 96.2 with no model at all.
Several calls would add minutes per week and bring back the conflicts between
sports that Go now rules out.

**Why 8 waits.** An adapter needs a few hundred weeks that were accepted, done
and judged, and the app has none yet. What the model now writes is titles and
cues, which `gemma4:26b` does well without training. Worth another look if a
year of use shows a sport whose text is consistently poor; the data will be in
the plans, the sessions and the benchmark results.

Two limits remain. The rubric layer in section 4 (someone judging how good the
written sessions are) is not built, so text quality is unmeasured. And the
easing and fitting rules are reasoned, not proven; real seasons will show.

The timeline is in `api-go/internal/timeline.go` (tests in `timeline_test.go`), the
prompt sections are `priorities` and `priorities_assumption` in
`service-planner/app/prompts.py`, and the UI is `SeasonOutline.vue` and the
General mix in `PlanPreferences.vue`.
