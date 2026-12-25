#!/bin/sh
# Creates .env with random development passwords. Existing values are kept, missing ones are added.
set -eu
cd "$(dirname "$0")/.."
umask 077
[ -e .env ] || echo "# Development only. Never commit this file." > .env
for name in POSTGRES_PASSWORD DMS_OWNER_PASSWORD DMS_APP_PASSWORD KEYCLOAK_DB_PASSWORD KEYCLOAK_ADMIN_PASSWORD \
  KEYCLOAK_TENANTCTL_SECRET DMS_SECRET VALKEY_PASSWORD NATS_TOKEN S3_SECRET_KEY \
  DMS_SERVICE_CLIENT_SECRET DMS_PROVISIONER_CLIENT_SECRET; do
  # Starts with a letter: NATS would read some all-digit values as numbers.
  grep -q "^$name=" .env || echo "$name=k$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')" >> .env
done
