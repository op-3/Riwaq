#!/usr/bin/env bash
# Runs the Agent's image against real Docker: a small stand-in installation (project riwaq-agent-test) and a
# decoy of another project that the Agent must never see. Everything it starts is removed afterwards.
# KEEP=1 leaves it running.
set -euo pipefail
cd "$(dirname "$0")/.."
export MSYS_NO_PATHCONV=1
work=.dev/agent-test; here="$(pwd -W 2>/dev/null || pwd)"
rm -rf $work; mkdir -p $work/run $work/state $work/bin
openssl rand -hex 32 > $work/token

compose() { docker compose -p riwaq-agent-test -f infrastructure/compose/agent-test.yaml "$@"; }
decoy() { docker compose -p riwaq-agent-decoy -f infrastructure/compose/agent-test-decoy.yaml "$@"; }
clean() { [ -n "${KEEP:-}" ] || { compose logs --no-color agent > $work/agent.log 2>&1 || true; compose down --remove-orphans >/dev/null 2>&1 || true; decoy down --remove-orphans >/dev/null 2>&1 || true; }; }
trap clean EXIT

docker build -q -f infrastructure/docker/agent.Dockerfile -t riwaq-agent:test --label riwaq.env=agent-test . >/dev/null
# The tests are built once and then run as different users, as Admin and as a stranger.
docker run --rm --label riwaq.env=agent-test -v "$here/services/agent:/src:ro" -v "$here/$work/bin:/out" -w /src -e GOWORK=off -e CGO_ENABLED=0 -e GOFLAGS=-buildvcs=false \
  golang:1.27.5-alpine go test -tags integration -c -o /out/it.test ./internal/it

compose down --remove-orphans >/dev/null 2>&1 || true
decoy up -d
compose up -d
decoy_started=$(docker inspect -f '{{.State.StartedAt}}' riwaq-agent-decoy-web-1)

# as USER:GROUP TEST runs one test against the Agent's socket as that user.
as() { docker run --rm --label riwaq.env=agent-test --network none --user "$1" -v "$here/$work/bin:/t:ro" -v "$here/$work/run:/run/riwaq" -v "$here/$work/token:/token:ro" \
  -e AGENT_SOCKET=/run/riwaq/agent.sock -e AGENT_TOKEN_FILE=/token alpine:3.25.1 /t/it.test -test.run "$2" -test.count=1 -test.v | grep -E "^(---|===|ok|FAIL|PASS|panic)|_test.go" | grep -v "^=== RUN" ; }

as 65532:65532 'TestAgent$'
as 12345:12345 'TestAStrangerCannotConnect$'
as 65532:65532 'TestBeginSlowRestart$'
docker restart riwaq-agent-test-agent-1 >/dev/null # in the middle of the operation
as 65532:65532 'TestTheRestartWasFinishedAfterTheAgentCameBack$'

[ "$(docker inspect -f '{{.State.Running}} {{.State.StartedAt}}' riwaq-agent-decoy-web-1)" = "true $decoy_started" ] || { echo "FAIL: the other project's container was touched"; exit 1; }
echo "the other project's container was not touched"
