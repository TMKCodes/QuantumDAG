# syntax=docker/dockerfile:1

# --- Stage 1: Build stage ---
FROM golang:1.27 AS build

WORKDIR /build

# Cache Go module downloads across builds
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
  go mod download

COPY . .

RUN --mount=type=cache,target=/go/pkg/mod \
  --mount=type=cache,target=/root/.cache/go-build \
  CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/qdagexplorer ./cmd/qdagexplorer

# Packages for forks (see cmd/qdagexplorer/forks/README.md): built here, once, from this same checkout, so the
# runtime image needs no Go toolchain and no --build-forks ("a server without Go works too: copy fork-binaries/
# to it"). The platform and program lists must track cmd/qdagexplorer/forks/build.go's.
RUN --mount=type=cache,target=/go/pkg/mod \
  --mount=type=cache,target=/root/.cache/go-build \
  set -eu; \
  mkdir -p /fork-binaries; \
  cp LICENSE /fork-binaries/; \
  for platform in windows:amd64 linux:amd64 linux:arm64 darwin:arm64; do \
    goos="${platform%%:*}"; goarch="${platform##*:}"; \
    dir="/fork-binaries/${goos}-${goarch}"; \
    mkdir -p "$dir"; \
    ext=""; [ "$goos" = "windows" ] && ext=".exe"; \
    for prog in .:qdag cmd/qdagwallet:qdagwallet cmd/qdagminer:qdagminer cmd/qdagstratum:qdagstratum cmd/qdagseeder:qdagseeder cmd/qdagctl:qdagctl; do \
      src="${prog%%:*}"; name="${prog##*:}"; \
      echo "Building $name for $goos/$goarch"; \
      CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build -trimpath -ldflags="-s -w" -o "$dir/${name}${ext}" "./$src"; \
    done; \
  done

# --- Stage 2: Runtime image ---
FROM ubuntu:24.04

WORKDIR /app

RUN apt-get update && \
  apt-get install -y --no-install-recommends ca-certificates && \
  rm -rf /var/lib/apt/lists/* && \
  mkdir -p /data && \
  chown nobody:nogroup /data && \
  chmod 700 /data

COPY --from=build --chown=nobody:nogroup --chmod=755 /out/qdagexplorer /app/
COPY --from=build --chown=nobody:nogroup --chmod=755 /fork-binaries/ /fork-binaries/

USER nobody
ENTRYPOINT ["/app/qdagexplorer"]
