# syntax=docker/dockerfile:1

# The image make up and CI build from source: a Go builder stage, then the runtime image.
# Build it from the repository root: docker build -f deploy/Dockerfile .
FROM golang:1.27.5-alpine3.24@sha256:b06f2e2c1335c73a9a528db388690cf5190e2d93d1352bfe962ddd2cfc21b968 AS builder

ARG VERSION=dev
ARG COMMIT=unknown

WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/cmj0121/cardout/internal/version.Version=${VERSION} -X github.com/cmj0121/cardout/internal/version.Commit=${COMMIT}" \
    -o /out/cardout ./cmd/cardout

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc

ARG VERSION=dev
ARG COMMIT=unknown

LABEL org.opencontainers.image.source="https://github.com/cmj0121/cardout" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}"

RUN apk add --no-cache git ca-certificates tzdata \
    && addgroup -S -g 10001 cardout \
    && adduser -S -D -H -u 10001 -G cardout cardout \
    && mkdir -p /data \
    && chown cardout:cardout /data

COPY --from=builder /out/cardout /usr/local/bin/cardout

ENV CARDOUT_DB_DRIVER=sqlite \
    CARDOUT_DB_DSN=/data/cardout.db

USER cardout:cardout
WORKDIR /data
VOLUME /data
EXPOSE 8080

# The probe assumes the server listens on port 8080 inside the container.
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/readyz || exit 1

ENTRYPOINT ["/usr/local/bin/cardout"]
CMD ["serve", "--listen", "0.0.0.0:8080"]
