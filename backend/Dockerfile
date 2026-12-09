# syntax=docker/dockerfile:1
# Multi-arch build: docker buildx build --platform linux/amd64,linux/arm64 .
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/tdf-share ./cmd/tdf-share
# The data directory must exist in the image, owned by the runtime user, so a
# fresh named volume mounted there is writable.
RUN mkdir -p /out/data/files

# Distroless: no shell, no package manager, runs as an unprivileged user.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/tdf-share /usr/local/bin/tdf-share
COPY --from=build --chown=65532:65532 /out/data /data
ENV STORAGE_DIR=/data/files
USER nonroot:nonroot
EXPOSE 8081
ENTRYPOINT ["/usr/local/bin/tdf-share"]
