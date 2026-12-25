# service-planner

The model calls for the workout tracker, behind the Go API (nothing else may
call it).

**Stateless.** It holds no keys and no settings. Every request from the API
carries an `ai` block: the ordered attempts to make (provider kind, model,
effort, refusal fallback, key), the route's provider first and its backup
second. Which model answers which route, and the keys, are set in the app
(Admin > AI) and stored encrypted by the API.

| Endpoint | What it asks for |
|---|---|
| `/assessment` | judgment on an event brief: realistic target, limiter, fitness or adherence gap |
| `/block` | the arc of a training block: phases, weekly hours, recovery, taper |
| `/onboard` | the first-run conversation and the first plan |
| `/week` | one week of written sessions inside the block (`PLANNER_MODE=full`) |
| `/choose` | split planner: what each session is made of, picked from the menu Go built |
| `/write` | split planner: titles, cues and reasons for sessions whose work Go fixed |
| `/adjust` | split planner: a Replan message read as changes to the week, for the athlete to confirm |
| `/adjust_turn` | the same, a turn at a time with tools that Go carries out (`PLANNER_ADJUST=tools`, local models only) |
| `/repick` | split planner: what a message changes inside some sessions, picked from their menus |
| `/chat` | the older replan conversation, where the working week goes in and comes back whole (`PLANNER_MODE=full`, or a turn the split planner cannot take) |
| `/revision` | whether the remaining weeks should change (usually: no) |
| `/prediction` | adjustments to formula-based race predictions, in seconds |
| `/test` | a tiny call, for the admin page's "test this provider" |

Every response is schema-valid JSON (structured outputs) plus the provider,
the model that answered, token counts and latency; the API prices the call
and checks it against the user's monthly limit before the next one. Go
computes every number in a brief and validates every answer; the model is
never asked to do arithmetic.

Every response, errors included, also carries a `call_log`: the prompt and each
attempt with its raw reply, for the API to store. Nothing is kept here.

Anthropic models that support it use the server-side refusal fallback, so a
declined request is re-run on a fallback model instead of failing. A
truncated answer is retried once with double the output budget.

```bash
pip install --require-hashes -r requirements.lock
pip install -r requirements-dev.txt
python -m pytest -q tests
```
