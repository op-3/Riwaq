#!/usr/bin/env bash
# Starts the development services, prepares the databases and Keycloak, then runs the Portal, Drive, Meet and Admin backends.
#   scripts/dev.sh                run everything (Ctrl+C stops the backend, the services keep running)
#   scripts/dev.sh setup < file   create the organization and first administrator from JSON
#   scripts/dev.sh stop           stop the services, data is kept
#   scripts/dev.sh app register <id> <version> < manifest.json | app remove <id>
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p .dev
if [ ! -f .dev/env ]; then
  umask 077
  for k in POSTGRES_PASSWORD KEYCLOAK_DB_PASSWORD ADMIN_DB_OWNER_PASSWORD ADMIN_DB_PASSWORD VALKEY_PASSWORD KEYCLOAK_BOOTSTRAP_SECRET KEYCLOAK_SERVICE_SECRET OIDC_CLIENT_SECRET; do
    echo "$k=$(openssl rand -hex 24)"
  done > .dev/env
  echo "SESSION_KEY=$(openssl rand -base64 32)" >> .dev/env
fi
# Secrets added after .dev/env was first written.
for k in PORTAL_DB_OWNER_PASSWORD PORTAL_DB_PASSWORD PORTAL_OIDC_CLIENT_SECRET PORTAL_FEED_SECRET \
  DRIVE_DB_OWNER_PASSWORD DRIVE_DB_PASSWORD DRIVE_OIDC_CLIENT_SECRET DRIVE_FEED_SECRET STORAGE_SECRET_KEY DRIVE_PREVIEW_TOKEN METRICS_TOKEN \
  MEET_DB_OWNER_PASSWORD MEET_DB_PASSWORD MEET_OIDC_CLIENT_SECRET MEET_FEED_SECRET; do
  grep -q "^$k=" .dev/env || echo "$k=$(openssl rand -hex 24)" >> .dev/env
done
grep -q "^PORTAL_SESSION_KEY=" .dev/env || echo "PORTAL_SESSION_KEY=$(openssl rand -base64 32)" >> .dev/env
grep -q "^DRIVE_SESSION_KEY=" .dev/env || echo "DRIVE_SESSION_KEY=$(openssl rand -base64 32)" >> .dev/env
grep -q "^MEET_SESSION_KEY=" .dev/env || echo "MEET_SESSION_KEY=$(openssl rand -base64 32)" >> .dev/env
grep -q "^STORAGE_ACCESS_KEY=" .dev/env || echo "STORAGE_ACCESS_KEY=riwaq-$(openssl rand -hex 8)" >> .dev/env
set -a; . .dev/env; set +a
compose() { docker compose --env-file .dev/env -f infrastructure/compose/dev.yaml "$@"; }
if [ "${1:-}" = stop ]; then compose stop; exit; fi

export PUBLIC_URL="${PUBLIC_URL:-http://localhost:5181/admin}" INTERNAL_URL=http://host.docker.internal:8081 LISTEN=127.0.0.1:8081
export DATABASE_URL="postgres://riwaq_admin_app:$ADMIN_DB_PASSWORD@127.0.0.1:15432/riwaq_admin?sslmode=disable"
export DATABASE_OWNER_URL="postgres://riwaq_admin_owner:$ADMIN_DB_OWNER_PASSWORD@127.0.0.1:15432/riwaq_admin?sslmode=disable"
export VALKEY_ADDR=127.0.0.1:16379 KEYCLOAK_URL=http://localhost:58080 OIDC_ISSUER=http://localhost:58080/realms/riwaq
export METRICS_LISTEN=127.0.0.1:9101 PROMETHEUS_URL=http://127.0.0.1:19090
export INTERNAL_LISTEN=127.0.0.1:8082 KEYCLOAK_BOOTSTRAP_ID=riwaq-bootstrap LOGIN_THEME="${LOGIN_THEME:-riwaq}"
# Portal, as Admin knows it: its sign-in client, its address and the secret it reads the directory with.
export PORTAL_URL="${PORTAL_URL:-http://localhost:5182}" PORTAL_INTERNAL_URL=http://host.docker.internal:8083
# Drive, as an installation that has installed it: its address, its sign-in client and its directory secret.
# Admin registers it and makes its sign-in client when it starts, as it does once the Agent has installed Drive.
export DRIVE_URL="${DRIVE_URL:-http://localhost:5183/drive}" DRIVE_INTERNAL_URL=http://host.docker.internal:8084 DRIVE_ADMIN_URL=http://127.0.0.1:8085
# Meet, the same way. It has no media server or recorder here, so people connect to each other directly; set LIVEKIT_URL,
# LIVEKIT_API_URL, LIVEKIT_KEY and LIVEKIT_SECRET for a LiveKit server of your own, or add it in Admin.
export MEET_URL="${MEET_URL:-http://localhost:5184/meet}" MEET_INTERNAL_URL=http://host.docker.internal:8086 MEET_ADMIN_URL=http://127.0.0.1:8087
export APP_ADDRESSES="portal=$PORTAL_URL,drive=$DRIVE_URL/,meet=$MEET_URL/"
export FEED_SECRETS="portal=$PORTAL_FEED_SECRET,drive=$DRIVE_FEED_SECRET,meet=$MEET_FEED_SECRET"

# Records or forgets an installed product with the backend that is already built, as the installer will.
if [ "${1:-}" = app ]; then exec .dev/admin.exe "$@"; fi
(cd apps/admin/backend && go build -o ../../../.dev/admin.exe ./cmd/admin)
(cd apps/portal/backend && go build -o ../../../.dev/portal.exe ./cmd/portal)
(cd apps/drive/backend && go build -o ../../../.dev/drive.exe ./cmd/drive)
(cd apps/meet/backend && go build -o ../../../.dev/meet.exe ./cmd/meet)
if [ "${1:-}" = setup ]; then exec .dev/admin.exe setup; fi
node scripts/build-keycloak-theme.mjs
compose up -d --wait postgres valkey rustfs
compose up -d --build drive-preview prometheus
# The malware scanner when asked for; Drive is always told where it would be, so that with scanning required and
# no scanner, files wait locked, as they do in production.
if [ "${RIWAQ_DEV_SCANNER:-}" = 1 ]; then compose --profile scanner up -d --wait clamav; fi
compose up -d keycloak
until curl -sf "$KEYCLOAK_URL/realms/master" >/dev/null; do sleep 1; done
# A database made before Portal existed gets Portal's database and roles here; a new one got them from init.sh.
compose exec -T postgres psql -v ON_ERROR_STOP=1 -U postgres -q -v ownerpw="$PORTAL_DB_OWNER_PASSWORD" -v apppw="$PORTAL_DB_PASSWORD" <<'SQL'
SELECT 'CREATE ROLE riwaq_portal_owner LOGIN PASSWORD ' || quote_literal(:'ownerpw') WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'riwaq_portal_owner') \gexec
SELECT 'CREATE ROLE riwaq_portal_app LOGIN PASSWORD ' || quote_literal(:'apppw') WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'riwaq_portal_app') \gexec
SELECT 'CREATE DATABASE riwaq_portal OWNER riwaq_portal_owner' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'riwaq_portal') \gexec
REVOKE ALL ON DATABASE riwaq_portal FROM PUBLIC;
GRANT CONNECT ON DATABASE riwaq_portal TO riwaq_portal_app;
SQL
compose exec -T postgres psql -v ON_ERROR_STOP=1 -U postgres -q -v ownerpw="$DRIVE_DB_OWNER_PASSWORD" -v apppw="$DRIVE_DB_PASSWORD" <<'SQL'
SELECT 'CREATE ROLE riwaq_drive_owner LOGIN PASSWORD ' || quote_literal(:'ownerpw') WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'riwaq_drive_owner') \gexec
SELECT 'CREATE ROLE riwaq_drive_app LOGIN PASSWORD ' || quote_literal(:'apppw') WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'riwaq_drive_app') \gexec
SELECT 'CREATE DATABASE riwaq_drive OWNER riwaq_drive_owner' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'riwaq_drive') \gexec
REVOKE ALL ON DATABASE riwaq_drive FROM PUBLIC;
GRANT CONNECT ON DATABASE riwaq_drive TO riwaq_drive_app;
SQL
compose exec -T postgres psql -v ON_ERROR_STOP=1 -U postgres -q -v ownerpw="$MEET_DB_OWNER_PASSWORD" -v apppw="$MEET_DB_PASSWORD" <<'SQL'
SELECT 'CREATE ROLE riwaq_meet_owner LOGIN PASSWORD ' || quote_literal(:'ownerpw') WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'riwaq_meet_owner') \gexec
SELECT 'CREATE ROLE riwaq_meet_app LOGIN PASSWORD ' || quote_literal(:'apppw') WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'riwaq_meet_app') \gexec
SELECT 'CREATE DATABASE riwaq_meet OWNER riwaq_meet_owner' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'riwaq_meet') \gexec
REVOKE ALL ON DATABASE riwaq_meet FROM PUBLIC;
GRANT CONNECT ON DATABASE riwaq_meet TO riwaq_meet_app;
SQL
# pg_trgm is created by Drive's first migration, which its owner may do on PostgreSQL 13 and later (a trusted extension).
.dev/admin.exe migrate
.dev/admin.exe provision
# Portal runs beside Admin and stops with it; it reads the directory from Admin's private listener.
(
  export METRICS_LISTEN=127.0.0.1:9102
  export PUBLIC_URL="$PORTAL_URL" LISTEN=127.0.0.1:8083 OIDC_CLIENT_SECRET="$PORTAL_OIDC_CLIENT_SECRET" SESSION_KEY="$PORTAL_SESSION_KEY"
  export DATABASE_URL="postgres://riwaq_portal_app:$PORTAL_DB_PASSWORD@127.0.0.1:15432/riwaq_portal?sslmode=disable"
  export DATABASE_OWNER_URL="postgres://riwaq_portal_owner:$PORTAL_DB_OWNER_PASSWORD@127.0.0.1:15432/riwaq_portal?sslmode=disable"
  export DIRECTORY_URL=http://$INTERNAL_LISTEN DIRECTORY_SECRET="$PORTAL_FEED_SECRET"
  exec .dev/portal.exe serve
) &
portal=$!
(
  export METRICS_LISTEN=127.0.0.1:9103
  export PUBLIC_URL="$DRIVE_URL" LISTEN=127.0.0.1:8084 OIDC_CLIENT_SECRET="$DRIVE_OIDC_CLIENT_SECRET" SESSION_KEY="$DRIVE_SESSION_KEY"
  export DATABASE_URL="postgres://riwaq_drive_app:$DRIVE_DB_PASSWORD@127.0.0.1:15432/riwaq_drive?sslmode=disable"
  export DATABASE_OWNER_URL="postgres://riwaq_drive_owner:$DRIVE_DB_OWNER_PASSWORD@127.0.0.1:15432/riwaq_drive?sslmode=disable"
  export DIRECTORY_URL=http://$INTERNAL_LISTEN DIRECTORY_SECRET="$DRIVE_FEED_SECRET" STORAGE_ENDPOINT=http://127.0.0.1:19000
  export PREVIEW_URL=http://127.0.0.1:18090 PREVIEW_TOKEN="$DRIVE_PREVIEW_TOKEN" INTERNAL_LISTEN=127.0.0.1:8085 SCAN_ADDR=127.0.0.1:13310
  .dev/drive.exe migrate && exec .dev/drive.exe serve
) &
drive=$!
(
  export METRICS_LISTEN=127.0.0.1:9104
  export PUBLIC_URL="$MEET_URL" LISTEN=127.0.0.1:8086 OIDC_CLIENT_SECRET="$MEET_OIDC_CLIENT_SECRET" SESSION_KEY="$MEET_SESSION_KEY"
  export DATABASE_URL="postgres://riwaq_meet_app:$MEET_DB_PASSWORD@127.0.0.1:15432/riwaq_meet?sslmode=disable"
  export DATABASE_OWNER_URL="postgres://riwaq_meet_owner:$MEET_DB_OWNER_PASSWORD@127.0.0.1:15432/riwaq_meet?sslmode=disable"
  export DIRECTORY_URL=http://$INTERNAL_LISTEN DIRECTORY_SECRET="$MEET_FEED_SECRET" INTERNAL_LISTEN=127.0.0.1:8087
  unset DRIVE_INTERNAL_URL
  exec .dev/meet.exe serve
) &
meet=$!
# On Windows a signal does not reach a native program, so it is ended by its Windows process ID.
stop_products() {
  local p
  for p in $portal $drive $meet; do
    [ -r /proc/$p/winpid ] && command -v taskkill >/dev/null && taskkill //F //PID "$(cat /proc/$p/winpid)" >/dev/null 2>&1
    kill $p 2>/dev/null || true
  done
}
trap stop_products EXIT
.dev/admin.exe serve
