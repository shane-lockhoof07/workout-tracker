#!/usr/bin/env bash
#
# Build, push and roll out the workout tracker on a single-node k3s cluster.
#
# Runs ON the node: the images are built locally and pushed to a local
# registry, then the manifests are rendered with kustomize and applied.
#
#   deploy/k8s-update.sh                          base manifests (workouts.example.com)
#   deploy/k8s-update.sh --overlay ../my/overlay  your hostname and storage
#   deploy/k8s-update.sh --only api,web           build and restart just these
#   deploy/k8s-update.sh --skip-build             apply manifests and restart only
#   deploy/k8s-update.sh --rebuild                build without the Docker cache
#
# First time? Create the Secrets (deploy/k8s/secrets.example.yaml), then run
# this, then create the first user (deploy/README.md).
#
set -euo pipefail

GREEN='\033[0;32m'; BLUE='\033[0;34m'; RED='\033[0;31m'; NC='\033[0m'
info() { echo -e "${BLUE}$*${NC}"; }
ok()   { echo -e "${GREEN}$*${NC}"; }
err()  { echo -e "${RED}$*${NC}" >&2; }

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
NS="workout-tracker"
OVERLAY="$REPO/deploy/k8s/base"
REGISTRY="localhost:32000"
REBUILD=false
SKIP_BUILD=false
ONLY="api,garmin,planner,web"

# component -> build context and image name
declare -A CONTEXT=([api]=api-go [garmin]=service-garmin [planner]=service-planner [web]=frontend)

KUBECTL="kubectl"
[[ -r /etc/rancher/k3s/k3s.yaml ]] || KUBECTL="sudo kubectl"

usage() { sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'; }

while [[ $# -gt 0 ]]; do
    case "$1" in
        --overlay) OVERLAY="$(cd "$2" && pwd)"; shift 2 ;;
        --registry) REGISTRY="$2"; shift 2 ;;
        --only) ONLY="$2"; shift 2 ;;
        --rebuild) REBUILD=true; shift ;;
        --skip-build) SKIP_BUILD=true; shift ;;
        -h|--help) usage; exit 0 ;;
        *) err "Unknown argument: $1"; usage; exit 1 ;;
    esac
done

IFS=',' read -r -a COMPONENTS <<< "$ONLY"
for c in "${COMPONENTS[@]}"; do
    [[ -n "${CONTEXT[$c]:-}" ]] || { err "Unknown component: $c (api, garmin, planner, web)"; exit 1; }
done

for s in workout-db workout-api; do
    if ! $KUBECTL get secret "$s" -n "$NS" >/dev/null 2>&1; then
        err "Secret $s is missing in namespace $NS."
        err "Create it first: deploy/k8s/secrets.example.yaml"
        exit 1
    fi
done

if ! $SKIP_BUILD; then
    REV="$(git -C "$REPO" rev-parse --short HEAD 2>/dev/null || echo unknown)"
    for c in "${COMPONENTS[@]}"; do
        IMAGE="$REGISTRY/workout-$c:latest"
        args=()
        $REBUILD && args+=(--no-cache)
        info "Building $IMAGE"
        # Stamp the commit, so a running pod can be traced back to it.
        docker build "${args[@]+"${args[@]}"}" \
            --label "org.opencontainers.image.revision=$REV" \
            -t "$IMAGE" "$REPO/${CONTEXT[$c]}"
        docker push "$IMAGE"
    done
fi

# An overlay usually lives outside this repo (it holds your hostnames), so
# kustomize must be allowed to load the base from here.
info "Applying $OVERLAY"
$KUBECTL kustomize --load-restrictor=LoadRestrictionsNone "$OVERLAY" | $KUBECTL apply -f -
$KUBECTL rollout status statefulset/postgres -n "$NS" --timeout=180s

# The tags are always :latest, so the manifests do not change between
# builds: a restart is what makes the pods pull the new images.
info "Restarting ${COMPONENTS[*]}"
for c in "${COMPONENTS[@]}"; do
    $KUBECTL rollout restart deployment/"$c" -n "$NS"
done
for c in "${COMPONENTS[@]}"; do
    $KUBECTL rollout status deployment/"$c" -n "$NS" --timeout=240s
done

ok "Deployed."
