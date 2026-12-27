#!/bin/sh
# Starts everything, or brings it up to date after a change of versions or settings. It can be repeated.
#   start.sh [--force-recreate]   the option: also programs of which only a file with settings has changed
set -eu
cd "$(dirname "$0")/.."
docker compose up --wait "$@" postgres
docker compose exec -T postgres sh /docker-entrypoint-initdb.d/10-dms.sh
# Keycloak keeps the look of its pages in memory, and Compose does not see when only those files change.
keycloak=$(docker compose ps --quiet keycloak)
if [ -n "$keycloak" ] && [ -n "$(find deployments/keycloak -newermt "$(docker inspect --format '{{.State.StartedAt}}' "$keycloak")" -print -quit)" ]; then
  docker compose restart keycloak
fi
docker compose up --remove-orphans --wait --wait-timeout 300 "$@"
docker compose run --rm -T tenantctl sync
scripts/files.sh staging
scripts/files.sh start
scripts/files.sh pending
