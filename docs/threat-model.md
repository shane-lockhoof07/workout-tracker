# Threat model

## What's worth protecting

| Asset | Why it matters |
|---|---|
| Training and health data | HRV, sleep, resting heart rate, weight, injuries, a shift pattern, what they eat: health detail about identifiable people. |
| Garmin tokens | They read (and write hydration to) someone's Garmin account. |
| API keys saved in the app | They cost money. |
| The model-hub and updater tokens | One queues work on the household GPU; the other installs a new version of the app. |
| AI spend | A stolen session or a loop could run up a bill. |
| The network the app runs on | Two services make outbound calls; neither may become a way into the LAN. |

## Who we defend against

1. **Someone on the internet**, once the app is exposed: password guessing,
   session theft, CSRF.
2. **A signed-in person going beyond their role**: a member changing someone
   else's plan, connecting someone else's Garmin account, or reaching the
   admin settings.
3. **A device or a token in the wrong hands**: a coaster token used to write
   for another person.
4. **A malicious or mistaken setting**: a provider URL pointing at the LAN or
   a cloud metadata service (SSRF).
5. **Hostile files**: an export archive that expands to gigabytes.
6. **Leaks through logs, errors, model calls, backups or the repo.**

Out of scope: root on the host; someone holding both the master key and a
copy of the database. Model output is untrusted data: it is validated against
the same rules as a manual edit and never executed.

## Controls

### Getting in
- argon2id passwords (at least 10 characters); an unknown user costs the same
  time to check as a wrong password.
- Server-side sessions: a random token in an HttpOnly, Secure, SameSite=Lax
  cookie limited to `/workouts/`; the database stores only its SHA-256. 30
  days idle, 90 days in total; ended by sign-out, "sign out everywhere", a
  password change (other sessions), a reset, or deactivation.
- Login limits: 5 failures per username and 20 attempts per address per 15
  minutes. The client address is counted from the trusted proxies
  (`FORWARDED_HOPS`), so a spoofed `X-Forwarded-For` does not help.
- Every state-changing request must send `X-Requested-With: workout-tracker`;
  a cross-site page cannot, and the API grants no CORS.
- No self sign-up; the last active admin cannot be removed.

### Staying in your lane
- Every route is declared in one table with an access policy, enforced by one
  guard. Handlers never decide who may call them, and read the user a request
  is about only from the guard (a request that skipped it fails loudly).
- Reads of household data are open to every signed-in user, by design;
  writes need the data to be yours or you to be an admin; Garmin sign-in,
  MFA and disconnect need it to be yours, admins included.
- The food diary is private: its owner alone reads and writes it, administrators
  included, unless they let the household read it. An error while checking that
  counts as no. Foods and ingredient corrections are shared, without saying who
  ate them.
- **A test generated from the route table** checks every route and method as
  a signed-out visitor, a member, an admin, a deactivated user, and with
  expired, idle and forged sessions.

### Devices
- The coaster's endpoint is on its own port, which the ingress never routes,
  and admits no one until a deployment says where devices connect from.
- `POST /api/drinks` is the exception, for a phone's widget: it is on the main
  port and takes a device token instead of a session. It can only add drinks for
  the token's owner, is limited per client address, and answers with that
  person's water and caffeine for today and nothing else.
- Per-device tokens (stored hashed, shown once, revocable). A device writes
  for its owner only; a payload naming someone else is refused.

### Connected apps
- The feed is on that port too. Its tokens (stored hashed, shown once,
  revocable) are separate from device tokens and from sessions: one reads its
  owner's plan for today, and can neither write nor open any other route.
- Only you can create or revoke yours, administrators included. A
  deactivated account's tokens stop working.

### Garmin
- The password passes through to Garmin once and is never stored; tokens
  are files in a per-user directory (0700) selected by the guard's user id.
- Sign-in attempts are limited per account, so a burst of failures cannot get
  the Garmin account locked.
- Imports: 200 MB per upload; archive entries are read with a hard cap (32 MB
  each, 1 GB in total, 50,000 entries), and only activity files are ever
  decompressed.

### Outbound requests (SSRF)
- Provider URLs typed into the app must be `https`, without credentials,
  query or fragment, and resolve to a **public** address, unless the host is
  in `OUTBOUND_ALLOW_HOSTS`, which only the deployment can set. Checked when
  saved and again before every call.
- Notifications go through ntfy, on a server only the deployment can set.
  Whoever knows a topic's name can read it, so names are random (130 bits),
  sealed like the AI keys and shown once, and messages say nothing about health.
- A scanned barcode goes to Open Food Facts: the number, never who scanned it or
  what was logged. It must be 8 to 14 digits, the address is fixed, and the
  answer is checked and shown before it is saved.
- The meal planner's address comes only from the deployment, its token only reads
  the plan, and redirects are not followed.
- Underneath, NetworkPolicies: the API reaches only Postgres and the two
  services; those two reach only public addresses on 443. The exceptions are
  named: the planner reaches model-hub's queue in its own namespace, and the
  API reaches the app-updater and the meal planner only where an overlay allows it.

### Secrets and model calls
- Keys saved in the app are sealed with AES-256-GCM under a master key held
  only in the cluster Secret, bound to their row (associated data) and
  versioned for rotation. The UI shows the last four characters only.
- The planner service holds no keys: the API sends them per call, inside the
  cluster, and they are never logged.
- Names and contact details are replaced before a brief is sent to a model
  provider, and restored in the reply.
- Prompts and replies are kept for 180 days (longer if an admin pins one) so a
  bad plan can be looked into. They hold health detail, so only administrators
  can open them, and each opening is in the audit log. Keys are never part of
  what is logged. Deleting a user deletes theirs.
- Monthly spend limits per user, checked before every call, priced by the
  API from token counts. Local calls cost nothing, and a failed local call
  falls back to the built-in planner, never to a paid model.
- The model-hub token comes from the cluster Secret and, like provider keys,
  goes to the planner per call. The updater token stays in the API, and only
  an admin can start an update; the updater backs the database up first and
  rolls back an unhealthy release.
- CI runs gitleaks and a direct check for Anthropic-style keys over the full
  history.

### Platform
- Non-root containers with read-only root filesystems, no service-account
  tokens, Pod Security `restricted`, images pinned by digest, Python
  dependencies pinned by hash.
- Security headers and a strict Content-Security-Policy on every page. It allows
  WebAssembly (`wasm-unsafe-eval`, not `unsafe-eval`) for the barcode reader, which
  is served by the app itself, and the camera to the app's own pages. Camera
  pictures stay on the phone.
- A nightly database dump, verified readable before it replaces the oldest.

## Known gaps

- The household-reads-everything rule is a product decision; a deployment
  for people who should not see each other's data would need per-user read
  policies.
- There is no second factor for the app's own sign-in.
