#!/usr/bin/env bash
# Backup, restore and updates on a real installation, on a disposable server:
#   scripts/upkeep-test.sh
# 1. scripts/install-test.sh installs and sets up Riwaq 0.9.1 in the container riwaq-install-test (KEEP=1), with
#    Riwaq Drive and Riwaq Meet chosen in setup, so that updates and backups carry them too.
# 2. Release 0.9.2 is built and pushed to a registry inside that server, and staged as Admin stages a release it
#    found on GitHub. Release 0.9.3 has an Admin that never becomes healthy and comes as an offline package;
#    a copy of it whose manifest was changed after signing must be refused.
# 3. services/agent/internal/it (tags integration, upkeep) drives the installation's Agent over its socket:
#    backup, restore (a probe database shows the data really came back), refusals, the update to 0.9.2 pulled by
#    digest, the offline import and the failing update to 0.9.3, which must roll back to 0.9.2.
# Every release is signed with install-test's own key. Everything is removed afterwards; KEEP=1 leaves it.
set -euo pipefail
cd "$(dirname "$0")/.."
export MSYS_NO_PATHCONV=1
work=.dev/install-test
up="$work/bundle/upkeep" # the bundle directory is mounted into the server at /bundle
name=riwaq-install-test
here="$(pwd -W 2>/dev/null || pwd)"
from=0.9.1 to=0.9.2 bad=0.9.3

cleanup() {
  docker exec "$name" sh -c 'cd /opt/riwaq && docker compose -p riwaq logs --no-color' >"$work/upkeep-riwaq.log" 2>&1 || true
  [ -n "${KEEP:-}" ] && return
  docker rm -f "$name" >/dev/null 2>&1 || true
  docker volume rm "$name-docker" "$name-containerd" >/dev/null 2>&1 || true
}

RIWAQ_TEST_VERSION=$from RIWAQ_DRIVE_FROM=setup KEEP=1 bash scripts/install-test.sh
trap cleanup EXIT
mkdir -p "$up"
on() { docker exec "$name" sh -c "$1"; }
keys="$work/release-key"
trusted="$(cat "$keys/public")"
tool() { (cd services/agent && go run ./cmd/riwaq-release "$@"); }
definition() { # definition VERSION FILE: release/release.json for a test version that updates from 0.9.1
  sed -E -e "s/\"version\": \"[^\"]*\"/\"version\": \"$1\"/" -e "s/\"(upgradeFrom|restoresFrom)\": \"[^\"]*\"/\"\\1\": \"$from\"/" release/release.json >"$2"
}
commit="$(printf %040d 0)"

# --- Release 0.9.2: other builds of Admin and the Agent, pulled from a registry by digest -----------------------
for img in admin agent; do
  docker build -q -f "infrastructure/docker/$img.Dockerfile" --build-arg VERSION=$to --build-arg RELEASE_KEYS="$trusted" \
    -t "riwaq-$img:upkeep-b" --label riwaq.env=install-test . >/dev/null
done
docker save -o "$up/b.tar" riwaq-admin:upkeep-b riwaq-agent:upkeep-b
# The registry runs on the server's loopback, where Docker allows plain HTTP. Each image is pushed, removed and
# pulled back by digest, so the ID recorded is what a pull yields; then removed again, so the Agent must pull it.
on '
  set -e
  docker run -d --name riwaq-test-registry --label riwaq.env=install-test -p 127.0.0.1:5000:5000 registry:3.0.0 >/dev/null
  sleep 2
  docker load -q -i /bundle/upkeep/b.tar >/dev/null
  docker tag riwaq-admin:upkeep-b 127.0.0.1:5000/riwaq/admin:'$to'
  docker tag riwaq-agent:upkeep-b 127.0.0.1:5000/riwaq/agent:'$to'
  docker tag "$(sed -n "s/^RIWAQ_KEYCLOAK_IMAGE=//p" /opt/riwaq/config/riwaq.env)" 127.0.0.1:5000/riwaq/keycloak:'$to'
  docker tag "$(sed -n "s/^RIWAQ_PORTAL_IMAGE=//p" /opt/riwaq/config/riwaq.env)" 127.0.0.1:5000/riwaq/portal:'$to'
  docker tag "$(sed -n "s/^RIWAQ_DRIVE_IMAGE=//p" /opt/riwaq/config/riwaq.env)" 127.0.0.1:5000/riwaq/drive:'$to'
  docker tag "$(sed -n "s/^RIWAQ_DRIVE_PREVIEW_IMAGE=//p" /opt/riwaq/config/riwaq.env)" 127.0.0.1:5000/riwaq/drive-preview:'$to'
  docker tag "$(sed -n "s/^RIWAQ_MEET_IMAGE=//p" /opt/riwaq/config/riwaq.env)" 127.0.0.1:5000/riwaq/meet:'$to'
  for c in admin agent keycloak portal drive drive-preview meet; do docker push -q 127.0.0.1:5000/riwaq/$c:'$to' >/dev/null; done
'
images_json() { # the components of a release as the server's Docker sees them after a pull
  on '
    sep=""; printf "{"
    for c in admin agent keycloak portal drive drive-preview meet; do
      ref=$(docker image inspect --format "{{range .RepoDigests}}{{println .}}{{end}}" 127.0.0.1:5000/riwaq/$c:'"$1"' | grep "^127.0.0.1:5000/riwaq/$c@" | head -1)
      docker rmi -f 127.0.0.1:5000/riwaq/$c:'"$1"' >/dev/null
      docker pull -q "$ref" >/dev/null
      id=$(docker image inspect --format "{{.Id}}" "$ref")
      size=$(docker image inspect --format "{{.Size}}" "$ref")
      printf "%s\"%s\":{\"version\":\"%s\",\"image\":\"%s\",\"id\":\"%s\",\"size\":%s}" "$sep" "$c" "'"$1"'" "$ref" "$id" "$size"
      sep=","
    done
    printf "}"'
}
images_json $to >"$up/images-b.json"
cat "$up/images-b.json"; echo
# The Agent must pull what is not the installed version's: Admin and the Agent of 0.9.2.
on 'for c in admin agent; do docker rmi -f $(docker image inspect --format "{{.Id}}" "$(grep -o "\"image\":\"[^\"]*$c@[^\"]*\"" /bundle/upkeep/images-b.json | cut -d\" -f4)") >/dev/null 2>&1 || true; done' || true
definition $to "$up/def-b.json"
tool build -def "../../$up/def-b.json" -images "../../$up/images-b.json" -optional "../../$work/optional.json" -files ../.. -commit "$commit" -out "../../$up/$to.json"
tool sign -id install-test -key "../../$keys/private" -out "../../$up/$to.json.sig" "../../$up/$to.json"
# Staged as Admin does with a release it verified: run/upload/release/<version>.json and .sig.
on "install -d -m 0770 /opt/riwaq/run/upload/release && cp /bundle/upkeep/$to.json /bundle/upkeep/$to.json.sig /opt/riwaq/run/upload/release/"

# --- Release 0.9.3: an Admin that never becomes healthy, as an offline package -----------------------------------
printf 'FROM riwaq-admin:upkeep-b\nHEALTHCHECK --interval=3s --timeout=2s --start-period=5s --retries=2 CMD ["/usr/local/bin/admin", "no-such-check"]\n' |
  docker build -q -t riwaq-admin:upkeep-c --label riwaq.env=install-test - >/dev/null
docker save -o "$up/c-admin.tar" riwaq-admin:upkeep-c
on '
  set -e
  docker load -q -i /bundle/upkeep/c-admin.tar >/dev/null
  docker tag riwaq-admin:upkeep-c 127.0.0.1:5000/riwaq/admin:'$bad'
'
# The Agent, Keycloak, Portal, Drive, its preview service and Meet of 0.9.3 are those of 0.9.2: only Admin changes.
on '
  set -e
  for c in agent keycloak portal drive drive-preview meet; do
    ref=$(grep -o "\"image\":\"[^\"]*$c@[^\"]*\"" /bundle/upkeep/images-b.json | cut -d\" -f4)
    docker image inspect "$ref" >/dev/null 2>&1 || docker pull -q "$ref" >/dev/null
    docker tag "$ref" 127.0.0.1:5000/riwaq/$c:'$bad'
  done
  for c in admin agent keycloak portal drive drive-preview meet; do docker push -q 127.0.0.1:5000/riwaq/$c:'$bad' >/dev/null; done
'
images_json $bad >"$up/images-c.json"
definition $bad "$up/def-c.json"
tool build -def "../../$up/def-c.json" -images "../../$up/images-c.json" -optional "../../$work/optional.json" -files ../.. -commit "$commit" -out "../../$up/$bad.json"
tool sign -id install-test -key "../../$keys/private" -out "../../$up/$bad.json.sig" "../../$up/$bad.json"
on '
  set -e
  refs=$(grep -o "\"image\":\"[^\"]*\"" /bundle/upkeep/images-c.json | cut -d\" -f4)
  docker save -o /root/images-c.tar $refs
  # Gone from the server, so only the package can bring them back.
  docker rmi -f $(for r in $refs; do docker image inspect --format "{{.Id}}" "$r"; done | sort -u) >/dev/null 2>&1 || true
'
docker cp "$name:/root/images-c.tar" "$up/images-c.tar"
pkg=0123456789abcdef0123456789abcdef.riwaq-offline.tar
tampered=fedcba9876543210fedcba9876543210.riwaq-offline.tar
tool package -manifest "../../$up/$bad.json" -signature "../../$up/$bad.json.sig" -images "../../$up/images-c.tar" -out "../../$up/$pkg"
sed 's/"channel": "stable"/"channel": "beta"/' "$up/$bad.json" >"$up/$bad-changed.json"
tool package -manifest "../../$up/$bad-changed.json" -signature "../../$up/$bad.json.sig" -images "../../$up/images-c.tar" -out "../../$up/$tampered"
on "install -d -m 0770 /opt/riwaq/run/upload/packages && cp /bundle/upkeep/$pkg /bundle/upkeep/$tampered /opt/riwaq/run/upload/packages/"

# --- The tests ---------------------------------------------------------------------------------------------------
mkdir -p "$up/bin" "$up/out"
docker run --rm --label riwaq.env=install-test -v "$here/services/agent:/src:ro" -v "$here/$up/bin:/out" -w /src -e GOWORK=off -e CGO_ENABLED=0 -e GOFLAGS=-buildvcs=false \
  golang:1.27.5-alpine go test -tags "integration upkeep" -c -o /out/upkeep.test ./internal/it
# Runs one test as Admin's user, against the installation's Agent.
it() {
  docker exec "$name" docker run --rm --label riwaq.env=install-test --network none --user 65532:65532 \
    -v /bundle/upkeep/bin:/t:ro -v /opt/riwaq/run:/run/riwaq -v /opt/riwaq/secrets/agent-token:/token:ro -v /root/upkeep-out:/out \
    -e AGENT_SOCKET=/run/riwaq/agent.sock -e AGENT_TOKEN_FILE=/token -e UPKEEP_OUT=/out \
    -e UPKEEP_FROM=$from -e UPKEEP_TO=$to -e UPKEEP_BAD=$bad -e UPKEEP_OBJECTS="${objects:-}" -e UPKEEP_PACKAGE=$pkg -e UPKEEP_TAMPERED=$tampered \
    alpine:3.25.1 /t/upkeep.test -test.run "^$1\$" -test.count=1 -test.v -test.timeout 40m
}
psql() { on "docker exec riwaq-postgres-1 psql -U postgres -tAc \"$1\" ${2:-postgres}"; }
on 'install -d -o 65532 -g 65532 /root/upkeep-out'

psql "CREATE DATABASE riwaq_upkeep_probe"
psql "CREATE TABLE probe (v int); INSERT INTO probe VALUES (1)" riwaq_upkeep_probe
# A stored file of Drive, put in its store the way a restore puts files back.
# Absolute paths, without cd: the command is often one side of a pipe.
dc() { echo "docker compose -p riwaq --project-directory /opt/riwaq -f /opt/riwaq/compose.yaml --env-file /opt/riwaq/config/riwaq.env --env-file /opt/riwaq/secrets/secrets.env --profile drive $1"; }
object=objects/0190a0b2-0000-7000-8000-0000000c0ffe
on "mkdir -p /root/probe/objects && printf 'a file kept in Drive' >/root/probe/$object && tar -C /root/probe -cf - $object | $(dc "run --rm --no-deps -T drive objects import")"
# What Drive holds, by content: this file, and what the installation's own test left (a recorded meeting).
stored() { on "$(dc "run --rm --no-deps -T drive objects export") 2>/dev/null | tar -xf - --to-command='echo \"\$TAR_FILENAME \$(sha256sum)\"' | sort"; }
kept="$(stored)"; echo "$kept"
[ "$(echo "$kept" | wc -l)" -ge 2 ] && echo "$kept" | grep -q "$object" || { echo "Drive does not hold the recorded meeting and the test's file"; exit 1; }
objects="$(echo "$kept" | wc -l)"
it TestUpkeepBackup
# The store's disk is lost: its containers and its volume go, on this disposable server only.
on "$(dc "rm --stop --force drive rustfs") && docker volume rm riwaq_storage >/dev/null"
psql "UPDATE probe SET v = 2" riwaq_upkeep_probe
on 'echo "# changed after the backup" >> /opt/riwaq/caddy/common.caddy'
it TestUpkeepRestore
[ "$(psql "SELECT v FROM probe" riwaq_upkeep_probe)" = 1 ] || { echo "the restore did not bring the database back"; exit 1; }
on '! grep -q "changed after the backup" /opt/riwaq/caddy/common.caddy' || { echo "the restore did not bring the files back"; exit 1; }
[ "$(on "$(dc "run --rm --no-deps -T drive objects export") | tar -xOf - $object")" = "a file kept in Drive" ] || { echo "the restore did not bring Drive's files back"; exit 1; }
[ "$(stored)" = "$kept" ] || { echo "the restore did not bring every stored file back unchanged"; exit 1; }
echo "restore brought the database, the files and Drive's stored files back"
# The restore put Admin's log back as it was in the backup; Admin writes the restore into it again, once, naming
# the backup that holds what was recorded in between.
back=""
for i in $(seq 1 24); do
  back="$(psql "SELECT count(*) || ' ' || coalesce(max(context->>'safetyBackup'), '') FROM audit_events WHERE action = 'backup.restored'" riwaq_admin)"
  [ "${back%% *}" = 1 ] && [ -n "${back#* }" ] && break
  sleep 5
done
[ "${back%% *}" = 1 ] && [ -n "${back#* }" ] || { echo "the restore was not written into the audit log again ($back)"; exit 1; }

it TestUpkeepRefusesOlder
# An installation older than Prometheus, on this disposable server: no metrics token, no Prometheus.
on "sed -i '/^METRICS_TOKEN=/d' /opt/riwaq/secrets/secrets.env && docker rm -f riwaq-prometheus-1 >/dev/null"
it TestUpkeepUpdate
# The update made the token and started Prometheus.
on "grep -Eq '^METRICS_TOKEN=.{32,}' /opt/riwaq/secrets/secrets.env && [ \"\$(docker inspect -f '{{.State.Health.Status}}' riwaq-prometheus-1)\" = healthy ]" || { echo "the update did not bring Prometheus"; exit 1; }
on "grep -q '\"version\": \"$to\"' /opt/riwaq/release.json && grep -q '^RIWAQ_ADMIN_IMAGE=riwaq/admin:$to\$' /opt/riwaq/config/riwaq.env" || { echo "the installation does not name $to"; exit 1; }
[ "$(psql "SELECT v FROM probe" riwaq_upkeep_probe)" = 1 ] || { echo "the update lost data"; exit 1; }
# From here on nothing can be pulled: the release that follows must come from its offline package alone.
on 'docker rm -f riwaq-test-registry >/dev/null'
it TestUpkeepImportRefusesTampered
it TestUpkeepImport
it TestUpkeepFailedUpdateRollsBack
on "grep -q '\"version\": \"$to\"' /opt/riwaq/release.json && grep -q '^RIWAQ_ADMIN_IMAGE=riwaq/admin:$to\$' /opt/riwaq/config/riwaq.env" || { echo "the rollback did not put $to back"; exit 1; }
[ "$(psql "SELECT v FROM probe" riwaq_upkeep_probe)" = 1 ] || { echo "the rollback lost data"; exit 1; }
# Administrators were told, once, that the update failed and was undone (Admin looks at the Agent every minute).
told=0
for i in $(seq 1 24); do
  told="$(psql "SELECT count(*) FROM notifications WHERE kind = 'update_rolled_back' AND data->>'version' = '$bad'" riwaq_admin)"
  [ "$told" = 1 ] && break
  sleep 5
done
[ "$told" = 1 ] || { echo "nobody was told of the undone update ($told)"; exit 1; }
# Meet and its parts run after the update and the rollback, under the version that is installed.
on 'cd /opt/riwaq && for s in meet meet-relay livekit egress; do [ "$(docker inspect -f "{{.State.Health.Status}} {{.Config.Image}}" riwaq-$s-1)" = "healthy riwaq/$s:'$to'" ] || { docker inspect -f "{{.State.Health.Status}} {{.Config.Image}}" riwaq-$s-1; exit 1; }; done' || { echo "Meet does not run as it should after the upkeep"; exit 1; }
# Admin answers through the web server after all of it.
on 'curl -sk -o /dev/null -w "%{http_code}" --resolve riwaq.localhost:443:127.0.0.1 https://riwaq.localhost/admin/' | grep -q 200 || { echo "Admin does not answer after the upkeep"; exit 1; }
echo "upkeep test passed"
