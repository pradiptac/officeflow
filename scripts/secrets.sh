#!/bin/sh
# Changes passwords, keys and certificates (ADR-044, docs/SECURITY.md). Users keep their passwords.
#   secrets.sh list            when each was changed the last time
#   secrets.sh passwords       new passwords between all programs; everything starts again, for about two minutes
#   secrets.sh keys            new keys for sessions, Keycloak, files and seals; the old ones still count
#   secrets.sh finish [now]    a day after "keys": the old keys do not count any more. "now": at once, if a key
#                              was stolen; then everybody must sign in again
#   secrets.sh certificates    new certificates between the programs; everything starts again
#   secrets.sh continue        go on after "passwords", "keys" or "finish" was interrupted
set -eu
cd "$(dirname "$0")/.."
umask 077
next=.env.next # the new settings, until Keycloak knows them
passwords="POSTGRES_PASSWORD DMS_OWNER_PASSWORD DMS_APP_PASSWORD DMS_WORKER_PASSWORD DMS_PLATFORM_PASSWORD DMS_BACKUP_PASSWORD KEYCLOAK_DB_PASSWORD KEYCLOAK_ADMIN_PASSWORD
  KEYCLOAK_TENANTCTL_SECRET VALKEY_PASSWORD S3_ROOT_SECRET_KEY STAGING_SECRET_KEY SOLR_SEARCH_PASSWORD SOLR_INDEX_PASSWORD DMS_METRICS_TOKEN GRAFANA_ADMIN_PASSWORD"
keys="DMS_SECRET DMS_FILES_SECRET DMS_DESTRUCTION_SECRET DMS_PLATFORM_SECRET"

random() { od -An -N24 -tx1 /dev/urandom | tr -d ' \n'; }
setting() { sed -n "s/^$1=//p" .env; }
tenantctl() { docker compose run --rm -T "$@"; }

put() { # name, value, file: replaces a line or adds it. The value is in no process list, because "echo" belongs to the shell.
  { grep -v "^$1=" "$3" || true; echo "$1=$2"; } > "$3.part"
  mv "$3.part" "$3"
}

# Everything after .env has its new content. It can be repeated.
apply() {
  what=$(setting SECRETS_CHANGING)
  [ -n "$what" ] || { echo "There is nothing to continue." >&2; exit 1; }
  docker compose up --detach --wait postgres
  docker compose exec -T postgres sh /docker-entrypoint-initdb.d/10-dms.sh
  docker compose up --detach --wait --wait-timeout 300 s3 keycloak
  scripts/files.sh staging
  if [ "$what" = passwords ]; then
    scripts/files.sh keys
  fi
  tenantctl tenantctl sync # while the programs still have the old keys, Keycloak accepts both
  docker compose up --detach --wait --wait-timeout 300
  if [ -n "$(docker compose --env-file .env -f deployments/monitoring/compose.yaml ps -q prometheus)" ]; then
    docker compose --env-file .env -f deployments/monitoring/compose.yaml --profile charts up --detach --wait --force-recreate # Compose does not see that the token is another one
  fi
  tenantctl tenantctl secrets-changed "$what"
  grep -v '^SECRETS_CHANGING=' .env > .env.part
  mv .env.part .env
}

begin() { # what: a copy of the settings to work on
  [ -z "$(setting SECRETS_CHANGING)" ] || { echo "The last change is not complete. First: scripts/secrets.sh continue" >&2; exit 1; }
  cp .env "$next.part"
  put SECRETS_CHANGING "$1" "$next.part"
}

case "${1:-}" in
list) tenantctl tenantctl secrets ;;
passwords)
  # If the file is there, Keycloak perhaps knows the passwords in it already.
  if [ ! -e "$next" ]; then
    begin passwords
    for name in $passwords; do put "$name" "$(random)" "$next.part"; done
    mv "$next.part" "$next"
  fi
  DMS_KEYCLOAK_NEW_SECRET=$(sed -n 's/^KEYCLOAK_TENANTCTL_SECRET=//p' "$next")
  DMS_KEYCLOAK_NEW_ADMIN_PASSWORD=$(sed -n 's/^KEYCLOAK_ADMIN_PASSWORD=//p' "$next")
  export DMS_KEYCLOAK_NEW_SECRET DMS_KEYCLOAK_NEW_ADMIN_PASSWORD
  tenantctl -e DMS_KEYCLOAK_NEW_SECRET -e DMS_KEYCLOAK_NEW_ADMIN_PASSWORD tenantctl keycloak-passwords
  mv "$next" .env
  apply
  echo "Done. Make a backup now: the last one has the old passwords."
  ;;
keys)
  [ -z "$(setting DMS_SECRET_PREVIOUS)" ] || { echo "The keys from the last change still count. First: scripts/secrets.sh finish" >&2; exit 1; }
  begin keys
  for name in $keys; do
    put "${name}_PREVIOUS" "$(setting "$name")" "$next.part"
    put "$name" "$(random)" "$next.part"
  done
  docker compose stop provisioner # it must not make a seal with the old key after we have asked which was the last
  old=$(tenantctl tenantctl log-key)
  put DMS_AUDIT_OLD_KEYS "$(echo "$(setting DMS_AUDIT_OLD_KEYS) $old" | sed 's/^ //')" "$next.part"
  put DMS_AUDIT_SECRET "$(random)" "$next.part"
  put SECRETS_CHANGED_AT "$(date +%s)" "$next.part"
  mv "$next.part" .env
  apply
  echo "Done. The old keys still count, so that nobody has to sign in again. Tomorrow: scripts/secrets.sh finish"
  ;;
finish)
  [ -n "$(setting DMS_SECRET_PREVIOUS)" ] || { echo "There are no old keys." >&2; exit 1; }
  if [ "${2:-}" != now ] && [ $(($(date +%s) - $(setting SECRETS_CHANGED_AT))) -lt 86400 ]; then
    echo "The keys were changed less than a day ago. Somebody may still be signed in with the old ones." >&2
    exit 1
  fi
  begin finish
  grep -vE '_PREVIOUS=|^SECRETS_CHANGED_AT=' "$next.part" > .env.part
  rm "$next.part"
  mv .env.part .env
  apply
  echo "Done. The old keys do not count any more."
  ;;
certificates)
  docker compose run --rm -T certificates /certify renew
  docker compose restart
  scripts/files.sh restart
  docker compose up --detach --wait --wait-timeout 300
  tenantctl tenantctl secrets-changed certificates
  echo "Done."
  ;;
continue) apply ;;
*) sed -n '2,10p' "$0"; exit 1 ;;
esac
