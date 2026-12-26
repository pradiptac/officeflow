#!/bin/sh
# The file platforms of the tenants: one OpenCloud, one bucket and one S3 key for each.
#   files.sh staging                     create the bucket where uploads wait; can be repeated
#   files.sh add SLUG NAME ADMIN_EMAIL   create the tenant with its files; can be repeated
#   files.sh pending                     start the storage of tenants ordered on the website
#   files.sh prepare                     make empty buckets and volumes for all, for a restore
#   files.sh keys                        new S3 keys for all tenants; can be repeated
#   files.sh opencloud SLUG VERSION      another version of OpenCloud for one tenant, after a copy of its data;
#                                        VERSION can be "pinned" (the one of all others) or "copy" (back to that copy)
#   files.sh start | stop | restart | delete  all of them
set -eu
cd "$(dirname "$0")/.."
keys=.tenants # one file per tenant with its S3 key, never committed

setting() { sed -n "s/^$1=//p" .env; }

setup="-f deployments/opencloud/compose.yaml"
[ ! -e .env ] || [ -z "$(setting DMS_DOMAIN)" ] || setup="$setup -f deployments/production/opencloud.yaml"
image="$([ ! -e .env ] || setting DMS_IMAGES)dms-opencloud"

platform() { # tenant, compose arguments
  tenant=$1; shift
  # shellcheck disable=SC2086 # several arguments
  TENANT=$tenant docker compose -p "dms-files-$tenant" --env-file .env --env-file "$keys/$tenant.env" $setup "$@"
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

copies() { # tenant, command: runs it where the data of its OpenCloud and the copy of it are
  tenant=$1; shift
  docker run --rm --network none --user 0 --entrypoint "" -v "dms-files-${tenant}_config:/config" -v "dms-files-${tenant}_data:/data" \
    -v "dms-files-${tenant}_config-before:/config-before" -v "dms-files-${tenant}_data-before:/data-before" "$image:9.1.2" "$@"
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
staging) bucket staging "$(setting STAGING_SECRET_KEY)" ;;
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
    (umask 077; { grep -v '^S3_SECRET_KEY=' "$file" || true; echo "S3_SECRET_KEY=k$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"; } > "$file.new")
    mv "$file.new" "$file"
    storage "$tenant"
  done
  ;;
opencloud) # Uploads wait meanwhile, and are stored afterwards.
  file="$keys/$2.env"
  [ -e "$file" ] || { echo "There is no tenant $2 here." >&2; exit 1; }
  now=$(sed -n 's/^OPENCLOUD_VERSION=//p' "$file")
  version=$3
  [ "$version" != copy ] || version=$(copies "$2" cat /data-before/.version)
  [ -n "$version" ] || { echo "There is no copy." >&2; exit 1; }
  [ "$version" = pinned ] || docker image inspect "$image:$version" > /dev/null
  platform "$2" stop
  if [ "$3" = copy ]; then
    copies "$2" sh -euc 'for v in config data; do find /$v -mindepth 1 -delete; cp -a /$v-before/. /$v/; done; rm -f /data/.version'
  else
    copies "$2" sh -euc 'for v in config data; do find /$v-before -mindepth 1 -delete; cp -a /$v/. /$v-before/; done; echo "$0" > /data-before/.version' "${now:-pinned}"
  fi
  (umask 077; { grep -v '^OPENCLOUD_VERSION=' "$file"; [ "$version" = pinned ] || echo "OPENCLOUD_VERSION=$version"; } > "$file.new")
  mv "$file.new" "$file"
  platform "$2" up --detach --wait --wait-timeout 300
  ;;
restart) all up --detach --wait --wait-timeout 120 --force-recreate ;;
start)
  for file in "$keys"/*.env; do [ ! -e "$file" ] || certificate "$(basename "$file" .env)"; done
  all up --detach --wait --wait-timeout 120
  ;;
stop) all down ;;
delete)
  all down --volumes
  docker volume ls -q --filter name=^dms-files- | xargs -r docker volume rm > /dev/null # copies of files.sh opencloud
  rm -rf "$keys"
  ;;
*) sed -n '2,11p' "$0"; exit 1 ;;
esac
