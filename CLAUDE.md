# CLAUDE.md

A training planner and tracker for one household: Garmin data, a shared load model, readiness,
adaptive plans, and strength workouts logged on a phone. Self-hosted on a Raspberry Pi; the repo
is public. Read `docs/architecture.md` before changing how parts talk to each other, and
`docs/training-model.md` before changing any number the app computes.

## Layout

- `api-go/`: Go, standard library HTTP. Computes every number the app shows; owns the database.
  - `internal/`: handlers, load model, solver, linking, workouts. `internal/db/`: store and
    migrations (`migrations/NNN_name.sql`, embedded, applied at start).
- `frontend/`: Vue 3 + Vuetify SPA, built with Vite, served by nginx with a strict CSP.
  `src/views/` pages, `src/components/`, `src/lib/` shared logic (`api.js`, `format.js`,
  `workout.js` for offline-first logging).
- `service-garmin/`, `service-planner/`: Python. Garmin sync; model calls returning schema-valid JSON.
- `deploy/`: Kubernetes manifests (kustomize). `eval/`: planner model evals.

## Rules that are easy to break

- **Go computes, models judge.** A model never does arithmetic the app shows; every model output
  is validated in Go before it is stored. With no model the app must still work (deterministic
  planner).
- **Per-user scoping is structural:** everything is keyed by `(user_id, id)`. Keep new tables
  and queries that way; an athlete changes only their own data unless they are an admin.
- **Migrations must let the previous release run.** A failed update goes back one version on the
  new database (`.github/older-version.sh`): add columns and tables, never rename or drop one
  the last release uses.
- **Weights are stored in kg.** Convert only for display (`frontend/src/lib/format.js`).
- **The workout logger is used one-handed on a phone, mid-set, often without signal.** Keep
  touch targets at least 44px, check that rows fit a 360px-wide screen, and keep every save
  going through the offline-first path in `lib/workout.js` (`changed()`).
- **Server checks must accept everything the app itself produces.** Before adding a limit to an
  incoming field, find where that field is made (plans, imports, Garmin) and make sure nothing
  valid is refused. Errors name the field that failed.
- **Keep data the user wrote** (plan labels, notes, names) unless the task asks to change it.
- No new dependencies unless the task needs one; say why in the PR.

## Checks (the same as CI)

- `api-go/`: `go mod verify`, `go vet ./...`, `gofmt -l .` (must print nothing),
  `go test -p 1 ./...`. The store tests need Postgres in `TEST_DATABASE_URL` and skip without it,
  so a green run without one has not tested the store.
- `frontend/`: `npm ci`, `npm run build`. There are no frontend tests: say what you checked by
  hand, and what you could not (how it looks on a phone). A PR that changes `frontend/` gets
  before/after screenshots of the demo in a comment (`.github/screenshots/`); say which page to
  look at, and if a new view needs adding to `pages.json`.
- Python services: `pip install --require-hashes -r requirements.lock`, `python -m pytest -q tests`.

## Style

- Comments say why, in plain sentences. Test names read as sentences
  (`TestAnOldSaveCannotUndoANewOne`).
- Small, focused changes. Don't reformat or rename code the task doesn't touch.
- PR descriptions: what changed, why, how it was tested, and anything you guessed.
