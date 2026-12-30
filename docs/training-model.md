# Training model and AI design

How the app reasons about training: the load model that makes triathlon,
strength and backpack hunting comparable, readiness and race prediction, how
plans adapt, and how Garmin data is ingested and linked to the plan. The
system around it (services, security, deployment) is in
[architecture.md](architecture.md).

This began as the design brief written before the code; the sections kept here
still describe what the code does. Where a detail differs, the code wins.

---

## 1. What it does

Five loops, running at different cadences:

| Loop | Cadence | What happens |
|---|---|---|
| **Ingest** | Nightly, hourly polls (+ on demand) | Pull Garmin activities, sleep, HRV and Body Battery, and Withings weight. Read the shift schedule and training windows the athlete entered. Link activities to planned sessions. |
| **Plan** | Weekly (Sunday) + on demand | Compute training load and per-discipline fitness, then generate next week's sessions within a deterministic envelope. |
| **Adapt** | Continuously | Schedule changed, session missed, feeling wrecked. Resolved by a free solver where possible, by a model where sequence genuinely needs rethinking. |
| **Evaluate** | Weekly, after the week closes | Compare planned vs. actual — distinguishing missed, modified, and substituted. Feed the delta into the next plan. |
| **Project** | Nightly | Score readiness for every upcoming event and predict finish times against your targets — per discipline for a triathlon, overall for everything else. |

**The design principle throughout:** deterministic Go owns anything that must be
reproducible or safe (load math, sequence rules, envelope limits). Models own
judgment — interpreting goals, restructuring a disrupted block, explaining why.
Every model output is validated against the same Go rules before it's persisted.

---

## 2. Why the training model is the hard part

The athletes this was built for train for three things that don't share a currency:

- **Triathlon** — swim/bike/run, measured in duration and intensity. Load is
  well-modeled by TSS/TRIMP and the CTL/ATL/TSB framework.
- **Strength** — sets, reps, load, RPE. Load is per-muscle-group tonnage. A heavy
  squat day costs you a quality run 24h later, but no endurance metric captures that.
- **Western backpack hunting** — the actual event is 5-10 days of loaded hiking at
  altitude with heavy packs. Training for it is rucking, posterior-chain strength,
  eccentric/downhill loading, and Zone 2 volume.

These interfere with each other. That interference is the thing the app has to
model, and it's why a naive "ask the LLM for a plan" approach produces plans that
look reasonable and wreck you in week four.

### The unified load model

Every session, regardless of sport, produces a **session load score** and a set of
**fatigue vectors**:

```
session → {
  aerobic_load:      float   # TRIMP/TSS-equivalent, drives CTL/ATL
  neuromuscular:     float   # heavy lifting, sprints, plyos, downhill running
  structural_lower:  float   # impact + loaded carries — the thing that gets injured
  structural_upper:  float
  metabolic_strain:  float   # glycolytic work — intervals, threshold, CrossFit-style
}
```

Each vector gets its own exponentially-weighted acute (7d) and chronic (42d)
average. Constraints are then expressible in one language across all three
disciplines:

- Don't let any vector's acute:chronic ratio exceed ~1.3
- Don't stack `neuromuscular` high the day before a key `aerobic_load` session
- Ramp `structural_lower` no more than 10%/week when building toward a hunt

**This is the core intellectual property of the app, and it is deterministic Go
code — not LLM output.** The model can't be trusted to do this arithmetic
consistently, and getting it wrong is an injury.

### Transfer: how non-specific work still counts

Fatigue vectors alone say what a session *costs*. They don't say what it *builds*,
and those are different questions. A 6-day elk hunt costs an enormous amount of
`structural_lower` and `aerobic_load` — but what does it contribute toward a
June triathlon?

Not nothing, and not full credit. So every session also carries a **fitness
contribution**, mapped through a transfer matrix onto the disciplines you
actually care about:

```
session vectors ──[transfer matrix]──> discipline fitness
                                        { swim, bike, run, ruck, strength }
```

The transfer coefficient depends on the session's *physiological character*, not
its label. A few representative values:

| Session | → run | → bike | → swim | → ruck | Why |
|---|---|---|---|---|---|
| Zone 2 run | 1.00 | 0.55 | 0.15 | 0.65 | Central adaptations transfer broadly; peripheral ones don't |
| Zone 2 ruck, 45lb | 0.60 | 0.40 | 0.10 | 1.00 | Same aerobic base, different gait mechanics and cadence |
| 6-day hunt | 0.45 | 0.35 | 0.05 | 0.95 | Huge volume, very low intensity, high structural cost |
| Heavy squat | 0.20 | 0.25 | 0.05 | 0.45 | Force production, tendon stiffness, no aerobic stimulus |
| Threshold bike | 0.45 | 1.00 | 0.20 | 0.35 | Shared central adaptation at high intensity |
| Swim | 0.10 | 0.15 | 1.00 | 0.05 | Famously non-transferring |

A walk (a watch's "walking", as against "hiking" or "rucking") adds a little to the
load, about a third of a hike's aerobic cost and less on the legs, and is not
training: it is left out of training hours and specificity, and never stands in for
a planned session.

The principle underneath the numbers: **central adaptations** (cardiac output,
plasma volume, mitochondrial density, capillarization) transfer well between
modalities. **Peripheral adaptations** (sport-specific muscle recruitment, gait
economy, tendon stiffness in a particular position, technique) barely transfer at
all. Zone 2 work of any kind builds the central engine; only running builds
running economy.

**What this changes in practice:**

- A hunt isn't a 6-day hole in your triathlon training. It's a large aerobic block
  with substantial run/bike carryover and a heavy structural cost that must be
  repaid afterward. The planner treats the return week as recovery, not as
  "catching up on missed sessions."
- Rucking during tri build isn't wasted. It's Zone 2 volume at 0.60 run-transfer
  with a lower impact cost than the equivalent run — sometimes the *better* choice
  when `structural_lower` is already elevated.
- The evaluator can honestly say "you're 8 weeks from your A-race and your run
  fitness is behind, but your aerobic base is ahead of schedule because of the
  hunt block" rather than just flagging missed sessions.

**Decay differs by discipline too.** Swim technique degrades fast (~2 weeks),
aerobic base slowly (~6 weeks), and maximal strength slowest (~8+ weeks). Each
discipline's fitness score decays at its own rate, so an off-season block of
lifting and rucking shows up correctly: strength up, aerobic base maintained,
swim needing rebuilding.

The matrix lives in Go as tunable configuration, not hardcoded. Starting values
come from the endurance-science literature; you adjust them as you see what
actually correlates with your own race performance. **The transfer values are
opinions, and the code should treat them as such** — they're the piece most worth
revisiting after a season of real data.

### Event readiness and predicted finish times

Every event carries a **readiness score** (0-100) and a **predicted finish time**,
both computed from the current data whenever a page asks for them, so a synced
workout or a new target shows at once. For most events that's one score and one time. For a
triathlon it's per-discipline *and* overall, because those genuinely differ — you
can be 90% ready on the bike and 60% on the run, and the aggregate hides exactly
the thing you'd want to act on.

**Readiness answers "am I on track?"**, and it's relative to *your target*, not to
some absolute standard. Being 70% ready for an aggressive target and 95% ready for
a conservative one are different situations, and both are worth knowing.

#### Structure

```jsonc
{
  "event_id": 12, "name": "Boulder 70.3", "date": "2027-06-13",
  "days_out": 281,
  "overall": {
    "readiness": 62,
    "target": "5:45:00", "predicted": "6:04:30", "delta_pct": +5.7,
    "confidence": [ "5:52:00", "6:19:00" ],     // 80% interval
    "trajectory": "on_track"                     // on_track|ahead|behind|at_risk
  },
  "disciplines": {
    "swim": { "readiness": 48, "target": "0:34:00", "predicted": "0:38:10",
              "limiter": "volume", "note": "1.2 swims/wk vs 2.5 needed" },
    "bike": { "readiness": 71, "target": "3:05:00", "predicted": "3:09:40",
              "limiter": null },
    "run":  { "readiness": 66, "target": "1:58:00", "predicted": "2:07:20",
              "limiter": "durability", "note": "no run >90min in 6wk" }
  },
  "biggest_lever": "swim"
}
```

#### How readiness is computed

Four components, each 0-1, combined per-discipline:

```
readiness = 0.40 · fitness_ratio      // current vs required discipline fitness
          + 0.25 · specificity        // have you done the actual event demands?
          + 0.20 · trajectory         // is the trend arriving in time?
          + 0.15 · freshness          // TSB projected to race day
```

- **fitness_ratio** — current `discipline_fitness` against the level the event
  asks for (below). Clamped at 1.0; being fitter than needed doesn't score above 100.
- **specificity** — how much of the last eight weeks' sessions were in the
  discipline; a quarter of them counts in full.
- **trajectory** — carry the last six weeks' trend per discipline to race day,
  levelling off at the rate that discipline's fitness changes, because the same
  training holds a level rather than adding to it for ever. This is
  what distinguishes "behind but climbing fast" from "behind and flat," which
  matters far more than the current number when you're 6 months out.
- **freshness** — projected TSB on race day given the planned taper. Near 100 when
  the plan has you arriving rested; drops if the plan is still ramping into the
  event.

**What an event asks for** (`required.go`) comes in two parts:

1. *The distance* sets a training week: about 4 hours of running for a half
   marathon, 6 for a marathon, 9 for 100 km, growing much more slowly than the
   distance does. Every 100 m climbed on foot counts as another kilometre. A
   triathlon has a week for each leg, with less running than the same race alone.
   The load model turns that week into the fitness it would hold, transfer
   between sports included, so "required" and "current" are in the same units.
2. *The target* scales it by its gap to the predicted time: each 1% faster than
   today's prediction asks for 7% more, from 0.7 to 1.75 times. A leg without its
   own target uses the finish time's gap. With no target, or nothing to predict
   from, the distance stands alone.

The predicted time never depends on the target. Its own allowance for low
fitness uses fixed levels per kind of event (`timeFitness`), except that a run
over 45 km uses what its distance asks for when that is more.

A **hunt** asks for 3.5 hours of rucking and 1.5 of lifting a week, scored 70/30.
A **strength event** is scored on its goal lifts (`goal_lifts.go`): fitness_ratio
is the latest max against the goal, where half the goal counts as nothing and
all of it as 1, averaged over the lifts. Trajectory is the same for the max
projected to the day, at the benchmarks' rate for the athlete's experience,
scaled down when they lift less than about three times a week and never more than
25%. The weakest lift sets the ahead/behind label. A lift with no max is left
out; with no goal lifts, only the amount of lifting is scored.

These hours, the 7% and the 25% are opinions, like the constants above.

Overall readiness for multi-discipline events is **not** a simple average — it's
weighted by each discipline's share of predicted finish time, then penalized for
imbalance:

```
overall = Σ(readiness_d · time_share_d) · (1 - 0.25·spread)
```

where `spread` is the normalized gap between best and worst discipline. A 70.3 is
~10% swim / 52% bike / 38% run by time, so weak bike fitness hurts more than a weak
swim — but a *badly imbalanced* athlete gets penalized regardless, because in
practice the weakest discipline tends to wreck the ones that follow it.

#### How finish times are predicted

**Running:** the [Riegel formula](https://fitmetriclab.com/blog/riegel-formula-race-prediction/)
`T₂ = T₁ · (D₂/D₁)^1.06`, fitted against your own recent race and hard-effort
efforts rather than the generic exponent. Riegel is well-calibrated up to the half
marathon and [underestimates the marathon](https://www.ncbi.nlm.nih.gov/pmc/articles/PMC5000509/),
so the exponent is fitted per-athlete when there's enough data (≥3 efforts across
distances) and falls back to 1.06 when there isn't. Calculators of this kind are
[~80% accurate](https://runnersconnect.net/race-calculators/) — which is why a
confidence interval is shown rather than a single number pretending at precision.

Beyond the marathon the exponent is **1.34**. Riegel's was fitted to efforts
under four hours, and carried on to 100 km it promised a 1:42 half marathoner
8:51. [591 amateurs](https://doi.org/10.1371/journal.pone.0279662) who raced
both in one year averaged 3:52 for the marathon and 12:17 for 100 km, which is
where 1.34 comes from. It applies only to the part of the distance beyond the
marathon (or beyond the reference run, if that was longer), so shorter
predictions don't move, and a personal exponent doesn't replace it: trials up to
the marathon say nothing about hour ten.

For a run over 45 km:

- Every 100 m of saved climb counts as another kilometre, as it does in the
  training an event asks for. That is the ITRA's effort-kilometre;
  [fell-race records](https://doi.org/10.1080/02640410600874906) put it nearer
  800 m. With no climb saved, none is assumed and the note says so.
- The range widens with distance, to 18% faster and 25% slower at 100 km. The
  study's standard error was 14%, so 80% of runners fall within about 18%.
- The allowance for low fitness is measured against what the distance asks for,
  when that is more than the level used for shorter runs.

What is judgement here: using one exponent from 42 to 100 km, when the study only
measured the two ends (50 km is the least certain); the 45 km line; the extra room
on the slow side; and keeping the same fitness allowance (18% at most) as for
shorter races. The study's runners were average entrants on road courses with
their own hills, so someone fully trained for 100 km may beat the prediction.
Shorter runs still ignore climb.

**Cycling:** critical-power model. Predicted sustainable power for the event
duration from your power-duration curve, then solved against the course
(distance, elevation, estimated CdA and rolling resistance) for time.

**Swimming:** CSS pace with a distance-degradation factor and an open-water penalty
(~3-6% depending on wetsuit, conditions, and sighting).

**Triathlon overall:** the three legs plus transitions, with a **run-off-bike
fatigue multiplier** (~1.04-1.12 depending on bike intensity relative to threshold
and your brick-run history). The run leg is never predicted as a standalone run —
that's the single most common way these estimates go wrong.

**The model's review.** After the weekly assessment a model may adjust each
prediction by up to 8% and each score by up to 15 points, with its reasons. The
review is saved with what it judged and applied for two weeks, or until the
date, course, a target or a goal lift changes, a predicted time moves by more
than 3%, or a score by more than 8 points.

**Non-endurance events** (a hunt, a strength target) get a single readiness score
with no time prediction; `target_time` is simply null.

#### Altitude

Set per-event by the user when adding it, and adjusted against **the altitude they
live at** — which matters as much as the event's altitude and is the part most
tools get wrong.

`users.home_altitude_m` is set once in profile. Each event carries
`altitude_m` and optional `arrive_days_before`.

Two separate effects:

**1. Performance decrement.** Endurance performance declines roughly
[1-2% per 1,000 ft](https://blog.teambuildr.com/a-coachs-guide-to-training-and-competing-at-high-altitude)
above ~5,000 ft — but the reference point is your *residence* altitude, not sea
level. Someone living at 5,400 ft in Denver is already substantially adapted to a
7,000 ft event; someone flying in from sea level is not.

```
relative_gain = event_altitude - home_altitude
decrement_pct = k · max(0, relative_gain_ft - threshold) / 1000
              · (1 - acclimatization_fraction)
```

The threshold is itself a function of home altitude — living high raises the
altitude at which decrements begin.

**2. Acclimatization credit.** Days spent at or near event altitude before the
event recover part of the decrement. The literature suggests
[~6 days as a practical minimum](https://nolimitsendurance.com/altitude-acclimation-for-endurance-athletes/)
and [~14 days for moderate-to-high altitude](https://www.ncbi.nlm.nih.gov/pmc/articles/PMC9130592/),
with full chronic adaptation nearer 3 weeks. Modeled as a saturating curve —
steep early gains, diminishing after ~2 weeks.

**One counterintuitive case worth encoding**, and the reason home altitude belongs
in the model at all: research found that living
[300-1,000 m *higher* than the competition altitude](https://journals.physiology.org/doi/full/10.1152/japplphysiol.00909.2015)
produced significantly worse acute performance, needing up to 19 days to resolve.
Descending isn't automatically free. The model flags this rather than silently
assuming a lower event is easier.

For **hunts**, altitude affects readiness rather than a finish time: a 9,000 ft
elk hunt for someone living at 5,400 ft implies both more aerobic reserve and,
ideally, arriving a few days early. The planner can then recommend arrival timing
as part of hunt prep — which is genuinely actionable and not something you'd get
from a generic training app.

**Caveat worth stating plainly:** individual altitude response varies a great deal,
more than most training variables. These are population averages. The model tracks
your *own* performance at altitude when it has the data (a hunt or race with HR
and pace at known elevation) and shifts toward your measured response over the
defaults.

#### Targets

You set them, per discipline where applicable. The app doesn't invent goals — but
it does flag when a target looks inconsistent with your history (a 30-minute
marathon PR improvement over 8 weeks), and offers a "what would be realistic?"
computation from your current trajectory. The number stays yours.

**Targets are versioned.** Revising a target mid-block is normal and interesting —
it's how you'd later see that you were chasing something unrealistic, or that you
sandbagged.

#### What it's actually for

`biggest_lever` — the discipline where a marginal training hour buys the most
predicted-time improvement — is shown on the dashboard and goes to the replan
chat, so "your swim is the constraint" can shape a requested change. How the
weeks divide between goals is decided by the goal timeline (below), not by
readiness.

#### On the dashboard, in words

The home page leads with what the numbers mean (`dashboard_story.go`,
`dashboard_plan.go`); the charts are one tap below. Each card has one tone, and the page colours by it.
The cut-offs are judgement, not measurements:

- **This week:** of the sessions due so far, 75% done is mostly on track, and
  under 50% is well behind. Sessions still to come don't count against it.
- **Following the plan:** the same shares over the last four finished weeks,
  once two had a plan. 90% of the planned time on other sessions is told apart
  from too little training.
- **How hard you're pushing:** ACWR as a percentage above or below usual. Up to
  15% over is usual, 30% over is too much, 20% under is light.
- **The plan timeline** shows each week's planned hours by phase, with hours
  trained over them. Walks and lift-served snowboarding are not training hours. Events after its last week are listed beside it. Weeks gone by use what was really planned that week when
  it is known, and the block's hours otherwise.
- **Your body** shows each number as its distance from your own average, which
  is always the middle of the bar. Fitness (CTL, aerobic) is against its average
  over the last 6 months, and 5% in 4 weeks counts as a trend. Freshness is TSB as a share of CTL: under -30% is very tired, -30% to
  -10% is tired from good work, up to +5% balanced, over +25% very rested.
  HRV and sleep are 7-day averages against your own normal; sleep under 7 h is
  short for anyone.
- **Goals with a time** are judged by tests (`dashboard_tests.go`): FTP for the
  bike, CSS for the swim, 30-minute threshold pace for the run. Each leg's goal
  time is worked back, through the prediction that turns a test into a time, to
  the result it needs with the endurance in place. A goal set only for the whole
  race asks the same share of each leg. Where the result will likely be on the
  day is the typical rate of gain (`benchmarkRate`, by experience, three weeks in
  four), moved towards the athlete's own as tests at least 3 weeks apart add up,
  and never more than 12%. The next test's target is on a straight line from the
  last result to the need two weeks before the race. Within 1% counts as there.
  Falling short is only a warning within 12 weeks. A goal whose tests are all
  fast enough but whose finish time is not is short of endurance.
- **The rough finish time** of a goal with a test in every leg is each test as
  expected on the day, slowed for the fitness the plan's hours leave missing, the
  way today's prediction is (`outlookFor`).
- **What you can do** (`goal_plan.go`) offers tests in the unwritten weeks of the
  current plan, and goal times that match that finish: the same total shared out
  by what each sport can do when that is enough, and a later one when it isn't.
  One the athlete dismisses stays away, even as the time it offers moves, until
  they change the event's goal times, date or course.
- **For a goal with a leg untested** (`dashboard_goals.go`), the finish time carries fitness per sport on
  to the day twice: with the training
  of the last 6 weeks kept up, and with the plan's weekly hours split by sport
  as the season outline splits them. It becomes a time by the same rule
  that turns a goal into training, 7% more training for 1% faster, starting from
  today's prediction. Fitness is held for 21 days so that a taper doesn't read as
  getting slower, and the plan's last four weeks are carried on for up to 8 more.
  All of this is judgement, and the plan line assumes every session is
  done. No sport is projected to improve by more than 6%. It decides the verdict
  only when a goal has no tests. Hours a week are
  the average over 6 weeks, and the plan's best 4 weeks before the event.
- **Recovery** is one line on today's card. One night counts as poor under 6 h
  or 1.5 h below usual, or with HRV 15% below usual; a week does at 45 min or
  10% below.

### Power on a bike without a power meter

`bike_power.go` works out a ride's average power when nothing measured it, each
time it is read. It is never stored as a measurement.

- **On a trainer with a fixed magnetic brake**, watts rise in a straight line with
  wheel speed, one line for each lever position. The lines are read off the
  maker's chart, and one known speed and power sets their height. Such charts can
  be 50 W or more from a power meter, so what matters is that the known point
  comes from the same source as the FTP: then rides, laps and zones agree with
  each other, whatever the true number. The usual level counts from the day it
  is set, and a change leaves older rides as they were. A ride from before that
  has no watts until the athlete says which level it was on.
- **Outdoors** it is the race prediction (`PredictBike`) run backwards, from
  average speed, climbing and weight, plus 3% lost in the chain. Wind, drafting
  and stops are not in it, and nothing is given back for descents, so a hilly
  ride reads high. It is rounded to 5 W and never used to judge a repeat.
- **While riding**, a session's watts are also shown as a speed at the usual
  level, and for the road as a heart rate: 69–83% of threshold heart rate for
  endurance, 84–94% for tempo and 95–105% for threshold. Efforts above that go by
  feel, as the heart lags behind them.

A ride outdoors gets more room before it differs from the plan, for lights and
traffic: a repeat may be 25% or 45 s out in length (10% or 10 s otherwise) and 10%
out in power (3%), and a whole ride 40% out in load (25%) or 25% in distance
(15%). All of these are judgement.

### Goal phases

Goals change through the year, so the plan is driven by a **goal timeline**
computed from dates and priorities (`timeline.go`): every current event and goal
gets a phase (prep, build, peak, taper, or ongoing for a goal with no date)
and a share of each week. A
block runs from now to the date that matters most, building toward each event
on the way, tapering into it and recovering after. The design is in
[multi-goal-planning.md](multi-goal-planning.md).

A race's own share of the week is split between its legs by its kind
(`eventMix`), and its goal times then move some of that (`leanMix`). A leg whose
test is expected to fall short on the day gets 4% more weight for each 1% it is
short, up to 60% more. A leg that is already fast enough, and has the fitness the
distance asks for, keeps 60% of its weight. Strength and the other goals keep
what they had. The split follows new tests, so it eases off as the gap closes; it
applies to weeks not written yet. A new block also gets a test every 4 weeks or
so, until 2 weeks before the race, in each sport that is short. The 4%, 60% and
60% are judgement.

### Nutrition targets

`internal/nutrition/targets.go`, worked out for each day when it is read.

- **Energy** = what the day burns + the weight goal. How the first is known
  (`internal/energy.go`), best first:
  1. A finished day: Garmin's total for it. Not if the watch counted nothing
     active, or gave less than 85% of a day's resting energy, which is a day not
     worn or not synced to its end.
  2. Today: what days usually burn apart from training, + today's training. Usual
     is the median of Garmin's measured days in the last 14, less their training,
     and takes at least 4 of them. Once a full day's rest + what Garmin has counted
     as active so far + training still planned comes to more, that is used, so the
     target rises on an active day and doesn't fall.
  3. Without those: resting (Mifflin-St Jeor) × 1.3 for a day of sitting, 1.45 on
     the feet, 1.65 for physical work, + the day's training.

  The latest weigh-in is used when there is one. A watch's figure is itself an
  estimate, and often some hundred kcal off; the scale has the last word.
- **Training** is what was recorded, plus what is still planned, at a cost per kg
  and hour by sport and effort (from the Compendium of Physical Activities,
  rounded). Planned and done use the same figures, so doing the plan does not
  move the target.
- **Weight goal**: 7,700 kcal a kg. Loss is held to 0.7% of body weight a week, and
  the target never goes below resting + training.
- **Protein** 1.6 g/kg, 2.0 while losing. **Carbohydrate** from 3 g/kg on a rest
  day to 8 at four hours, moderate minutes counting 1.25 and hard ones 1.5.
  **Fat** is the rest, at least 0.7 g/kg if it fits and at most 35% of energy.
- **Vitamins and minerals**: the US Dietary Reference Intakes by age and sex, for
  adults who are not pregnant or breastfeeding.
- An athlete's own figure replaces any of these; carbohydrate takes up the
  difference unless it was set too.

The protein and carbohydrate ranges follow the 2016 joint position of the Academy
of Nutrition and Dietetics, Dietitians of Canada and the ACSM. The daily-life
multipliers, the 1.25 and 1.5, the four hours, the 85% and the 4 of 14 days are
judgement.

---

---

## 3. AI design: four paths, most adjustments free

### The shift-work problem

One user is a nurse working unpredictable 12-hour day and night shifts. Schedule
churn is the *normal* case here, not an exception — expect several plan
disruptions per week, sometimes with a day's notice.

The naive response is "make replanning cheap by using a cheaper model." That's the
wrong lever, and so is "just move the session." **Sequence matters as much as
volume** — a plan is an ordered sequence of stimuli, not a bag of sessions to be
poured into whatever gaps exist.

### Why moving sessions is not always the answer

Training weeks encode ordering that carries real physiological meaning:

- A hard interval session needs 48h of recovery before the next quality session.
  Shoving Tuesday's intervals to Wednesday can put them a day before Thursday's
  long run — technically inside the weekly volume cap, but a worse week.
- Long runs work best on a day preceded by an easy or rest day.
- Heavy lower-body lifting before a key run session compromises the run; after it
  is fine.
- Two consecutive rest days mid-week usually means the week's stimulus is now
  back-loaded into a 4-day block, which raises acute load even though the weekly
  total is unchanged.

So the solver isn't just packing a calendar — it's preserving **sequence
constraints**, and it must be able to say *"I can't do this well"* rather than
silently producing a legal-but-bad week. That refusal is the escalation signal.

### Filling a strength session

The sets are laid out to take the time the session says (`strengthLayout` in
`sets.go`), by an estimate of 3 s a rep, twice that for each side, and the rests
(`blockSeconds`). Against workouts logged on the phone, 22 sets that took 45
minutes come out at 46. A heavy day is its lift, a second lift when there is
room, then pairs of accessories: push and pull, legs and core, arms and
hamstrings or lower back. Other days are rounds of legs, push and pull, then
the last two pairs. Each gets two to four rounds, or five from 50 minutes,
whatever fits. A full-body day over 65 minutes stops at that.

How the last two rated workouts felt changes the next (`liftingEffort`). Both too
easy: one rep nearer failure, a little over the time, and from 55 minutes one more
set of the main lift. Both too hard: one rep further from failure, one main set
fewer, and it ends early. Recovery and taper weeks ignore
it. Two ratings and four weeks are judgement, not measurements.

### Lifting for a max

Strength is usually 15 to 25% of a week, and by default a week has one heavy day,
if it holds at least 100 minutes of lifting. That keeps strength; it does not
raise three lifts. When lifting is for getting stronger (`strength_style: max`),
an ordinary week has **two heavy days** instead (`lifting_days.go`):

- Each is at least 45 minutes: a warm-up, up to five hard sets with three minutes'
  rest, three lighter sets of a second lift, and accessories. In a short week they shrink to 30 before one is dropped.
- The time comes from easy endurance sessions, longest first, down to 45 minutes
  for a ride and 30 for the rest. Key and long sessions and the week's hours stay
  as they were. Borrowing never takes lifting past a third of the week.
- The tested lifts take turns, two a week, so each of three has two heavy days
  every three weeks. A lift that a goal names gets one of the days every week.
  One that misses out is the second lift on a day for the other half of the body
  and leads the week's full-body day, so no tested lift goes a week without.
- The athlete's fewest and most strength sessions a week come first. Sessions
  past the two are full-body work of about 30 minutes.
- Recovery and taper weeks, weeks that test a lift, and weeks with an event keep
  the ordinary rule.

Two days, 45 minutes and the third are judgement, not measurements.

**Before a max-lift event** (any lifting style, `max_days.go`) the two days before it
hold only easy sessions and no lifting. The event is that week's heavy day, so
there are at most two other lifting sessions and neither is heavy.

**Late in a week**, the athlete's "at least" counts only as far as the days left can
hold it: one session of a sport a day, and lifting with a day between. Two days
left hold one lifting session, whatever is still owed.

**Two independent axes, not one dial:**

| | Same sessions | Different sessions |
|---|---|---|
| **User-driven** | Manual drag-and-drop (always available) | User asks for a change in the Replan chat |
| **System-driven** | Auto-reflow (solver) | Weekly revision and next week's upkeep |

Manual control and changes on request are different rows of that table, and
both are first-class.

### The four paths

| Path | Trigger | Handler | Cost | Latency |
|---|---|---|---|---|
| **0 — Manual move** | User drags a session in the UI | Go validator only. Accepts the move, shows a live warning if it breaks a sequence rule or the envelope — but **never blocks**. | **$0** | instant |
| **1 — Auto-reflow** | Shift drop, single conflict | Go constraint solver. Same sessions, new times, best available sequence. Returns a *quality score* + warnings; suggests escalation below threshold. | **$0** | ~1ms |
| **2 — Change a week** | User asks, in the week dialog or the Replan chat: days off, more or less, add a test, swap a workout | The model reads the request into a small set of changes; Go makes them and fits the rest of the week round them; the model writes up the sessions that changed (`plan_chat.go`). | $0 locally | ~10-15s to read |
| **3 — Revise the block** | The Sunday assessment, a goal or event changed, or the user rebuilds the plan | The remaining weeks are laid out again by Go from the goal timeline (`season_block.go`); the weekly revision asks a model whether they should change, and the default is no (`revision.go`). | $0 locally | minutes, unattended |

**Path 0 never blocks you.** It's your plan. The UI shows what a move costs
("moves intervals to 24h before your long run") and offers a one-click "let the
solver fix the rest of the week," but you always get the final say.

**Path 1 scores and warns rather than refusing.** The solver evaluates every
candidate arrangement on sequence-rule satisfaction, spacing, and envelope
headroom, and returns the best one it found along with its score and any warnings.
When that score falls below threshold, it *suggests* escalation — "I can fit these
sessions in, but the sequence isn't great; want me to rethink the week?" — while
still handing you the arrangement. This is the mechanism that answers your concern
directly: **when rearranging genuinely isn't the right answer, the system says so
without taking the decision away from you.**

**Path 2 is a fixed pipeline, not an agent.** The model never edits the week: it
reads the message, Go decides what the week becomes, and the athlete agrees
before anything moves. A request is added and the week fitted round it; a
planned session is replaced only when the athlete says swap. Because Go made
the change, the reply can say truthfully what changed, and each step is one
model call that a local model answers in seconds. An agent with tools, as first
designed here, would need several calls a message and give the model room to
claim changes it did not make.

**Path 3 works on the rest of the block.** That's a different question from
"where does Tuesday go": given 9 weeks to the A-race, a week lost to overtime and
run fitness behind schedule, does the taper shorten, or do we accept a lower
peak? Go lays the weeks out from the dates; the model's part is judgment, and
`revision.go` validates what it returns. A week of low HRV, a load spike or
mostly missed sessions also brings next week's hours down by 15% before it is
written (`upkeep.go`). Sessions missed because the athlete was "Not motivated" do
not count toward that, nor as a sign that the plan is too big (`Compliance.Fit`).

In every path the model proposes and Go scores, with the same sequence rules
and validator. A week that is plainly off goes back to the model once with what
is wrong in numbers (`corrections.go`); what still breaks a rule is shown to
you as a warning, not silently discarded.

**Night-shift handling is a tier-1 concern, and it deserves real modeling.** A
night shift isn't just "busy 19:00–07:00" — it shifts the whole circadian picture.
Training immediately post-night-shift is low-quality and high-injury-risk; the
first sleep block after a night run is the real recovery window. The Go solver
encodes this directly as scheduling rules:

- A night shift (19:00-07:00) leaves the athlete unavailable from 18:00 to 08:00
  the next morning, so training on those days falls in the middle of the day;
  a day shift (07:00-19:00) leaves only the early morning
- No key session before 11:00 the morning a night shift ends
- No hard session on a 12-hour shift day, nothing of two hours or more, and no
  more than 150 minutes in all

These are exactly the rules you want deterministic and inspectable, not
re-derived probabilistically by a model on every call.

### Sequence rules

The solver's rule set is one list in `solver.go`, each rule a name, a severity,
a weight and a check, so it's inspectable and tunable in one place:

```go
type SequenceRule struct {
    Name     string
    Severity Severity  // mild | moderate | strong — warning loudness
    Weight   float64   // contribution to the quality score
    Check    func(sessions []PlannedSession, i int, ctx RuleContext) string
}
```

| Rule | Severity | Weight |
|---|---|---|
| ≥48h between quality sessions | strong | 1.0 |
| ≥24h between heavy lower lifting and the key run after it | strong | 0.9 |
| A long session (100 min+) not within 30h of a hard or 90-minute one | moderate | 0.8 |
| ≥72h between max-effort strength sessions | strong | 0.9 |
| No key session before 11:00 after a night shift | strong | 1.0 |
| No hard session on a 12-hour shift day | strong | 1.1 |
| Nothing of 2 hours or more on a shift day | moderate | 0.9 |
| No more than 150 minutes on a shift day | mild | 0.6 |
| Two sessions in the same slot | strong | 1.2 |
| No two clear days mid-week | mild | 0.5 |

**No rule is hard.** Every rule is advisory: violations reduce the quality score
and surface as warnings, but nothing is ever refused or blocked. Severity controls
how loudly the UI complains and how strongly the solver avoids it — not whether an
arrangement is permitted.

This applies across all four paths:

- **Path 0** shows the warning and accepts the move.
- **Path 1** prefers high-scoring arrangements, and escalates when the best it can
  find scores poorly — escalation means *"a model should look at this"*, not
  *"rejected"*. If escalation isn't wanted, the low-scoring arrangement is still
  returned, with its warnings attached.
- **Paths 2/3**: Go lays out the week and fits changes with the same rules in its
  cost, so the model is not asked to weigh them. Whatever comes out is scored the
  same way rather than rejected.

**Load is handled before the week is written, not by refusing it.** Go sets each
week's hours from the block, and a load spike (acute:chronic above its limit),
a week of low HRV or mostly missed sessions brings next week's hours down by 15%
(`upkeep.go`). When the athlete set the plan's peak, that waits for their
approval. You can always decide to do something the system thinks is a bad
idea; it just won't let that happen by accident.

### Models

Which model answers each route is set in the app (Admin > AI), with an optional
backup provider per route; the defaults and the reasons for them are in
[architecture.md](architecture.md#ai). Everything runs on a local model by
default, at no cost, and a cloud model runs only where an admin picks one. The
planner service speaks to Anthropic, Google, an OpenAI-compatible server or
Ollama, holds no keys or settings of its own, and returns schema-valid JSON
(structured outputs) for Go to validate.

**Benchmark rather than trust a price table.** `api-go/cmd/planner-eval` runs
recorded scenarios and real replan conversations against any provider and scores
the answers in Go ([eval/README.md](../eval/README.md)). That, not a model's
reputation, decides which model a route uses.

### What the model is given

Go does the analysis and hands the model a pre-digested brief; the model never
sees raw activity rows and never computes a training metric. The brief carries
the athlete's zones and maxes, the week's phase, hours and sports split,
training windows and shifts, recent weeks planned against done, goals and their
phases, this week's tests, and the athlete's own preferences and notes. It also
carries how their last few events went, in their words, with a race's target and
result (`event_review.go`): the app asks once an event is over.
Only the rules that apply to this athlete are sent
(`service-planner/app/prompts.py`).

In the split planner (the default) Go fixes each session's day, start, sport,
length and intensity, and the model picks from a menu of workouts and writes the
words. With `PLANNER_MODE=full` the model writes whole weeks and Go checks
them. Either way the model is a *scheduler working within constraints*, not the
authority on training load, and you remain the authority over both.

---

---

## 4. Garmin ingest

`service-garmin`, Python, using `garminconnect` (which uses `garth` underneath
for Garmin's token exchange and persists tokens, so nobody logs in nightly).

**What it pulls:** activities with their detail, and daily sleep, HRV, resting
HR, stress, Body Battery and weight; hydration both ways. Withings weight comes
in through the same service.

**Failure mode to design for:** this is an unofficial API. It *will* break. So:

- Ingest is idempotent and incremental (one row per user and Garmin activity id)
- A failed sync shows in the app's Garmin status, rather than silently serving
  stale data
- File import (`.fit`, a CSV, or a full export `.zip`) is the manual fallback
- Field names come from live responses, and the tests use captured payloads

**Scheduling:** the API's own scheduler syncs daily at 04:00 local time and
polls hourly through the day, plus a manual "sync now" button.

**Sign-in:** each athlete connects their own Garmin account from the app
(MFA codes included). The password is exchanged for a token bundle and never
stored; the token lives on a volume, one directory per user.

**Initial backfill: 3 years.** It runs in the background in the Garmin service,
started from the app — Garmin rate-limits aggressively, so it paces itself
(one request every two seconds, backing off on 429) and buffers as it goes, so a
failure late in a long pull loses nothing already fetched. Expect a few hours
per user. Three years is well beyond what CTL needs, but it gives the
per-discipline fitness model real seasonal structure to work with, makes the
Riegel exponent fit meaningful, and costs nothing but patience once.

### Strength data: Garmin first, user-editable

Garmin populates `strength_sets` on ingest — it does detect sets, reps, and rest
periods reasonably well, though exercise identification and weights are often
wrong or missing.

The editing model:

- Every set row is editable and deletable in the UI
- `garmin_original` retains what Garmin reported, so a re-sync never silently
  reverts your correction, and the UI can show "Garmin said 8 reps, you said 10"
- `deleted` is a **soft** delete — a re-sync must not resurrect a set you removed
- Manual set entry for lifts Garmin missed entirely
- `source` distinguishes `garmin` / `user` / `plan` so the evaluator knows how much
  it can trust the numbers

**Logging from the plan.** Since you'll usually be following a planned strength
session, it is logged on the phone with the planned exercises, sets and weights
already filled in, and you change only what differed. That turns logging from
data entry into confirmation, which is the difference between doing it and not.
The finished log joins the watch's recording of the same workout, and its sets
win over Garmin's ([architecture.md](architecture.md#logging-a-workout-on-the-phone)).

### Laps against planned sets

Opening an activity linked to a session with a main set compares its laps with
the repeats (`internal/laps.go`). A lap is a repeat when it is within 10% of
its length (or 10 s, for timed ones) and was harder than the activity's
average, unless a workout on the watch says which laps were work. Repeats are
placed in order, as many as fit, on the hardest laps. A repeat is on target
within 1.5% of the pace range or 3% of the power range, since GPS and power
meters are no better over a few minutes. Swum repeats with a short rest often
run together, so a lap as long as several counts as that many, unless it is the
planned warm-up or cool-down or more than 8% slower than the target. It is on
target if it is with or without the planned rest in its time, since the lap
does not say whether the rest was taken. These margins are judgement, not
measured.

The watch may also lap by itself every mile or kilometre inside a repeat. Those
laps are exact to a few metres, so such laps in a row and the one after them
count as one, judged as a whole: three miles and the rest of a 30 min run are
one 30 min lap. The steady part of an easy session is compared the same way,
within 25% of its length.

When no lap shows a repeat, the activity's recording is searched instead
(`internal/recording.go`), for runs, rucks, hikes and rides. A repeat is a
stretch within 10% of its length whose pace (or power, or a trainer's speed) is
at least 8% above both the easy time beside it and the easy part of the whole
activity. Heart rate is shown and not searched, as it trails the effort. An easy
run has no such edge, so its steady part is taken by the clock from the planned
minutes, and the page says so. Climbs, swims, and road rides without a power
meter are not searched. These margins are judgement too.

"Calibrate and save" after a treadmill run corrects the run's distance but not
its laps or recording, so those are scaled by the same amount before their pace
is judged. This takes the watch to have been out by as much all the way through.

The session's card says how it went in a line, such as "3 of 5 repeats on
target, 2 slower". It is a remark: the session's status, compliance and the
planner do not go by it.

### Linking activities to planned sessions

This is what makes evaluation meaningful — without it, "compliance" is just a
session count. Matching runs automatically on ingest, with a confidence score:

```
score = 0.40 · sport_match          // exact, or transfer-compatible (ruck≈run)
      + 0.25 · time_proximity       // by local day first, then hour (below)
      + 0.20 · volume_ratio         // min(a,p)/max(a,p) of distance or duration
      + 0.15 · load_ratio           // actual vs planned aerobic_load
```

**Time proximity is decided by the day, refined by the hour.** Same local day
scores 0.6 + 0.4 · gaussian(σ = 3h around the planned start); one day away
0.35; two days 0.1; further, 0. Athletes move sessions within a day all the
time, and a pure hour-gaussian scored an afternoon run against a morning plan
as no match on time — enough to keep same-day, same-sport, same-length pairs
under the auto-link threshold. The planned start is wall-clock in the
athlete's zone (`time.Local`), never UTC.

**Volume is distance when the session is prescribed by distance** — a planned
session with a `distance_m`, of the same sport as the activity, where the
activity recorded a distance. Elapsed time includes rest at the wall and jog
recoveries, so a 2,000 m swim with long rests is still the swim that was
planned. Easy runs and easy rides are always compared on duration, even if a
distance is set: they are held to a heart-rate ceiling, and covering less
ground under it is the session done right. Strength, and anything recorded
without a distance, also fall back to duration.

- **≥ 0.75** → auto-link, `link_source = auto`
- **0.45 – 0.75** → suggest in UI, one tap to confirm
- **< 0.45** → leave unlinked, show as unplanned activity

At most one activity links to a planned session and vice versa; ties resolve by
highest score. A user link (`link_source = user`) is authoritative and never
overwritten by the matcher.

**Unlinked activities still count.** They contribute cost vectors and fitness via
the transfer matrix — an unplanned Saturday ruck builds real fitness and carries
real cost. They're simply reported separately from plan compliance, and the weekly
assessment sees both.

The evaluator uses linkage to distinguish cases that look identical in a session
count but mean opposite things: *missed* (planned, nothing linked), *modified*
(linked but distance differs >15% for a distance-prescribed session, or load
differs >25% otherwise), *substituted* (different sport, transfer-credited),
and *extra* (unplanned activity).

---
