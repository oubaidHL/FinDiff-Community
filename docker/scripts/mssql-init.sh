#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# The official MSSQL image has no built-in init-script hook (unlike the
# postgres/mysql images), so this runs as a one-shot compose service that
# waits for the server to accept connections, then applies the seed SQL.
set -e

HOST="${MSSQL_HOST:-mssql}"
PASSWORD="${SA_PASSWORD:?SA_PASSWORD is required}"

echo "Waiting for MSSQL at $HOST to accept connections..."
until /opt/mssql-tools18/bin/sqlcmd -C -S "$HOST" -U sa -P "$PASSWORD" -Q "SELECT 1" >/dev/null 2>&1; do
    sleep 2
done

echo "Applying seed data..."
/opt/mssql-tools18/bin/sqlcmd -C -S "$HOST" -U sa -P "$PASSWORD" -i /seed/init.sql
echo "MSSQL seed complete."
