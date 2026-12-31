#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

broker=sandbox-broker
gateway=sandbox-gateway
control_alias=chat-lite-sandbox-control:latest
worker_alias=chat-lite-table-sandbox:latest
worker_repo=localhost/chat-lite/table-sandbox
default_worker="$worker_repo:2026-11-17-v1"
standalone=0
build_worker=0
worker_ref=
HEALTH_RETRIES="${HEALTH_RETRIES:-30}"

usage() {
  echo 'Usage: bash deploy/rebuild-sandbox-pool.sh [--standalone] [--sandbox-image NAME:VERSION_OR_DIGEST] [--build-worker]'
  echo 'Default: build sandbox control and update only the sandbox pool broker and gateway.'
  echo '--standalone: update only the backend Compose project broker (local socket).'
  echo 'Reuse the local worker alias by default; --build-worker builds a new version tag, never overwrites one.'
}
die() { echo "$*" >&2; exit 1; }

while [ "$#" -gt 0 ]; do
  case "$1" in
    --standalone) standalone=1; shift ;;
    --build-worker) build_worker=1; shift ;;
    --sandbox-image)
      if [ "$#" -lt 2 ] || [[ "$2" == -* || -z "$2" ]]; then usage >&2; exit 2; fi
      worker_ref="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
  esac
done
[[ "$HEALTH_RETRIES" =~ ^[1-9][0-9]*$ ]] || die 'HEALTH_RETRIES must be a positive integer.'

services=("$broker" "$gateway")
compose_file=docker-compose.sandbox-pool.yml
project=(-p chat-lite-sandboxes)
if [ "$standalone" = 1 ]; then
  services=("$broker")
  compose_file="${COMPOSE_FILE:-docker-compose.backend.yml}"
  project=() # Same project resolution as deploy/rebuild-backend.sh.
fi
compose() { COMPOSE_REMOVE_ORPHANS=false docker compose "${project[@]}" -f "$compose_file" "$@"; }
command -v docker >/dev/null 2>&1 || die 'docker not found.'
command -v flock >/dev/null 2>&1 || die 'flock is required for safe deployment.'
[ -f "$compose_file" ] || die "Compose file not found: $compose_file"
exec 9>/var/lock/chat-lite-backend-deploy.lock
flock -n 9 || die 'Another deployment or environment build holds the host lock; nothing changed.'

# Return an empty result for a missing image, but fail closed on other Docker errors.
local_image_id() {
  local output
  if output="$(docker image inspect --format '{{.Id}}' "$1" 2>&1)"; then
    printf '%s\n' "$output"
  elif [[ "$output" != *'No such image:'* && "$output" != *'No such object:'* ]]; then
    printf '%s\n' "$output" >&2
    return 1
  fi
}

check_broker_owner() {
  local own="$1" running id other_project
  running="$(docker ps --no-trunc --filter "label=com.docker.compose.service=$broker" \
    --format '{{.ID}} {{.Label "com.docker.compose.project"}}')" || return 1
  while read -r id other_project; do
    [ -n "$id" ] || continue
    if [ "$id" != "$own" ]; then
      echo "Another broker is running in Compose project '${other_project:-unknown}' ($id). Stop it explicitly before switching modes." >&2
      return 1
    fi
  done <<< "$running"
}

compose config --quiet
declare -A old_container old_running old_health old_image old_pin
stamp="$(date -u +%Y%m%dT%H%M%SZ)-$$"
candidate="localhost/chat-lite/sandbox-control-candidate:$stamp"
for service in "${services[@]}"; do
  old_container[$service]=
  id="$(compose ps --all --quiet "$service")"
  [[ "$id" != *$'\n'* ]] || die "Multiple containers for $service; cannot snapshot a single rollback image."
  if [ -n "$id" ]; then
    snapshot="$(docker container inspect --format '{{.Id}} {{.Image}} {{.State.Running}} {{with .Config.Healthcheck}}{{if .Test}}{{if eq (index .Test 0) "NONE"}}none{{else}}health{{end}}{{else}}none{{end}}{{else}}none{{end}}' "$id")"
    read -r id image running health <<< "$snapshot"
    old_container[$service]="$id"
    old_running[$service]="$running"
    old_health[$service]="$health"
    # Keep the actual image ID, even if it came from chat-lite-backend.
    old_image[$service]="$image"
    old_pin[$service]="localhost/chat-lite/$service-rollback:$stamp"
  fi
done
check_broker_owner "${old_container[$broker]}"
old_control_alias="$(local_image_id "$control_alias")"
old_worker_alias="$(local_image_id "$worker_alias")"

cache=()
if [ "${NO_CACHE:-0}" = 1 ]; then cache=(--no-cache); fi
build_worker_image() {
  docker build "${cache[@]}" -f sandbox/Dockerfile \
    --build-arg "PYTHON_IMAGE=$1/python:3.12-slim-bookworm" \
    --build-arg "GO_IMAGE=$1/golang:1.26-bookworm" -t "$worker_candidate" sandbox
}
if [ "$build_worker" = 1 ]; then worker_ref="${worker_ref:-$default_worker}"; fi
if [ -n "$worker_ref" ]; then
  last="${worker_ref##*/}"
  if [[ "$worker_ref" == *@* ]]; then
    [ "$build_worker" = 0 ] || die 'Worker build output must be a new version tag, not a digest.'
    [[ "$worker_ref" =~ ^[^@]+@sha256:[[:xdigit:]]{64}$ ]] || die "Invalid worker digest: $worker_ref"
  elif [[ "$last" != *:* || "${last##*:}" == latest || ! "${last##*:}" =~ ^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$ ]]; then
    die "Select a fixed worker version tag or sha256 digest, not latest: $worker_ref"
  fi
  worker_id="$(local_image_id "$worker_ref")"
  if [ "$build_worker" = 1 ]; then
    [ -z "$worker_id" ] || die "Worker output $worker_ref already exists; choose a new version with --sandbox-image."
    worker_candidate="localhost/chat-lite/table-sandbox-candidate:$stamp"
    if ! build_worker_image docker.m.daocloud.io/library; then
      echo 'Worker build failed using public mirror; retrying official bases.' >&2
      build_worker_image docker.io/library
    fi
    worker_id="$(docker image inspect --format '{{.Id}}' "$worker_candidate")"
    existing="$(local_image_id "$worker_ref")"
    [ -z "$existing" ] || die "Worker output $worker_ref appeared during the build; choose a new version."
    docker image tag "$worker_id" "$worker_ref"
  elif [ -z "$worker_id" ]; then
    registry="${worker_ref%%/*}"
    if [[ "$worker_ref" != */* || "$registry" == localhost || ( "$registry" != *.* && "$registry" != *:* ) ]]; then
      die "Local worker image $worker_ref is missing; build a version explicitly or specify a real registry."
    fi
    echo "Pulling explicitly selected worker image: $worker_ref"
    docker pull "$worker_ref"
    worker_id="$(docker image inspect --format '{{.Id}}' "$worker_ref")"
  fi
else
  worker_ref="$worker_alias"
  worker_id="$old_worker_alias"
  if [ -z "$worker_id" ]; then
    worker_ref="$default_worker"
    worker_id="$(local_image_id "$worker_ref")"
  fi
  if [ -z "$worker_id" ]; then
    reuse=
    images="$(docker image ls --format '{{.Repository}} {{.Tag}}' "$worker_repo")"
    while read -r repo tag; do
      [[ "$repo" == "$worker_repo" && "$tag" == reuse-* ]] || continue
      [ -z "$reuse" ] || die 'Multiple local worker reuse tags; select one with --sandbox-image.'
      reuse="$repo:$tag"
    done <<< "$images"
    [ -n "$reuse" ] || die 'No local worker found; select --sandbox-image or explicitly use --build-worker.'
    worker_ref="$reuse"
    worker_id="$(docker image inspect --format '{{.Id}}' "$worker_ref")"
  fi
fi
echo "Selected worker: $worker_ref ($worker_id)"

for service in "${services[@]}"; do
  [ -n "${old_container[$service]}" ] || continue
  docker image tag "${old_image[$service]}" "${old_pin[$service]}"
done
if [ -n "$old_worker_alias" ]; then
  docker image tag "$old_worker_alias" "localhost/chat-lite/sandbox-worker-alias-rollback:$stamp"
fi
if [ -n "$old_control_alias" ]; then
  docker image tag "$old_control_alias" "localhost/chat-lite/sandbox-control-alias-rollback:$stamp"
fi

override_dir="$(mktemp -d ./deploy/.sandbox-switch.XXXXXX)"
candidate_file="$override_dir/candidate.yml"
rollback_file="$override_dir/rollback.yml"
maintenance=0
attempted_switch=0
worker_changed=0
control_changed=0
committed=0
up_options=(--no-build --pull never --no-deps --force-recreate)

wait_healthy() {
  local phase="$1" i service id status all_ok snapshot actual expected state restarts polls="$HEALTH_RETRIES"
  local -A stable=()
  shift
  # Rollback of a legacy no-healthcheck container needs two observations.
  if [ "$phase" = rollback ] && [ "$polls" -lt 2 ]; then polls=2; fi
  for ((i=0; i<polls; i++)); do
    all_ok=1
    for service in "$@"; do
      snapshot=
      if id="$(compose ps --quiet "$service")" && [[ -n "$id" && "$id" != *$'\n'* ]]; then
        snapshot="$(docker container inspect --format '{{.Image}} {{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}} {{.RestartCount}}' "$id")" || snapshot=
      fi
      read -r actual state status restarts <<< "$snapshot"
      if [ "$phase" = rollback ]; then expected="${old_image[$service]}"; else expected="$candidate_id"; fi
      if [ "$state" = running ] && [ "$actual" = "$expected" ]; then
        [ "$status" != healthy ] || continue
        if [ "$phase" = rollback ] && [ "${old_health[$service]}" = none ] && [ "$status" = none ]; then
          # No probe existed before deployment. Require the old image and the
          # same running container with no restarts across two polls.
          [ "${stable[$service]:-}" != "$id:$restarts" ] || continue
          stable[$service]="$id:$restarts"
          all_ok=0
          continue
        fi
      fi
      stable[$service]=
      all_ok=0
    done
    [ "$all_ok" = 0 ] || return 0
    sleep 2
  done
  return 1
}

restore_alias() {
  local alias="$1" old="$2" current
  current="$(local_image_id "$alias")" || return 1
  [ "$current" != "$old" ] || return 0
  if [ -n "$old" ]; then docker image tag "$old" "$alias";
  else docker image rm --no-prune "$alias"; fi
}

finish() {
  local result=$? failed=0 stopped=1 service
  local -a restart=() recreate_stopped=()
  trap - EXIT
  trap '' INT TERM
  if [ "$maintenance" = 1 ] && [ "$committed" = 0 ]; then
    set +e
    echo 'Build or switch failed or was interrupted; restoring the previous deployment.' >&2
    if [ "$attempted_switch" = 1 ]; then
      compose -f "$candidate_file" stop --timeout 30 "${services[@]}" || { failed=1; stopped=0; }
    fi
    if [ "$worker_changed" = 1 ]; then restore_alias "$worker_alias" "$old_worker_alias" || failed=1; fi
    if [ "$control_changed" = 1 ]; then restore_alias "$control_alias" "$old_control_alias" || failed=1; fi
    if [ "$stopped" = 1 ]; then
      for service in "${services[@]}"; do
        if [ -z "${old_container[$service]}" ]; then
          if [ "$attempted_switch" = 1 ]; then compose rm -f "$service" || failed=1; fi
        elif [ "${old_running[$service]}" = true ]; then
          restart+=("$service")
        elif [ "$attempted_switch" = 1 ]; then
          recreate_stopped+=("$service")
        fi
      done
    fi
    if [ "${#recreate_stopped[@]}" -gt 0 ]; then
      compose -f "$rollback_file" up --no-start "${up_options[@]}" "${recreate_stopped[@]}" || failed=1
    fi
    if [ "${#restart[@]}" -gt 0 ] && [ "$failed" = 0 ]; then
      if check_broker_owner "${old_container[$broker]}"; then
        if [ "$attempted_switch" = 1 ]; then
          compose -f "$rollback_file" up -d "${up_options[@]}" "${restart[@]}" || failed=1
        else
          for service in "${restart[@]}"; do
            docker container start "${old_container[$service]}" || failed=1
          done
        fi
        if [ "$failed" = 0 ]; then wait_healthy rollback "${restart[@]}" || failed=1; fi
      else
        failed=1
      fi
    fi
    if [ "$failed" = 0 ]; then echo 'Rollback completed.' >&2;
    else echo "ROLLBACK INCOMPLETE; inspect services and retained rollback tags with stamp $stamp." >&2; fi
    [ "$result" != 0 ] || result=1
  fi
  rm -f -- "$candidate_file" "$rollback_file"
  rmdir -- "$override_dir"
  exit "$result"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

printf 'services:\n' > "$candidate_file"
for service in "${services[@]}"; do
  printf '  %s:\n    image: "%s"\n' "$service" "$candidate" >> "$candidate_file"
  if [ -n "${old_container[$service]}" ]; then
    if [ ! -f "$rollback_file" ]; then printf 'services:\n' > "$rollback_file"; fi
    printf '  %s:\n    image: "%s"\n' "$service" "${old_pin[$service]}" >> "$rollback_file"
    if [ "${old_health[$service]}" = none ]; then
      # Legacy images (notably the gateway) may not support the new probe.
      printf '    healthcheck: {disable: true}\n' >> "$rollback_file"
    fi
  fi
done
compose -f "$candidate_file" config --quiet
if [ -f "$rollback_file" ]; then compose -f "$rollback_file" config --quiet; fi

check_broker_owner "${old_container[$broker]}"
echo 'Entering low-memory maintenance: stopping only the selected Compose services.'
echo 'Sandbox workloads may still consume memory. Broker startup can clean up managed workers; active sessions cannot be restored by rollback.' >&2
maintenance=1
compose stop --timeout 30 "${services[@]}"
available_kb=0
if [ -r /proc/meminfo ]; then
  while read -r key value rest; do
    if [ "$key" = MemAvailable: ]; then available_kb="$value"; break; fi
  done < /proc/meminfo
fi
if ! [[ "$available_kb" =~ ^[0-9]+$ ]] || [ "$available_kb" -lt $((756 * 1024)) ]; then
  die "Insufficient/unknown MemAvailable after stop: ${available_kb} kB; need 756 MiB (500 for OS/Docker/BuildKit + 256 for Go)."
fi
go_mb=$((available_kb / 1024 - 500))
if [ "$go_mb" -gt 512 ]; then go_mb=512; fi
echo "MemAvailable ${available_kb} kB; Go build with soft GOMEMLIMIT ${go_mb} MiB (not an OOM guarantee)."
build_control() {
  docker build "${cache[@]}" --target sandbox-control \
    --build-arg "GO_IMAGE=$1/golang:1.26-bookworm" \
    --build-arg "GO_MEM_LIMIT_MB=$go_mb" \
    --build-arg "DEBIAN_IMAGE=$1/debian:bookworm-slim" -t "$candidate" .
}
if ! build_control docker.m.daocloud.io/library; then
  echo 'Sandbox control build failed using public mirror; retrying official bases.' >&2
  build_control docker.io/library
fi
candidate_id="$(docker image inspect --format '{{.Id}}' "$candidate")"
check_broker_owner "${old_container[$broker]}"
if [ "$worker_id" != "$old_worker_alias" ]; then
  worker_changed=1
  docker image tag "$worker_id" "$worker_alias"
fi
check_broker_owner "${old_container[$broker]}"
attempted_switch=1
compose -f "$candidate_file" up -d "${up_options[@]}" "${services[@]}"
if ! wait_healthy candidate "${services[@]}"; then
  compose -f "$candidate_file" logs --tail=100 "${services[@]}" >&2 || true
  die 'Candidate health check failed.'
fi
control_changed=1
docker image tag "$candidate_id" "$control_alias"
committed=1
echo "Healthy services: ${services[*]}. Control: $control_alias ($candidate_id); worker: $worker_ref."
