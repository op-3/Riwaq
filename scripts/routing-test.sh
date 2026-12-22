#!/usr/bin/env bash
# Proves both address layouts with the real pieces: the Admin image, Keycloak in production mode and Caddy with
# a certificate, then a browser.
#   scripts/routing-test.sh                 both layouts, one after the other
#   scripts/routing-test.sh single-domain   https://riwaq.localhost:18443/ (Portal), /admin/ and /sso/
#   scripts/routing-test.sh subdomains      https://portal.riwaq.localhost:18443, https://admin.riwaq.localhost:18443 and https://sso.riwaq.localhost:18443
#   scripts/routing-test.sh apps            Drive's and Meet's routes in both layouts, before and after they are
#                                           installed: the real Caddy files, with stand-ins that say which service answered
# KEEP=1 leaves the last stack running. Its containers and its one volume are named riwaq-routing-*; removing the
# stack removes only those, and nothing else on this machine is touched.
set -euo pipefail
cd "$(dirname "$0")/.."
export MSYS_NO_PATHCONV=1
work=.dev/routing; mkdir -p $work/certs $work/run
export RIWAQ_PORT="${RIWAQ_PORT:-18443}" RIWAQ_SUBNET="${RIWAQ_SUBNET:-172.31.250.0/24}"

# Each secret is made once; one that an older version of this script did not make is added.
umask 077; touch $work/env
for k in POSTGRES_PASSWORD KEYCLOAK_DB_PASSWORD ADMIN_DB_OWNER_PASSWORD ADMIN_DB_PASSWORD VALKEY_PASSWORD KEYCLOAK_BOOTSTRAP_SECRET KEYCLOAK_SERVICE_SECRET OIDC_CLIENT_SECRET OWNER_PASSWORD \
  PORTAL_DB_OWNER_PASSWORD PORTAL_DB_PASSWORD PORTAL_OIDC_CLIENT_SECRET PORTAL_FEED_SECRET; do
  grep -q "^$k=" $work/env || echo "$k=$(openssl rand -hex 24)" >> $work/env
done
for k in SESSION_KEY PORTAL_SESSION_KEY; do grep -q "^$k=" $work/env || echo "$k=$(openssl rand -base64 32)" >> $work/env; done
umask 022
# The secret Admin shows the Agent. Read by Admin's user inside the container; the directory is ignored by Git.
[ -f $work/agent-token ] || { openssl rand -hex 32 > $work/agent-token; chmod 644 $work/agent-token; }
set -a; . $work/env; set +a

# A certificate authority of this test's own, as an organization would have, and one certificate for all names.
if ! grep -q meet.riwaq.localhost $work/certs/site.ext 2>/dev/null; then
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 30 -subj "/CN=Riwaq routing test authority" \
    -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign" -keyout $work/certs/ca.key -out $work/certs/ca.pem 2>/dev/null
  openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj "/CN=riwaq.localhost" -keyout $work/certs/site.key -out $work/certs/site.csr 2>/dev/null
  printf 'subjectAltName=DNS:riwaq.localhost,DNS:admin.riwaq.localhost,DNS:sso.riwaq.localhost,DNS:portal.riwaq.localhost,DNS:drive.riwaq.localhost,DNS:meet.riwaq.localhost\nextendedKeyUsage=serverAuth\n' > $work/certs/site.ext
  openssl x509 -req -in $work/certs/site.csr -CA $work/certs/ca.pem -CAkey $work/certs/ca.key -CAcreateserial -days 30 -extfile $work/certs/site.ext -out $work/certs/site.pem 2>/dev/null
  chmod 644 $work/certs/site.key # read by Caddy's user inside the container; the directory is ignored by Git
fi
# The browser accepts exactly this key and no other unverifiable certificate.
RIWAQ_SPKI=$(openssl x509 -in $work/certs/site.pem -pubkey -noout | openssl pkey -pubin -outform der | openssl dgst -sha256 -binary | openssl enc -base64)
export RIWAQ_SPKI RIWAQ_CA="$(pwd -W 2>/dev/null || pwd)/$work/certs/ca.pem"

# The products' routes. Each stand-in answers "<service> <path>", so the path Drive receives is checked too.
app_routes() {
  local net=riwaq-routing-stub caddy=riwaq-routing-edge failed=0
  docker network create --label riwaq.env=routing-test $net >/dev/null 2>&1 || true
  for svc in admin portal drive meet livekit keycloak; do
    docker rm -f "riwaq-routing-$svc-stub" >/dev/null 2>&1 || true
    docker run -d --name "riwaq-routing-$svc-stub" --label riwaq.env=routing-test --network $net --network-alias $svc caddy:2.11.9-alpine \
      sh -c "printf ':8080, :7880 {\n\trespond \"$svc {path}\"\n}\n' > /tmp/stub && exec caddy run --adapter caddyfile --config /tmp/stub" >/dev/null
  done
  check() { # check LAYOUT_ENV... -- HOST PATH WANT
    local args=() host path want got
    while [ "$1" != -- ]; do args+=(-e "$1"); shift; done; shift
    docker rm -f $caddy >/dev/null 2>&1 || true
    docker run -d --name $caddy --label riwaq.env=routing-test --network $net -p "127.0.0.1:$RIWAQ_PORT:443" \
      -e RIWAQ_TLS="/certs/site.pem /certs/site.key" -e RIWAQ_DEFAULT_SNI=riwaq.localhost "${args[@]}" \
      -v "$(pwd -W 2>/dev/null || pwd)/infrastructure/caddy:/etc/caddy:ro" -v "$(pwd -W 2>/dev/null || pwd)/$work/certs:/certs:ro" \
      caddy:2.11.9-alpine caddy run --config "/etc/caddy/$layout_file" --adapter caddyfile >/dev/null
    ask() { curl -s --ssl-no-revoke --cacert $work/certs/ca.pem --resolve "$1:$RIWAQ_PORT:127.0.0.1" "https://$1:$RIWAQ_PORT$2" 2>/dev/null; }
    for i in $(seq 1 30); do ask "$1" / >/dev/null && break; sleep 1; done
    while [ $# -gt 0 ]; do
      host=$1 path=$2 want=$3; shift 3
      # A name with no site gets no answer at all (or an empty one): "none".
      got="$(ask "$host" "$path")" || got=""
      [ -n "$got" ] || got=none
      if [ "$got" = "$want" ]; then echo "  ok   $host$path -> $got"; else echo "  FAIL $host$path -> $got (wanted $want)"; failed=1; fi
    done
  }
  echo "Drive's routes, one domain, Drive not installed"
  layout_file=single-domain.caddy check RIWAQ_SITE=riwaq.localhost RIWAQ_APPS= -- riwaq.localhost /drive/ "portal /drive/" riwaq.localhost /drive/api/v1/me "portal /drive/api/v1/me"
  echo "Drive's routes, one domain, Drive installed"
  layout_file=single-domain.caddy check RIWAQ_SITE=riwaq.localhost RIWAQ_APPS=drive -- riwaq.localhost /drive/ "drive /" riwaq.localhost /drive/api/v1/me "drive /api/v1/me" \
    riwaq.localhost /drives "portal /drives" riwaq.localhost / "portal /" riwaq.localhost /admin/x "admin /x"
  local hosts=(RIWAQ_ADMIN_HOST=admin.riwaq.localhost RIWAQ_SSO_HOST=sso.riwaq.localhost RIWAQ_PORTAL_HOST=portal.riwaq.localhost)
  echo "Drive's routes, a domain each, Drive not installed"
  layout_file=subdomains.caddy check "${hosts[@]}" RIWAQ_DRIVE_HOST= -- portal.riwaq.localhost / "portal /" drive.riwaq.localhost / none
  echo "Drive's routes, a domain each, Drive installed"
  layout_file=subdomains.caddy check "${hosts[@]}" RIWAQ_DRIVE_HOST=drive.riwaq.localhost -- drive.riwaq.localhost /api/v1/me "drive /api/v1/me" \
    portal.riwaq.localhost / "portal /" admin.riwaq.localhost / "admin /"
  # Of the media server only the way into a meeting is reachable: never its interface for programs.
  echo "Meet's routes, one domain, Meet not installed"
  layout_file=single-domain.caddy check RIWAQ_SITE=riwaq.localhost RIWAQ_APPS=drive -- riwaq.localhost /meet/ "portal /meet/" riwaq.localhost /meet/media/rtc "portal /meet/media/rtc"
  echo "Meet's routes, one domain, Meet without a media server"
  layout_file=single-domain.caddy check RIWAQ_SITE=riwaq.localhost RIWAQ_APPS=drive,meet -- riwaq.localhost /meet/123456789 "meet /123456789" riwaq.localhost /meet/media/rtc "meet /media/rtc" \
    riwaq.localhost /meetings "portal /meetings" riwaq.localhost /drive/ "drive /"
  echo "Meet's routes, one domain, Meet with a media server"
  layout_file=single-domain.caddy check RIWAQ_SITE=riwaq.localhost RIWAQ_APPS=drive,meet,meet-media -- riwaq.localhost /meet/media/rtc "livekit /rtc" riwaq.localhost /meet/media/rtc/v1/validate "livekit /rtc/v1/validate" \
    riwaq.localhost /meet/media/twirp/livekit.RoomService/ListRooms "meet /media/twirp/livekit.RoomService/ListRooms" riwaq.localhost /meet/api/v1/me "meet /api/v1/me"
  echo "Meet's routes, a domain each, Meet not installed"
  layout_file=subdomains.caddy check "${hosts[@]}" RIWAQ_DRIVE_HOST=drive.riwaq.localhost RIWAQ_MEET_HOST= RIWAQ_APPS=drive -- drive.riwaq.localhost /media/rtc "drive /media/rtc" meet.riwaq.localhost / none
  echo "Meet's routes, a domain each, Meet with a media server"
  layout_file=subdomains.caddy check "${hosts[@]}" RIWAQ_DRIVE_HOST=drive.riwaq.localhost RIWAQ_MEET_HOST=meet.riwaq.localhost RIWAQ_APPS=drive,meet,meet-media -- meet.riwaq.localhost /media/rtc/v1 "livekit /rtc/v1" \
    meet.riwaq.localhost /media/twirp/x "meet /media/twirp/x" meet.riwaq.localhost /123456789 "meet /123456789" drive.riwaq.localhost /media/rtc "drive /media/rtc" portal.riwaq.localhost /media/rtc "portal /media/rtc"
  docker rm -f $caddy $(for svc in admin portal drive meet livekit keycloak; do echo "riwaq-routing-$svc-stub"; done) >/dev/null 2>&1
  docker network rm $net >/dev/null 2>&1 || true
  [ $failed = 0 ] || { echo "the products' routes are not right"; exit 1; }
}
if [ "${1:-}" = apps ]; then app_routes; exit 0; fi

node scripts/build-keycloak-theme.mjs
docker build -q -f infrastructure/docker/admin.Dockerfile -t riwaq-admin:routing-test --label riwaq.env=routing-test . >/dev/null
docker build -q -f infrastructure/docker/agent.Dockerfile -t riwaq-agent:routing-test --label riwaq.env=routing-test . >/dev/null
docker build -q -f infrastructure/docker/portal.Dockerfile -t riwaq-portal:routing-test --label riwaq.env=routing-test . >/dev/null

compose() { docker compose -p riwaq-routing --env-file $work/env --env-file $work/layout.env -f infrastructure/compose/routing-test.yaml "$@"; }
# The certificate is checked against the test authority. That authority publishes no revocation list, which
# Windows' curl would otherwise insist on.
reach() { curl -s --ssl-no-revoke --cacert $work/certs/ca.pem --resolve "$1:$RIWAQ_PORT:127.0.0.1" -o /dev/null -w '%{http_code}' "https://$1:$RIWAQ_PORT$2" || true; }

run() {
  export RIWAQ_LAYOUT=$1
  # The addresses, Caddy file and TLS setting are what the Agent writes for these answers during installation
  # (install.configure), not values of this script's own.
  if [ "$1" = single-domain ]; then
    answers="layout=single-domain site=riwaq.localhost"; admin_host=riwaq.localhost admin_path=/admin
  else
    answers="layout=subdomains adminHost=admin.riwaq.localhost ssoHost=sso.riwaq.localhost portalHost=portal.riwaq.localhost"; admin_host=admin.riwaq.localhost admin_path=
  fi
  # shellcheck disable=SC2086
  docker run --rm --network none riwaq-agent:routing-test env $answers tls=own lang=en port=$RIWAQ_PORT > $work/layout.env
  while IFS='=' read -r k v; do export "$k=$v"; done < $work/layout.env # values may hold spaces
  compose down --volumes --remove-orphans >/dev/null 2>&1 || true
  trap '[ -n "${KEEP:-}" ] || { compose logs --no-color > "$work/$RIWAQ_LAYOUT.log" 2>&1; compose down --volumes --remove-orphans >/dev/null 2>&1; }' EXIT
  compose up -d --wait postgres valkey
  compose up -d keycloak
  compose run --rm admin migrate
  for i in $(seq 1 90); do compose run --rm admin provision >/dev/null 2>&1 && break; [ "$i" = 90 ] && { echo "Keycloak did not become ready"; exit 1; }; sleep 2; done
  printf '{"organizationEn":"Wahat Authority","organizationAr":"هيئة الواحات","domain":"wahat.example","lang":"en","timeZone":"Asia/Riyadh","firstName":"Noura","lastName":"Al-Harbi","email":"noura@wahat.example","password":"%s"}' "$OWNER_PASSWORD" \
    | compose run --rm -T admin setup
  compose up -d agent admin
  compose run --rm portal migrate
  compose up -d portal caddy
  for i in $(seq 1 60); do [ "$(reach $admin_host $admin_path/readyz)" = 200 ] && break; [ "$i" = 60 ] && { echo "Admin did not become ready behind Caddy"; exit 1; }; sleep 2; done
  portal_host=${RIWAQ_PORTAL_HOST:-$RIWAQ_SITE}
  for i in $(seq 1 60); do [ "$(reach $portal_host /readyz)" = 200 ] && break; [ "$i" = 60 ] && { echo "Portal did not become ready behind Caddy"; exit 1; }; sleep 2; done
  # New containers give the host new interfaces whose addresses settle a few seconds later, and Chrome fails every
  # request in flight when they change (ERR_NETWORK_CHANGED). Wait until they have been the same for 3 seconds.
  local same=0 before now
  before="$(ip -o addr 2>/dev/null || true)"
  for i in $(seq 1 30); do
    sleep 1; now="$(ip -o addr 2>/dev/null || true)"
    if [ "$now" = "$before" ]; then same=$((same + 1)); [ $same -ge 3 ] && break; else same=0; before="$now"; fi
  done
  npx playwright test -c tests/routing/playwright.config.ts --reporter=line
  [ -n "${KEEP:-}" ] || { compose logs --no-color > "$work/$1.log" 2>&1; compose down --volumes --remove-orphans; }
  trap - EXIT
}

app_routes
for layout in ${1:-single-domain subdomains}; do
  case $layout in single-domain|subdomains) run "$layout" ;; *) echo "unknown layout: $layout"; exit 2 ;; esac
done
