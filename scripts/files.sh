#!/bin/sh
# The file platforms of the tenants in the development stack: one OpenCloud, one bucket
# and one S3 key for each. In production the deployment tool does this work.
#   files.sh staging                     create the bucket where uploads wait; can be repeated
#   files.sh add SLUG NAME ADMIN_EMAIL   create the tenant with its files; can be repeated
#   files.sh pending                     start the storage of tenants ordered on the website
#   files.sh prepare                     make empty buckets and volumes for all, for a restore
#   files.sh keys                        new S3 keys for all tenants; can be repeated
#   files.sh start | stop | restart | delete  all of them
set -eu
cd "$(dirname "$0")/.."
keys=.tenants # one file per tenant with its S3 key, never committed

platform() { # tenant, compose arguments
  tenant=$1; shift
  TENANT=$tenant docker compose -p "dms-files-$tenant" --env-file "$keys/$tenant.env" -f deployments/opencloud/compose.yaml "$@"
}

all() {
  for file in "$keys"/*.env; do
    [ -e "$file" ] || continue
    tenant=$(basename "$file" .env)
    platform "$tenant" "$@"
  done
}

bucket() { # name, key: a bucket with a user of its own, who can use no other bucket
  # The key goes in through the environment, so that it is in no process list here.
  BUCKET=$1 S3_SECRET_KEY=$2 docker compose exec -T -e S3_SECRET_KEY -e BUCKET s3 sh -euc '
    export ADMIN_ACCESS_KEY="$ROOT_ACCESS_KEY" ADMIN_SECRET_KEY="$ROOT_SECRET_KEY" ADMIN_ENDPOINT_URL=https://localhost:7070
    if versitygw admin list-users | grep -q "^$BUCKET "; then
      versitygw admin update-user -a "$BUCKET" -s "$S3_SECRET_KEY" # perhaps it was changed
    else
      versitygw admin create-user -a "$BUCKET" -s "$S3_SECRET_KEY" -r user
    fi
    versitygw admin list-buckets | grep -q "^$BUCKET " || versitygw admin create-bucket --bucket "$BUCKET" --owner "$BUCKET"' > /dev/null
}

certificate() { docker compose run --rm -T certificates /certify "opencloud-$1=1000"; } # tenant

storage() { # tenant: a key, a bucket and an OpenCloud
  mkdir -p -m 700 "$keys"
  [ -e "$keys/$1.env" ] || (umask 077; echo "S3_SECRET_KEY=k$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')" > "$keys/$1.env")
  bucket "tenant-$1" "$(sed -n 's/^S3_SECRET_KEY=//p' "$keys/$1.env")"
  certificate "$1"
  platform "$1" up --detach --wait --wait-timeout 120 --quiet-pull
}

case "${1:-}" in
staging) bucket staging "$(sed -n 's/^STAGING_SECRET_KEY=//p' .env)" ;;
add)
  docker compose run --rm -T tenantctl create "$2" "$3" "$4"
  storage "$2"
  docker compose run --rm -T tenantctl connect "$2" "https://opencloud-$2:9200"
  ;;
pending)
  for tenant in $(docker compose run --rm -T tenantctl waiting); do storage "$tenant"; done
  ;;
prepare)
  "$0" staging
  for file in "$keys"/*.env; do
    [ -e "$file" ] || continue
    bucket "tenant-$(basename "$file" .env)" "$(sed -n 's/^S3_SECRET_KEY=//p' "$file")"
    certificate "$(basename "$file" .env)"
  done
  all create
  ;;
keys)
  for file in "$keys"/*.env; do
    [ -e "$file" ] || continue
    tenant=$(basename "$file" .env)
    (umask 077; echo "S3_SECRET_KEY=k$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')" > "$file.new")
    mv "$file.new" "$file"
    storage "$tenant"
  done
  ;;
restart) all up --detach --wait --wait-timeout 120 --force-recreate ;;
start)
  for file in "$keys"/*.env; do [ ! -e "$file" ] || certificate "$(basename "$file" .env)"; done
  all up --detach --wait --wait-timeout 120
  ;;
stop) all down ;;
delete)
  all down --volumes
  rm -rf "$keys"
  ;;
*) sed -n '2,9p' "$0"; exit 1 ;;
esac
