# syntax=docker/dockerfile:1
# Riwaq Meet: the server and its pages in one image. Build from the repository root:
#   docker build -f infrastructure/docker/meet.Dockerfile -t riwaq-meet:dev .
# The pages are built twice, because a page's own address is fixed when it is built: once for
# https://workspace.example/meet/ and once for a domain of its own. The server picks one from PUBLIC_URL.
# Media goes through LiveKit and coturn, which run as images of their own: this one carries signaling only.

FROM node:26.13.0-alpine AS pages
WORKDIR /src
COPY package.json package-lock.json tsconfig.base.json ./
COPY packages packages
COPY apps/meet/frontend apps/meet/frontend
RUN --mount=type=cache,target=/root/.npm npm ci
RUN RIWAQ_BASE=/meet/ npm run build -w @riwaq/meet-frontend && mv apps/meet/frontend/build/client /pages-path \
 && RIWAQ_BASE=/ npm run build -w @riwaq/meet-frontend && mv apps/meet/frontend/build/client /pages-domain

FROM golang:1.27.5-alpine AS server
ARG VERSION=0.0.0-dev
WORKDIR /src
COPY go.work go.work.sum ./
COPY packages/go-common packages/go-common
COPY apps/meet/backend apps/meet/backend
# The workspace names every module; Meet uses none of the others.
COPY apps/admin/backend/go.mod apps/admin/backend/go.mod
COPY apps/portal/backend/go.mod apps/portal/backend/go.mod
COPY apps/drive/backend/go.mod apps/drive/backend/go.mod
COPY services/agent/go.mod services/agent/go.mod
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    cd apps/meet/backend && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /meet ./cmd/meet
# Where the recorder, a user of its own, leaves films and Meet takes them away: a new volume gets this owner and mode.
RUN mkdir -p /volumes/recordings && chmod 1777 /volumes/recordings

# No shell and no package manager. Root certificates and time zones (meetings are scheduled in them) are included.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=server /meet /usr/local/bin/meet
COPY --from=server --chown=65532:65532 /volumes/ /
COPY --from=pages /pages-path /srv/meet/path
COPY --from=pages /pages-domain /srv/meet/domain
ENV STATIC_DIR=/srv/meet LISTEN=:8080
USER nonroot
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=4s --start-period=20s CMD ["/usr/local/bin/meet", "health"]
ENTRYPOINT ["/usr/local/bin/meet"]
CMD ["serve"]
