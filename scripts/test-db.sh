#!/bin/sh
# Runs a command against a throwaway PostgreSQL set up like the real one:
#   scripts/test-db.sh go test ./...
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
image=$(sed -n 's/^ *image: *\(postgres:.*\)$/\1/p' "$root/compose.yaml")
password=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
id=$(docker run -d --rm -p 127.0.0.1::5432 --tmpfs /var/lib/postgresql/data \
  -e POSTGRES_PASSWORD="$password" -e DMS_OWNER_PASSWORD="$password" \
  -e DMS_APP_PASSWORD="$password" -e DMS_WORKER_PASSWORD="$password" -e KEYCLOAK_DB_PASSWORD="$password" \
  -v "$root/deployments/postgres/init.sh:/docker-entrypoint-initdb.d/10-dms.sh:ro" "$image" -c fsync=off -c max_connections=400)
trap 'docker stop -t 1 "$id" >/dev/null' EXIT
trap 'exit 130' INT TERM
port=$(docker port "$id" 5432/tcp | sed 's/.*://;q')
n=0
# Over TCP: during initialisation the server listens only on its socket.
until docker exec "$id" pg_isready -q -h 127.0.0.1; do
  n=$((n + 1)); [ "$n" -lt 150 ] || { docker logs "$id"; exit 1; }
  sleep 0.2
done
DMS_TEST_ADMIN_URL="postgres://postgres:$password@127.0.0.1:$port/postgres?sslmode=disable" "$@"
