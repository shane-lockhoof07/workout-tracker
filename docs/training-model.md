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

Four loops, running at different cadences:

| Loop | Cadence | What happens |
|---|---|---|
| **Ingest** | Nightly (+ on demand) | Pull Garmin activities, sleep, HRV, Body Battery, training status. Pull Google Calendar and shift schedule. Link activities to planned sessions. |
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
both recomputed nightly. For most events that's one score and one time. For a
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

- **fitness_ratio** — current `discipline_fitness` against the level the target
  time implies. Clamped at 1.0; being fitter than needed doesn't score above 100.
- **specificity** — have you done sessions resembling the event? Long-course
  triathlon needs long rides and brick runs; a hunt needs loaded vertical at
  duration. Scored as coverage of a per-event-type session profile.
- **trajectory** — extrapolate current per-discipline trend to race day. This is
  what distinguishes "behind but climbing fast" from "behind and flat," which
  matters far more than the current number when you're 6 months out.
- **freshness** — projected TSB on race day given the planned taper. Near 100 when
  the plan has you arriving rested; drops if the plan is still ramping into the
  event.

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

**Cycling:** critical-power model. Predicted sustainable power for the event
duration from your power-duration curve, then solved against the course
(distance, elevation, estimated CdA and rolling resistance) for time.

**Swimming:** CSS pace with a distance-degradation factor and an open-water penalty
(~3-6% depending on wetsuit, conditions, and sighting).

**Triathlon overall:** the three legs plus transitions, with a **run-off-bike
fatigue multiplier** (~1.04-1.12 depending on bike intensity relative to threshold
and your brick-run history). The run leg is never predicted as a standalone run —
that's the single most common way these estimates go wrong.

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

Readiness feeds the planner, not just the dashboard. `biggest_lever` — the
discipline where a marginal training hour buys the most predicted-time improvement
— goes into the path-3 brief. It's what turns "here's a balanced week" into "your
swim is the constraint; here's a week that fixes it."

### Goal phases

Goals change through the year, so the plan is driven by a **phase timeline**:

```
2026-09 ── 2026-11   Hunt prep      (structural_lower ramp, rucking, Z2 base)
2026-11 ── 2027-01   Off / recovery (maintain, rebuild strength)
2027-01 ── 2027-06   Tri build      (aerobic ramp, strength → maintenance)
2027-06             ── A-race
```

Each phase declares which vectors are ramping, which are maintenance, and which
are deliberately suppressed. The planner never plans outside the current phase's
envelope.

---

---

## 3. AI design: three tiers, most adjustments free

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

**Two independent axes, not one dial:**

| | Same sessions | Different sessions |
|---|---|---|
| **User-driven** | Manual drag-and-drop (always available) | User asks for a replan |
| **System-driven** | Auto-reflow (solver) | Agentic replan |

You asked for both manual control and agentic replanning on demand. Those are
different rows of that table, and both are first-class.

### The four paths

| Path | Trigger | Handler | Cost | Latency |
|---|---|---|---|---|
| **0 — Manual move** | User drags a session in the UI | Go validator only. Accepts the move, shows a live warning if it breaks a sequence rule or the envelope — but **never blocks**. | **$0** | instant |
| **1 — Auto-reflow** | Shift drop, single conflict | Go constraint solver. Same sessions, new times, best available sequence. Returns a *quality score* + warnings; suggests escalation below threshold. | **$0** | ~1ms |
| **2 — Adjust** | Reflow scored poorly, 1-2 sessions missed, minor illness | Cheap model, modifying the existing week within the envelope. | ~$0.005 | ~3s |
| **3 — Agentic replan** | User asks, or: multi-day disruption, 3+ missed sessions, block of shifts changed, returning from a hunt | Strong model + tools. Re-derives the *remaining phase*, not just the week. | ~$0.15 | ~40s |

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

**Path 3 is agentic and phase-scoped.** This is the important one for missed-block
scenarios. Rather than patching one week, it gets tools (`get_load_state`,
`get_discipline_fitness`, `get_remaining_phase`, `simulate_plan`) and reasons about
the rest of the training block: given 9 weeks to the A-race, a week lost to
mandatory overtime, and run fitness now behind schedule — does the phase boundary
move? Does the taper shorten? Do we accept a lower peak?

That's a genuinely different question from "where does Tuesday go," and it's worth
both the tokens and the tool-use loop. **It's invocable from a button any time**,
not only on system triggers — a user who knows their next three weeks are wrecked
shouldn't have to wait for the system to notice.

Critically, path 3 calls `simulate_plan`, which runs the *same Go envelope and
sequence scorer*. The model proposes; Go scores. A plan that exceeds an envelope
limit is returned to the model with the violation quoted (up to two retries);
sequence-rule violations come back as warnings the model can weigh or accept.
Anything that still exceeds an envelope limit after retries is surfaced to you
with the violation named, not silently discarded.

**Night-shift handling is a tier-1 concern, and it deserves real modeling.** A
night shift isn't just "busy 19:00–07:00" — it shifts the whole circadian picture.
Training immediately post-night-shift is low-quality and high-injury-risk; the
first sleep block after a night run is the real recovery window. The Go solver
encodes this directly as scheduling rules:

- No key sessions within 4h of a night shift ending
- No sessions during the primary post-shift sleep window
- Day 1 of a night-shift block and day 1 back on days are both `easy_only`
- Consecutive night shifts suppress the weekly `aerobic_load` ceiling by ~15%

These are exactly the rules you want deterministic and inspectable, not
re-derived probabilistically by a model on every call.

### Sequence rules

The solver's rule set, stored as data so it's inspectable and tunable rather than
buried in code:

```go
type SequenceRule struct {
    Name     string
    Kind     RuleKind  // MinGap | MaxGap | Precedence | Forbidden | Preferred
    A, B     SessionMatcher
    Hours    int
    Severity Severity  // mild | moderate | strong — warning loudness
    Weight   float64   // contribution to the quality score
}
```

Starting rule set:

| Rule | Kind | Severity | Weight |
|---|---|---|---|
| ≥48h between quality aerobic sessions | MinGap | strong | 1.0 |
| ≥24h between heavy lower lifting and key run | Precedence (lift after) | strong | 0.9 |
| Long session preceded by easy/rest day | Preferred | moderate | 0.8 |
| No two consecutive rest days mid-block | Forbidden | mild | 0.5 |
| ≥72h between max-effort strength sessions | MinGap | strong | 0.9 |
| Key session ≥4h after a night shift ends | MinGap | strong | 1.0 |
| Post-hunt: 3 days easy-only | Forbidden | strong | 1.0 |
| Swim may follow anything (low structural cost) | — | — | — |

**No rule is hard.** Every rule is advisory: violations reduce the quality score
and surface as warnings, but nothing is ever refused or blocked. Severity controls
how loudly the UI complains and how strongly the solver avoids it — not whether an
arrangement is permitted.

This applies uniformly across all four paths:

- **Path 0** shows the warning and accepts the move.
- **Path 1** prefers high-scoring arrangements, and escalates when the best it can
  find scores poorly — escalation means *"a model should look at this"*, not
  *"rejected"*. If escalation isn't wanted, the low-scoring arrangement is still
  returned, with its warnings attached.
- **Paths 2/3** receive violations in the brief as context ("this arrangement puts
  intervals 24h before the long run") so the model can weigh them, and its output
  is scored the same way rather than rejected.

**The envelope limits in §4 are the one exception** — ACWR ceilings and weekly
ramp caps are still enforced against model output, because those are injury
thresholds rather than sequencing preferences. Even those surface as an override
prompt in the UI rather than a silent refusal. You can always decide to do
something the system thinks is a bad idea; it just won't let that happen by
accident.

Expected steady-state: **~65% path 0/1** (free), ~20% path 2, ~15% path 3 — path 3
higher than a typical setup because shift work produces genuine multi-day
disruptions, which is exactly what it's for.

### Model selection

Current pricing (Sept 2026), per million tokens:

| Model | Input | Output | Structured outputs | Notes |
|---|---|---|---|---|
| `claude-opus-5` | $5.00 | $25.00 | yes | Strongest reasoning; adaptive thinking |
| `claude-sonnet-5` | $2.00 | $10.00 | yes | |
| `claude-haiku-4-5` | $1.00 | $5.00 | yes | 200K context |
| Gemini 3.8 Flash | $0.75 | $3.75 | yes | Promo pricing through 2026-12-31 |
| Gemini 3.5 Flash-Lite | $0.30 | $2.50 | yes | |
| Gemini 3.1 Flash-Lite | $0.25 | $1.50 | yes | |
| GPT-5 mini | $0.25 | $2.00 | yes | |
| GPT-5 nano | $0.05 | $0.40 | yes | |

### Multi-provider design

You're fine with a multi-model solution, so `service-planner` is built
provider-agnostic from the start rather than retrofitted.

```python
class PlanProvider(Protocol):
    def generate(self, brief: dict, schema: dict, effort: str) -> dict: ...
    def generate_agentic(self, brief: dict, tools: list, schema: dict) -> dict: ...

PROVIDERS = {"anthropic": AnthropicProvider,
             "google":    GeminiProvider,
             "openai":    OpenAIProvider}
```

Which provider and model answer each route is set in the app (Admin > AI),
with an optional backup provider per route; the Go API sends the chosen
attempts, keys included, with every request, and the Python service holds no
configuration of its own. See [architecture.md](architecture.md#ai).

**Recommended assignment:**

- **Path 3 (agentic replan): `claude-opus-5`.** This is the call that matters —
  multi-week reasoning across three sports, a rotating shift schedule, and a phase
  envelope, with tool use. Adaptive thinking and the strongest available reasoning
  earn their cost here. ~2-6×/week → **~$30/year**.

- **Path 2 (adjustments): `gemini-3.1-flash-lite`** ($0.25/$1.50). The envelope
  validator does the safety work, so this path only needs a plausible swap within
  stated constraints — well within Flash-Lite's range, at ~4× cheaper than Haiku.
  **~$1/year.**

- **Fallback:** if a provider errors or rate-limits, fall through to the other.
  Two providers means an outage degrades rather than breaks. Worth having given
  the nurse may need a replan at 03:00.

**Total: ~$30-45/year.**

**Why not go cheaper on path 3?** [Gemini 3.1 Pro](https://ai.google.dev/gemini-api/docs/pricing)
($2/$12) and the GPT-5 tier are credible alternatives. But path 3 runs a few times
a week, and the difference between a good and a mediocre 9-week block restructure
is worth far more than $20/year. Keep the strongest model where judgment
concentrates; economize everywhere else.

**Benchmark rather than trust this table.** Once path 2 and 3 are live, capture 30
real requests and run them across providers. Structured outputs make the diffs
mechanical to compare, and `plans.brief`/`plans.response` retain everything needed
to replay. That's an afternoon's work and a much better basis than my estimate.

**One caution:** each provider's structured-output implementation differs in
enforcement strictness and how it handles nested optional fields. Validate every
response against the JSON schema in Python *before* returning it to Go, regardless
of provider guarantees.

### Phase 1 — deterministic constraints, LLM scheduling

The plan generation call is a single structured-output request. Go does the
analysis and hands Claude a pre-digested brief; Claude never sees raw activity
rows and never computes a training metric.

**What Go computes and sends:**

```jsonc
{
  "athlete": { "name": "the athlete", "age": 30, "ftp": 245, "threshold_pace": "7:12/mi",
               "swim_css": "1:48/100m", "max_hr": 186 },
  "phase":   { "name": "hunt_prep", "week": 6, "of": 12,
               "ramping": ["structural_lower", "aerobic_load"],
               "maintenance": ["neuromuscular"],
               "suppressed": ["metabolic_strain"] },
  "load_state": {
    "aerobic":          { "ctl": 62.4, "atl": 71.2, "tsb": -8.8, "acwr": 1.14 },
    "structural_lower": { "ctl": 41.0, "atl": 39.8, "tsb":  1.2, "acwr": 0.97 },
    "neuromuscular":    { "ctl": 22.1, "atl": 18.0, "tsb":  4.1, "acwr": 0.81 }
  },
  "envelope": {                        // injury-threshold limits (Go computed);
    "max_weekly_hours": 11.5,           //   enforced, overridable by the user
    "max_aerobic_load": 520,
    "max_structural_lower_gain_pct": 10,
    "min_rest_days": 1
  },
  "sequence_rules": [                   // advisory — scored, never blocking
    { "rule": "48h_between_quality", "severity": "strong" },
    { "rule": "lift_after_key_run",  "severity": "strong" }
  ],
  "availability": [                    // from Google Calendar free/busy
    { "date": "2026-09-07", "windows": [["05:30","07:00"], ["18:00","20:00"]] },
    { "date": "2026-09-08", "windows": [["05:30","07:00"]], "note": "travel PM" }
  ],
  "recent_weeks": [ /* 4 weeks of session summaries, planned vs actual */ ],
  "recovery": { "hrv_7d_avg": 68, "hrv_baseline": 71, "sleep_7d_avg_h": 6.9,
                "body_battery_trend": "declining" },
  "events": [ { "date": "2026-11-02", "name": "Elk — High Country",
                "type": "hunt", "priority": "A", "duration_days": 7 } ],
  "user_notes": "Left achilles slightly sore after Sunday's ruck."
}
```

**What Claude returns** (enforced via `output_config.format` structured outputs):

```jsonc
{
  "week_summary": "Sixth week of hunt prep...",
  "sessions": [
    { "date": "2026-09-07", "start": "05:30", "sport": "ruck",
      "duration_min": 75, "description": "45lb pack, 1200ft vert, Z2 HR cap 145",
      "vectors": { "aerobic_load": 78, "structural_lower": 62 },
      "rationale": "Primary structural stimulus. Achilles note → flat approach, no downhill." }
  ],
  "warnings": ["HRV 4% below baseline — Wednesday is intentionally easy."],
  "phase_notes": "..."
}
```

**Go scores the returned plan before persisting it.** Sequence violations are
recorded as warnings and shown alongside the plan. An exceeded *envelope* limit —
an injury threshold, not a preference — is quoted back for one retry, and if it
persists, the plan is surfaced with the violation named rather than discarded.
This is the guardrail that makes the whole thing safe without making it
paternalistic: the model is a *scheduler working within constraints*, not the
authority on training load, and you remain the authority over both.

**Model choice:** `claude-opus-5` ($5/$25 per MTok) with adaptive thinking. The
brief is ~4-6K input tokens and the plan ~3-4K output, so a weekly plan for two
users is roughly **$0.25/week — about $13/year**. Not worth optimizing. Reach for
`claude-sonnet-5` ($2/$10) only if you end up regenerating plans constantly while
tuning prompts.

Effort `high` for weekly plans; `low` for trivial regenerations like "shift
Thursday to Friday."

### Phase 2 — agentic chat (later)

Once the hybrid generator works, add a chat endpoint using the Anthropic SDK's
tool runner, with tools that are thin wrappers over the Go API:

`get_activities` · `get_load_state` · `get_plan` · `propose_plan_change` ·
`get_calendar` · `get_event_details`

The important design decision: **`propose_plan_change` runs the same Go envelope
validator.** The chat can't talk its way past a constraint the weekly generator
enforces. It returns a diff you approve in the UI rather than writing directly.

This is deliberately deferred — it's a strictly additive layer, and building it
before the deterministic core exists means the constraint validator gets designed
around chat rather than the other way round.

---

---

## 4. Garmin ingest

`service-garmin`, Python, using `garth` (the modern successor to
`python-garminconnect`; it handles Garmin's OAuth1→OAuth2 token dance and
persists tokens so you're not logging in nightly).

**What it pulls:** activities + full detail, daily sleep, HRV, Body Battery,
stress, resting HR, VO2max, training status/load, body composition.

**Token handling:** log in once with credentials, persist the OAuth token bundle
to the PVC. Tokens last ~1 year. Credentials are stored encrypted only as a
fallback for re-auth. **MFA on the Garmin account will require an interactive
first login** — plan a one-time `kubectl exec` for that.

**Failure mode to design for:** this is an unofficial API. It *will* break. So:

- Ingest is idempotent and incremental (`garmin_activity_id` unique)
- Raw JSON is stored verbatim in `raw_json`, so a parsing change can be
  re-run against history without re-fetching
- A failed sync raises a visible banner in the UI, doesn't silently serve stale data
- `.fit` upload endpoint as a manual fallback path from day one

**Scheduling:** the API's own scheduler syncs daily at 04:00 local time and
polls hourly through the day, plus a manual "sync now" button.

**Sign-in:** each athlete connects their own Garmin account from the app
(MFA codes included). The password is exchanged for a token bundle and never
stored; the token lives on a volume, one directory per user.

**Initial backfill: 3 years, both users.** Run once as a `Job`, not the nightly
`CronJob` — Garmin rate-limits aggressively, so it paces itself (~1 req/2s) and
checkpoints progress so an interruption resumes rather than restarts. Expect a few
hours per user. Three years is well beyond what CTL needs, but it gives the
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

**Prefilling from the plan.** Since you'll usually be following a planned strength
session, opening an unlinked strength activity offers "prefill from planned
session" — the planned exercises, sets, and target weights populate immediately,
and you adjust only what differed. That turns logging from data entry into
confirmation, which is the difference between doing it and not.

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
real cost. They're simply reported separately from plan compliance, and path 3
sees both.

The evaluator uses linkage to distinguish cases that look identical in a session
count but mean opposite things: *missed* (planned, nothing linked), *modified*
(linked but distance differs >15% for a distance-prescribed session, or load
differs >25% otherwise), *substituted* (different sport, transfer-credited),
and *extra* (unplanned activity).

---
