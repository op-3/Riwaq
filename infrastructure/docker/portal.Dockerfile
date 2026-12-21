# syntax=docker/dockerfile:1
# Riwaq Portal: the server and its pages in one image. Build from the repository root:
#   docker build -f infrastructure/docker/portal.Dockerfile -t riwaq-portal:dev .
# Portal is at the root of its address in both layouts, so its pages are built once.

FROM node:26.13.0-alpine AS pages
WORKDIR /src
COPY package.json package-lock.json tsconfig.base.json ./
COPY packages packages
COPY apps/portal/frontend apps/portal/frontend
RUN --mount=type=cache,target=/root/.npm npm ci
RUN npm run build -w @riwaq/portal-frontend && mv apps/portal/frontend/build/client /pages

FROM golang:1.27.5-alpine AS server
ARG VERSION=0.0.0-dev
WORKDIR /src
COPY go.work go.work.sum ./
COPY packages/go-common packages/go-common
COPY apps/portal/backend apps/portal/backend
# The workspace names every module; Portal uses none of the others.
COPY apps/admin/backend/go.mod apps/admin/backend/go.mod
COPY services/agent/go.mod services/agent/go.mod
COPY apps/drive/backend/go.mod apps/drive/backend/go.mod
COPY apps/meet/backend/go.mod apps/meet/backend/go.mod
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    cd apps/portal/backend && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /portal ./cmd/portal

# No shell and no package manager. Root certificates and time zones are included.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=server /portal /usr/local/bin/portal
COPY --from=pages /pages /srv/portal
ENV STATIC_DIR=/srv/portal LISTEN=:8080
USER nonroot
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=4s --start-period=20s CMD ["/usr/local/bin/portal", "health"]
ENTRYPOINT ["/usr/local/bin/portal"]
CMD ["serve"]
