# Workout Tracker

A training planner and tracker for a household that trains together: it pulls
each athlete's Garmin data, models how triathlon, strength and backpack-hunt
training load interact, scores readiness for upcoming events, and plans the
weeks ahead, adapting when life gets in the way.

![Dashboard](docs/images/dashboard.png)

- **One load model for everything.** Swim, bike, run, lifting and loaded
  rucking are scored on shared fatigue vectors (aerobic, structural,
  neuromuscular, metabolic), so a heavy squat day counts against tomorrow's
  run, and a ruck counts toward a hunt.
- **Readiness and race predictions** per event and per discipline, with
  altitude adjustment and a Riegel exponent fitted to the athlete's own time
  trials.
- **Plans that adapt**: drag a session and get warnings rather than refusals;
  reflow the week with a deterministic solver; or talk it through with a model
  that rewrites the week, validated by the same rules.
- **Garmin**: per-user sign-in, a daily sync plus hourly polls, file import as
  the fallback, and activities linked to planned sessions on a scored match.
- **Workout logging on a phone**: planned sets filled in, a rest timer, works
  without signal, and joined with the watch's recording of the same workout.
- **Household**: everyone sees everyone's training and the combined calendar,
  with shared sessions flagged; you change your own (admins anyone's).

Go computes every number; models supply judgment on top and never do the
arithmetic. With no model configured the app uses a deterministic planner:
duller, never broken.

| | |
|---|---|
| ![Schedule](docs/images/schedule.png) | ![Readiness](docs/images/readiness.png) |
| ![Both users](docs/images/both-users.png) | ![Testing](docs/images/testing.png) |

## Try it

A demo on generated data (two athletes, three years of history), nothing to
set up:

```bash
docker compose -f compose.demo.yaml up --build
# http://localhost:8080/workouts/  (the sign-in page shows the demo accounts)
```

The whole app, with Postgres and the Garmin and model services:

```bash
cp .env.example .env            # two database passwords, WT_MASTER_KEYS
docker compose up --build
docker compose exec api /api create-user --username you --name "You" --admin
# http://localhost:8080/workouts/
```

Then add the others under Admin > Users, an AI provider under Admin > AI, and
each person connects their own Garmin account from the top bar.

## How it is built

| Part | Stack |
|---|---|
| [`api-go`](api-go) | Go, standard library HTTP, Postgres (`lib/pq`); the training math, sign-in, access control, AI settings, the scheduler |
| [`service-garmin`](service-garmin) | Python, FastAPI, `garminconnect`; Garmin sign-in, sync and file import |
| [`service-planner`](service-planner) | Python, FastAPI; stateless model calls with structured output |
| [`frontend`](frontend) | Vue 3, Vuetify, served by unprivileged nginx |
| [`deploy`](deploy) | Kustomize for k3s, a demo manifest, Docker Compose |

- [docs/architecture.md](docs/architecture.md): the components, data, sign-in
  and access, AI settings, deployment.
- [docs/training-model.md](docs/training-model.md): the load model,
  readiness, race prediction, how plans adapt, Garmin ingest.
- [docs/threat-model.md](docs/threat-model.md): what it defends against and
  how; [SECURITY.md](SECURITY.md) for reporting.
- [deploy/README.md](deploy/README.md): Kubernetes, backups, key rotation.

### Security in brief

argon2id passwords and server-side sessions; every route declared with an
access policy and checked by a test generated from the route table; CSRF
header; AI keys encrypted with AES-GCM and never sent to the browser; provider
URLs checked against SSRF; monthly AI spend limits; names stripped before
anything goes to a model; non-root, read-only containers under Pod Security
`restricted`, digest-pinned images, hash-pinned Python dependencies, and
NetworkPolicies that let only the two outbound services reach the internet.

## Development

```bash
# Go (the store tests need a throwaway Postgres; without one they skip)
cd api-go && TEST_DATABASE_URL=postgres://... go test -p 1 ./...

# Python services
cd service-planner && pip install --require-hashes -r requirements.lock pytest==8.3.4 && pytest -q tests

# Frontend with hot reload, against the API in demo mode on :8085
cd api-go && PORT=8085 DEMO=true DEMO_PASSWORD=try-the-demo COOKIE_SECURE=false FORWARDED_HOPS=1 go run .
cd frontend && npm ci && API_URL=http://localhost:8085 npm run dev   # http://localhost:5173/workouts/
```

Units are imperial in the interface and metric inside: the training
literature is metric, and converting at the edges is how unit bugs are
avoided.

## License

[MIT](LICENSE)
