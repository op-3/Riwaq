#!/usr/bin/env bash
# Updates an installation of the version that is published today to the version in this source, on a disposable server:
#   scripts/upgrade-test.sh
# 1. The published bundle of $FROM is downloaded from GitHub; its checksum and its signature, made with Riwaq's
#    release key, are checked. A test can't sign with that key, so Admin and the Agent are rebuilt from the tag:
#    built with the published key they are the same as the published images, file by file, or the test stops; then
#    built with a test key, one file differs, the program. Admin also gets the authority of the test's stand-in for
#    GitHub. Everything else installed is the published release itself.
# 2. An organization is set up on it with that version's own wizard test, and filled with people, groups, roles, a
#    directory, files, versions and shares.
# 3. A stand-in for GitHub, inside the server, offers a release that somebody else signed, one that fails after it is
#    installed, and then the new version. Admin finds them the way it finds real ones. The forged one is refused, the
#    failing one is taken back, the new one is installed; each time all data is compared, files to the byte.
# 4. Riwaq Meet is installed from the Application Center of the updated installation.
# 5. The backup the update made is restored, which brings the old version and its data back, without Meet.
# Needs what scripts/install-test.sh needs, that script's key and authorities (run it first), and gh.
# KEEP=1 leaves the server running. It listens on $RIWAQ_TEST_BIND (127.0.0.5 by default).
set -euo pipefail
cd "$(dirname "$0")/.."
export MSYS_NO_PATHCONV=1
here="$(pwd -W 2>/dev/null || pwd)"
from="${FROM:-0.1.0}" to="$(node -p 'JSON.parse(require("fs").readFileSync("release/release.json", "utf8")).version')"
bad=0.1.9 forged=9.9.9 repo=op-3/Riwaq
work=.dev/upgrade-test name=riwaq-upgrade-test label=riwaq.env=upgrade-test
base=.dev/install-test
keys="$base/release-key" certs="$base/certs" ldap="$base/ldap"
export RIWAQ_TEST_BIND="${RIWAQ_TEST_BIND:-127.0.0.5}"
export RIWAQ_MEDIA_IP="${RIWAQ_MEDIA_IP:-$(node -p 'const a = Object.values(require("os").networkInterfaces()).flat().filter((i) => i.family === "IPv4" && !i.internal); a.at(-1).address')}"
for f in "$keys/public" "$certs/ca.key" "$ldap/openldap.tar"; do
  [ -f "$f" ] || { echo "run scripts/install-test.sh first: it makes $f"; exit 1; }
done
trusted="$(cat "$keys/public")" key_id="$(sed 's/=.*//' "$keys/public")"
tool() { (cd services/agent && go run ./cmd/riwaq-release "$@"); }
on() { docker exec "$name" sh -c "$1"; }
sign() { tool sign -id "$key_id" -key "../../$keys/private" -out "../../$1.sig" "../../$1"; }

cleanup() {
  on 'cat /opt/riwaq/installer.log; cd /opt/riwaq && docker compose -p riwaq logs --no-color' >"$work/riwaq.log" 2>&1 || true
  [ -n "${KEEP:-}" ] && return
  docker rm -f "$name" >/dev/null 2>&1 || true
  docker volume rm "$name-docker" "$name-containerd" >/dev/null 2>&1 || true
}

# --- 1. The published release ------------------------------------------------------------------------------------
tarball="riwaq-$from-amd64.tar.gz" published="$work/v$from" pub="$work/riwaq-$from" src="$work/src"
mkdir -p "$published"
[ -f "$published/$tarball" ] || gh release download "v$from" --repo "$repo" -D "$published" -p "$tarball" -p SHA256SUMS --clobber
(cd "$published" && grep " \**$tarball\$" SHA256SUMS | sha256sum -c)
rm -rf "$pub" "$src"
tar -xzf "$published/$tarball" -C "$work"
git -c core.autocrlf=false archive --prefix=src/ "v$from" | tar -x -C "$work"
real_keys="$(sed -n 's/^readonly RELEASE_KEYS="\(.*\)"$/\1/p' "$pub/install.sh")"
tool verify -keys "$real_keys" "../../$pub/riwaq-release.json" "../../$pub/riwaq-release.json.sig"
docker load -q -i "$pub/images.tar" >/dev/null
for c in admin agent; do
  for v in real test; do
    k="$real_keys"; [ "$v" = real ] || k="$trusted"
    docker build -q -f "$src/infrastructure/docker/$c.Dockerfile" --build-arg VERSION="$from" --build-arg RELEASE_KEYS="$k" \
      -t "riwaq-$c:upgrade-$v" --label "$label" "$src" >/dev/null
  done
  node scripts/same-image.mjs "ghcr.io/op-3/riwaq-$c:$from-amd64" "riwaq-$c:upgrade-real"
  node scripts/same-image.mjs "riwaq-$c:upgrade-real" "riwaq-$c:upgrade-test" "usr/local/bin/$c"
done
mkdir -p "$work/ca"
id="$(docker create riwaq-admin:upgrade-test)"
{ docker cp "$id:/etc/ssl/certs/ca-certificates.crt" - | tar -xO; cat "$certs/ca.pem"; } >"$work/ca/authorities.crt"
docker rm "$id" >/dev/null
printf 'FROM riwaq-admin:upgrade-test\nCOPY authorities.crt /etc/ssl/certs/ca-certificates.crt\n' |
  docker build -q -f - -t riwaq-admin:upgrade-old --label "$label" "$work/ca" >/dev/null
docker tag riwaq-agent:upgrade-test riwaq-agent:upgrade-old

# The published bundle with those two images, its manifest changed for them and signed with the test's key.
rm -rf "$work/bundle"; mkdir -p "$work/bundle/github/www"
old="$work/bundle/old"; mkdir -p "$old"
node -e '
  const fs = require("fs"), [, from, to, admin, agent] = process.argv, m = JSON.parse(fs.readFileSync(from, "utf8"));
  for (const [c, id] of Object.entries({ admin, agent })) Object.assign(m.components[c], { image: `registry.riwaq.test/riwaq/${c}@${id}`, id });
  fs.writeFileSync(to, JSON.stringify(m, null, 2) + "\n");
' "$pub/riwaq-release.json" "$old/riwaq-release.json" "$(docker image inspect --format '{{.Id}}' riwaq-admin:upgrade-old)" "$(docker image inspect --format '{{.Id}}' riwaq-agent:upgrade-old)"
sign "$old/riwaq-release.json"
docker save -o "$old/images.tar" riwaq-admin:upgrade-old riwaq-agent:upgrade-old $(for c in keycloak portal drive drive-preview; do echo "ghcr.io/op-3/riwaq-$c:$from-amd64"; done)
sed "s|^readonly RELEASE_KEYS=.*|readonly RELEASE_KEYS=\"$trusted\"|" "$pub/install.sh" >"$old/install.sh"
[ "$(diff "$pub/install.sh" "$old/install.sh" | grep -c '^>')" = 1 ] || { echo "more than the key of the published installer changed"; exit 1; }

# --- The new version ---------------------------------------------------------------------------------------------
rm -rf "$work/new"
TAG=upgrade-new PARTS=1 UPGRADE_FROM="$from" bash scripts/test-bundle.sh "$to" "$work/new"
rm -f "$work"/new/bundle/*.riwaq-offline.tar "$work/new/bundle/images.tar"
own="admin agent keycloak portal drive drive-preview meet meet-captions"
# One whose Admin never becomes healthy, after its database was changed.
printf 'FROM riwaq-admin:upgrade-new\nHEALTHCHECK --interval=3s --timeout=2s --start-period=20s --retries=3 CMD ["/usr/local/bin/admin", "no-such-check"]\n' |
  docker build -q -t riwaq-admin:upgrade-bad --label "$label" - >/dev/null
docker save -o "$work/bundle/new.tar" riwaq-admin:upgrade-bad $(for c in $own; do echo "riwaq-$c:upgrade-new"; done)

# The stand-in's certificate, from the test's authority.
if [ ! -f "$work/github.pem" ]; then
  openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj "/CN=api.github.com" -keyout "$work/github.key" -out "$work/github.csr" 2>/dev/null
  printf 'subjectAltName=DNS:api.github.com\nextendedKeyUsage=serverAuth\n' >"$work/github.ext"
  openssl x509 -req -in "$work/github.csr" -CA "$certs/ca.pem" -CAkey "$certs/ca.key" -CAcreateserial -days 30 -extfile "$work/github.ext" -out "$work/github.pem" 2>/dev/null
fi
cp "$work/github.pem" "$work/github.key" "$work/bundle/github/"
cat >"$work/bundle/github/Caddyfile" <<'EOF'
{
	admin off
	auto_https off
}
https://api.github.com {
	tls /srv/github.pem /srv/github.key
	root * /srv/www
	rewrite /repos/op-3/Riwaq/releases /releases.json
	file_server
}
EOF

# --- The server --------------------------------------------------------------------------------------------------
trap cleanup EXIT
docker rm -f "$name" >/dev/null 2>&1 || true
docker volume rm "$name-docker" "$name-containerd" >/dev/null 2>&1 || true
docker build -q -f infrastructure/installer/test-server.Dockerfile -t riwaq-install-test-server --label riwaq.env=install-test infrastructure/installer >/dev/null
for v in docker containerd; do docker volume create --label "$label" "$name-$v" >/dev/null; done
docker run -d --name "$name" --hostname riwaq-server --label "$label" --privileged --cgroupns=host \
  -v /sys/fs/cgroup:/sys/fs/cgroup:rw --tmpfs /run --tmpfs /run/lock -v "$name-docker:/var/lib/docker" -v "$name-containerd:/var/lib/containerd" \
  -v "$here/$work/bundle:/bundle:ro" -v "$here/$ldap:/ldap:ro" -p "$RIWAQ_TEST_BIND:80:80" -p "$RIWAQ_TEST_BIND:443:443" \
  -p "$RIWAQ_MEDIA_IP:3478:3478/udp" -p "$RIWAQ_MEDIA_IP:3478:3478/tcp" -p "$RIWAQ_MEDIA_IP:7882:7882/udp" -p "$RIWAQ_MEDIA_IP:7881:7881/tcp" riwaq-install-test-server >/dev/null
# Docker Desktop starts a container without its ports, and without a word, when something else holds one of them.
[ -n "$(docker port "$name")" ] || { echo "ports of $RIWAQ_TEST_BIND or $RIWAQ_MEDIA_IP are taken by something else"; exit 1; }
for _ in $(seq 1 30); do on 'systemctl is-system-running' 2>/dev/null | grep -qE 'running|degraded' && break; sleep 1; done
on 'cp -r /bundle/old /root/riwaq && chmod +x /root/riwaq/install.sh'
echo "Installing Riwaq $from (Docker comes from Docker's repository; this takes a few minutes)"
docker exec "$name" /root/riwaq/install.sh --yes --address "$RIWAQ_TEST_BIND" >"$work/install.out"
first="$(sed -n 's/^  Setup code: *//p' "$work/install.out")"
docker exec "$name" /root/riwaq/install.sh --yes --address "$RIWAQ_TEST_BIND" >"$work/install2.out"
code="$(sed -n 's/^  Setup code: *//p' "$work/install2.out")"
[ -n "$code" ] || { echo "the installer gave no setup code"; exit 1; }
on '
  set -e
  docker load -q -i /ldap/openldap.tar >/dev/null
  for d in one:ldap.wahat.test two:ldap2.wahat.test; do
    dir=${d%%:*} host=${d#*:}
    docker create --name "riwaq-test-$dir" --label riwaq.env=upgrade-test --network riwaq_edge --network-alias "$host" --hostname "$host" \
      -e LDAP_ORGANISATION=Wahat -e LDAP_DOMAIN=wahat.example -e LDAP_ADMIN_PASSWORD=dir-test -e LDAP_TLS=true \
      -e LDAP_TLS_CRT_FILENAME=riwaq.crt -e LDAP_TLS_KEY_FILENAME=riwaq.key -e LDAP_TLS_CA_CRT_FILENAME=riwaq-ca.crt -e LDAP_TLS_VERIFY_CLIENT=never \
      osixia/openldap:1.5.0 >/dev/null
    for f in riwaq.crt riwaq.key riwaq-ca.crt; do docker cp "/ldap/$dir/$f" "riwaq-test-$dir:/container/service/slapd/assets/certs/$f" >/dev/null; done
    docker start "riwaq-test-$dir" >/dev/null
  done
'
spki() { openssl x509 -pubkey -noout | openssl pkey -pubin -outform der | openssl dgst -sha256 -binary | openssl enc -base64; }
export RIWAQ_DIRECTORY_CA="$here/$ldap/one/riwaq-ca.crt" RIWAQ_BRANCH_CA="$here/$ldap/two/riwaq-ca.crt" RIWAQ_LDAP_LEAF="$here/$ldap/one/riwaq.crt"
export RIWAQ_SETUP_SPKI="$(echo | openssl s_client -connect "$RIWAQ_TEST_BIND:443" 2>/dev/null | spki)" RIWAQ_SITE_SPKI="$(spki <"$certs/site.pem")"
export RIWAQ_SETUP_CODE="$code" RIWAQ_FIRST_CODE="$first" RIWAQ_CERT="$here/$certs/site.pem" RIWAQ_KEY="$here/$certs/site.key"
export RIWAQ_TOTP="$here/$work/totp" RIWAQ_BEFORE="$here/$work/before.json"

# --- 2. The organization -----------------------------------------------------------------------------------------
# The published version's own test of its wizard, at this server's address; it leaves the second step's key here.
# Portal 0.1.0 reads its apps once, so the page is loaded again until the access that was just given has arrived.
wizard="$src/tests/install"
sed -i -e "s|https://127\.0\.0\.1/|https://$RIWAQ_TEST_BIND/|" \
  -e 's|^  const secret = page.locator("#kc-totp-secret-key");|&\n  secret.textContent().then((s) => writeFileSync(env("RIWAQ_TOTP"), s!));|' \
  -e 's|^  await expect(tile).toBeVisible({ timeout: 30_000 });|  await expect(async () => { await page.reload(); await expect(tile).toBeVisible({ timeout: 3_000 }); }).toPass({ timeout: 60_000 });|' \
  -e 's|^import { readFileSync } from "node:fs";|import { readFileSync, writeFileSync } from "node:fs";|' "$wizard/install.spec.ts"
grep -q "https://$RIWAQ_TEST_BIND/" "$wizard/install.spec.ts" && grep -q 'writeFileSync(env' "$wizard/install.spec.ts" && grep -q 'page.reload(); await expect(tile)' "$wizard/install.spec.ts"
cp tests/install/playwright.config.ts "$wizard/"
rm -f "$RIWAQ_TOTP" "$RIWAQ_BEFORE"
RIWAQ_DRIVE_FROM=setup npx playwright test -c "$wizard/playwright.config.ts" --reporter=line install.spec.ts
grep -q . "$RIWAQ_TOTP"
browser() { npx playwright test -c tests/upgrade/playwright.config.ts --reporter=line "$1"; }
browser 1-fill.spec.ts

# --- 3. The updates ----------------------------------------------------------------------------------------------
# The registry is on the server's loopback, where Docker allows plain HTTP. The releases name what a pull gives.
on '
  set -e
  docker run -d --name riwaq-test-registry --label riwaq.env=upgrade-test -p 127.0.0.1:5000:5000 registry:3.0.0 >/dev/null
  sleep 2
  docker load -q -i /bundle/new.tar >/dev/null
  push() { docker tag "$1" "127.0.0.1:5000/riwaq/$2" && docker push -q "127.0.0.1:5000/riwaq/$2" >/dev/null; }
  for c in '"$own"'; do push "riwaq-$c:upgrade-new" "$c:new"; done
  push riwaq-admin:upgrade-bad admin:bad
'
reference() { on "docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' 127.0.0.1:5000/riwaq/$1 | grep '^127.0.0.1:5000/riwaq/${1%%:*}@' | head -1"; }
declare -A REF
for c in $own; do REF[$c]="$(reference "$c:new")"; done
bad_admin="$(reference admin:bad)"
# None of the new images stays on the server: the update has to fetch them.
on 'docker rmi -f $({ docker image ls -q --no-trunc "riwaq-*:upgrade-new"; docker image ls -q --no-trunc "riwaq-*:upgrade-bad"; } | sort -u) >/dev/null 2>&1; docker rmi -f $(docker image ls -q --no-trunc "127.0.0.1:5000/riwaq/*" | sort -u) >/dev/null 2>&1; true'
mkdir -p "$work/releases"
release() { # release VERSION ADMIN-REF: a signed manifest whose images come from the registry
  local out="$work/releases/$1" c; mkdir -p "$out"
  node -e '
    const fs = require("fs"), [, dir, out, version, ...refs] = process.argv, map = Object.fromEntries(refs.map((r) => [/riwaq\/([a-z-]+)@/.exec(r)[1], r]));
    for (const f of ["images.json", "optional.json"]) {
      const m = JSON.parse(fs.readFileSync(`${dir}/${f}`, "utf8"));
      for (const [c, v] of Object.entries(m)) if (map[c]) Object.assign(v, { image: map[c], id: map[c].split("@")[1] });
      fs.writeFileSync(`${out}/${f}`, JSON.stringify(m));
    }
    const def = JSON.parse(fs.readFileSync(`${dir}/release-def.json`, "utf8"));
    fs.writeFileSync(`${out}/def.json`, JSON.stringify({ ...def, version }));
  ' "$work/new" "$out" "$1" "$2" $(for c in $own; do [ "$c" = admin ] || echo "${REF[$c]}"; done)
  tool build -def "../../$out/def.json" -images "../../$out/images.json" -optional "../../$out/optional.json" -files ../.. -commit "$(git rev-parse HEAD)" -out "../../$out/riwaq-release-amd64.json"
  sign "$out/riwaq-release-amd64.json"
}
release "$bad" "$bad_admin"
release "$to" "${REF[admin]}"
release "$forged" "${REF[admin]}"
if [ ! -f "$work/other-key" ]; then tool keygen -id "$key_id" -out "../../$work/other-key" >/dev/null; fi
tool sign -id "$key_id" -key "../../$work/other-key" -out "../../$work/releases/$forged/riwaq-release-amd64.json.sig" "../../$work/releases/$forged/riwaq-release-amd64.json"
offer() { # offer VERSION…: what GitHub answers
  local v
  for v in "$@"; do mkdir -p "$work/bundle/github/www/$v"; cp "$work/releases/$v"/riwaq-release-amd64.json* "$work/bundle/github/www/$v/"; done
  node -e '
    const list = process.argv.slice(1).map((v) => ({ tag_name: `v${v}`, draft: false, prerelease: false, published_at: new Date().toISOString(),
      assets: ["", ".sig"].map((s) => ({ name: `riwaq-release-amd64.json${s}`, size: 1, browser_download_url: `https://api.github.com/${v}/riwaq-release-amd64.json${s}` })) }));
    console.log(JSON.stringify(list));
  ' "$@" >"$work/bundle/github/www/releases.json"
}
offer "$forged" "$bad"
on '
  set -e
  caddy=$(docker inspect --format "{{.Config.Image}}" riwaq-caddy-1)
  docker run -d --name riwaq-test-github --label riwaq.env=upgrade-test --network riwaq_edge --network-alias api.github.com -v /bundle/github:/srv:ro "$caddy" caddy run --config /srv/Caddyfile --adapter caddyfile >/dev/null
'
export RIWAQ_FROM="$from" RIWAQ_FORGED="$forged"
version_is() { on "grep -q '\"version\": *\"$1\"' /opt/riwaq/release.json && grep -q '^RIWAQ_ADMIN_IMAGE=riwaq/admin:$1\$' /opt/riwaq/config/riwaq.env" || { echo "the installation is not Riwaq $1"; exit 1; }; }
settled() { # every service of the installation runs and is healthy
  on 'cd /opt/riwaq && for i in $(seq 1 60); do bad=$(docker compose -p riwaq ps -a --format "{{.Service}} {{.State}} {{.Health}}" | grep -vE "running( healthy)? *$" | grep -v "exited" || true); [ -z "$bad" ] && exit 0; sleep 3; done; echo "$bad"; exit 1' ||
    { echo "not every service is healthy"; exit 1; }
}
RIWAQ_TO="$bad" RIWAQ_EXPECT=undone browser 2-update.spec.ts
version_is "$from"; settled
offer "$forged" "$bad" "$to"
RIWAQ_TO="$to" RIWAQ_EXPECT=done browser 2-update.spec.ts
version_is "$to"; settled
# Nothing of Meet came with the update: it is optional.
on '! docker ps -a --format "{{.Names}}" | grep -Eq "riwaq-(meet|livekit|egress)" && ! docker image ls | grep -Eq "livekit|egress"' || { echo "the update brought services of Meet"; exit 1; }
echo "updated from $from to $to; nothing was lost"

# --- 4 and 5. Meet, and the way back -----------------------------------------------------------------------------
RIWAQ_TO="$to" browser 3-meet.spec.ts
settled
on 'docker exec riwaq-postgres-1 psql -U postgres -tAc "select 1 from pg_database where datname = '"'riwaq_meet'"'" | grep -qx 1'
RIWAQ_TO="$to" browser 4-back.spec.ts
version_is "$from"; settled
on '! docker ps --format "{{.Names}}" | grep -Eq "riwaq-(meet|livekit|egress)" && ! grep -q "^RIWAQ_APPS=.*meet" /opt/riwaq/config/riwaq.env' || { echo "Meet outlived the restore"; exit 1; }
echo "upgrade test passed: $from to $to and back"
