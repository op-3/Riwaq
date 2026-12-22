# syntax=docker/dockerfile:1
# Riwaq Meet's optional live-caption service: speech recognition on the organization's own server, with
# whisper.cpp and llama.cpp (both MIT) behind a small Go supervisor. Build from the repository root:
#   docker build -f infrastructure/docker/meet-captions.Dockerfile -t riwaq-meet-captions:dev .
# No speech model is in the image: administrators install the ones they choose, from a pinned source, checked
# against a SHA-256 before use. Only the voice-activity model (under 1 MB, MIT) is built in.
# Compose runs it read-only, as a user without rights, on a network only Meet reaches.

FROM golang:1.27.5-alpine AS server
ARG VERSION=0.0.0-dev
WORKDIR /src
COPY go.work go.work.sum ./
COPY packages/go-common packages/go-common
COPY apps/meet/backend apps/meet/backend
COPY apps/admin/backend/go.mod apps/admin/backend/go.mod
COPY apps/portal/backend/go.mod apps/portal/backend/go.mod
COPY apps/drive/backend/go.mod apps/drive/backend/go.mod
COPY services/agent/go.mod services/agent/go.mod
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    cd apps/meet/backend && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /captions ./cmd/captions

# whisper.cpp v1.9.6, from the commit its tag names. The CPU code is built for every x86 level and chosen when it
# starts, so one image runs on old and new processors alike. Both engines have a libggml of their own: each program
# loads the libraries beside it ($ORIGIN).
FROM debian:13-slim@sha256:353279db7fe205451ab3aaf24621c31ce51c344b72fc8a1e9e8003dc03833747 AS engine
RUN apt-get update && apt-get install -y --no-install-recommends build-essential cmake git ca-certificates && rm -rf /var/lib/apt/lists/*
RUN git init /src && cd /src \
 && git fetch --depth 1 https://github.com/ggml-org/whisper.cpp 96ec4d9823e9d0211944172da35f9f29134af990 \
 && git checkout FETCH_HEAD
WORKDIR /src
RUN cmake -B build -DCMAKE_BUILD_TYPE=Release -DGGML_NATIVE=OFF -DGGML_BACKEND_DL=ON -DGGML_CPU_ALL_VARIANTS=ON \
      -DCMAKE_BUILD_WITH_INSTALL_RPATH=ON -DCMAKE_INSTALL_RPATH='$ORIGIN' -DWHISPER_BUILD_TESTS=OFF -DWHISPER_BUILD_EXAMPLES=ON -DBUILD_SHARED_LIBS=ON \
 && cmake --build build -j 6 --target whisper-server \
 && mkdir /out && cp LICENSE /out/LICENSE-whisper.cpp && cp build/bin/whisper-server /out/ \
 && find build -name "*.so*" -exec cp -P {} /out/ \; \
 && test -x /out/whisper-server
# Silero VAD v6.2.0 for whisper.cpp (MIT), from a pinned revision.
ADD --chmod=644 --checksum=sha256:2aa269b785eeb53a82983a20501ddf7c1d9c48e33ab63a41391ac6c9f7fb6987 \
    https://huggingface.co/ggml-org/whisper-vad/resolve/9ffd54a1e1ee413ddf265af9913beaf518d1639b/ggml-silero-v6.2.0.bin /out/ggml-silero-v6.2.0.bin

# llama.cpp v1.2.0, from the commit its tag names, for the Arabic model.
FROM debian:13-slim@sha256:353279db7fe205451ab3aaf24621c31ce51c344b72fc8a1e9e8003dc03833747 AS llama
RUN apt-get update && apt-get install -y --no-install-recommends build-essential cmake git ca-certificates && rm -rf /var/lib/apt/lists/*
RUN git init /src && cd /src \
 && git fetch --depth 1 https://github.com/ggml-org/llama.cpp 7b923e60af99239b876f33c192b736623ab573cf \
 && git checkout FETCH_HEAD
WORKDIR /src
RUN cmake -B build -DCMAKE_BUILD_TYPE=Release -DGGML_NATIVE=OFF -DGGML_BACKEND_DL=ON -DGGML_CPU_ALL_VARIANTS=ON \
      -DCMAKE_BUILD_WITH_INSTALL_RPATH=ON -DCMAKE_INSTALL_RPATH='$ORIGIN' -DLLAMA_CURL=OFF -DLLAMA_BUILD_TESTS=OFF \
      -DLLAMA_BUILD_WEBUI=OFF -DBUILD_SHARED_LIBS=ON \
 && cmake --build build -j 6 --target llama-server \
 && mkdir /out && cp LICENSE /out/LICENSE-llama.cpp && cp build/bin/llama-server /out/ \
 && find build -name "*.so*" -exec cp -P {} /out/ \; \
 && test -x /out/llama-server

FROM debian:13-slim@sha256:353279db7fe205451ab3aaf24621c31ce51c344b72fc8a1e9e8003dc03833747
RUN apt-get update && apt-get install -y --no-install-recommends libgomp1 ca-certificates \
 && rm -rf /var/lib/apt/lists/* /usr/share/doc /usr/share/man \
 && useradd --system --uid 65532 --home-dir /nonexistent --shell /usr/sbin/nologin captions \
 && install -d -o 65532 -g 65532 -m 0750 /data
COPY --from=engine /out/ /opt/whisper/
COPY --from=llama /out/ /opt/llama/
COPY --from=server /captions /usr/local/bin/captions
ENV LISTEN=:8095 DATA_DIR=/data WHISPER_SERVER=/opt/whisper/whisper-server VAD_MODEL=/opt/whisper/ggml-silero-v6.2.0.bin \
    LLAMA_SERVER=/opt/llama/llama-server
USER 65532:65532
EXPOSE 8095
HEALTHCHECK --interval=10s --timeout=4s --start-period=20s CMD ["/usr/local/bin/captions", "health"]
ENTRYPOINT ["/usr/local/bin/captions"]
CMD ["serve"]
