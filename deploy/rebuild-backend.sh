#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

COMPOSE_FILE="${COMPOSE_FILE:-docker-compose.backend.yml}"
SERVICE_NAME="${SERVICE_NAME:-chat-lite}"
NO_CACHE="${NO_CACHE:-0}"
HEALTH_RETRIES="${HEALTH_RETRIES:-30}"
default_runtime=localhost/chat-lite/backend-runtime:2026-11-17-v1
backend_alias=chat-lite-backend:latest
pool_overlay=docker-compose.sandbox-client.yml
runtime_image=
build_runtime_requested=0
pool=0

usage() {
  echo 'Usage: bash deploy/rebuild-backend.sh [--runtime-image REGISTRY/NAME:VERSION_OR_DIGEST] [--build-runtime] [--pool]'
  echo 'Builds and updates only the Go backend. By default it reuses the versioned local runtime.'
  echo 'Use --build-runtime to explicitly build a runtime version tag, or --runtime-image to select an existing image.'
  echo 'Use --pool on pool clients to retain the Compose client configuration; standalone is the default.'
  echo 'Low-memory deployment stops the existing backend before compilation and restores it on failure.'
}
while [ "$#" -gt 0 ]; do
  case "$1" in
    --runtime-image)
      [ "$#" -ge 2 ] && [[ -n "$2" && "$2" != -* ]] || { usage >&2; exit 2; }
      runtime_image="$2"; shift 2 ;;
    --build-runtime) build_runtime_requested=1; shift ;;
    --pool) pool=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
  esac
done
die() { echo "$*" >&2; exit 1; }
[[ "$HEALTH_RETRIES" =~ ^[1-9][0-9]*$ ]] || { echo 'HEALTH_RETRIES must be a positive integer' >&2; exit 2; }
[[ "$SERVICE_NAME" =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] || { echo 'Invalid service name' >&2; exit 2; }
case "$SERVICE_NAME" in
  sandbox|sandbox-*|table-sandbox|table-sandbox-*) die 'SERVICE_NAME must name the backend app service.' ;;
esac
if ((pool)) && [ "$SERVICE_NAME" != chat-lite ]; then
  die "--pool requires SERVICE_NAME=chat-lite (the service configured by $pool_overlay)."
fi
command -v docker >/dev/null 2>&1 || die 'docker not found'
[ -f "$COMPOSE_FILE" ] || die "Compose file not found: $COMPOSE_FILE"
if ((pool)) && [ ! -f "$pool_overlay" ]; then die "Compose file not found: $pool_overlay"; fi
command -v flock >/dev/null 2>&1 || die 'flock is required for safe deployment'
# Hold the host lock through the build, switch, and any rollback.
exec 9>/var/lock/chat-lite-backend-deploy.lock
flock -n 9 || die 'Another deployment holds the host lock; no services were changed.'

compose_base=(docker compose -f "$COMPOSE_FILE")
candidate_compose=("${compose_base[@]}")
previous_compose=("${compose_base[@]}")
if ((pool)); then candidate_compose+=(-f "$pool_overlay"); fi

# The overlay does not change the Compose project. Detect the old mode from the
# actual app container, so opting into pool does not also change rollback mode.
old_container="$("${compose_base[@]}" ps -aq "$SERVICE_NAME")"
[[ "$old_container" != *$'\n'* ]] || die 'Multiple backend containers are not supported; no services were changed.'
old_id=
if [ -n "$old_container" ]; then
  old_mount="$(docker inspect --format '{{range .Mounts}}{{if eq .Destination "/etc/chat-lite/sandbox-client.json"}}pool{{end}}{{end}}' "$old_container")"
  if [ -n "$old_mount" ]; then
    ((pool)) || die 'The existing backend mounts the pool client config. Re-run with --pool; no services were changed.'
    previous_compose+=(-f "$pool_overlay")
  fi
  old_id="$(docker inspect --format '{{.Image}}' "$old_container")"
fi

# If the default is absent, try only the two version tags used for migration.
# Explicit image selection or runtime builds never fall back to these tags.
if [ -z "$runtime_image" ]; then
  runtime_image="$default_runtime"
  if ((!build_runtime_requested)) && ! docker image inspect "$default_runtime" >/dev/null 2>&1; then
    selected=
    for tag in reuse-47-20261117 reuse-182-20261117; do
      ref="localhost/chat-lite/backend-runtime:$tag"
      if docker image inspect "$ref" >/dev/null 2>&1; then
        [ -z "$selected" ] || die 'Multiple local backend runtime reuse tags found; select one with --runtime-image.'
        selected="$ref"
      fi
    done
    runtime_image="${selected:-$default_runtime}"
  fi
fi
last="${runtime_image##*/}"
if [[ "$runtime_image" == *@* ]]; then
  ((!build_runtime_requested)) || die '--build-runtime requires a version tag, not a digest.'
  [[ "$runtime_image" =~ @sha256:[a-fA-F0-9]{64}$ ]] || die "Invalid runtime digest: $runtime_image"
elif [[ "$last" != *:* || "${last##*:}" == latest || -z "${last##*:}" ]]; then
  die "Select a fixed runtime version tag or sha256 digest, not latest: $runtime_image"
fi

ensure_runtime() {
  local registry="${runtime_image%%/*}"
  if docker image inspect "$runtime_image" >/dev/null 2>&1; then
    echo "Reusing local backend runtime: $runtime_image (no freshness check)"
    return
  fi
  if [[ "$runtime_image" != */* || ( "$registry" != *.* && "$registry" != *:* ) || "$registry" == localhost ]]; then
    die "Local backend runtime missing: $runtime_image. Use --build-runtime or select a version at an accessible registry with --runtime-image."
  fi
  echo "Pulling missing backend runtime: $runtime_image"
  docker pull "$runtime_image" || die 'Backend runtime pull failed; no services were changed.'
}
if ((!build_runtime_requested)); then
  ensure_runtime
elif docker image inspect "$runtime_image" >/dev/null 2>&1; then
  die "Backend runtime tag already exists: $runtime_image. Select a new version with --runtime-image."
fi

stamp="$(date -u +%Y%m%dT%H%M%SZ)-$$"
candidate="localhost/chat-lite/backend-candidate:$stamp"
runtime_pin="localhost/chat-lite/backend-runtime-selected:$stamp"
rollback_image=
alias_rollback=
if [ -n "$old_id" ]; then
  rollback_image="localhost/chat-lite/backend-rollback:$stamp"
  docker image tag "$old_id" "$rollback_image"
fi
if alias_id="$(docker image inspect --format '{{.Id}}' "$backend_alias" 2>/dev/null)"; then
  alias_rollback="localhost/chat-lite/backend-alias-rollback:$stamp"
  docker image tag "$alias_id" "$alias_rollback"
fi

cache=()
if [ "$NO_CACHE" = 1 ]; then cache=(--no-cache); fi
build_runtime() {
  docker build "${cache[@]}" -f deploy/Dockerfile.backend-runtime \
    --build-arg "DEBIAN_IMAGE=$1/debian:bookworm-slim" -t "$runtime_image" .
}
build_app() {
  docker build "${cache[@]}" --target runner \
    --build-arg "GO_IMAGE=$1/golang:1.26-bookworm" \
    --build-arg "BACKEND_RUNTIME_IMAGE=$runtime_pin" \
    --build-arg "GO_MEM_LIMIT_MB=$go_mb" -t "$candidate" .
}

candidate_override=
rollback_override=
old_stop_attempted=0
candidate_attempted=0
alias_update_attempted=0
committed=0
compose_candidate() { "${candidate_compose[@]}" "$@"; }
compose_previous() { "${previous_compose[@]}" "$@"; }
wait_healthy() {
  local compose_cmd="$1" expected_id="$2" i id status
  for ((i=0; i<HEALTH_RETRIES; i++)); do
    id="$("$compose_cmd" ps -q "$SERVICE_NAME")" || id=
    if [[ -n "$id" && "$id" != *$'\n'* ]]; then
      status="$(docker inspect --format '{{if .State.Running}}{{if .State.Health}}{{.State.Health.Status}} {{.Image}}{{end}}{{end}}' "$id" 2>/dev/null)" || status=
      if [ "$status" = "healthy $expected_id" ]; then return 0; fi
    fi
    sleep 2
  done
  return 1
}
finish() {
  local result=$? failed=0
  trap - EXIT
  trap '' INT TERM
  set +e
  if ((!committed && (old_stop_attempted || candidate_attempted))); then
    echo 'Backend deployment failed or was interrupted; rolling back.' >&2
    if ((candidate_attempted)); then
      compose_candidate stop --timeout 30 "$SERVICE_NAME" || failed=1
    fi
    if ((alias_update_attempted)); then
      if [ -n "$alias_rollback" ]; then
        docker image tag "$alias_rollback" "$backend_alias" || failed=1
      elif docker image inspect "$backend_alias" >/dev/null 2>&1; then
        docker image rm "$backend_alias" || failed=1
      fi
    fi
    if [ -n "$rollback_image" ]; then
      if ((candidate_attempted)); then
        compose_previous up -d --no-build --pull never --no-deps --force-recreate "$SERVICE_NAME" || failed=1
      else
        # Build failed before replacing the container; start it unchanged.
        docker start "$old_container" || failed=1
      fi
      wait_healthy compose_previous "$old_id" || failed=1
      echo "Rollback image retained: $rollback_image" >&2
    fi
    if ((failed)); then
      echo 'ROLLBACK INCOMPLETE: check the backend container and retained image tags.' >&2
    elif [ -z "$rollback_image" ]; then
      echo 'No previous backend existed; the candidate app was stopped.' >&2
    else
      echo 'Rollback completed.' >&2
    fi
    if ((result == 0)); then result=1; fi
  fi
  if [ -n "$candidate_override" ]; then rm -f "$candidate_override"; fi
  if [ -n "$rollback_override" ]; then rm -f "$rollback_override"; fi
  exit "$result"
}
trap finish EXIT
trap 'echo "Backend deployment interrupted (INT)." >&2; exit 130' INT
trap 'echo "Backend deployment interrupted (TERM)." >&2; exit 143' TERM

candidate_override="$(mktemp './deploy/.backend-switch.XXXXXX')"
printf 'services:\n  %s:\n    image: "%s"\n' "$SERVICE_NAME" "$candidate" > "$candidate_override"
candidate_compose+=(-f "$candidate_override")
compose_candidate config --quiet
if [ -n "$rollback_image" ]; then
  rollback_override="$(mktemp './deploy/.backend-rollback.XXXXXX')"
  printf 'services:\n  %s:\n    image: "%s"\n' "$SERVICE_NAME" "$rollback_image" > "$rollback_override"
  previous_compose+=(-f "$rollback_override")
  compose_previous config --quiet
fi

echo 'Entering low-memory maintenance window before compilation; other services stay untouched.'
if [ -n "$old_container" ]; then
  old_stop_attempted=1
  compose_previous stop --timeout 30 "$SERVICE_NAME" || die 'Could not stop the existing backend.'
fi

# Reserve 500 MiB for Docker, BuildKit and the OS. GOMEMLIMIT is a soft Go
# runtime target, not a container limit or an OOM guarantee.
measure_go_memory() {
  local key value rest available_kb=0
  if [ -r /proc/meminfo ]; then
    while read -r key value rest; do
      if [ "$key" = MemAvailable: ]; then
        available_kb="$value"
        break
      fi
    done < /proc/meminfo
  fi
  if ! [[ "$available_kb" =~ ^[0-9]+$ ]] || [ "$available_kb" -lt $((756 * 1024)) ]; then
    die "Insufficient/unknown MemAvailable: ${available_kb} kB; need at least 756 MiB (500 reserve + 256 Go target)."
  fi
  go_mb=$((available_kb / 1024 - 500))
  if [ "$go_mb" -gt 512 ]; then go_mb=512; fi
  echo "MemAvailable ${available_kb} kB; serial Go build with soft GOMEMLIMIT ${go_mb} MiB (not an OOM guarantee)."
}
measure_go_memory
if ((build_runtime_requested)); then
  echo "Explicitly building backend runtime: $runtime_image"
  if ! build_runtime docker.m.daocloud.io/library; then
    echo 'Runtime build failed using the public mirror; retrying the official Debian base.' >&2
    build_runtime docker.io/library || die 'Backend runtime build failed.'
  fi
  measure_go_memory
fi
# Both Go build attempts use the same local runtime image, even if its source
# ref is a digest or another process changes its tag.
runtime_id="$(docker image inspect --format '{{.Id}}' "$runtime_image")"
docker image tag "$runtime_id" "$runtime_pin"
if ! build_app docker.m.daocloud.io/library; then
  echo 'Backend build failed using the public mirror; retrying the official Go base with the same runtime.' >&2
  build_app docker.io/library || die 'Backend build failed.'
fi
candidate_id="$(docker image inspect --format '{{.Id}}' "$candidate")"
candidate_attempted=1
compose_candidate up -d --no-build --pull never --no-deps --force-recreate "$SERVICE_NAME" || die 'Could not start the backend candidate.'
if ! wait_healthy compose_candidate "$candidate_id"; then
  echo 'Backend candidate health check failed.' >&2
  compose_candidate logs --tail=100 "$SERVICE_NAME" >&2 || true
  exit 1
fi

alias_update_attempted=1
docker image tag "$candidate_id" "$backend_alias" || die 'Could not update the backend alias.'
committed=1
echo "Backend candidate is healthy: $candidate (runtime: $runtime_image)"
if [ -n "$rollback_image" ]; then echo "Rollback image retained: $rollback_image"; fi
if [ -n "$alias_rollback" ]; then echo "Previous backend alias retained: $alias_rollback"; fi
