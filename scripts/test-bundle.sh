#!/usr/bin/env bash
# Builds Riwaq's production images from this source and signs them into an installer bundle with a key made for
# tests. The images and the installer trust that key and nothing else; real releases are signed only in the
# release workflow. Used by scripts/install-test.sh.
#   scripts/test-bundle.sh VERSION OUT
# OUT/ receives images.json, optional.json and bundle/. TAG names the images (riwaq-admin:$TAG), KEYS is the
# directory of the key. PARTS=1 puts Meet's optional images into the bundle too, as offline packages beside it.
set -euo pipefail
cd "$(dirname "$0")/.."
version="$1" out="$2" tag="${TAG:-install-test}" keys="${KEYS:-.dev/install-test/release-key}"
own="admin agent keycloak portal drive drive-preview meet"
mkdir -p "$out/bundle"
if [ ! -f "$keys/public" ]; then
  mkdir -p "$keys"
  (cd services/agent && go run ./cmd/riwaq-release keygen -id install-test -out "../../$keys/private") >"$keys/public"
fi
trusted="$(cat "$keys/public")" id="$(sed 's/=.*//' "$keys/public")"
tool() { (cd services/agent && go run ./cmd/riwaq-release "$@"); }
node scripts/build-keycloak-theme.mjs >/dev/null
for img in $own ${PARTS:+meet-captions}; do
  docker build -q -f "infrastructure/docker/$img.Dockerfile" --build-arg VERSION="$version" --build-arg RELEASE_KEYS="$trusted" \
    -t "riwaq-$img:$tag" --label "riwaq.env=$tag" . >/dev/null
done
if [ -n "${PARTS:-}" ]; then
  for ref in $(node -p 'Object.values(JSON.parse(require("fs").readFileSync("release/optional-images.json", "utf8"))).map((o) => o.image).join(" ")'); do
    docker image inspect "$ref" >/dev/null 2>&1 || docker pull -q "$ref" >/dev/null
  done
fi
# The registry names are never pulled: the bundle carries the images, and the installer finds them by their IDs. As in
# a real release that is the digest of the image's configuration, its ID in Docker's classic image store.
config_of() { docker save "$1" | tar -xO manifest.json | node -p '"sha256:" + JSON.parse(require("fs").readFileSync(0, "utf8"))[0].Config.replace(/^blobs.sha256.|\.json$/g, "")'; }
entry() { # entry NAME VERSION REF [APP]
  local digest="${3##*@}" size id
  if docker image inspect "$digest" >/dev/null 2>&1; then id="$(config_of "$digest")"; else id="$digest"; fi
  [[ "$id" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "$1: no configuration digest" >&2; return 1; }
  size="$(docker image inspect --format '{{.Size}}' "$digest" 2>/dev/null || echo 0)"
  printf '%s"%s":{%s"version":"%s","image":"%s","id":"%s","size":%s}' "$sep" "$1" "${4:+\"app\":\"$4\",}" "$2" "$3" "$id" "$size"
  sep=","
}
own_ref() { echo "registry.riwaq.test/riwaq/$1@$(docker image inspect --format '{{.Id}}' "riwaq-$1:$tag")"; }
{ printf '{'; sep=""; for img in $own; do entry "$img" "$version" "$(own_ref "$img")"; done; printf '}'; } >"$out/images.json"
{
  printf '{'; sep=""
  while read -r name app ver ref; do entry "$name" "$ver" "$ref" "$app"; done < <(node -e '
    for (const [n, o] of Object.entries(JSON.parse(require("fs").readFileSync("release/optional-images.json", "utf8")))) console.log(n, o.app, o.version, o.image)')
  [ -z "${PARTS:-}" ] || entry meet-captions "$version" "$(own_ref meet-captions)" meet-captions
  printf '}'
} >"$out/optional.json"
sed -E "s/\"(version|upgradeFrom|restoresFrom)\": \"[^\"]*\"/\"\\1\": \"$version\"/" release/release.json >"$out/release-def.json"
[ -z "${UPGRADE_FROM:-}" ] || sed -i -E "s/\"(upgradeFrom|restoresFrom)\": \"[^\"]*\"/\"\\1\": \"$UPGRADE_FROM\"/" "$out/release-def.json"
m="$out/bundle/riwaq-release.json"
tool build -def "../../$out/release-def.json" -images "../../$out/images.json" -optional "../../$out/optional.json" -files ../.. -commit "$(git rev-parse HEAD)" -out "../../$m"
tool sign -id "$id" -key "../../$keys/private" -out "../../$m.sig" "../../$m"
docker save -o "$out/bundle/images.tar" $(for img in $own; do echo "riwaq-$img:$tag"; done)
if [ -n "${PARTS:-}" ]; then
  # As in a real release, each part's images come in an offline package of their own.
  for part in "meet:meet-relay livekit" "meet-recording:egress" "meet-captions:meet-captions"; do
    names=()
    for name in ${part#*:}; do
      if [ "$name" = meet-captions ]; then names+=("riwaq-$name:$tag"); continue; fi
      ref="$(node -p 'JSON.parse(require("fs").readFileSync("release/optional-images.json", "utf8"))[process.argv[1]].image' "$name")"
      docker tag "$ref" "riwaq-$name:$tag"; names+=("riwaq-$name:$tag")
    done
    docker save -o "$out/part.tar" "${names[@]}"
    tool package -manifest "../../$m" -signature "../../$m.sig" -images "../../$out/part.tar" -out "../../$out/bundle/riwaq-${part%%:*}-$version.riwaq-offline.tar"
    rm "$out/part.tar"
  done
fi
sed "s|@RELEASE_KEYS@|$trusted|" infrastructure/installer/install.sh >"$out/bundle/install.sh"
