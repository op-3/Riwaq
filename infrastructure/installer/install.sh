#!/usr/bin/env bash
# Riwaq installer. Run it as root from an unpacked release bundle:
#   sudo ./install.sh [--yes] [--address IP]...
# It checks the server, installs Docker from Docker's signed repository when it is missing (after asking),
# prepares /opt/riwaq, generates the installation's secrets and starts the setup wizard. Running it again is
# safe: an installation in setup gets a new setup code, a set-up installation is left alone.
set -Eeuo pipefail
umask 077

readonly DIR=/opt/riwaq
readonly BUNDLE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
readonly DOCKER_KEY_FINGERPRINT="9DC858229FC7DD38854AE2D88D81803C0EBFCD88"
readonly MIN_CPUS=2 MIN_MEMORY_KB=$((4 * 1024 * 1024 * 95 / 100)) MIN_DISK_KB=$((20 * 1024 * 1024)) MIN_DOCKER=27
readonly AGENT_GROUP=65532
# The public keys of Riwaq's releases, "id=base64[@from[~until]],...". Written in when the bundle is built; the
# Agent and Admin of the release have the same keys built in.
readonly RELEASE_KEYS="@RELEASE_KEYS@"
readonly RELEASE_REPOSITORY="@RELEASE_REPOSITORY@" # owner/name on GitHub, where Admin looks for new releases
YES=0
ADDRESSES=()
LOG="$(mktemp)"
# The terminal the installer was started from: messages reach it even from a step whose output goes to the log.
exec 3>&2

say() { printf '%s\n' "$*" | tee -a "$LOG"; }
fail() {
  trap - ERR
  printf 'Riwaq can not be installed: %s\n' "$*" >>"$LOG"
  printf 'Riwaq can not be installed: %s\n' "$*" >&3
  # The log of a failed run is kept where the next person looks for it.
  if [ -d "$DIR" ]; then cat "$LOG" >>"$DIR/installer.log"; chmod 0600 "$DIR/installer.log"; rm -f "$LOG"; echo "The installer's log is $DIR/installer.log." >&3; fi
  exit 1
}
trap 'fail "a step stopped unexpectedly (line $LINENO of the installer)."' ERR

while [ $# -gt 0 ]; do
  case "$1" in
    --yes) YES=1 ;;
    --address)
      [ $# -ge 2 ] || fail "--address needs an IP address"
      [[ "$2" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] || fail "--address takes an IPv4 address, not $2"
      ADDRESSES+=("$2"); shift ;;
    -h|--help) sed -n '2,6p' "$0"; exit 0 ;;
    *) fail "unknown option $1" ;;
  esac
  shift
done

ask() { # ask QUESTION: yes with --yes, otherwise the answer typed on the terminal
  [ "$YES" = 1 ] && return 0
  [ -t 0 ] || fail "$1 Run the installer again with --yes to agree."
  local answer
  read -r -p "$1 [y/N] " answer
  [[ "$answer" =~ ^[Yy] ]]
}

compose() {
  docker compose --project-name riwaq --project-directory "$DIR" \
    --env-file "$DIR/config/riwaq.env" --env-file "$DIR/secrets/secrets.env" -f "$DIR/compose.yaml" "$@"
}

# --- The server --------------------------------------------------------------------------------------------------
[ "$(id -u)" = 0 ] || fail "run it as root, for example with sudo."
for f in riwaq-release.json riwaq-release.json.sig; do
  [ -f "$BUNDLE/$f" ] || fail "the release bundle is incomplete: $f is missing."
done

. /etc/os-release
case "${ID:-}:${VERSION_ID:-}" in
  ubuntu:22.04|ubuntu:24.04|ubuntu:26.04|debian:12|debian:13) OS="$PRETTY_NAME"; SUPPORTED=true ;;
  *) fail "${PRETTY_NAME:-this system} is not supported. Riwaq runs on Ubuntu 22.04, 24.04 or 26.04 and on Debian 12 or 13." ;;
esac
ARCH="$(uname -m)"
case "$ARCH" in x86_64|aarch64) ;; *) fail "the processor architecture $ARCH is not supported (x86-64 and ARM64 are)." ;; esac

CPUS="$(nproc)"
MEMORY_KB="$(awk '/^MemTotal:/ {print $2}' /proc/meminfo)"
mkdir -p /opt
DISK_KB="$(df -Pk /opt | awk 'NR==2 {print $4}')"
say "Server: $OS, $ARCH, $CPUS processors, $((MEMORY_KB / 1024)) MB memory, $((DISK_KB / 1024 / 1024)) GB free under /opt"
[ "$CPUS" -ge "$MIN_CPUS" ] || fail "it has $CPUS processors; Riwaq needs at least $MIN_CPUS."
[ "$MEMORY_KB" -ge "$MIN_MEMORY_KB" ] || fail "it has $((MEMORY_KB / 1024)) MB of memory; Riwaq needs 4 GB."
[ "$DISK_KB" -ge "$MIN_DISK_KB" ] || fail "/opt has $((DISK_KB / 1024 / 1024)) GB free; Riwaq needs 20 GB."

# --- The release ------------------------------------------------------------------------------------------------
# riwaq-release.json is signed by Nahj Tech. Nothing in the bundle is used before its signature is checked here,
# with OpenSSL and the keys written into this installer. The manifest names each image by digest and by the ID its
# content must have; an image whose ID differs is refused. The Agent's image, checked that way, then verifies the
# manifest again with its own keys and writes the release's files (agent unpack).
MANIFEST="$BUNDLE/riwaq-release.json"
verify_release() {
  local sig="$BUNDLE/riwaq-release.json.sig" id b64 key="" entry tmp
  command -v openssl >/dev/null || fail "OpenSSL is needed to check the release's signature. Install the openssl package and run the installer again."
  [[ "$RELEASE_KEYS" == *=* ]] || fail "this installer trusts no release key, so it installs nothing. Use the bundle from Riwaq's release page."
  grep -Eq '"algorithm": *"ed25519"' "$sig" || fail "the release's signature is not an Ed25519 signature."
  id="$(sed -n 's/.*"keyId": *"\([^"]*\)".*/\1/p' "$sig")"
  b64="$(sed -n 's/.*"signature": *"\([^"]*\)".*/\1/p' "$sig")"
  IFS=',' read -ra entries <<<"$RELEASE_KEYS"
  for entry in "${entries[@]}"; do
    entry="${entry// /}"
    if [ "${entry%%=*}" = "$id" ]; then key="${entry#*=}"; key="${key%%@*}"; fi
  done
  [ -n "$key" ] || fail "the release is signed with the key \"$id\", which this installer does not trust."
  tmp="$(mktemp -d)"
  # An Ed25519 public key as DER: the fixed algorithm header, then the 32 bytes of the key.
  { printf '\x30\x2a\x30\x05\x06\x03\x2b\x65\x70\x03\x21\x00'; printf '%s' "$key" | base64 -d; } >"$tmp/key.der"
  printf '%s' "$b64" | base64 -d >"$tmp/sig.bin" 2>/dev/null || { rm -rf "$tmp"; fail "the release's signature can't be read."; }
  if ! openssl pkey -pubin -inform DER -in "$tmp/key.der" -out "$tmp/key.pem" 2>>"$LOG" \
    || ! openssl pkeyutl -verify -pubin -inkey "$tmp/key.pem" -rawin -in "$MANIFEST" -sigfile "$tmp/sig.bin" >>"$LOG" 2>&1; then
    rm -rf "$tmp"
    fail "the release's signature is not valid. The bundle was changed or damaged; download it again from Riwaq's release page."
  fi
  rm -rf "$tmp"
}
component() { # component NAME FIELD: a field of one component in the manifest, as riwaq-release writes it
  awk -v n="    \"$1\": {" -v f="\"$2\":" '
    /^  "components": \{/ { inside = 1; next }
    inside && /^  \}/ { exit }
    inside && index($0, n) == 1 { here = 1; next }
    here && /^    \}/ { exit }
    here && index($0, f) { sub(/^[^:]*: *"/, ""); sub(/".*$/, ""); print; exit }' "$MANIFEST"
}
verify_release
VERSION="$(sed -n 's/^  "version": "\([^"]*\)",$/\1/p' "$MANIFEST" | head -n 1)"
[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$ ]] || fail "the release has no valid version."
say "Riwaq $VERSION, signed by a trusted release key"
# --- An earlier installation ---------------------------------------------------------------------------------------
RERUN=0
if [ -e "$DIR" ]; then
  if [ -f "$DIR/secrets/secrets.env" ] && ! grep -q '^SETUP_CODE_HASH=' "$DIR/secrets/secrets.env"; then
    fail "Riwaq is already installed in $DIR. Updates are made from Riwaq Admin; nothing was changed."
  fi
  if [ -f "$DIR/compose.yaml" ] && [ -f "$DIR/secrets/secrets.env" ]; then
    RERUN=1
    say "An installation in setup was found in $DIR. Its secrets are kept and a new setup code is made."
  elif [ -n "$(ls -A "$DIR" 2>/dev/null)" ]; then
    fail "$DIR exists and holds files that are not a Riwaq installation. Move them away first; nothing was changed."
  fi
fi

port_free() { ! ss -Hltn "sport = :$1" | grep -q .; }
PORTS_JSON=""
for p in 80 443; do
  free=true
  if ! port_free "$p"; then
    # During a rerun Riwaq's own web server holds them.
    if [ "$RERUN" = 1 ] && command -v docker >/dev/null && docker ps --filter "label=com.docker.compose.project=riwaq" --format '{{.Ports}}' | grep -q ":$p->"; then
      free=true
    else
      fail "port $p is used by another program. Riwaq's web server needs ports 80 and 443."
    fi
  fi
  PORTS_JSON="$PORTS_JSON${PORTS_JSON:+,}{\"port\":$p,\"free\":$free}"
done

# --- Docker ------------------------------------------------------------------------------------------------------
install_docker() {
  say "Installing Docker Engine and the Compose plugin from Docker's repository for $ID"
  apt-get update -qq
  DEBIAN_FRONTEND=noninteractive apt-get install -y -qq ca-certificates curl gnupg >>"$LOG"
  install -m 0755 -d /etc/apt/keyrings
  local key
  key="$(mktemp)"
  curl -fsSL "https://download.docker.com/linux/$ID/gpg" -o "$key"
  # The key is trusted only if it is Docker's published release key.
  local found
  found="$(gpg --batch --with-colons --show-keys "$key" | awk -F: '/^fpr:/ {print $10; exit}')"
  [ "$found" = "$DOCKER_KEY_FINGERPRINT" ] || fail "the key from download.docker.com is not Docker's release key ($found)."
  gpg --batch --yes --dearmor -o /etc/apt/keyrings/docker.gpg "$key"
  chmod a+r /etc/apt/keyrings/docker.gpg
  rm -f "$key"
  printf 'deb [arch=%s signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/%s %s stable\n' \
    "$(dpkg --print-architecture)" "$ID" "$VERSION_CODENAME" >/etc/apt/sources.list.d/docker.list
  chmod a+r /etc/apt/sources.list.d/docker.list
  apt-get update -qq
  DEBIAN_FRONTEND=noninteractive apt-get install -y -qq docker-ce docker-ce-cli containerd.io docker-compose-plugin >>"$LOG"
  systemctl enable --now docker >>"$LOG" 2>&1
}

if ! command -v docker >/dev/null; then
  ask "Docker is not installed. Install Docker Engine from Docker's signed repository?" || fail "Riwaq runs on Docker. Install it and run the installer again."
  install_docker
fi
DOCKER_VERSION="$(docker version --format '{{.Server.Version}}' 2>/dev/null)" || fail "Docker is installed but is not running. Start it (systemctl start docker) and run the installer again."
[ "${DOCKER_VERSION%%.*}" -ge "$MIN_DOCKER" ] || fail "Docker $DOCKER_VERSION is too old; Riwaq needs Docker $MIN_DOCKER or later. Riwaq does not change an existing Docker."
docker compose version >/dev/null 2>&1 || fail "the Docker Compose plugin is missing. Install docker-compose-plugin and run the installer again."
say "Docker $DOCKER_VERSION with $(docker compose version --short)"

# --- The release's images ---------------------------------------------------------------------------------------
if [ -f "$BUNDLE/images.tar" ]; then
  say "Loading the images of Riwaq $VERSION"
  docker load -q -i "$BUNDLE/images.tar" >>"$LOG" || fail "the bundle's images can't be loaded."
fi
# Offline packages of this version put beside the installer bring the images of optional parts, for a server without
# internet. Each image is checked against the signed manifest before it is used, like every other.
for p in "$BUNDLE"/*.riwaq-offline.tar; do
  [ -f "$p" ] || continue
  tar -xOf "$p" riwaq-release.json | cmp -s - "$MANIFEST" || fail "$(basename "$p") belongs to another version of Riwaq."
  say "Loading the images of $(basename "$p")"
  tar -xOf "$p" images.tar | docker load -q >>"$LOG" || fail "the images of $(basename "$p") can't be loaded."
done
image() { # image NAME REF ID: Docker holds the image with exactly this content, under the Agent's local name
  local name="$1" ref="$2" want="$3" got
  [[ "$ref" =~ @sha256:[0-9a-f]{64}$ ]] && [[ "$want" =~ ^sha256:[0-9a-f]{64}$ ]] || fail "the release does not name the $name image by digest and ID."
  # Docker's classic image store gives an image its configuration's digest as ID, the containerd store its manifest
  # digest. Both are named by the signed release.
  local id
  for id in "$want" "${ref##*@}"; do
    [ "$(docker image inspect --format '{{.Id}}' "$id" 2>/dev/null)" = "$id" ] && { got="$id"; break; }
  done
  if [ -z "${got:-}" ]; then
    docker pull -q "$ref" >>"$LOG" 2>&1 || fail "the $name image $ref is not available."
    for id in "$want" "${ref##*@}"; do
      [ "$(docker image inspect --format '{{.Id}}' "$id" 2>/dev/null)" = "$id" ] && { got="$id"; break; }
    done
  fi
  [ -n "${got:-}" ] || fail "the $name image is not the one this release names."
  docker tag "$got" "riwaq/$name:$VERSION"
}
image agent "$(component agent image)" "$(component agent id)"

# --- The installation's directory ------------------------------------------------------------------------------------
say "Preparing $DIR"
install -d -m 0755 "$DIR" "$DIR/config" "$DIR/caddy" "$DIR/postgres" "$DIR/certs" "$DIR/state"
install -d -m 0755 "$DIR/config/caddy" "$DIR/trust"
install -d -m 0700 "$DIR/secrets" "$DIR/state/agent"
# The Agent's socket and the wizard's uploads: the Agent (root) and Riwaq's own user group only.
install -d -m 0770 -g "$AGENT_GROUP" "$DIR/run"
install -d -m 0755 "$DIR/state/releases"
# Backups: the first copy here, the second on a separate disk mounted at backups-second (see the Backup page).
install -d -m 0700 "$DIR/backups" "$DIR/backups-second"
# The release's files, written by the Agent of the release from the manifest it verifies.
declare -A IMAGE
while read -r kind name ref id; do
  case "$kind" in
    version) [ "$name" = "$VERSION" ] || fail "the Agent read another version ($name) from the manifest." ;;
    image)
      case "$name" in
        admin|agent|keycloak|portal) image "$name" "$ref" "$id"; IMAGE[$name]="riwaq/$name:$VERSION" ;;
        # The products of the Application Center are installed later, from the same release.
        *) if docker image inspect "$id" >/dev/null 2>&1 || docker image inspect "${ref##*@}" >/dev/null 2>&1; then image "$name" "$ref" "$id"; fi ;;
      esac ;;
  esac
done < <(docker run --rm --network none --user 0:0 -v "$BUNDLE:/bundle:ro" -v "$DIR:/opt/riwaq" --entrypoint /usr/local/bin/agent "riwaq/agent:$VERSION" unpack /bundle /opt/riwaq 2>>"$LOG" || echo "failed")
for name in admin agent keycloak portal; do
  [ -n "${IMAGE[$name]:-}" ] || fail "the release's files could not be read by its Agent (see $DIR/installer.log)."
done

random_hex() { head -c "$1" /dev/urandom | od -An -tx1 | tr -d ' \n'; }
random_b64() { head -c "$1" /dev/urandom | base64 -w0; }
SECRETS="$DIR/secrets/secrets.env"
if [ ! -f "$SECRETS" ]; then
  say "Generating the installation's secrets"
  echo "# Generated by the Riwaq installer. Keep this file private; a backup needs it." >"$SECRETS"
fi
chmod 0600 "$SECRETS"
# Each secret is made once and never replaced: a rerun adds only the ones still missing.
for k in POSTGRES_PASSWORD KEYCLOAK_DB_PASSWORD ADMIN_DB_OWNER_PASSWORD ADMIN_DB_PASSWORD VALKEY_PASSWORD KEYCLOAK_BOOTSTRAP_SECRET KEYCLOAK_SERVICE_SECRET OIDC_CLIENT_SECRET \
  PORTAL_DB_OWNER_PASSWORD PORTAL_DB_PASSWORD PORTAL_OIDC_CLIENT_SECRET PORTAL_FEED_SECRET METRICS_TOKEN; do
  grep -q "^$k=" "$SECRETS" || echo "$k=$(random_hex 24)" >>"$SECRETS"
done
for k in SESSION_KEY PORTAL_SESSION_KEY; do
  grep -q "^$k=" "$SECRETS" || echo "$k=$(random_b64 32)" >>"$SECRETS"
done
if [ ! -f "$DIR/secrets/agent-token" ]; then
  random_hex 32 >"$DIR/secrets/agent-token"
fi
chown "root:$AGENT_GROUP" "$DIR/secrets/agent-token"
chmod 0640 "$DIR/secrets/agent-token"
# Containers read the token through a bind mount; the directory itself stays closed to everyone else.
chmod 0711 "$DIR/secrets"

# A setup code of 16 letters and digits that are hard to confuse, shown once. Only its hash is kept.
ALPHABET=abcdefghjkmnpqrstuvwxyz23456789
CODE=""
while [ ${#CODE} -lt 16 ]; do
  c="$(head -c 1 /dev/urandom | od -An -tu1 | tr -d ' ')"
  [ "$c" -lt $((256 / ${#ALPHABET} * ${#ALPHABET})) ] && CODE="$CODE${ALPHABET:$((c % ${#ALPHABET})):1}"
done
CODE="${CODE:0:4}-${CODE:4:4}-${CODE:8:4}-${CODE:12:4}"
HASH="$(printf '%s' "$CODE" | sha256sum | cut -d' ' -f1)"
grep -v '^SETUP_CODE_HASH=' "$SECRETS" >"$SECRETS.new" || true
echo "SETUP_CODE_HASH=$HASH" >>"$SECRETS.new"
chmod 0600 "$SECRETS.new"
mv "$SECRETS.new" "$SECRETS"

# The web server's private network must not overlap a network this server already uses.
pick_subnet() {
  local used candidate
  used="$( { ip -4 route | awk '{print $1}'; docker network inspect $(docker network ls -q) --format '{{range .IPAM.Config}}{{.Subnet}} {{end}}' 2>/dev/null; } | tr ' ' '\n')"
  for candidate in 10.247.13.0/24 10.247.14.0/24 172.31.247.0/24 192.168.247.0/24; do
    if ! grep -q "^${candidate%.*}\." <<<"$used"; then echo "$candidate"; return; fi
  done
  fail "no free private network was found for Riwaq's web server."
}
if [ -f "$DIR/config/riwaq.env" ] && grep -q '^RIWAQ_EDGE_SUBNET=' "$DIR/config/riwaq.env"; then
  SUBNET="$(sed -n 's/^RIWAQ_EDGE_SUBNET=//p' "$DIR/config/riwaq.env")"
else
  SUBNET="$(pick_subnet)"
fi

# The wizard is reached at the server's own addresses until a domain is chosen.
# Docker's own bridges are not addresses a person can reach the server at.
mapfile -t OWN < <(ip -4 -o addr show scope global | awk '$2 !~ /^(docker|br-|veth)/ {split($4, a, "/"); print a[1]}')
SITES=""
# Addresses named with --address come first: the first one is the certificate a browser gets.
for a in "${ADDRESSES[@]}" "${OWN[@]}"; do
  case ",$SITES," in *",https://$a,"*) ;; *) SITES="$SITES${SITES:+, }https://$a" ;; esac
done
[ -n "$SITES" ] || fail "the server has no IPv4 address to reach the setup wizard at. Name one with --address."

touch "$DIR/config/riwaq.env"
set_env() { # set_env KEY VALUE: in config/riwaq.env, keeping every other line
  grep -v "^$1=" "$DIR/config/riwaq.env" >"$DIR/config/riwaq.env.new" || true
  echo "$1=$2" >>"$DIR/config/riwaq.env.new"
  chmod 0644 "$DIR/config/riwaq.env.new"
  mv "$DIR/config/riwaq.env.new" "$DIR/config/riwaq.env"
}
set_env RIWAQ_VERSION "$VERSION"
set_env RIWAQ_ADMIN_IMAGE "${IMAGE[admin]}"
set_env RIWAQ_AGENT_IMAGE "${IMAGE[agent]}"
set_env RIWAQ_KEYCLOAK_IMAGE "${IMAGE[keycloak]}"
set_env RIWAQ_PORTAL_IMAGE "${IMAGE[portal]}"
set_env RIWAQ_EDGE_SUBNET "$SUBNET"
set_env RIWAQ_SETUP_SITES "$SITES"
FIRST="${SITES%%,*}"; set_env RIWAQ_DEFAULT_SNI "${FIRST#https://}"
grep -q '^RIWAQ_CADDYFILE=' "$DIR/config/riwaq.env" || set_env RIWAQ_CADDYFILE setup.caddy
# Kept when present, also when emptied: an organization that installs updates only from offline packages empties it.
if [[ "$RELEASE_REPOSITORY" == */* ]] && ! grep -q '^RIWAQ_RELEASE_REPOSITORY=' "$DIR/config/riwaq.env"; then
  set_env RIWAQ_RELEASE_REPOSITORY "$RELEASE_REPOSITORY"
fi
# The Agent sees a disk mounted later at backups-second only if /opt/riwaq's mount passes new mounts on, as it
# does on a server started by systemd. Otherwise the second copy waits until the Agent restarts.
case "$(findmnt -n -o PROPAGATION --target "$DIR" 2>/dev/null)" in
  *shared*|*slave*) set_env RIWAQ_MOUNT_PROPAGATION rslave ;;
  *) set_env RIWAQ_MOUNT_PROPAGATION rprivate; say "Note: a disk mounted at $DIR/backups-second later is seen by Riwaq Agent after it restarts." ;;
esac

# What the setup wizard shows on its Requirements page.
cat >"$DIR/run/requirements.json" <<JSON
{"checkedAt":"$(date -u +%Y-%m-%dT%H:%M:%SZ)","os":"$OS","supported":$SUPPORTED,"arch":"$ARCH","cpus":$CPUS,"memoryBytes":$((MEMORY_KB * 1024)),"diskFreeBytes":$((DISK_KB * 1024)),"ports":[$PORTS_JSON],"docker":"$DOCKER_VERSION"}
JSON
chown "root:$AGENT_GROUP" "$DIR/run/requirements.json"
chmod 0640 "$DIR/run/requirements.json"

# --- Start ---------------------------------------------------------------------------------------------------------
say "Starting the database, the session store, Riwaq Agent and the setup wizard"
compose config -q
compose up --detach --wait --wait-timeout 300 postgres valkey agent >>"$LOG" 2>&1
# The wizard reads the setup code's hash when it starts: a rerun replaces it.
compose --profile setup up --detach --wait --wait-timeout 300 --force-recreate setup caddy >>"$LOG" 2>&1

FINGERPRINT=""
for _ in $(seq 1 30); do
  FINGERPRINT="$(compose exec -T caddy sh -c 'f=/data/caddy/pki/authorities/local/root.crt; [ -f $f ] && sed "/-----/d" $f | base64 -d | sha256sum | cut -d" " -f1' 2>/dev/null || true)"
  [ -n "$FINGERPRINT" ] && break
  sleep 1
done

cat "$LOG" >>"$DIR/installer.log"
rm -f "$LOG"
chmod 0600 "$DIR/installer.log"

cat <<TXT

Riwaq $VERSION is ready to be set up.

  Open one of: $SITES
  Setup code:  $CODE

The browser warns about the certificate: it comes from this server's own authority, because there is no
domain yet. Before you continue, check that the authority's SHA-256 fingerprint is
  ${FINGERPRINT:-(not available yet: run the installer again to see it)}
The setup code is shown only now. Run the installer again for a new one. The installer's log is $DIR/installer.log.
TXT
