# Flintarr — single static binary, intentionally Flintarr-only image (~15 MB).
# FlexGet runs separately on the host or as a sidecar if you use it; this image
# ships only the Flintarr binary to stay lean.

FROM golang:1.22-alpine AS builder

ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
    -o /flintarr ./cmd/flintarr

FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -g 1000 -S flintarr \
    && adduser -u 1000 -S -D -H -G flintarr flintarr \
    && mkdir -p /config /data /media \
    && chown -R flintarr:flintarr /config /data /media

# Container-suitable defaults; override with FLINTARR_* env vars or CLI flags.
ENV FLINTARR_LISTEN=0.0.0.0:8989 \
    FLINTARR_WATCHLIST=/config/watchlist.yml \
    FLINTARR_SECRETS=/config/secrets.yml \
    FLINTARR_CACHE=/data/flintarr-cache.json \
    FLINTARR_STATE=/data/flintarr-state.json \
    FLINTARR_MEDIA_MOUNT=/media \
    FLINTARR_ROUTER_MEDIA=/media

COPY --from=builder /flintarr /usr/local/bin/flintarr

USER 1000:1000
EXPOSE 8989
VOLUME ["/config", "/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD sh -c 'bp="${FLINTARR_BASE_PATH%/}"; case "$bp" in ""|/) bp="";; /*) ;; *) bp="/$bp";; esac; wget -qO- "http://127.0.0.1:8989${bp}/api/health" > /dev/null || exit 1'

ENTRYPOINT ["/usr/local/bin/flintarr"]
