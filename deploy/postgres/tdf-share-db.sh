#!/bin/sh
# Creates the tdf_share role and database in the shared Postgres, or updates
# the role's password if they already exist. Runs at every start of the
# stack, so it also upgrades installs that predate the database.
set -eu

: "${TDF_SHARE_DB_PASSWORD:?set TDF_SHARE_DB_PASSWORD}"

psql -v ON_ERROR_STOP=1 -v pw="$TDF_SHARE_DB_PASSWORD" <<'SQL'
SELECT 'CREATE ROLE tdf_share LOGIN'
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'tdf_share')
\gexec
ALTER ROLE tdf_share PASSWORD :'pw';
SELECT 'CREATE DATABASE tdf_share OWNER tdf_share'
WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = 'tdf_share')
\gexec
-- Only tdf_share may connect to its database.
REVOKE CONNECT ON DATABASE tdf_share FROM PUBLIC;
SQL
echo "tdf_share database is ready"
