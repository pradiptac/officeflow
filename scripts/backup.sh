#!/bin/sh
# Backups of the whole platform (ADR-038, docs/BACKUP.md).
#   backup.sh keys FILE             make the keys; FILE is for restoring and must be kept elsewhere
#   backup.sh store                 development only: keep the backups on this computer
#   backup.sh run                   make a backup and remove old ones; at least once a day
#   backup.sh note                  store which documents were destroyed; every few minutes
#   backup.sh list [FILE]           all backups; FILE has the keys, where there is no .env
#   backup.sh check [all]           whether nothing is missing; all: read everything and compare it
#   backup.sh restore FILE [ID]     restore the newest backup, or this one, on an empty computer
set -eu
cd "$(dirname "$0")/.."
umask 077

program() { # environment files, --, options and arguments of docker compose
  files=
  while [ "$1" != -- ]; do files="$files --env-file $1"; shift; done
  shift
  # shellcheck disable=SC2086 # several arguments
  docker compose $files -f deployments/backup/compose.yaml "$@"
}

setting() { sed -n "s/^$1=//p" .env; }

volumes() { # the options that show the program the OpenCloud of every tenant; "ro" to only read it
  for file in .tenants/*.env; do
    [ -e "$file" ] || continue
    tenant=$(basename "$file" .env)
    for name in config data; do
      # Docker would make a missing one, and an empty backup of it would look right.
      docker volume inspect "dms-files-${tenant}_$name" > /dev/null
      printf ' --volume dms-files-%s_%s:/volumes/%s/%s%s' "$tenant" "$name" "$tenant" "$name" "${1:+:$1}"
    done
  done
}

# Without .env the tag of the repository says which images belong to these scripts.
if [ ! -e .env ] && version=$(git describe --tags --exact-match 2> /dev/null); then
  export DMS_VERSION="${version#v}"
fi

case "${1:-}" in
keys)
  file=${2:?the file for the keys that must be kept elsewhere}
  [ ! -e "$file" ] || { echo "$file exists already." >&2; exit 1; }
  [ -z "$(setting DMS_BACKUP_RECIPIENT)" ] || { echo "There are keys already. With new ones the old backups could not be continued: see docs/BACKUP.md." >&2; exit 1; }
  for name in DMS_BACKUP_URL DMS_BACKUP_ACCESS_KEY DMS_BACKUP_SECRET_KEY; do
    [ -n "$(setting $name)" ] || { echo "$name must be in .env first." >&2; exit 1; }
  done
  keys=$(program .env -- run --rm -T reader keys)
  {
    echo "# With this file everybody can read the backups, and without it nobody can. Keep it in two"
    echo "# safe places outside of the server, and never on it."
    grep -E '^DMS_(BACKUP_(URL|ACCESS_KEY|SECRET_KEY)|IMAGES|PULL)=' .env
    echo "$keys" | sed '1,/^$/d'
  } > "$file"
  echo "$keys" | sed '/^$/,$d' >> .env
  echo "The keys are in $file. Take it away from this computer now."
  ;;
store)
  grep -q '^DMS_BACKUP_URL=' .env || {
    echo "DMS_BACKUP_URL=https://store:7070/dms-backup"
    echo "DMS_BACKUP_ACCESS_KEY=backup"
    echo "DMS_BACKUP_SECRET_KEY=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"
  } >> .env
  program "${2:-.env}" -- --profile store up --detach --wait store
  ;;
run)
  options=$(volumes ro)
  # shellcheck disable=SC2046,SC2086 # several arguments
  tar -cf - .env .tenants $(ls -d .env.dns .https 2> /dev/null || true) | program .env -- run --rm -T $options backup run
  ;;
note) program .env -- run --rm -T backup note ;;
list) program "${2:-.env}" -- run --rm -T reader list ;;
check) program .env -- run --rm -T reader check ${2:+all} ;;
restore)
  recovery=${2:?the file with the keys}
  [ -r "$recovery" ] || { echo "$recovery cannot be read." >&2; exit 1; }
  [ ! -e .env ] && [ ! -e .tenants ] && [ -z "$(docker volume ls -q --filter name='^dms_' --filter name='^dms-files-')" ] || {
    echo "There is something here already, and a restore never overwrites. See docs/BACKUP.md." >&2; exit 1; }
  id=${3:-$(program "$recovery" -- run --rm -T reader newest)}
  echo "Restoring $id"
  secrets=$(mktemp)
  trap 'rm -f "$secrets"' EXIT
  program "$recovery" -- run --rm -T reader secrets "$id" > "$secrets"
  tar -xf "$secrets" .env .tenants
  tar -xf "$secrets" --exclude .env --exclude .tenants # on a real server also the certificate for browsers
  if [ -n "$(setting DMS_DOMAIN)" ] && [ -n "${DMS_VERSION:-}" ]; then # it can be newer than the backup
    { grep -v '^DMS_VERSION=' .env; echo "DMS_VERSION=$DMS_VERSION"; } > .env.part
    mv .env.part .env
  fi
  docker compose up --wait postgres s3 keycloak-tls # the last one only for its network, which each OpenCloud needs
  scripts/files.sh prepare
  options=$(volumes)
  DMS_RESTORE_DATABASE_URL="postgres://postgres:$(setting POSTGRES_PASSWORD)@postgres:5432/dms?sslmode=verify-full"
  export DMS_RESTORE_DATABASE_URL
  # shellcheck disable=SC2086 # several arguments
  program .env "$recovery" -- run --rm -T $options backup restore "$id"
  docker compose up migrate --exit-code-from migrate
  program "$recovery" -- run --rm -T reader destroyed | docker compose run --rm -T tenantctl after-restore
  docker compose up --wait --wait-timeout 300
  scripts/files.sh start
  docker compose run --rm -T tenantctl check-all
  echo "Everything runs again as it was at $id (UTC). What is to be done now: docs/BACKUP.md"
  ;;
*) sed -n '2,9p' "$0"; exit 1 ;;
esac
