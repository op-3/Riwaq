#!/bin/sh
# Runs once, when the data directory is empty. One database and its own roles per product:
# the owner applies migrations, the app role only works with the data.
set -eu

secret() { # secret NAME: from NAME_FILE (Docker secret) or NAME
  eval "file=\${$1_FILE:-}; value=\${$1:-}"
  if [ -n "$file" ]; then cat "$file"; else printf %s "$value"; fi
}

role_and_database() { # database owner owner_password [app app_password]
  psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname postgres \
    -v db="$1" -v owner="$2" -v ownerpw="$3" <<'SQL'
CREATE ROLE :"owner" LOGIN PASSWORD :'ownerpw';
CREATE DATABASE :"db" OWNER :"owner";
REVOKE ALL ON DATABASE :"db" FROM PUBLIC;
SQL
  if [ $# -ge 5 ]; then
    psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname postgres -v db="$1" -v app="$4" -v apppw="$5" <<'SQL'
CREATE ROLE :"app" LOGIN PASSWORD :'apppw';
GRANT CONNECT ON DATABASE :"db" TO :"app";
SQL
  fi
}

role_and_database riwaq_keycloak riwaq_keycloak "$(secret KEYCLOAK_DB_PASSWORD)"
role_and_database riwaq_admin riwaq_admin_owner "$(secret ADMIN_DB_OWNER_PASSWORD)" riwaq_admin_app "$(secret ADMIN_DB_PASSWORD)"
# Portal's own database. Absent from a stack that runs without Portal (the routing and Agent tests set no password).
if [ -n "$(secret PORTAL_DB_PASSWORD)" ]; then
  role_and_database riwaq_portal riwaq_portal_owner "$(secret PORTAL_DB_OWNER_PASSWORD)" riwaq_portal_app "$(secret PORTAL_DB_PASSWORD)"
fi
# Drive's database, when the installation is created with Drive; the Agent makes it when Drive is installed later.
if [ -n "$(secret DRIVE_DB_PASSWORD)" ]; then
  role_and_database riwaq_drive riwaq_drive_owner "$(secret DRIVE_DB_OWNER_PASSWORD)" riwaq_drive_app "$(secret DRIVE_DB_PASSWORD)"
fi
# Meet's, the same way.
if [ -n "$(secret MEET_DB_PASSWORD)" ]; then
  role_and_database riwaq_meet riwaq_meet_owner "$(secret MEET_DB_OWNER_PASSWORD)" riwaq_meet_app "$(secret MEET_DB_PASSWORD)"
fi
