#!/bin/sh
# Creates the database roles and sets their passwords. Runs when the database server is
# created, and again with every "make dev", so that new roles reach existing servers.
# Roles belong to the server, so they cannot be part of a migration.
#   dms_owner     owns the schema, used only by migrations and tenantctl
#   dms_app       used by the API; owns nothing and is subject to Row Level Security
#   dms_worker    used by the worker; the same, with rights on fewer tables
#   dms_platform  used by the administration of the platform; sees tenants, not their data
#   dms_backup    used by the program for backups; can read everything, and change nothing
set -eu
psql -v ON_ERROR_STOP=1 --quiet --username postgres --dbname postgres \
  -v superuser="$POSTGRES_PASSWORD" -v owner="$DMS_OWNER_PASSWORD" -v app="$DMS_APP_PASSWORD" -v worker="$DMS_WORKER_PASSWORD" -v platform="$DMS_PLATFORM_PASSWORD" -v backup="$DMS_BACKUP_PASSWORD" -v keycloak="$KEYCLOAK_DB_PASSWORD" <<'SQL'
SELECT format('CREATE ROLE %I', r) FROM unnest(ARRAY['dms_owner', 'dms_app', 'dms_worker', 'dms_platform', 'dms_backup', 'keycloak']) r
  WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = r) \gexec
ALTER ROLE postgres PASSWORD :'superuser';
ALTER ROLE dms_owner LOGIN PASSWORD :'owner' NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
ALTER ROLE dms_app LOGIN PASSWORD :'app' NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
ALTER ROLE dms_worker LOGIN PASSWORD :'worker' NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
ALTER ROLE dms_platform LOGIN PASSWORD :'platform' NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
ALTER ROLE dms_backup LOGIN PASSWORD :'backup' NOSUPERUSER BYPASSRLS NOCREATEDB NOCREATEROLE;
GRANT pg_read_all_data TO dms_backup;
ALTER ROLE keycloak LOGIN PASSWORD :'keycloak' NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
SELECT format('CREATE DATABASE %I OWNER %I', d, o) FROM (VALUES ('dms', 'dms_owner'), ('keycloak', 'keycloak')) v (d, o)
  WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = d) \gexec
REVOKE CONNECT, TEMPORARY ON DATABASE dms, keycloak, postgres FROM PUBLIC;
GRANT CONNECT ON DATABASE dms TO dms_app, dms_worker, dms_platform, dms_backup;
GRANT CONNECT ON DATABASE keycloak TO dms_backup;
SQL
