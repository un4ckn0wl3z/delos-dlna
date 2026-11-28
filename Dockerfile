# delos-dlna server image: the Go binary + ffmpeg + a built-in rtorrent (optional).
#   docker compose up -d        (see docker-compose.yml)
# Multi-arch (amd64, arm64) images: ghcr.io/un4ckn0wl3z/delos-dlna

FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod ./
COPY main.go ./
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/delos-dlna .

FROM alpine:3.22
RUN apk add --no-cache ffmpeg rtorrent ca-certificates tzdata tini su-exec
COPY --from=build /out/delos-dlna /usr/local/bin/delos-dlna
COPY deploy/docker/entrypoint.sh /entrypoint.sh
RUN chmod 755 /entrypoint.sh
ENV DELOS_DLNA_DATA=/data \
    DELOS_ADDR=:8220 \
    DELOS_DOCKER=1 \
    RTORRENT=1 \
    RTORRENT_PORT=50000 \
    RTORRENT_DHT_PORT=6881 \
    PUID=1000 \
    PGID=1000 \
    TZ=UTC
VOLUME ["/data", "/media"]
EXPOSE 8220 50000 6881/udp
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s CMD wget -qO- "http://127.0.0.1:${DELOS_ADDR##*:}/api/info" >/dev/null || exit 1
ENTRYPOINT ["/sbin/tini", "--", "/entrypoint.sh"]
CMD ["server"]
