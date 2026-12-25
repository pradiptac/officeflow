#!/bin/sh
# Creates .env with random development passwords. Existing values are kept, missing ones are added.
set -eu
cd "$(dirname "$0")/.."
umask 077
[ -e .env ] || echo "# Development only. Never commit this file." > .env
for name in POSTGRES_PASSWORD DMS_OWNER_PASSWORD DMS_APP_PASSWORD DMS_WORKER_PASSWORD KEYCLOAK_DB_PASSWORD KEYCLOAK_ADMIN_PASSWORD \
  KEYCLOAK_TENANTCTL_SECRET DMS_SECRET DMS_FILES_SECRET VALKEY_PASSWORD NATS_TOKEN S3_ROOT_SECRET_KEY \
  STAGING_SECRET_KEY SOLR_SEARCH_PASSWORD SOLR_INDEX_PASSWORD; do
  # Starts with a letter: NATS would read some all-digit values as numbers.
  grep -q "^$name=" .env || echo "$name=k$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')" >> .env
done
