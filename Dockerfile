# syntax=docker/dockerfile:1

FROM golang:1.27.4-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS builder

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

FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf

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
