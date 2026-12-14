#!/usr/bin/env bash
#
# The previous release must run on a database that this one has changed: that
# is how a failed update goes back.
#
#   older-version.sh NAME=OLD_IMAGE... -- NAME=NEW_IMAGE...
#
# The old version makes a database, the new one takes it over, then the old one
# has to start on it again, sign someone in, open the pages' data and save
# changes. Only the API touches the database.
set -euo pipefail

old="" new="" side=old
for arg in "$@"; do
    case "$arg" in
        --) side=new ;;
        workout-api=*) printf -v "$side" %s "${arg#*=}" ;;
    esac
done
[[ -n "$old" && -n "$new" ]] || { echo "usage: older-version.sh workout-api=OLD -- workout-api=NEW" >&2; exit 1; }
id="workout-older-version-$$"
port="${PORT:-18099}"
url="http://127.0.0.1:$port/api"
jar="$(mktemp)"
dsn="postgres://workout:check@$id-db:5432/workout_tracker?sslmode=disable"
trap 'docker rm -f "$id" "$id-db" >/dev/null 2>&1; docker network rm "$id" >/dev/null 2>&1; rm -f "$jar"' EXIT
docker network create "$id" >/dev/null
docker run -d --name "$id-db" --network "$id" -e POSTGRES_USER=workout -e POSTGRES_PASSWORD=check \
    -e POSTGRES_DB=workout_tracker "${POSTGRES_IMAGE:-postgres:17-alpine}" >/dev/null

fail() { echo "::error::$1" >&2; docker logs "$id" 2>&1 | tail -n 60 >&2; return 1; }

# The cookie's path is the app's, which a direct call doesn't have: /api here.
call() { curl -fsS -b "$jar" -H "X-Requested-With: workout-tracker" -H "Content-Type: application/json" "$@"; }

try() {
    local path name="Check $RANDOM" date
    date="$(date -u -d '+60 days' +%F)"
    docker rm -f "$id" >/dev/null 2>&1 || true
    docker run -d --name "$id" --network "$id" -p "127.0.0.1:$port:8080" -e DATABASE_URL="$dsn" \
        -e COOKIE_SECURE=false -e COOKIE_PATH=/api -e SCHEDULER=off "$1" >/dev/null
    curl -fsS --retry 60 --retry-delay 1 --retry-all-errors "$url/health" >/dev/null 2>&1 ||
        { fail "$1 doesn't start on this database"; return 1; }
    # The first time there is nobody yet.
    if ! call -o /dev/null -c "$jar" -d '{"username":"checker","password":"a password for checks"}' "$url/auth/login" 2>/dev/null; then
        [[ -z "${signed_in:-}" ]] &&
            printf 'a password for checks\n' | docker exec -i "$id" /api create-user --username checker --name Checker --admin >/dev/null &&
            call -o /dev/null -c "$jar" -d '{"username":"checker","password":"a password for checks"}' "$url/auth/login" ||
            { fail "$1 can't sign in with this database"; return 1; }
    fi
    signed_in=yes
    call -o /dev/null -d "{\"name\":\"$name\",\"kind\":\"run\",\"date\":\"$date\",\"priority\":\"A\",\"sub_events\":[{\"discipline\":\"run\",\"distance_m\":10000}],\"targets\":[]}" "$url/events" &&
        [[ "$(call "$url/events")" == *"$name"* ]] ||
        { fail "$1 can't save with this database"; return 1; }
    for path in admin/users admin/audit admin/ai admin/ai/calls admin/library ai/usage users dashboard \
        activities load fitness schedule schedule/combined workouts readiness shifts devices app-tokens \
        blocks fluid spend onboarding/state protocols tests fitness-profile venues compliance assessment \
        preferences plan/season plan/audit plan/revision availability goals; do
        call -o /dev/null "$url/$path" || { fail "$1 fails on $path with this database"; return 1; }
    done
    # Some pages show nothing rather than fail when a query goes wrong.
    path="$(docker logs "$id" 2>&1)"
    [[ "$path" != *"pq: "* ]] || { fail "$1 has queries that fail on this database"; return 1; }
    echo "ok: $1"
}
try "$old"
try "$new"
try "$old"
