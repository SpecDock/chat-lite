#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

NO_CACHE="${NO_CACHE:-0}"

if ! command -v docker >/dev/null 2>&1; then
  echo "docker not found" >&2
  exit 1
fi

command -v flock >/dev/null 2>&1 || { echo 'flock is required for serial builds' >&2; exit 1; }
exec 9>/var/lock/chat-lite-backend-deploy.lock
flock -n 9 || { echo 'Another chat-lite build holds the host lock.' >&2; exit 1; }
web_compose() { docker compose -f docker-compose.web.yml "$@"; }
web_compose config --quiet

avail_kb="$(awk '/MemAvailable:/ {print $2}' /proc/meminfo 2>/dev/null || echo 0)"
node_mb=512
if [[ "$avail_kb" =~ ^[1-9][0-9]*$ ]]; then
  node_mb=$((avail_kb / 1024 - 450))
fi
if [ "$node_mb" -gt 768 ]; then node_mb=768; fi
if [ "$node_mb" -lt 384 ]; then node_mb=384; fi
echo "MemAvailable ${avail_kb} kB; Node heap capped at ${node_mb} MB"

cache=()
if [ "$NO_CACHE" = "1" ]; then
  cache=(--no-cache)
fi
vite_ms="${VITE_STREAM_MARKDOWN_INTERVAL_MS:-50}"
mirror_prefix="docker.m.daocloud.io/library"
official_prefix="docker.io/library"

build_web() {
  local prefix="$1"
  echo "Building frontend with $prefix"
  docker build "${cache[@]}" --target web -t chat-lite-web:build \
    --build-arg "NODE_IMAGE=${prefix}/node:24.18.0-bookworm-slim" \
    --build-arg "NODE_HEAP_MB=${node_mb}" \
    --build-arg "VITE_STREAM_MARKDOWN_INTERVAL_MS=${vite_ms}" \
    -f Dockerfile . || return 1
}

if ! build_web "$mirror_prefix"; then
  echo "Frontend mirror failed. Falling back to Docker Hub..."
  build_web "$official_prefix"
fi

mkdir -p deploy/www
stage="$(mktemp -d deploy/www/.chat-release.XXXXXX)"
container=
swapping=0
committed=0
had_nginx=0
touched_nginx=0
finish() {
  local rc=$?
  trap - EXIT INT TERM
  if [ -n "$container" ]; then docker rm "$container" >/dev/null 2>&1 || true; fi
  if [ "$swapping" = 1 ] && [ "$committed" = 0 ]; then
    if [ -d "$stage/previous" ]; then
      if ! rm -rf deploy/www/chat || ! mv "$stage/previous" deploy/www/chat; then
        echo "Frontend rollback failed; inspect $stage before retrying." >&2
        exit 1
      fi
    elif [ ! -d "$stage/new" ]; then
      rm -rf deploy/www/chat
    fi
    if [ "$touched_nginx" = 1 ]; then
      if [ "$had_nginx" = 1 ]; then
        web_compose up -d --no-deps --force-recreate --wait --wait-timeout 30 nginx || echo 'Nginx rollback failed.' >&2
      else
        web_compose stop nginx || echo 'Could not stop the failed candidate Nginx.' >&2
      fi
    fi
    rc=1
  fi
  rm -rf "$stage"
  exit "$rc"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir "$stage/new"
container="$(docker create chat-lite-web:build)"
docker cp "$container":/app/dist/. "$stage/new/"
[ -s "$stage/new/index.html" ]
nginx_id="$(web_compose ps -q nginx)"
if [ -n "$nginx_id" ]; then had_nginx=1; fi
if [ -L deploy/www/chat ] || { [ -e deploy/www/chat ] && [ ! -d deploy/www/chat ]; }; then
  echo 'Expected deploy/www/chat to be a directory, not a file or symlink.' >&2
  exit 1
fi
swapping=1
if [ -d deploy/www/chat ]; then
  mv deploy/www/chat "$stage/previous"
fi
mv "$stage/new" deploy/www/chat
touched_nginx=1
web_compose up -d --no-deps --force-recreate --wait --wait-timeout 30 nginx
web_compose exec -T nginx test -s /var/www/chat/index.html
committed=1
echo 'Frontend updated: deploy/www/chat (Nginx only).'
