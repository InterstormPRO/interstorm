#!/bin/sh
# Creates the two roles the knowledge-base database uses (phase 4, task 4.2).
#
# The postgres image runs every /docker-entrypoint-initdb.d/*.sh on the first
# boot of an empty data directory, as the superuser, against POSTGRES_DB --
# this file is mounted there by docker-compose.{dev,prod,e2e}.yml. It has to
# run here rather than inside the API because creating a role is cluster-wide
# and pgvector is not a trusted extension: both need superuser, and kb_app is
# deliberately neither.
#
# What it creates:
#   kb_app     -- schema owner. The API connects with it to migrate and write.
#                 Making it the database owner gives it CREATE on the public
#                 schema (which PG15+ maps to pg_database_owner).
#   kb_reader  -- SELECT only. The API connects with it for search.
#   vector, pg_trgm -- extensions (HNSW index and the ILIKE fallback).
#
# The migration itself grants kb_reader SELECT on every table; this script
# only makes the role exist. Re-running on an existing data directory is a
# no-op as far as Docker is concerned, so a password change needs
#   docker compose exec kb psql -U postgres -c "ALTER ROLE kb_app PASSWORD '...'"
# plus the matching KB_APP_DSN update.
#
# Idempotent, and meant to be re-run: install.sh/upgrade.sh execute it again
# after start-up to cover the case Docker's entrypoint never handles — a data
# directory that already existed, which is when the roles are missing. The
# Helm chart carries a copy of this script as a ConfigMap
# (deploy/helm/interstorm/templates/knowledgebase/init-configmap.yaml) because Helm
# cannot read files outside the chart; keep the two identical.
set -eu

: "${KB_APP_PASSWORD:?KB_APP_PASSWORD is required}"
: "${KB_READER_PASSWORD:?KB_READER_PASSWORD is required}"
: "${POSTGRES_DB:?POSTGRES_DB is required}"
: "${POSTGRES_USER:=postgres}"

psql \
	--username "$POSTGRES_USER" \
	--dbname "$POSTGRES_DB" \
	--set ON_ERROR_STOP=1 \
	--set app_password="$KB_APP_PASSWORD" \
	--set reader_password="$KB_READER_PASSWORD" \
	--set dbname="$POSTGRES_DB" <<'EOSQL'
-- Roles ----------------------------------------------------------------------
-- format() + :'var' keeps the password out of this file and out of the server
-- log; psql's :'app_password' is quote_literal-ed by the client.
SELECT format('CREATE ROLE kb_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD %L', :'app_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'kb_app')\gexec
SELECT format('ALTER ROLE kb_app WITH LOGIN PASSWORD %L', :'app_password')
WHERE EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'kb_app')\gexec

SELECT format('CREATE ROLE kb_reader LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD %L', :'reader_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'kb_reader')\gexec
SELECT format('ALTER ROLE kb_reader WITH LOGIN PASSWORD %L', :'reader_password')
WHERE EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'kb_reader')\gexec

-- Ownership and connection rights --------------------------------------------
-- kb_app owns the database so the public schema's CREATE privilege (owned by
-- pg_database_owner) is its; kb_reader gets nothing but CONNECT and USAGE.
SELECT format('ALTER DATABASE %I OWNER TO kb_app', :'dbname')\gexec
SELECT format('GRANT CONNECT, TEMPORARY ON DATABASE %I TO kb_reader', :'dbname')\gexec
SELECT format('REVOKE ALL ON DATABASE %I FROM PUBLIC', :'dbname')\gexec
SELECT format('GRANT CONNECT ON DATABASE %I TO kb_app', :'dbname')\gexec

GRANT USAGE ON SCHEMA public TO kb_reader;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;

-- Extensions ----------------------------------------------------------------
-- pgvector is not a trusted extension, so these must be created by a
-- superuser. They live in the public schema, which kb_app then owns; the
-- extension objects themselves stay owned by the superuser, which is fine --
-- nothing in the API alters or drops them.
CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pg_trgm;
EOSQL
