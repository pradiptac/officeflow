#!/bin/sh
# Runs a command against a throwaway PostgreSQL, Solr and Valkey set up like the real ones:
#   scripts/test-services.sh go test ./...
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
image() { sed -n "s,^ *image: *\($1:.*\)$,\1,p" "$root/compose.yaml"; }
password=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
db= solr= valkey=
trap 'docker rm -f -v $db $solr $valkey >/dev/null' EXIT
trap 'exit 130' INT TERM
db=$(docker run -d -p 127.0.0.1::5432 --tmpfs /var/lib/postgresql/data \
  -e POSTGRES_PASSWORD="$password" -e DMS_OWNER_PASSWORD="$password" \
  -e DMS_APP_PASSWORD="$password" -e DMS_WORKER_PASSWORD="$password" -e DMS_PLATFORM_PASSWORD="$password" -e DMS_BACKUP_PASSWORD="$password" -e KEYCLOAK_DB_PASSWORD="$password" \
  -v "$root/deployments/postgres/init.sh:/docker-entrypoint-initdb.d/10-dms.sh:ro" "$(image postgres)" -c fsync=off -c max_connections=400)
solr=$(docker run -d -p 127.0.0.1::8983 --read-only --tmpfs /tmp --tmpfs /var/solr:uid=8983,gid=8983 \
  -e SOLR_HEAP=512m -e SOLR_SEARCH_PASSWORD="$password" -e SOLR_INDEX_PASSWORD="$password" --entrypoint /start.sh \
  -v "$root/deployments/solr/start.sh:/start.sh:ro" -v "$root/deployments/solr/documents:/settings/documents:ro" "$(image solr)")
valkey=$(docker run -d -p 127.0.0.1::6379 --read-only --tmpfs /data "$(image valkey/valkey)" --save "" --appendonly no --requirepass "$password")
port() { docker port "$1" "$2" | sed 's/.*://;q'; }
wait_for() { # container, command...
  id=$1 n=0; shift
  until docker exec "$id" "$@" >/dev/null 2>&1; do
    n=$((n + 1)); [ "$n" -lt 200 ] || { docker logs "$id"; exit 1; }
    sleep 0.2
  done
}
# Over TCP: during initialisation the server listens only on its socket.
wait_for "$db" pg_isready -q -h 127.0.0.1
wait_for "$solr" wget -qO- --auth-no-challenge --user dms_search --password "$password" "http://127.0.0.1:8983/solr/documents/select?q=*:*&rows=0"
wait_for "$valkey" sh -c "valkey-cli ping | grep -q ."
DMS_TEST_ADMIN_URL="postgres://postgres:$password@127.0.0.1:$(port "$db" 5432/tcp)/postgres?sslmode=disable" \
DMS_TEST_VALKEY_URL="redis://:$password@127.0.0.1:$(port "$valkey" 6379/tcp)" \
DMS_TEST_SOLR_URL="http://any:$password@127.0.0.1:$(port "$solr" 8983/tcp)/solr" "$@"
