#!/usr/bin/env bash
# Build and start one checkout's demo, take its screenshots, stop it.
#
#   demo.sh <checkout dir> <before|after> <out dir> <page>...
#
# The tools come from the PR's checkout (after/), the app from <checkout dir>.
set -euo pipefail
dir="$1" side="$2" out="$3"
shift 3
tools="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
project="shots-$side"

cleanup() { docker compose -p "$project" -f "$dir/compose.demo.yaml" down -v >/dev/null 2>&1 || true; }
trap cleanup EXIT

# --build: this checkout's code, never the released images.
docker compose -p "$project" -f "$dir/compose.demo.yaml" up -d --build
for _ in $(seq 1 60); do
    curl -sf http://localhost:8080/workouts/_api/health >/dev/null && break
    sleep 2
done
curl -sf http://localhost:8080/workouts/_api/health >/dev/null ||
    { docker compose -p "$project" -f "$dir/compose.demo.yaml" logs; exit 1; }

node "$tools/shoot.mjs" http://localhost:8080/workouts "$side" "$out" "$@"
