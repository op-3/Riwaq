# The harness's Meet: mediabench (Meet's live rooms without sign-in) and the harness page. Built from the repository root.
FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY packages/go-common packages/go-common
COPY apps/meet/backend apps/meet/backend
RUN cd apps/meet/backend && GOWORK=off CGO_ENABLED=0 go build -o /mediabench ./cmd/mediabench

FROM alpine:3.25.1
COPY --from=build /mediabench /mediabench
COPY tests/media/page/dist /page
ENTRYPOINT ["/mediabench", "-static", "/page"]
