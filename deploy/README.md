# Deploying

Written for a single-node k3s cluster (Traefik ingress, the local-path
storage class), but the manifests are plain Kubernetes. To try it on one machine first, use Docker Compose (see the main
README).

## Layout

```
deploy/k8s/base/         the app: namespace, Postgres, API, services, web,
                         ingress, NetworkPolicies, nightly dump
deploy/k8s/demo/         a public demo on generated data, own namespace
deploy/k8s/secrets.example.yaml
deploy/k8s-update.sh     apply the manifests and run a released version
```

Keep your hostname and storage choices in an overlay outside this repository:

```yaml
# my-overlay/kustomization.yaml
resources:
  - ../workout-tracker/deploy/k8s/base
patches:
  - target: { kind: Ingress, name: workout-tracker }
    patch: |
      - op: replace
        path: /spec/rules/0/host
        value: workouts.my-home.lan
```

Bind `workout-storage` (Garmin tokens and the nightly dumps) to mirrored
disks if you have them: losing the tokens means everyone signs in to Garmin
again.

## First install

1. **Secrets.** Create `workout-db` and `workout-api` as described in
   [`k8s/secrets.example.yaml`](k8s/secrets.example.yaml) (or keep them
   encrypted with sops in your overlay repository).
2. **Deploy.**
   ```bash
   git checkout v1.0.0
   deploy/k8s-update.sh --version v1.0.0 --overlay ../my-overlay
   ```
3. **The first administrator.**
   ```bash
   kubectl exec -it -n workout-tracker deploy/api -- /api create-user \
     --username you --name "Your Name" --admin
   ```
   Then sign in at `https://<host>/workouts/`, add the other people under
   Admin > Users. AI runs on a local model: with `modelhub-token` in the
   Secret there is nothing more to set up; without model-hub, add an Ollama
   provider under Admin > AI. A paid model runs only where you choose one there.

Each person then connects their own Garmin account from the Garmin button in
the top bar.

**Withings scales (optional).** Make an app at developer.withings.com with the
callback `https://<host>/workouts/_api/withings/callback`. Withings refuses IP
addresses, `localhost` and ports other than 80 and 443. Set
`WITHINGS_CLIENT_ID` and `WITHINGS_CALLBACK_URL` on the `garmin` Deployment in
your overlay, and `withings-client-secret` in the `workout-api` Secret. Each
person then connects their scale under Account. Weigh-ins are polled, so
Withings never needs to reach the app.

**Planned meals (optional).** The food diary can offer the meals of a
[meal-planner](https://github.com/shane-lockhoof07/meal-planner). Make a token
there with `meal-planner ha-token diary`, and a Secret `workout-mealplanner`
holding `MEALPLANNER_URL` (`http://meal-planner.meal-planner.svc.cluster.local:8080`)
and `MEALPLANNER_TOKEN`. The API may not reach it until your overlay allows that:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: { name: to-meal-planner, namespace: workout-tracker }
spec:
  podSelector: { matchLabels: { app: api } }
  policyTypes: [Egress]
  egress:
    - to:
        - namespaceSelector: { matchLabels: { kubernetes.io/metadata.name: meal-planner } }
          podSelector: { matchLabels: { app: meal-planner } }
      ports: [{ protocol: TCP, port: 8080 }]
```

**Google Calendar (optional).** In console.cloud.google.com enable the Google
Calendar API, set up the consent screen as External and publish it (left in
"Testing", Google signs everyone out after 7 days), and make an OAuth client of
type Web application with the redirect
`https://<host>/workouts/_api/calendar/callback`. Google refuses IP addresses
and names that are not public domains; the browser has to reach the address, but
Google does not. Set `GOOGLE_CLIENT_ID` and `GOOGLE_CALLBACK_URL` on the
`garmin` Deployment in your overlay, and `google-client-secret` in the
`workout-api` Secret. Each person then connects their calendar under Account.

## Updates

With [app-updater](https://github.com/shane-lockhoof07/updater) in the cluster,
use the button in Admin > Updates. It needs Secret `workout-updater` with
`WORKOUT_UPDATER_URL` and `WORKOUT_UPDATER_TOKEN`, and in your overlay a
NetworkPolicy that lets the `api` pod reach it. List the Deployments `api`,
`garmin`, `planner` and `web`, and `db-backup` as `backup_cronjob`.

By hand:

```bash
kubectl -n workout-tracker create job --from=cronjob/db-backup before-update   # wait for it
git fetch --tags && git checkout v1.1.0
deploy/k8s-update.sh --version v1.1.0 --overlay ../my-overlay
```

Without `--version` the script applies the manifests and keeps the version
that runs. Set `WORKOUT_UPDATE_COMMAND` on the API to your own command
(`{version}` is filled in) and the Updates tab shows it when a release can't be
installed with the button.

Migrations run when the API starts, each in a transaction; a failed one stops
the API rather than serve a half-migrated database.

## Devices (the coaster)

The intake port (8081 on the `api` Service) is not routed by the ingress, and
the base NetworkPolicy admits nobody to it. Add an ingress rule to the `api`
policy for where your devices connect from (for example a NodePort and your
LAN's address range), then create a token for each device under Account >
Devices.

## Connected apps

Another app in the cluster can read today's plan from
`http://api.workout-tracker.svc.cluster.local:8081/api/feed/today`. Add an
overlay NetworkPolicy that admits its pods to the `api` pods on 8081, then
create a token for it under Account > Connected apps.

## Backups and restore

The `db-backup` CronJob writes `workout_tracker-<date>.dump` to the storage
volume's `_db/` directory at 04:30 and keeps 14 (plus the 5 newest made before
updates). Restore one into an empty
database:

```bash
pg_restore --no-owner --no-privileges -d workout_tracker workout_tracker-<date>.dump
```

`/api verify` (with `SOURCE_DATABASE_URL` and `DATABASE_URL` set) compares two
databases table by table, row counts and contents, which is how a restore or
a move to a new server is checked.

## Master key rotation

```bash
kubectl exec -n workout-tracker deploy/api -- /api new-master-key
# add it to master-keys as "1:<old>,2:<new>", restart the API, then:
kubectl exec -n workout-tracker deploy/api -- /api reencrypt
# once it reports every key re-encrypted, remove "1:<old>"
```

## Demo

```bash
kubectl apply -f deploy/k8s/demo/demo.yaml   # set the host first
```

Generated data, published demo accounts, per-address request limits; a
restart resets it. It shares nothing with a real deployment.
