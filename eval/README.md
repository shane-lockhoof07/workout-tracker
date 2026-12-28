# Planner evaluation

A fixed set of athletes, each with one week to plan, and a fixed way of
grading the weeks. Its job is to answer "is this better?" when comparing the
built-in planner, a model, a prompt change, or the split planner's layout,
with a number rather than an impression from one run. The design is in
[docs/multi-goal-planning.md](../docs/multi-goal-planning.md), section 4.

## Running it

From `api-go`:

```bash
go run ./cmd/planner-eval                          # every scenario, built-in planner
go run ./cmd/planner-eval -only competing          # scenarios whose id contains "competing"
go run ./cmd/planner-eval -v                       # every check, with its detail
go run ./cmd/planner-eval -out ../eval/results/x.json -compare ../eval/baseline-built-in.json
go run ./cmd/planner-eval -briefs ../eval/results/briefs   # save each brief as sent
go run ./cmd/planner-eval -scenarios ../eval/blocks -compare ../eval/baseline-blocks-built-in.json
```

`eval/scenarios` is the single-week set; `eval/blocks` is the multi-week set
(below).

A run of all 24 scenarios takes a few seconds with the built-in planner. It is
deterministic: the same code gives the same table on every run and every
machine. `go test ./cmd/planner-eval` checks that every scenario loads, runs and
repeats.

### With a model

```bash
go run ./cmd/planner-eval -planner http://localhost:8000 -ai ../eval/local.local.json \
    -out ../eval/results/local.json -compare ../eval/baseline-built-in.json
```

`-planner` is the planner service (`service-planner`). `-ai` is a file naming the
model, in the same shape the app sends:

```json
{"attempts": [{"kind": "ollama", "model": "qwen3.5:9b", "base_url": "http://gpu-box:11434"}]}
```

`kind` is `anthropic`, `google`, `openai_compatible` or `ollama`. An `api_key` left
out of the file is read from `PLANNER_EVAL_API_KEY`. Name the file `*.local.json`
and git ignores it.

For Ollama use `ollama`, not `openai_compatible`: Ollama's OpenAI-compatible
endpoint loads a model with a 4k context, the week prompt does not fit, and every
week falls back. Add `"hub": {"url": "…", "token": "…", "priority": "bulk"}` to an
attempt to go through model-hub's queue instead of to Ollama directly.

Weeks are written as the app writes them, including Go's correction pass
(`internal/corrections.go`): a week off its hours, windows or split goes back to
the model once. `-no-corrections` scores the model's first week alone. The table
shows `corrected (revised)` when the revision was kept, `corrected (kept the
first week)` when it was no better.

The runner refuses `-planner` without `-ai`, because the planner service refuses
a request that names no model, and the app then quietly writes the week with the
built-in planner. Any week that falls back is marked `FELL BACK` in the table,
with the reason, and the mean is flagged as not a score for the model.

A week that comes back with no sessions and no questions is asked for again
once; if it is empty again, the built-in planner writes it, marked as a fallback.

### First model runs

2026-12-11, Ollama on one local GPU box, called directly (not through
model-hub's queue). One run per model, so a point or two either way is noise.

| Model | Mean | Lowest | Seconds per week | Beat / lost to built-in |
|---|---|---|---|---|
| built-in | 87.0 | | under 1 | |
| qwen3.5:4b | 85.5 | 66.7 | 27 | 8 / 13 |
| gemma4:e4b | 87.2 | 76.4 | 17 | 13 / 11 |
| qwen3.5:9b | 88.4 | 67.6 | 55 | 12 / 8 |
| qwen3.5:35b | 89.8 | 74.0 | 158 | 13 / 9 |
| gemma4:26b | 92.3 | 78.6 | 105 | 17 / 5 |
| qwen3.5:9b, corrected | 90.7 | 81.3 | 128 | |
| gemma4:26b, corrected | 93.6 | 79.9 | 246 | |

The first five are without the correction pass. Hours and the sports split lose
the most points for every model. gemma4:26b, corrected, had one empty week
(hunt-prep, scored 0); that led to the empty-week retry above, and its mean
here uses that scenario's rerun with the retry (94.6). On the bare run it is
89.7.

- Corrections help the model that misses its numbers most: qwen3.5:9b lost 21
  points on hours and 17 on the split before, 14 and 14 after. Its weeks got
  shorter sessions too, so `long_session` went from 5 points lost to 13.
- No model holds the beginner (`beginner-first-5k`) to 1.3 hours. The best
  corrected week is 2.8 hours.
- The small models break "keep Saturday free"; the 26b and 35b models keep it.
- qwen3.5:35b ran mostly on the CPU (5.7 of 22 GB in GPU memory), so its time
  is not what it would be on a larger card.
- Corrections send back about 20 of 24 weeks, doubling the time per week.

## What is scored

Every check is computed by Go from the week and the brief. No model grades
another model. The week is written through the same code as the week dialog
(`internal.EvalWeek`), unattended, so the planner cannot ask questions.

| Check | Weight | Passes when |
|---|---|---|
| `produced` | 3 | There are sessions at all. Without any, the score is 0. |
| `valid` | 2 | No session had to be repaired or dropped (graded by the share that did). |
| `availability` | 2 | Sessions start inside the day's free windows (graded). |
| `sequence` | 2 | The sequence rules' own score (0–1), as shown in the app. |
| `no_strong_warnings` | 1 | No strong sequence warning (1 ÷ (1 + count)). |
| `hours` | 2 | Hours within 15% of the target, falling to 0 at 50% off. Mid-week, the target is scaled to the days left. |
| `focus_split` | 2 | Time by sport within 10 points of the goal timeline's split, falling to 0 at 40. |
| `preferences` | 2 | Session-count preferences are met (only when set). |
| `justified` | 1 | No sport that no event or goal calls for (rucking with no hunt). |
| `written_out` | 1 | Sessions have a written description (80+ characters, with numbers). |
| `key_session` | 1 | The leading goal, in build or peak, has a quality session. |
| `long_session` | 2 | The leading endurance goal's main sport has one session at least 1.5× the others' average (graded from 1.0×). |
| scenario checks | 2 each | What the scenario's `expect` asks for, below. |

The score is the weighted mean, out of 100.

### Built-in baseline

`baseline-built-in.json` holds the built-in planner's run: **mean 87.7**. It
loses points where a model should gain them. It doesn't write sessions out,
plan a long session, read the athlete's request, or taper for race week. It
also schedules at most one session a day, so with several sports the last one
alphabetically can get none (no swim for a triathlete, no strength in hunt
preparation).

It was 87.0 until blocks got benchmark tests and the runner started building
blocks the app's way (both 2026-12-11). Only `marathon-block` and
`half-ironman-block` changed. The first model runs above were scored before
that, so compare those two scenarios with care.

## Weeks in a row

A week can pass every check above and still belong to a bad plan: no recovery
week, a long run that never grows, hours that climb 30% a week, a taper that
cuts nothing. A scenario with `"weeks": n` writes n weeks in a row. Each week
is planned from the Saturday evening before it, and recorded as done exactly
as written, with its sessions completed and turned into activities, before
the next week is planned. Every week is scored as above, and the weeks are
also graded together (`internal/eval_block.go`):

| Check | Weight | Passes when |
|---|---|---|
| `follows_block` | 2 | Written hours rise and fall with the block's (correlation 0.8 or better). |
| `recovery_week` | 2 | A recovery week holds at most 80% of the weeks before it. |
| `ramp` | 2 | No week grows more than 10% on the last full week, falling to 0 at 30%. |
| `acwr` | 1 | Acute:chronic aerobic load stays at or under 1.3, falling to 0 at 1.6. |
| `fitness` | 1 | Aerobic fitness (CTL) does not fall outside a taper. |
| `intensity_mix` | 2 | At least 75% of endurance time is easy, when an endurance goal leads. |
| `long_progression` | 2 | The lead sport's long session holds or grows, in steps of at most 25%. |
| `taper` | 2 | A taper week holds 40–75% of the peak week and keeps some intensity. |
| `race_form` | 2 | Form (CTL − ATL) the day before the event is between 0 and 25. |
| `benchmarks` | 2 | Each test the block scheduled is in its week. |
| `strength_kept` | 1 | Strength appears every week when the split gives it 10% or more. |

Fitness, form and load come from the app's own model (`internal/load.go`).
These are training principles a coach would recognise, not proof that a plan
works. Whether it worked is what a block's benchmarks measure on a real
athlete (`internal/benchmarks.go`, and `docs/architecture.md`).

A scenario's score is the mean of its weekly scores and its together score,
equally weighted. The table prints both, then one line per week.

`baseline-blocks-built-in.json` holds the built-in planner's run: **mean
85.9**, over five scenarios. It was 82.9 over four until blocks began following
the goal timeline on 2026-12-12 and `10k-on-the-way-to-a-half` was added. It loses most on `intensity_mix` (half its endurance time is not
easy) and on `acwr`.

The load numbers need one caveat. The scenarios' generated history is all
easy and moderate sessions, never hard, so any week with intervals raises
acute load against it. Read `acwr` as a comparison between planners on the
same history, not as an absolute warning.

Model runs on 2026-12-11, with the correction pass on and the blocks as they
were then:

| Scenario | Built-in | `gemma4:26b` | `qwen3.5:9b` |
|---|---|---|---|
| run-build-with-recovery | 92.8 | 93.6 | 66.3 |
| sprint-tri-peak-and-race | 82.1 | 85.0 | 70.9 |
| deadlift-and-10k | 80.7 | 78.7 | 78.2 |
| hunt-build | 76.0 | 82.3 | 79.2 |
| **Mean** | **82.9** | **84.9** | **73.6** |
| Minutes for 16 weeks | – | 67 | 42 |

`qwen3.5:9b` often misses the week's target hours, so its weeks do not follow
the block. Both models fail `acwr` in every scenario and make too much
endurance time moderate or hard.

### The split planner

`-mode split` has Go lay out the week and the model write it up, as the app
does by default; `-mode structure` skips the model; `-mode full`, the runner's
default, has the model write whole weeks. `-chat ../eval/chat.json` runs
plan-change messages instead of weeks and checks the resulting week
(`-chat-full` uses the older chat, which rewrites the whole week). With
`-chat-tools` a local model makes the changes one at a time with tools, as
`PLANNER_ADJUST=tools` has the app do; a message it can't finish counts as failed
instead of being read again in one call. A case can
carry the `history` before its message, and a file its own `today`.

`chat-4.json` is adding sessions and tests. Its first five messages are a real
Replan conversation that failed on 2026-12-19; the rest check a swap, "leave
the rest as it is", thanks and a question. On 2026-12-20, `gemma4:26b` got 10 of
10, with the change shown in 13.7 s (median, 8-16 s) and the new sessions
written by 33.5 s. A first run the same day, with another heavy job on the
CPU, took about three times as long.

`chat-5.json` is the suggestions the Replan chat opens with, word for word.
"I'm confident in the swim but worried about the bike" could mean more riding
or less, so its right answer is a question (`asks`); the next case answers it.
At first `gemma4:26b` asked only "less, or remove some?". Once the reader was
told to offer each reading, more and less, it asked "more or less bike
training this week?", and on 2026-12-21 got 6 of 6 and chat-4's 10 of 10,
with the change shown in 8.7 s and 12.2 s (median). With the first wording of
that rule, `chat.json`, `chat-2.json` and `chat-3.json` stayed at 20, 20 and 8
right: it asked about no message that said what it wanted.

`chat-6.json` is ten messages that could mean different changes ("Move my swim
to Friday", in a week with three swims), whose right answer is a question, and
six plain ones that sound like them. It is where reading with tools may help:
on model-bench's messages of this kind (2026-12-25, a simplified copy of the
rules), `gemma4:26b` got 8 of 13 in one call and 13 with tools. No model has
run this file yet. Eight of the ten are also in model-bench, word for word or
nearly.

Runs on 2026-12-11 (RTX 2070 8 GB, 48 GB DDR4). `chat-2.json` was written
before any model saw it; `chat.json` was used while building.

| Planner | Multi-week score | Time per week | chat-2 right | chat right | Change shown |
|---|---|---|---|---|---|
| Go alone | 95.5 | under 1 s | – | – | – |
| Go + `qwen3.5:4b` | 95.5 | 13.5 s | 13 of 20 | 18 of 20 | 1.8 s |
| Go + `gemma4:e4b` | 95.4 | 8.8 s | 16 of 20 | 19 of 20 | 1.0 s |
| Go + `qwen3.5:9b` | 95.5 | 29.1 s | 14 of 20 | 16 of 20 | 3.4 s |
| Go + `gemma4:26b` | 95.4 | 43.3 s | 20 of 20 | 20 of 20 | 5.4 s |
| Older chat, `qwen3.5:9b` | – | – | 6 of 20 | – | 49 s |

Since blocks follow the timeline (2026-12-12), Go alone scores 96.2 on the
five multi-week scenarios and 97.6 on the single weeks. On the four scenarios
in the table it went from 95.7 to 96.1.

Two cautions. The layout was written knowing these checks, so its score shows
that it follows the rules, not that it is a better coach. And the models
score alike because the checks do not read the workouts.

These runs came before Go set the intervals and loads (`sets.go`) and before
the reader's prompt was changed for messages `chat-2.json` had caught, so
`chat-2.json` is no longer unseen. Replaying `gemma4:26b`'s saved answers
through the newer code still gives 40 of 40; the models have not been rerun.

## Scenarios

One JSON file per athlete in `scenarios/`. Each starts from the generated demo
data on its `today` (Mountain time), then replaces the athlete's events, goals and
preferences, and optionally their history:

| Field | Meaning |
|---|---|
| `id`, `description` | Name and what the scenario tests. |
| `today` | The date it is set on. |
| `athlete` | `jordan` (triathlon and hunting, desk hours) or `alex` (sprint triathlon, rotating shifts). |
| `profile` | Optional: `experience`, `typical_weekly_hours`, `shift_worker`, `work_start`, `work_end`. |
| `history` | Optional: hours per week by sport, replacing the generated history (`history_weeks`, default 12). |
| `events`, `goals` | Replace the athlete's own. A goal's `event` links it to an event by name. |
| `preferences` | As in Planning preferences. `focus_choices` name events or goals instead of giving keys. |
| `block` | Build a training block toward the named event first. |
| `week` | `next` (default) or `current`, a week already underway. |
| `request` | What the athlete typed into the week dialog. |
| `busy` | Calendar blocks: `{"date", "start", "end"}`. |
| `expect` | The scenario's own checks: `sports_present`, `sports_absent`, `min_hours`, `max_hours`, `max_hard` (-1 for none), `max_sessions`, `free_days`, `primary` (the goal the timeline must lead with), `conflict`. |

`primary` and `conflict` check Go's side of the plan, the goal timeline, so the
test fails if they are ever wrong, whatever planner wrote the sessions.

To add a scenario, add a file with the next number and run the tests. A scenario
should test one situation, and its `expect` should hold for any good week, not
only for the week one planner happens to write.
