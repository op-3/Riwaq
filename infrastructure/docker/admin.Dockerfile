# syntax=docker/dockerfile:1
# Riwaq Admin: the server and its pages in one image. Build from the repository root:
#   docker build -f infrastructure/docker/admin.Dockerfile -t riwaq-admin:dev .
# The pages are built twice, because a page's own address is fixed when it is built: once for
# https://workspace.example/admin/ and once for a domain of its own. The server picks one from PUBLIC_URL.

FROM node:26.13.0-alpine AS pages
WORKDIR /src
COPY package.json package-lock.json tsconfig.base.json ./
COPY packages packages
COPY apps/admin/frontend apps/admin/frontend
RUN --mount=type=cache,target=/root/.npm npm ci
RUN RIWAQ_BASE=/admin/ npm run build -w @riwaq/admin-frontend && mv apps/admin/frontend/build/client /pages-path \
 && RIWAQ_BASE=/ npm run build -w @riwaq/admin-frontend && mv apps/admin/frontend/build/client /pages-domain

FROM golang:1.27.5-alpine AS server
ARG VERSION=0.0.0-dev
# The public release keys, "id=base64[@from[~until]],...". Without them this build trusts no release.
ARG RELEASE_KEYS=
WORKDIR /src
COPY go.work go.work.sum ./
COPY packages/go-common packages/go-common
COPY apps/admin/backend apps/admin/backend
# The workspace names every module. Admin uses only the Agent's release format, to verify releases before staging them.
COPY services/agent/go.mod services/agent/go.mod
COPY apps/portal/backend/go.mod apps/portal/backend/go.mod
COPY apps/drive/backend/go.mod apps/drive/backend/go.mod
COPY apps/meet/backend/go.mod apps/meet/backend/go.mod
COPY services/agent/release services/agent/release
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    cd apps/admin/backend && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION} -X riwaq/agent/release.Trusted=${RELEASE_KEYS}" -o /admin ./cmd/admin

# No shell and no package manager. Root certificates and time zones are included.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=server /admin /usr/local/bin/admin
COPY --from=pages /pages-path /srv/admin/path
COPY --from=pages /pages-domain /srv/admin/domain
ENV STATIC_DIR=/srv/admin LISTEN=:8080
USER nonroot
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=4s --start-period=20s CMD ["/usr/local/bin/admin", "health"]
ENTRYPOINT ["/usr/local/bin/admin"]
CMD ["serve"]
