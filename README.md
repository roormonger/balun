# Holy Transcode

See `holy-transcode-idea.md` (decisions) and `SPEC.md` (design). This is **phase 1**: GUI, client setup, and a passthrough emulated qBittorrent. No transcoding yet.

Backend: Go (JSON API under `/api`, emulated qBittorrent on its own port). Frontend: React + HeroUI v3 + Tailwind v4 in `web/`, built into `internal/web/dist` and embedded in the Go binary.

## Run (production-style, single binary)

```powershell
cd web; npm install; npm run build; cd ..
go run ./cmd/holytranscode
```

- GUI: http://localhost:8080 (set the real qBittorrent, pick the category, set the credentials HolyArrs will use)
- Emulated qBittorrent for HolyArrs: port 8081
- Emulated SABnzbd for HolyArrs: port 8082
- Data (SQLite): `./data` (override with `DATA_DIR`; ports with `WEB_LISTEN`, `QBIT_LISTEN`)

The Go binary embeds whatever is in `internal/web/dist`, so rebuild the frontend (`npm run build`) before `go build` / `go run` to pick up UI changes.

## Develop the UI (hot reload)

Two terminals (the Go server on 8090, which is what the Vite proxy expects):

```powershell
.\dev.ps1 -SkipWeb
```

```powershell
cd web; npm run dev
```

Open the Vite URL it prints (usually http://localhost:5173); it forwards `/api` to the Go server on :8090. If you use another port, change the proxy target in `web/vite.config.ts`.

## Rebuild and restart after edits

```powershell
.\dev.ps1            # rebuild web UI + Go binary, restart (GUI on http://localhost:8090)
.\dev.ps1 -SkipWeb   # only Go changed
.\dev.ps1 -Stop      # stop the app
```

Logs: `bin/dev.log`. Settings persist in `./data`.

## Try it without a real qBittorrent

```powershell
go run ./cmd/devfake
```

It prints a URL; in the GUI use that URL with username `admin` and password `secret`.

## Test

```powershell
go test ./...
```

Tests use a fake qBittorrent. There are no frontend tests yet. Nothing has been run against HolyArrs yet; that is the first manual check.

## Docker

```powershell
docker build -t holytranscode .
```

Mounts (all folders are set in the GUI; see `holy-transcode-idea.md` section 15):

| Mount | Mode | Purpose |
|---|---|---|
| `/data` | read-write | this app's database and settings |
| `/downloads` | read-only | originals from the download client |
| `/transcoded` | read-write | finished output (HolyArrs reads it too) |
| `/work` | read-write, optional | scratch space, e.g. on a separate fast drive |

```powershell
docker run -p 8080:8080 -p 8081:8081 -p 8082:8082 `
  -v holytranscode-data:/data `
  -v /path/to/downloads:/downloads:ro `
  -v /path/to/transcoded:/transcoded `
  -v /path/to/scratch:/work `
  holytranscode
```

The image builds the React app in a Node stage first, then the Go binary.

## Deploying from GitHub

Every push to `main` runs the tests and publishes `ghcr.io/roormonger/holy-transcode:latest`
(plus a short-sha tag, and a version tag for `v*` tags) via `.github/workflows/docker.yml`.
`docker-compose.yml` is a ready stack for Dockhand: edit the host paths, deploy, and
redeploy (pull) after a new build to update.

## ffmpeg and the GPU

The image ships a static ffmpeg/ffprobe (BtbN build) with NVENC/NVDEC. The NVIDIA driver
libraries come from the host through the NVIDIA container toolkit, so the container needs
GPU access (the `deploy.resources.reservations.devices` block in `docker-compose.yml`, or
`--gpus all` with `docker run`). The Health page checks the ffmpeg build and has a
"Test the GPU" button that encodes 8-bit and 10-bit clips with NVENC and decodes one with
NVDEC. Outside Docker, set `FFMPEG_PATH` / `FFPROBE_PATH` if the programs are not on PATH.

## Manual jobs

The Jobs page has a Manual jobs section: pick files or folders, a profile and an output folder (or replace the originals) and the app transcodes them with the same pipeline as automated jobs. They share the "jobs at once" limit; automated jobs go first when a slot frees up. Handy for trying a profile on a real file.

On a development machine without an NVIDIA GPU, run with `ENCODER=software` to encode with libx265 instead (slow, but it exercises everything else). `HWDECODE=off` skips CUDA decoding.

Each manual job keeps a processing log (probe result, plan, the exact ffmpeg command, progress, verification, publishing, errors): press **Log** on its row. A one-line outcome per job also goes to the container log (`docker logs`).

## Settings page and screen size

The Settings page holds the qBittorrent and SABnzbd connections (each with its own folder mapping), what HolyArrs connects to, and the log retention rules (keep the logs of the newest N jobs, default 500; delete logs older than N days). The whole GUI is fluid: it uses the full width of the window, and the Settings cards go from one column to two and, on an ultrawide screen (2400 px and wider), four across.

### HolyArrs API (optional)

In Settings, under HolyArrs, you can give this app the address of HolyArrs and an API key (make one in HolyArrs under Settings > API with the **read** scope). The app only reads. It is not needed to transcode; it will be used to check your HolyArrs setup and to explain import results. "Test connection" shows which parts of the API the key may use.

### One address for everything

The GUI's own port also serves both emulated clients, so HolyArrs can be pointed at one address:

| For | Address |
|---|---|
| qBittorrent downloader | `http://host:8080` or `http://host:8080/qbit` |
| SABnzbd downloader | `http://host:8080/sab` or `http://host:8080/sabnzbd` |

The dedicated ports (8081 for qBittorrent, 8082 for SABnzbd) keep working too, and are the fallback if HolyArrs turns out not to accept an address with a path. Set `QBIT_LISTEN=off` or `SAB_LISTEN=off` to stop listening on one of them (then you can also drop it from the compose file). The Settings page shows the exact addresses.
