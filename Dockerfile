# 1. Build the React app (output goes to internal/web/dist, which Go embeds)
FROM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN mkdir -p /src/internal/web && npm run build

# 2. Build the static Go binary with the frontend embedded
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/internal/web/dist ./internal/web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/holytranscode ./cmd/holytranscode

# 3. A static ffmpeg build with NVENC/NVDEC (BtbN builds; the NVIDIA libraries themselves
#    are injected at run time by the NVIDIA container toolkit).
FROM debian:bookworm-slim AS ffmpeg
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl xz-utils \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /ff
RUN curl -fsSL -o ff.tar.xz \
      https://github.com/BtbN/FFmpeg-Builds/releases/download/latest/ffmpeg-n8.1-latest-linux64-gpl-8.1.tar.xz \
    && tar -xf ff.tar.xz --strip-components=2 --wildcards '*/bin/ffmpeg' '*/bin/ffprobe' \
    && ./ffmpeg -hide_banner -version | head -1 && ./ffprobe -hide_banner -version | head -1

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY --from=ffmpeg /ff/ffmpeg /ff/ffprobe /usr/local/bin/
COPY --from=build /out/holytranscode /holytranscode
ENV DATA_DIR=/data WEB_LISTEN=:8080 QBIT_LISTEN=:8081 SAB_LISTEN=:8082 \
    NVIDIA_VISIBLE_DEVICES=all NVIDIA_DRIVER_CAPABILITIES=compute,video,utility
VOLUME /data
EXPOSE 8080 8081 8082
ENTRYPOINT ["/holytranscode"]
