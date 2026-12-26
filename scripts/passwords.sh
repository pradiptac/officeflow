#!/bin/sh
# Creates .env with random passwords. Existing values are kept, missing ones are added.
set -eu
cd "$(dirname "$0")/.."
umask 077
[ -e .env ] || echo "# Development only. Never commit this file." > .env
for name in POSTGRES_PASSWORD DMS_OWNER_PASSWORD DMS_APP_PASSWORD DMS_WORKER_PASSWORD DMS_PLATFORM_PASSWORD DMS_BACKUP_PASSWORD KEYCLOAK_DB_PASSWORD KEYCLOAK_ADMIN_PASSWORD \
  KEYCLOAK_TENANTCTL_SECRET DMS_SECRET DMS_FILES_SECRET DMS_DESTRUCTION_SECRET DMS_PLATFORM_SECRET DMS_AUDIT_SECRET VALKEY_PASSWORD S3_ROOT_SECRET_KEY \
  STAGING_SECRET_KEY SOLR_SEARCH_PASSWORD SOLR_INDEX_PASSWORD DMS_METRICS_TOKEN GRAFANA_ADMIN_PASSWORD $(grep -q "^DMS_DOMAIN=" .env || echo TEST_PASSWORD); do
  grep -q "^$name=" .env || echo "$name=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')" >> .env
done
