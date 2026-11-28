# Phase 1 image: GUI + emulated qBittorrent only. ffmpeg and the NVIDIA runtime
# arrive with the pipeline phase (see SPEC.md section 15).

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

FROM gcr.io/distroless/static-debian12
COPY --from=build /out/holytranscode /holytranscode
ENV DATA_DIR=/data WEB_LISTEN=:8080 QBIT_LISTEN=:8081
VOLUME /data
EXPOSE 8080 8081
ENTRYPOINT ["/holytranscode"]
