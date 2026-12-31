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
  reflow the week with a deterministic solver; or ask in plain words ("add a
  mile time trial Monday", "I'm away Thursday"): a model reads the request, Go
  makes the change and fits the week round it, and you confirm first.
- **Garmin**: per-user sign-in, a daily sync plus hourly polls, file import as
  the fallback, and activities linked to planned sessions on a scored match.
- **Wrapped**: a year of training on a page: workouts and hours with walks
  counted apart, and how resting heart rate, HRV, sleep and weight moved.
- **Workout logging on a phone**: planned sets filled in, a rest timer, works
  without signal, and joined with the watch's recording of the same workout.
- **Food diary** with some 50 nutrients: search USDA's foods, scan a barcode, save
  meals to log again, or confirm and search the recipes of a
  [meal planner](https://github.com/shane-lockhoof07/meal-planner). Ate it differently?
  Say so in words and a small local model reads what changed.
  Targets follow the day's training and the calories Garmin measures. Private unless you share it.
- **Weekly report** on Sunday at 9 AM, with a notification on the phone
  through ntfy.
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
docker compose -f compose.demo.yaml up
# http://localhost:8080/workouts/  (the sign-in page shows the demo accounts)
```

The whole app, with Postgres and the Garmin and model services:

```bash
cp .env.example .env            # two database passwords, WT_MASTER_KEYS
docker compose up -d            # add --build to run this checkout instead of a release
docker compose exec api /api create-user --username you --name "You" --admin
# http://localhost:8080/workouts/
```

Then add the others under Admin > Users, an AI provider under Admin > AI, and
each person connects their own Garmin account from the top bar.

## Update

Each [release](https://github.com/shane-lockhoof07/workout-tracker/releases) comes as four
images for PCs and ARM boards: `workout-api`, `workout-garmin`, `workout-planner` and
`workout-web`, always used at the same version.

Admin > Updates shows the version that runs. With an
[app-updater](https://github.com/shane-lockhoof07/updater) set up (Kubernetes), it also shows
whether there is a newer one, with a button to install it: it dumps the database first and puts
the old version back if the new one isn't healthy. The button needs `WORKOUT_UPDATER_URL` and
`WORKOUT_UPDATER_TOKEN` (Secret `workout-updater`).

By hand, back up first, then:

- Docker Compose: `git pull`, set `WORKOUT_VERSION` in `.env`, `docker compose up -d`.
- Kubernetes: see [deploy/README.md](deploy/README.md#updates).

The version before also runs on a database the new one has changed, so you can go back one
release.

To back up with Compose (and keep your `.env`, it holds the master key):

```bash
docker compose exec -T postgres pg_dump -U workout -d workout_tracker -Fc > workout_tracker.dump
```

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
cd service-planner && pip install --require-hashes -r requirements.lock && pip install -r requirements-dev.txt && pytest -q tests

# Frontend with hot reload, against the API in demo mode on :8085
cd api-go && PORT=8085 DEMO=true DEMO_PASSWORD=try-the-demo COOKIE_SECURE=false FORWARDED_HOPS=1 go run .
cd frontend && npm ci && API_URL=http://localhost:8085 npm run dev   # http://localhost:5173/workouts/
```

Units are imperial in the interface and metric inside: the training
literature is metric, and converting at the edges is how unit bugs are
avoided.

## License

[MIT](LICENSE)
