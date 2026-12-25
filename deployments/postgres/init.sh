#!/bin/sh
# Runs once, when the database server is created. Roles belong to the server, so
# they cannot be part of a migration.
#   dms_owner  owns the schema, used only by migrations
#   dms_app    used by the DMS; owns nothing and is subject to Row Level Security
set -eu
psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname postgres \
  -v owner="$DMS_OWNER_PASSWORD" -v app="$DMS_APP_PASSWORD" -v keycloak="$KEYCLOAK_DB_PASSWORD" <<'SQL'
CREATE ROLE dms_owner LOGIN PASSWORD :'owner' NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
CREATE ROLE dms_app LOGIN PASSWORD :'app' NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
CREATE ROLE keycloak LOGIN PASSWORD :'keycloak' NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
CREATE DATABASE dms OWNER dms_owner;
CREATE DATABASE keycloak OWNER keycloak;
REVOKE CONNECT, TEMPORARY ON DATABASE dms, keycloak, postgres FROM PUBLIC;
GRANT CONNECT ON DATABASE dms TO dms_app;
SQL
