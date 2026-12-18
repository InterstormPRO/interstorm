#!/bin/sh
set -e

# Create plugin directories with correct ownership
echo "Initializing plugin directories..."
mkdir -p /plugins /plugins-frontend /plugins-mcp /plugins-skills
chown -R app:app /plugins /plugins-frontend /plugins-mcp /plugins-skills
chmod -R 755 /plugins /plugins-frontend /plugins-mcp /plugins-skills

# Interstorm site hosting: the API writes each published site's dist into the
# sites_hosting volume the gateway serves read-only, but a named volume is
# created root-owned on a fresh install and this process runs as the app user
# below — without this chown the first publish fails on
# "place dist: mkdir /var/www/sites: permission denied". Honors the same
# override the config layer reads (INTERSTORM_SITES_HOSTING_DIR).
SITES_DIR="${INTERSTORM_SITES_HOSTING_DIR:-/var/www/sites}"
echo "Initializing site hosting directory ${SITES_DIR}..."
mkdir -p "$SITES_DIR"
chown -R app:app "$SITES_DIR"
chmod -R 755 "$SITES_DIR"

echo "Starting API as app user..."
exec su-exec app:app /app/api "$@"
