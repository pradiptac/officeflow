#!/bin/sh
# Creates .env with random development passwords. An existing file is kept.
set -eu
cd "$(dirname "$0")/.."
[ ! -e .env ] || exit 0
umask 077
{
  echo "# Development only. Never commit this file."
  for name in POSTGRES_PASSWORD DMS_OWNER_PASSWORD DMS_APP_PASSWORD KEYCLOAK_DB_PASSWORD KEYCLOAK_ADMIN_PASSWORD \
    VALKEY_PASSWORD NATS_TOKEN S3_SECRET_KEY DMS_SERVICE_CLIENT_SECRET DMS_PROVISIONER_CLIENT_SECRET; do
    # Starts with a letter: NATS would read some all-digit values as numbers.
    echo "$name=k$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"
  done
} > .env.tmp
mv .env.tmp .env
echo "Created .env with random passwords"
