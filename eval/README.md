# Planner evaluation

A fixed set of athletes, each with one week to plan, and a fixed way of
grading the weeks. Its job is to answer "is this better?" when comparing the
built-in planner, a model, a prompt change, or per-sport specialist calls,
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
```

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
{"attempts": [{"kind": "openai_compatible", "model": "qwen-32b", "base_url": "http://gpu-box:8001/v1"}]}
```

`kind` is `anthropic`, `google` or `openai_compatible`. An `api_key` left out of
the file is read from `PLANNER_EVAL_API_KEY`. Name the file `*.local.json` and git
ignores it.

The runner refuses `-planner` without `-ai`, because the planner service refuses
a request that names no model, and the app then quietly writes the week with the
built-in planner. Any week that falls back is marked `FELL BACK` in the table,
with the reason, and the mean is flagged as not a score for the model.

Model runs have not been tried yet: they wait for the GPU infrastructure.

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

`baseline-built-in.json` holds the built-in planner's run: **mean 87.0**. It
loses points where a model should gain them. It doesn't write sessions out,
plan a long session, read the athlete's request, or taper for race week. It
also schedules at most one session a day, so with several sports the last one
alphabetically can get none (no swim for a triathlete, no strength in hunt
preparation).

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
