# ── Stage 1: build ───────────────────────────────────────────────────────────
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS builder

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src

# Cache module downloads before copying full source
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

# Copy everything and build
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o /out/tk ./cmd/tk

FROM scratch AS artifact

COPY --from=builder /out/tk /tk-linux

# ── Stage 2: runtime ────────────────────────────────────────────────────────
FROM alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e

RUN apk upgrade --no-cache && apk add --no-cache ca-certificates

# Non-root user for the runtime container
RUN addgroup -S -g 1000 ticket && adduser -S -D -u 1000 -G ticket -h /home/ticket ticket
RUN mkdir -p /data /home/ticket && chown -R ticket:ticket /data /home/ticket
ENV TICKET_DATA_DIR=/data
ENV TICKET_DB_PATH=/data/ticket-server.db
ENV TICKET_SERVER_ADDR=0.0.0.0:8080
WORKDIR /home/ticket

COPY --from=builder /out/tk /usr/local/bin/tk
COPY --chmod=755 deploy/entrypoint.sh /usr/local/bin/entrypoint.sh

USER ticket
EXPOSE 8080
VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://localhost:8080/healthz || exit 1

ENTRYPOINT ["entrypoint.sh"]
CMD []
