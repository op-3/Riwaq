# syntax=docker/dockerfile:1
# Riwaq Drive's document converter: LibreOffice in headless mode behind a small server, for previews of office
# documents. Build from the repository root:
#   docker build -f infrastructure/docker/drive-preview.Dockerfile -t riwaq-drive-preview:dev .
# Compose runs it read-only, as a user without rights, on a network only Drive reaches and that has no way out.

FROM golang:1.27.5-alpine AS server
ARG VERSION=0.0.0-dev
WORKDIR /src
COPY go.work go.work.sum ./
COPY packages/go-common packages/go-common
COPY apps/drive/backend apps/drive/backend
COPY apps/admin/backend/go.mod apps/admin/backend/go.mod
COPY apps/portal/backend/go.mod apps/portal/backend/go.mod
COPY services/agent/go.mod services/agent/go.mod
COPY apps/meet/backend/go.mod apps/meet/backend/go.mod
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    cd apps/drive/backend && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /preview ./cmd/preview

# The writer, spreadsheet and presentation parts only, without Java, a desktop or any extension; fonts for Arabic
# and Latin text so that converted documents keep their letters.
FROM debian:13-slim@sha256:353279db7fe205451ab3aaf24621c31ce51c344b72fc8a1e9e8003dc03833747
RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      libreoffice-writer-nogui libreoffice-calc-nogui libreoffice-impress-nogui \
      fonts-noto-core fonts-dejavu-core fonts-liberation2 \
 && rm -rf /var/lib/apt/lists/* /usr/share/doc /usr/share/man \
 && useradd --system --uid 65532 --home-dir /nonexistent --shell /usr/sbin/nologin preview
COPY --from=server /preview /usr/local/bin/preview
ENV LISTEN=:8080 WORK_DIR=/tmp
USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=4s --start-period=20s CMD ["/usr/local/bin/preview", "health"]
ENTRYPOINT ["/usr/local/bin/preview"]
CMD ["serve"]
