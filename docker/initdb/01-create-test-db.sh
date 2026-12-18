#!/bin/sh
# Creates the database that tests and load tests run against, so neither can touch
# development data.
#
# Postgres only runs this on a fresh volume. `make db-setup` does the same thing for a
# volume that already exists.
set -e

psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<-EOSQL
	CREATE DATABASE ${POSTGRES_DB}_test OWNER $POSTGRES_USER;
EOSQL
