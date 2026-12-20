# syntax=docker/dockerfile:1
# Riwaq Agent. Build from the repository root:
#   docker build -f infrastructure/docker/agent.Dockerfile -t riwaq-agent:dev .
FROM golang:1.27.5-alpine AS build
ARG VERSION=0.0.0-dev
# The public release keys, "id=base64[@from[~until]],...". Without them this build installs no release.
ARG RELEASE_KEYS=
WORKDIR /src
COPY services/agent .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION} -X riwaq/agent/release.Trusted=${RELEASE_KEYS}" -o /agent ./cmd/agent

# The official Docker Compose plugin, which the install and update operations run with fixed arguments.
# Pinned by version and by the SHA-256 that Docker publishes for each architecture.
FROM alpine:3.25.1 AS compose
ARG TARGETARCH
ARG COMPOSE_VERSION=v5.8.1
RUN set -eu; \
    case "$TARGETARCH" in \
      amd64) file=docker-compose-linux-x86_64;  sum=cf2713394ca63900da5d00e0be12045634cea93a504e1ab2f2ae24eed7f2d359 ;; \
      arm64) file=docker-compose-linux-aarch64; sum=e169103deb35aa6633a78eca0a2a0658275d573dd689a33c839c71badfa00cce ;; \
      *) echo "unsupported architecture $TARGETARCH"; exit 1 ;; \
    esac; \
    wget -q -O /docker-compose "https://github.com/docker/compose/releases/download/${COMPOSE_VERSION}/${file}"; \
    echo "${sum}  /docker-compose" | sha256sum -c -; \
    chmod 0755 /docker-compose

# No shell and no package manager: the Agent can't be made to run a command, because there is none to run.
# It runs as root, which the Docker socket requires; it has no network, and only Admin reaches it, through a Unix socket.
# Compose is the one program it runs, with arguments the Agent builds from fixed lists (internal/compose).
FROM gcr.io/distroless/static-debian12:latest@sha256:d75cdd72874d4790092fcb1b058493ecf6bb5bf2b2b897045b00ff01d91843f2
COPY --from=build /agent /usr/local/bin/agent
COPY --from=compose /docker-compose /usr/local/bin/docker-compose
HEALTHCHECK --interval=10s --timeout=4s --start-period=10s CMD ["/usr/local/bin/agent", "health"]
ENTRYPOINT ["/usr/local/bin/agent"]
CMD ["serve"]
