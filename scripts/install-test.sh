#!/usr/bin/env bash
# Installs Riwaq the way a customer would, on a disposable server, and sets it up through the wizard in a browser.
#   scripts/install-test.sh
# The "server" is a privileged container named riwaq-install-test (Ubuntu 24.04 with systemd, no Docker). The
# installer runs inside it from a release bundle built here, installs Docker from Docker's repository, and the
# browser test goes through every setup step and signs in to the installed Admin.
# Everything it makes is named riwaq-install-test or labelled riwaq.env=install-test; KEEP=1 leaves it running.
# RIWAQ_TEST_LAYOUT=subdomains gives every app an address of its own instead, and only that layout is tested.
# It listens on $RIWAQ_TEST_BIND (127.0.0.2 by default, so that an installation at 127.0.0.1 is left alone) with ports
# 80 and 443, takes media on an address of this computer that a browser can send to, and needs the internet (Docker's repository and the pinned images).
set -euo pipefail
cd "$(dirname "$0")/.."
export MSYS_NO_PATHCONV=1
work=.dev/install-test
export RIWAQ_TEST_BIND="${RIWAQ_TEST_BIND:-127.0.0.2}"
# Browsers never send media to a loopback address: an internal network of this computer is used, else any it has.
export RIWAQ_MEDIA_IP="${RIWAQ_MEDIA_IP:-$(node -p 'const a = Object.entries(require("os").networkInterfaces()).flatMap(([n, l]) => l.filter((i) => i.family === "IPv4" && !i.internal).map((i) => ({ n, a: i.address }))); (a.find((x) => /WSL|docker|vEthernet/i.test(x.n)) ?? a[0]).a')}"
name=riwaq-install-test
rm -rf "$work/bundle"; mkdir -p "$work/bundle" "$work/certs"
here="$(pwd -W 2>/dev/null || pwd)"

cleanup() {
  docker logs "$name" >"$work/server.log" 2>&1 || true
  docker exec "$name" sh -c 'cat /opt/riwaq/installer.log; cd /opt/riwaq && docker compose -p riwaq logs --no-color' >"$work/riwaq.log" 2>&1 || true
  [ -n "${KEEP:-}" ] && return
  docker rm -f "$name" >/dev/null 2>&1 || true
  docker volume rm "$name-docker" "$name-containerd" >/dev/null 2>&1 || true
}
trap cleanup EXIT
docker rm -f "$name" >/dev/null 2>&1 || true
docker volume rm "$name-docker" "$name-containerd" >/dev/null 2>&1 || true
# --- The release bundle --------------------------------------------------------------------------------------------
# scripts/upkeep-test.sh installs an older version of its own first.
version="${RIWAQ_TEST_VERSION:-0.0.0-installtest}"
keys="$work/release-key"
PARTS=1 bash scripts/test-bundle.sh "$version" "$work"

# A certificate authority of the test's own and one certificate for the address chosen in the wizard, and for the
# address the installation is moved to after setup.
if [ ! -f $work/certs/site.pem ] || ! grep -q new.localhost $work/certs/site.ext; then
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 30 -subj "/CN=Riwaq install test authority" \
    -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign" -keyout $work/certs/ca.key -out $work/certs/ca.pem 2>/dev/null
  openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj "/CN=riwaq.localhost" -keyout $work/certs/site.key -out $work/certs/site.csr 2>/dev/null
  printf 'subjectAltName=DNS:riwaq.localhost,DNS:new.localhost\nextendedKeyUsage=serverAuth\n' > $work/certs/site.ext
  openssl x509 -req -in $work/certs/site.csr -CA $work/certs/ca.pem -CAkey $work/certs/ca.key -CAcreateserial -days 30 -extfile $work/certs/site.ext -out $work/certs/site.pem 2>/dev/null
fi
# Two authorities of the "organization", each signing one directory server: the first is given to the wizard, the
# second is added later in Admin. A server certificate is offered to the wizard too, and must be refused.
ldap="$work/ldap"
if [ ! -f $ldap/two/riwaq.crt ]; then
  mkdir -p $ldap/one $ldap/two
  for pair in "one:Wahat Directory CA:ldap.wahat.test" "two:Wahat Branch CA:ldap2.wahat.test"; do
    IFS=: read -r d cn host <<<"$pair"
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 30 -subj "/O=Wahat/CN=$cn" \
      -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign" -keyout $ldap/$d/ca.key -out $ldap/$d/riwaq-ca.crt 2>/dev/null
    openssl req -newkey rsa:2048 -nodes -subj "/CN=$host" -keyout $ldap/$d/riwaq.key -out $ldap/$d/site.csr 2>/dev/null
    printf 'subjectAltName=DNS:%s\nextendedKeyUsage=serverAuth\n' "$host" > $ldap/$d/site.ext
    openssl x509 -req -in $ldap/$d/site.csr -CA $ldap/$d/riwaq-ca.crt -CAkey $ldap/$d/ca.key -CAcreateserial -days 30 -extfile $ldap/$d/site.ext -out $ldap/$d/riwaq.crt 2>/dev/null
    rm -f $ldap/$d/ca.key $ldap/$d/site.csr $ldap/$d/site.ext
  done
fi
docker image inspect osixia/openldap:1.5.0 >/dev/null 2>&1 || docker pull -q osixia/openldap:1.5.0 >/dev/null
[ -f $ldap/openldap.tar ] || docker save -o $ldap/openldap.tar osixia/openldap:1.5.0
spki() { openssl x509 -pubkey -noout | openssl pkey -pubin -outform der | openssl dgst -sha256 -binary | openssl enc -base64; }

# --- The server ------------------------------------------------------------------------------------------------------
docker build -q -f infrastructure/installer/test-server.Dockerfile -t riwaq-install-test-server --label riwaq.env=install-test infrastructure/installer >/dev/null
# Docker's data inside the server lives on volumes: overlay storage can not sit on the container's own overlay.
for v in docker containerd; do docker volume create --label riwaq.env=install-test "$name-$v" >/dev/null; done
docker run -d --name "$name" --hostname riwaq-server --label riwaq.env=install-test --privileged --cgroupns=host \
  -v /sys/fs/cgroup:/sys/fs/cgroup:rw --tmpfs /run --tmpfs /run/lock -v "$name-docker:/var/lib/docker" -v "$name-containerd:/var/lib/containerd" \
  -v "$here/$work/bundle:/bundle:ro" -v "$here/$ldap:/ldap:ro" -p "$RIWAQ_TEST_BIND:80:80" -p "$RIWAQ_TEST_BIND:443:443" \
  -p "$RIWAQ_MEDIA_IP:3478:3478/udp" -p "$RIWAQ_MEDIA_IP:3478:3478/tcp" -p "$RIWAQ_MEDIA_IP:7882:7882/udp" -p "$RIWAQ_MEDIA_IP:7881:7881/tcp" riwaq-install-test-server >/dev/null
# Docker Desktop starts a container without its ports, and without a word, when something else holds one of them.
[ -n "$(docker port "$name")" ] || { echo "ports of $RIWAQ_TEST_BIND or $RIWAQ_MEDIA_IP are taken by something else"; exit 1; }
for i in $(seq 1 30); do docker exec "$name" systemctl is-system-running 2>/dev/null | grep -qE 'running|degraded' && break; sleep 1; done

# The bundle is copied as a customer would unpack it: the installer runs from its own directory.
# As behind many routers, the server can't reach itself at its public address: recording must not depend on that.
docker exec "$name" ip route add blackhole "$RIWAQ_MEDIA_IP/32"
docker exec "$name" sh -c 'cp -r /bundle /root/riwaq && chmod +x /root/riwaq/install.sh'

# RIWAQ_TEST_STORE=classic: a server whose Docker keeps images as before version 29, where an image has another identity.
if [ "${RIWAQ_TEST_STORE:-}" = classic ]; then
  docker exec "$name" sh -c 'mkdir -p /etc/docker && echo "{\"features\":{\"containerd-snapshotter\":false}}" > /etc/docker/daemon.json'
fi

# --- Install -------------------------------------------------------------------------------------------------------
# An unsupported option and a missing bundle file are refused before anything changes.
if docker exec "$name" /root/riwaq/install.sh --frobnicate >/dev/null 2>&1; then echo "an unknown option was accepted"; exit 1; fi
# A bundle whose manifest was changed after signing is refused, and so is one without a signature.
docker exec "$name" sh -c 'set -e
  cp -r /root/riwaq /root/changed && sed -i "s/\"channel\": \"stable\"/\"channel\": \"beta\"/" /root/changed/riwaq-release.json
  cp -r /root/riwaq /root/unsigned && rm /root/unsigned/riwaq-release.json.sig'
for bad in changed unsigned; do
  if docker exec "$name" /root/$bad/install.sh --yes >"$work/install-$bad.out" 2>&1; then echo "the $bad bundle was installed"; exit 1; fi
  grep -q "can not be installed" "$work/install-$bad.out"
done
grep -q "signature is not valid" "$work/install-changed.out"
grep -q "incomplete: riwaq-release.json.sig" "$work/install-unsigned.out"
docker exec "$name" sh -c '[ ! -e /opt/riwaq ]' || { echo "a refused bundle changed the server"; exit 1; }
docker exec "$name" rm -rf /root/changed /root/unsigned
echo "Installing (Docker comes from Docker's repository; this takes a few minutes)"
docker exec "$name" /root/riwaq/install.sh --yes --address "$RIWAQ_TEST_BIND" | tee "$work/install.out"
first="$(sed -n 's/^  Setup code: *//p' "$work/install.out")"
docker exec "$name" docker info --format 'image store: {{.Driver}} {{.DriverStatus}}'
# A rerun keeps the secrets and gives a new code; the first one stops working.
docker exec "$name" /root/riwaq/install.sh --yes --address "$RIWAQ_TEST_BIND" >"$work/install2.out"
code="$(sed -n 's/^  Setup code: *//p' "$work/install2.out")"
[ -n "$code" ] && [ "$code" != "$first" ] || { echo "the rerun did not give a new setup code"; exit 1; }
grep -q 'fingerprint is' "$work/install2.out"

# What a customer would check on the server.
docker exec "$name" sh -c '
  set -e
  stat -c "%a %U %G %n" /opt/riwaq/secrets/secrets.env /opt/riwaq/secrets/agent-token /opt/riwaq/run /opt/riwaq/state/agent
  [ "$(stat -c %a /opt/riwaq/secrets/secrets.env)" = 600 ]
  grep -q "^SETUP_CODE_HASH=" /opt/riwaq/secrets/secrets.env
  ! grep -rq "'"$code"'" /opt/riwaq
  ! ss -Hltn | grep -E ":(5432|6379|8080|9000) "
' | tee "$work/checks.out"

# The two directory servers, on the installation's edge network where the sign-in service and Admin reach them by name.
docker exec "$name" sh -c '
  set -e
  docker load -q -i /ldap/openldap.tar >/dev/null
  for d in one:ldap.wahat.test two:ldap2.wahat.test; do
    dir=${d%%:*} host=${d#*:}
    docker create --name "riwaq-test-$dir" --label riwaq.env=install-test --network riwaq_edge --network-alias "$host" --hostname "$host" \
      -e LDAP_ORGANISATION=Wahat -e LDAP_DOMAIN=wahat.example -e LDAP_ADMIN_PASSWORD=dir-test -e LDAP_TLS=true \
      -e LDAP_TLS_CRT_FILENAME=riwaq.crt -e LDAP_TLS_KEY_FILENAME=riwaq.key -e LDAP_TLS_CA_CRT_FILENAME=riwaq-ca.crt -e LDAP_TLS_VERIFY_CLIENT=never \
      osixia/openldap:1.5.0 >/dev/null
    for f in riwaq.crt riwaq.key riwaq-ca.crt; do docker cp "/ldap/$dir/$f" "riwaq-test-$dir:/container/service/slapd/assets/certs/$f" >/dev/null; done
    docker start "riwaq-test-$dir" >/dev/null
  done
'
export RIWAQ_DIRECTORY_CA="$here/$ldap/one/riwaq-ca.crt" RIWAQ_BRANCH_CA="$here/$ldap/two/riwaq-ca.crt" RIWAQ_LDAP_LEAF="$here/$ldap/one/riwaq.crt"
export RIWAQ_SETUP_SPKI="$(echo | openssl s_client -connect "$RIWAQ_TEST_BIND:443" 2>/dev/null | spki)"
export RIWAQ_SITE_SPKI="$(spki < $work/certs/site.pem)"
export RIWAQ_SETUP_CODE="$code" RIWAQ_FIRST_CODE="$first"
# How Drive is installed: from the Application Center after setup (this test), or by setup (scripts/upkeep-test.sh).
export RIWAQ_DRIVE_FROM="${RIWAQ_DRIVE_FROM:-center}"
export RIWAQ_CERT="$here/$work/certs/site.pem" RIWAQ_KEY="$here/$work/certs/site.key"
export RIWAQ_SESSION="$here/$work/session.json"
if [ "${RIWAQ_TEST_LAYOUT:-}" = subdomains ]; then
  # An address for every app: that layout's own test, and the installation's health, are all of this run.
  openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj "/CN=riwaq.localhost" -keyout "$work/certs/names.key" -out "$work/certs/names.csr" 2>/dev/null
  printf 'subjectAltName=DNS:riwaq.localhost,DNS:*.riwaq.localhost\nextendedKeyUsage=serverAuth\n' >"$work/certs/names.ext"
  openssl x509 -req -in "$work/certs/names.csr" -CA "$work/certs/ca.pem" -CAkey "$work/certs/ca.key" -CAcreateserial -days 30 -extfile "$work/certs/names.ext" -out "$work/certs/names.pem" 2>/dev/null
  export RIWAQ_CERT="$here/$work/certs/names.pem" RIWAQ_KEY="$here/$work/certs/names.key"
  export RIWAQ_SITE_SPKI="$(spki <"$work/certs/names.pem")"
  npx playwright test -c tests/install/playwright.config.ts --reporter=line subdomains.spec.ts
  docker exec "$name" sh -c '
    set -e
    grep -q "^MEET_URL=https://meet.riwaq.localhost$" /opt/riwaq/config/riwaq.env
    cd /opt/riwaq && ! docker compose -p riwaq ps --format "{{.Service}} {{.State}} {{.Health}}" | grep -v "running healthy$" | grep -v "^caddy running"
  '
  echo "install test passed, with an address for each app"
  exit 0
fi
npx playwright test -c tests/install/playwright.config.ts --reporter=line install.spec.ts
npx playwright test -c tests/install/playwright.config.ts --reporter=line meet.spec.ts
npx playwright test -c tests/install/playwright.config.ts --reporter=line collab.spec.ts
# A mail server for the invitations in the next test. It keeps what it is sent and passes nothing on.
docker image inspect axllent/mailpit:v1.35.1 >/dev/null 2>&1 || docker pull -q axllent/mailpit:v1.35.1 >/dev/null
docker save axllent/mailpit:v1.35.1 | docker exec -i "$name" docker load -q >/dev/null
docker exec "$name" docker run -d --name riwaq-test-mail --label riwaq.env=install-test --network riwaq_edge axllent/mailpit:v1.35.1 >/dev/null
RIWAQ_TEST_SERVER="$name" npx playwright test -c tests/install/playwright.config.ts --reporter=line lifecycle.spec.ts

# After setup: the wizard is gone, the setup code no longer exists and the installer refuses to run again.
for i in $(seq 1 60); do docker exec "$name" sh -c 'cd /opt/riwaq && ! docker compose -p riwaq --profile setup ps --format "{{.Service}}" | grep -qx setup' && break; sleep 2; done
docker exec "$name" sh -c '
  set -e
  ! grep -q "^SETUP_CODE_HASH=" /opt/riwaq/secrets/secrets.env
  ! grep -q "^RIWAQ_SETUP_SITES=" /opt/riwaq/config/riwaq.env
  [ ! -e /opt/riwaq/config/caddy/handover.caddy ]
  ! docker ps --format "{{.Names}}" | grep -q setup
  # Both authorities are kept with the installation, readable, and the sign-in service reads them.
  [ "$(ls /opt/riwaq/trust/*.pem | wc -l)" = 2 ]
  [ "$(stat -c %a /opt/riwaq/trust/$(ls /opt/riwaq/trust | head -1))" = 644 ]
  [ "$(docker exec riwaq-keycloak-1 bash -c "n=0; for f in /opt/keycloak/conf/truststores/*.pem; do n=\$((n+1)); done; echo \$n")" = 2 ]
  [ ! -e /opt/riwaq/run/upload/trust ]
'
if docker exec "$name" /root/riwaq/install.sh --yes >"$work/install3.out" 2>&1; then echo "the installer ran over an installed Riwaq"; exit 1; fi
grep -q "already installed" "$work/install3.out"
# Drive, installed from the Application Center: its services run, its storage is private, its database exists.
docker exec "$name" sh -c '
  set -e
  grep -q "^RIWAQ_APPS=drive" /opt/riwaq/config/riwaq.env
  grep -q "^DRIVE_URL=https://riwaq.localhost/drive$" /opt/riwaq/config/riwaq.env
  grep -q "^DRIVE_SESSION_KEY=" /opt/riwaq/secrets/secrets.env
  grep -Eq "^DRIVE_PREVIEW_TOKEN=.{32,}" /opt/riwaq/secrets/secrets.env
  [ "$(docker inspect -f "{{.State.Health.Status}}" riwaq-drive-1)" = healthy ]
  [ "$(docker inspect -f "{{.State.Health.Status}}" riwaq-rustfs-1)" = healthy ]
  [ "$(docker inspect -f "{{.State.Health.Status}}" riwaq-drive-preview-1)" = healthy ]
  [ -z "$(docker port riwaq-rustfs-1)" ] && [ -z "$(docker port riwaq-drive-1)" ] && [ -z "$(docker port riwaq-drive-preview-1)" ]
  # The converter reads untrusted documents: it reaches only Drive, on a network with no way out, and writes nowhere.
  [ "$(docker inspect -f "{{range \$k, \$v := .NetworkSettings.Networks}}{{\$k}} {{end}}" riwaq-drive-preview-1)" = "riwaq_preview " ]
  [ "$(docker network inspect -f "{{.Internal}}" riwaq_preview)" = true ]
  [ "$(docker inspect -f "{{.HostConfig.ReadonlyRootfs}} {{.HostConfig.CapDrop}}" riwaq-drive-preview-1)" = "true [ALL]" ]
  [ "$(docker inspect -f "{{range \$k, \$v := .NetworkSettings.Networks}}{{\$k}} {{end}}" riwaq-rustfs-1)" = "riwaq_data " ]
  docker exec riwaq-postgres-1 psql -U postgres -tAc "select 1 from pg_database where datname = '"'"'riwaq_drive'"'"'" | grep -qx 1
'
# Meet: its services run and answer, and only its media ports are open to people. Nothing of it has the Docker socket.
docker exec "$name" sh -c '
  set -e
  grep -Eq "^RIWAQ_APPS=.*\bmeet\b.*meet-media.*meet-recording" /opt/riwaq/config/riwaq.env
  for s in $(cd /opt/riwaq && docker compose -p riwaq ps --format "{{.Service}}" | grep -E "^(meet|livekit|egress)"); do
    [ "$(docker inspect -f "{{.State.Health.Status}}" riwaq-$s-1)" = healthy ] || { echo "$s is not healthy"; exit 1; }
    ! docker inspect -f "{{range .Mounts}}{{.Source}} {{end}}" riwaq-$s-1 | grep -q docker.sock
  done
  [ -z "$(docker port riwaq-meet-1)" ] && [ -z "$(docker port riwaq-egress-1)" ] && [ -z "$(docker port riwaq-meet-bus-1)" ]
  [ "$(docker port riwaq-livekit-1 | cut -d" " -f1 | sort -u | tr "\n" " ")" = "7881/tcp 7882/udp " ]
  [ "$(docker port riwaq-meet-relay-1 | cut -d" " -f1 | sort -u | tr "\n" " ")" = "3478/tcp 3478/udp " ]
'
# Prometheus: private, reads Admin, Portal and Drive with the installation's token, and through Admin what the
# Agent measures. Nobody without the token reads the metrics.
docker exec "$name" sh -c '
  set -e
  grep -Eq "^METRICS_TOKEN=.{32,}" /opt/riwaq/secrets/secrets.env
  [ "$(docker inspect -f "{{.State.Health.Status}}" riwaq-prometheus-1)" = healthy ]
  [ -z "$(docker port riwaq-prometheus-1)" ]
  [ "$(docker inspect -f "{{range \$k, \$v := .NetworkSettings.Networks}}{{\$k}} {{end}}" riwaq-prometheus-1)" = "riwaq_metrics " ]
  [ "$(docker network inspect -f "{{.Internal}}" riwaq_metrics)" = true ]
  ! docker exec riwaq-prometheus-1 wget -qO- http://admin:9100/metrics >/dev/null 2>&1
  q() { docker exec riwaq-prometheus-1 wget -qO- "http://127.0.0.1:9090/api/v1/query?query=$1"; }
  for i in $(seq 1 30); do
    q "count(up%7Bjob%3D%22riwaq%22%7D%3D%3D1)" | grep -q "\"4\"" && q riwaq_service_up | grep -q postgres && q riwaq_host_cpu_used_ratio | grep -q value && break
    sleep 5
  done
  q "count(up%7Bjob%3D%22riwaq%22%7D%3D%3D1)" | grep -q "\"4\""
  q riwaq_service_up | grep -q "\"service\":\"postgres\""
  q riwaq_host_cpu_used_ratio | grep -q value
'
# A change of address after installation (site.change), asked of the Agent as Admin asks it: to new.localhost and
# back. Each time the sign-in service's issuer follows, Keycloak accepts Admin's callback at the new address only,
# Admin answers there, and the sessions kept before are gone.
docker cp "$work/certs/ca.pem" "$name:/root/test-ca.pem"
move() { # move SITE: start the operation and wait for it to end; the sessions, kept only in Valkey, are gone after
  local valkey; valkey="$(docker exec "$name" docker inspect -f "{{.Id}}" riwaq-valkey-1)"
  docker exec "$name" sh -c '
    set -e
    a() { curl -sf --unix-socket /opt/riwaq/run/agent.sock -H "Authorization: Bearer $(cat /opt/riwaq/secrets/agent-token)" "$@" http://agent/v1/operations$P; }
    id=$(P= a -X POST -H "Content-Type: application/json" -d "{\"kind\":\"site.change\",\"key\":\"$(cat /proc/sys/kernel/random/uuid)\",\"actor\":{\"id\":\"0190a1b2-0000-7000-8000-0000000000aa\",\"name\":\"install test\"},\"params\":{\"layout\":\"single-domain\",\"site\":\"'"$1"'\",\"tls\":\"own\"}}" | sed -n "s/^{\"id\":\"\([^\"]*\)\".*/\1/p")
    [ -n "$id" ]
    for i in $(seq 1 200); do
      state=$(P=/$id a | grep -o "\"state\":\"[a-z]*\"" | head -1 | cut -d\" -f4)
      [ "$state" = done ] && exit 0
      [ "$state" = failed ] && { P=/$id a; exit 1; }
      sleep 3
    done
    exit 1
  ' || return 1
  [ "$(docker exec "$name" docker inspect -f "{{.Id}}" riwaq-valkey-1)" != "$valkey" ] || { echo "Valkey kept its sessions"; return 1; }
}
check_site() { # check_site SITE OLD
  docker exec "$name" bash -c '
    set -e
    get() { curl -s --cacert /root/test-ca.pem --resolve "$1:443:127.0.0.1" "${@:2}"; }
    s=$1 old=$2
    grep -q "^ADMIN_URL=https://$s/admin$" /opt/riwaq/config/riwaq.env
    grep -q "^DRIVE_URL=https://$s/drive$" /opt/riwaq/config/riwaq.env
    grep -q "^MEET_URL=https://$s/meet$" /opt/riwaq/config/riwaq.env
    for i in $(seq 1 60); do get $s https://$s/sso/realms/riwaq/.well-known/openid-configuration | grep -q "\"issuer\":\"https://$s/sso/realms/riwaq\"" && break; sleep 3; done
    get $s https://$s/sso/realms/riwaq/.well-known/openid-configuration | grep -q "\"issuer\":\"https://$s/sso/realms/riwaq\""
    # Admin sends people to sign in with its callback at the new address, and the sign-in service accepts it.
    for i in $(seq 1 60); do loc=$(get $s -o /dev/null -w "%{redirect_url}" https://$s/admin/auth/login); [ -n "$loc" ] && break; sleep 3; done
    echo "$loc" | grep -q "redirect_uri=https%3A%2F%2F$s%2Fadmin%2Fauth%2Fcallback"
    [ "$(get $s -o /dev/null -w "%{http_code}" "$loc")" = 200 ]
    # The old callback is no longer accepted.
    [ "$(get $s -o /dev/null -w "%{http_code}" "$(echo "$loc" | sed "s/%2F$s%2F/%2F$old%2F/")")" = 400 ]
  ' bash "$1" "$2"
}
move new.localhost || { echo "the change of address failed"; exit 1; }
check_site new.localhost riwaq.localhost || { echo "the new address does not work as it should"; exit 1; }
move riwaq.localhost || { echo "the change back failed"; exit 1; }
check_site riwaq.localhost new.localhost || { echo "the address changed back does not work"; exit 1; }
# The server loses power and starts again: everything that ran comes back by itself, the Agent included.
running() { docker exec "$name" docker ps --filter label=com.docker.compose.project=riwaq --format '{{.Names}}' "$@" | sort; }
before="$(running)"
docker kill "$name" >/dev/null && docker start "$name" >/dev/null
for i in $(seq 1 60); do
  sleep 5
  back="$(running 2>/dev/null || true)"
  [ "$back" = "$before" ] && [ -z "$(running --filter health=starting)$(running --filter health=unhealthy)" ] && break
done
[ "$back" = "$before" ] || { echo "after a restart of the server these did not come back:"; comm -23 <(echo "$before") <(echo "$back"); exit 1; }
echo "everything is back $((i * 5)) s after the restart"
# The sign-in service is alone and knows it: it looks for no cluster, and so finds none that is broken.
if docker exec "$name" docker logs riwaq-keycloak-1 2>&1 | grep -iE "jgroups|split-brain"; then echo "the sign-in service runs as part of a cluster"; exit 1; fi
check_site riwaq.localhost new.localhost || { echo "Riwaq does not answer after a restart of the server"; exit 1; }
echo "install test passed"
