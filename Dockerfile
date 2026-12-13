ARG VARIANT=debian

FROM node:22-alpine AS ui-deps
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci --no-audit --no-fund

FROM ui-deps AS ui
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS server-deps
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

FROM server-deps AS server
COPY cmd ./cmd
COPY internal ./internal
COPY launcher/share ./launcher/share
COPY web/embed.go ./web/
COPY --from=ui /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /vidhutch ./cmd/vidhutch

FROM debian:bookworm-slim AS runtime-debian
RUN sed -i 's/^Components: main$/Components: main contrib non-free non-free-firmware/' /etc/apt/sources.list.d/debian.sources \
 && apt-get update && apt-get install -y --no-install-recommends \
    ffmpeg intel-media-va-driver-non-free libmfx1 ca-certificates wget \
 && rm -rf /var/lib/apt/lists/*

FROM alpine:3.22 AS runtime-alpine
RUN apk add --no-cache ffmpeg intel-media-driver intel-media-sdk libva-utils ca-certificates \
 && test -f /usr/lib/libmfxhw64.so.1

FROM runtime-${VARIANT} AS runtime
ARG VARIANT
RUN ffmpeg -hide_banner -encoders | grep -q h264_vaapi \
 && ffmpeg -hide_banner -h encoder=h264_qsv | grep -q forced_idr \
 && mkdir -p /data /cache /media
ENV LIBVA_DRIVER_NAME=iHD \
    VIDHUTCH_IMAGE_VARIANT=${VARIANT} \
    VIDHUTCH_LISTEN=:8080 \
    VIDHUTCH_DATA=/data \
    VIDHUTCH_CACHE=/cache
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s CMD wget -q -O /dev/null http://localhost:8080/api/health || exit 1
COPY --from=server /vidhutch /usr/local/bin/vidhutch
ENTRYPOINT ["/usr/local/bin/vidhutch"]
