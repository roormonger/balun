# Balun

See `balun-idea.md` (decisions) and `SPEC.md` (design). This is **phase 1**: GUI, client setup, and a passthrough emulated qBittorrent. No transcoding yet.

Backend: Go (JSON API under `/api`, emulated qBittorrent on its own port). Frontend: React + HeroUI v3 + Tailwind v4 in `web/`, built into `internal/web/dist` and embedded in the Go binary.

## Run (production-style, single binary)

```powershell
cd web; npm install; npm run build; cd ..
go run ./cmd/balun
```

- GUI: http://localhost:8080 (set the real qBittorrent, pick the category, set the credentials HolyArrs will use)
- Emulated qBittorrent and SABnzbd for HolyArrs: port 8081 (both, same address)
- Data (SQLite): `./data` (override with `DATA_DIR`; ports with `WEB_LISTEN`, `BACKEND_LISTEN`)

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
docker build -t balun .
```

Mounts (all folders are set in the GUI; see `balun-idea.md` section 15):

| Mount | Mode | Purpose |
|---|---|---|
| `/data` | read-write | this app's database and settings |
| `/downloads` | read-only | originals from the download client |
| `/transcoded` | read-write | finished output (HolyArrs reads it too) |
| `/work` | read-write, optional | scratch space, e.g. on a separate fast drive |

```powershell
docker run -p 8080:8080 -p 8081:8081 `
  -v balun-data:/data `
  -v /path/to/downloads:/downloads:ro `
  -v /path/to/transcoded:/transcoded `
  -v /path/to/scratch:/work `
  balun
```

The image builds the React app in a Node stage first, then the Go binary.

## Deploying from GitHub

Every push to `main` runs the tests and publishes `ghcr.io/roormonger/balun:latest`
(plus a short-sha tag, and a version tag for `v*` tags) via `.github/workflows/docker.yml`.
`docker-compose.yml` is a ready stack for Dockhand: edit the host paths, deploy, and
redeploy (pull) after a new build to update.

## ffmpeg and the GPU

The image ships a static ffmpeg/ffprobe (BtbN build) with NVENC/NVDEC. The NVIDIA driver
libraries come from the host through the NVIDIA container toolkit, so the container needs
GPU access (the `deploy.resources.reservations.devices` block in `docker-compose.yml`, or
`--gpus all` with `docker run`). Health, at the bottom of Settings → System, checks the ffmpeg build and has a
"Test the GPU" button that encodes 8-bit and 10-bit clips with NVENC and decodes one with
NVDEC. Outside Docker, set `FFMPEG_PATH` / `FFPROBE_PATH` if the programs are not on PATH.

## Manual jobs

The Dashboard shows totals (files processed, space saved, audio and subtitle tracks removed), the active jobs, the queue and the completed jobs. Its "Add manual jobs" button lets you pick files or folders, a profile and an output folder (or replace the originals) and the app transcodes them with the same pipeline as automated jobs. They share the "Jobs at once" limit (the first card on the Dashboard, changed with its up and down chevrons); automated jobs go first when a slot frees up. Handy for trying a profile on a real file.

On a development machine without an NVIDIA GPU, run with `ENCODER=software` to encode with libx265 instead (slow, but it exercises everything else). `HWDECODE=off` skips CUDA decoding. The working folder (scratch space while ffmpeg runs) is set with the `WORK_DIR` environment variable (for the mount above, `WORK_DIR=/work`), not in the GUI; Settings > System > Health checks it.

Each manual job keeps a processing log (probe result, plan, the exact ffmpeg command, progress, verification, publishing, errors): press **Log** on its row. A one-line outcome per job also goes to the container log (`docker logs`).

## Settings page and screen size

The Settings page holds the qBittorrent and SABnzbd connections (each with its own folder mapping), what HolyArrs connects to, and the log retention rules (keep the logs of the newest N jobs, default 500; delete logs older than N days). The whole GUI is fluid: it uses the full width of the window, and the Settings cards (qBittorrent, SABnzbd, HolyArrs, HolyArrs API, Logs, Security) flow into as many columns as fit, each at least 24rem wide: six across on an ultrawide screen, four on a 1920 px one, two on a small laptop and one on a phone.

### HolyArrs API (optional)

In Settings, under HolyArrs, you can give this app the address of HolyArrs and an API key (make one in HolyArrs under Settings > API with the **read** scope). The app only reads. It is not needed to transcode; it will be used to check your HolyArrs setup and to explain import results. "Test connection" shows which parts of the API the key may use.

### Two ports

The app listens on two ports: the GUI (8080) and the backend (8081). Both emulated clients answer on the backend port with no path added, so HolyArrs gets the same address for its torrent and its usenet downloader:

| For | Address |
|---|---|
| qBittorrent downloader | `http://host:8081` |
| SABnzbd downloader | `http://host:8081` |

They do not collide: qBittorrent's API lives under `/api/v2/`, SABnzbd's at `/api` (and `/sabnzbd/api`). Change the port with `BACKEND_LISTEN`. The Settings page shows the address on the Connection tab, and the install buttons there fill it in. The GUI port no longer serves the emulated clients (the old `/qbit` and `/sab` paths and the `QBIT_LISTEN` and `SAB_LISTEN` ports are gone).

## Security

**GUI password.** Set one under Settings > Security (or set the `GUI_PASSWORD` environment variable, which then wins and cannot be changed from the GUI). Until one is set the GUI is open and shows a warning. Only the GUI's API is protected: the page itself is public (it has to show the sign-in form), and the emulated qBittorrent and SABnzbd keep their own credentials, so HolyArrs is not affected. A stored password is a salted PBKDF2-SHA256 hash. A sign-in lasts two weeks of activity and survives a restart; changing the password signs every other browser out. Five wrong passwords lock that client out for a minute. **Forgot it?** Set `GUI_PASSWORD` to something you know and restart, sign in, then set a new one under Settings and remove the variable.

**Encrypted credentials.** The qBittorrent password and API key, the SABnzbd and HolyArrs keys, and the credentials HolyArrs uses to reach this app are stored encrypted (AES-256-GCM) in the database. The key comes from the `SECRET_KEY` environment variable if it is set (any long random string). If it is not, the app generates a random key on first start and keeps it in a key file, `secret.key`, in the data folder (a notice in the container log says so; the key itself is never logged). To move it to the environment later, open Settings > Security > Encryption key, type your GUI password to show it, copy the `SECRET_KEY=...` line into your compose file, secret or `.env` file, and restart: every saved credential stays readable and the key file is no longer needed. The file keeps the credentials out of sight in a copy of the database on its own (a backup, a file sent for support) but not from someone who gets the whole data folder; set `SECRET_KEY` in the compose file to keep the key outside it. If the key changes, the credentials that cannot be decrypted are left empty and Health says so (put the old key back to recover them). Credentials saved before encryption existed are encrypted the first time the app starts.

**qBittorrent API key.** On qBittorrent 5.2 or newer you can sign in to the real qBittorrent with an API key instead of a username and password (Settings > qBittorrent > Sign in with). HolyArrs can also use an API key for the emulated qBittorrent, as an alternative to the username and password.

A saved password or key is never sent to a different address than the one it was saved for: when you change an address, type the credential again.

## Permissions: PUID, PGID and UMASK

By default the container runs as root, so it can read and write anywhere it is given, but the files it creates (transcoded output, the data folder) belong to root on the host. To avoid that, set `PUID` and `PGID` (like the linuxserver.io images) to the user and group that should own them:

```yaml
    environment:
      - PUID=1000
      - PGID=1000
      - UMASK=022   # optional: 022 makes files 644, 002 makes them group-writable
```

At start the app hands its data folder (`/data`) to that user, then runs as that user, ffmpeg included. It never changes the ownership of your media, download, output or working folders: those must already allow that user to write (the output and working folders) or read (downloads). Health (Settings → System) shows which user the app runs as, and a "cannot write here" message in the folder checks says so too. If only one of `PUID` or `PGID` is set, the other takes the same number. Both are ignored if the container was not started as root (for example with a `user:` setting); the data folder must then already be writable by that user.

**Rootless Docker (or rootless Podman):** leave `PUID` and `PGID` unset. In a rootless setup the container's root is already your own user on the host, so files created by the app belong to you, and your existing media folders appear to the container as owned by root, which it can use. Setting `PUID=1000` there would run the app as a *different*, mapped user (a sub-id on the host), and files it creates would no longer belong to you.

**Reveal keys.** Saved passwords and keys are never sent to the browser, so those fields show "saved; leave blank to keep it". The Reveal keys button at the top of Settings asks for the GUI password again and then fills in every stored password and API key (and shows the encryption key, when it lives in the key file) until you leave the page. It needs a GUI password to be set, wrong tries count toward the sign-in lockout, and each reveal is noted in the container log (never the values).

**Install in HolyArrs, Radarr and Sonarr.** On the Connection tab, the qBittorrent card and the SABnzbd card each have an "Install to HolyArrs", "Install to Radarr" and "Install to Sonarr" button (with the app's logo). With more than one of an app connected, the button opens a small list above it to choose which. The app must be connected first (Connected apps tab). For HolyArrs it needs the HolyArrs API connection saved with a key that has the **write** scope (made by an owner or admin account). One window holds everything that is sent apart from the key: the name, the address HolyArrs uses to reach this app (from HolyArrs's side: the container name and port 8081 on a shared Docker network, or this machine and the port Docker published for 8081, which the app cannot see, so it remembers the one you used last, or set `BACKEND_PUBLIC_PORT`), a category from your profiles, the priority, and the folder pair (Balun's `/transcoded` is HolyArrs's `/downloads`, filled in for you; clear both when the paths already match). One press sends it. If a downloader named "Balun (qBittorrent)" or "(SABnzbd)", or one of that kind at the same address, already exists, it is updated instead of duplicated. It sets the credentials you made for HolyArrs, "HolyArrs can change this downloader", "show only this app's items", and Remove after seeding (qBittorrent) or clearing finished jobs (SABnzbd), then asks HolyArrs to test the connection. HolyArrs refuses changes to the address or category while that downloader has active downloads.

**Credentials follow.** Balun remembers where it was installed. When you save new credentials on the Connection tab (the qBittorrent user name, password or API key, or the SABnzbd API key), they are sent on to every app it is installed in as that client, by updating the download client there with what was sent before; the page says which apps were updated or could not be. An install made before this existed is not known: install it once more with the buttons. Removing a connected app forgets its installs.

## Automatic processing

Each profile has a type. A **manual** profile (the default) is only used for jobs you start yourself, so you can try it out first; it uses no categories. An **automatic** profile needs a torrent or usenet category (or both), and when it is on the app checks every enabled qBittorrent and SABnzbd every few seconds. When a download in that category has finished, one job is queued per video file in it, using that profile, and the result goes to the profile's output folder in a folder named after the download. These jobs show on the Dashboard as "Automatic" and go before manual ones in the queue.

- A new profile is manual. Making a profile automatic (or turning an automatic one on) does not touch what is already finished: the first time a category is watched, its finished downloads are marked as seen and skipped. Clearing finished jobs does not make a download run again.
- A client that sees its folders under another path than this app needs a folder mapping (Settings > Download clients), or the files will not be found; the problem is written to the container log.
- For the categories of automatic profiles that are on, what Sonarr and Radarr are told about a download in a profile's category changes: the real download fills the first part of the bar (90% by default; "Progress bar" under Settings > System) and the transcode fills the rest. A finished download whose transcode is not done is reported as still downloading, so the app does not import the original early. The reported progress never goes backwards, and stops at 99.9% until the transcode is finished. If a transcode fails, the original is reported as finished (or as failed, if the profile's "If a transcode fails" says to hold the download). Downloads in other categories, and everything when no profile is automatic and on, are passed through unchanged.
- "Only process downloads an app sent" (Settings > System, off by default): a finished download in a watched category that HolyArrs, Sonarr or Radarr does not know is left alone, so jobs added by other means (or by an app that was disconnected) are not transcoded. Balun waits 10 minutes for an app to list a download before it gives up on it; it needs a connected app on the Connection tab.
- When every file of a download has its result, Sonarr and Radarr are told the download is complete and that its files are the results: the save path is the profile's output folder ("as Sonarr or Radarr sees it" if that is set), the download's folder is inside it, and the state is `stoppedUP` (`pausedUP` on qBittorrent older than 5); for SABnzbd the history entry's storage folder is the result folder. Put the output folder on the same mount as the library, at the same path in both apps, so the import is a hardlink and not a copy. Only the transcoded video files are in the result folder; other files in the download (subtitles, .nfo) are not copied yet.
- A file the profile skips (already the wanted codec, nothing to change, the result was not smaller) and a file whose transcode failed, when the profile's "If a transcode fails" lets the original through, count as having a result: the original is hardlinked into the output folder (copied when a link cannot be made, e.g. another drive), in the same place a transcode would have gone, and the apps are told it is the download's file. The apps then find every file of the download under the one folder pair set up for this app, instead of at the real download client's own path, which they cannot see. A failure the profile holds ("fail closed") puts nothing in the output folder and is reported as failed.
- If one file of a download still has no result (a failure that is held, or a cancelled job), the download is not published: a held failure is reported as failed, a cancelled job's original is reported as finished and the apps import the original from the real download client's path.
- When Sonarr or Radarr removes a download it imported, the results are deleted. A torrent is left alone, so the original keeps seeding; a usenet download has nothing to seed, so the delete goes on to SABnzbd and the finished NZB is cleared there too, with its files: the app clears a finished job without them, but the copy it imported is the result in the output folder, so this app asks SABnzbd to delete the originals itself (only when the request is for downloads it made results for). Either way the removed download is not listed again. Removing a download this app made no results for goes to the real client as usual.
- "Delete imported files" (Settings > System, off by default): every two minutes Balun asks the app that sent each download what it imported, and deletes those transcoded files (with their subtitle files, and the folder once it is empty) from the output folder. This covers what no delete request covers: an app that copies on import and never removes the download, such as a torrent that keeps seeding across two drives. Only a file the app says it imported is deleted (HolyArrs: placed by copy, hardlink or move; Sonarr and Radarr: an import in their history), only for an import made after the transcode finished, and only while no job of the download is queued or running. HolyArrs lists only its newest 200 imports, so files imported long before this was switched on stay.
- The Dashboard's Downloads list shows the real progress next to what Sonarr and Radarr are told (and why: downloading, waiting for or running the transcode, complete, held, or removed by the app). For a download no automatic profile watches, the reported column says the real progress is passed through.

## Subtitle files next to the video

A profile's "Subtitle files next to the video" decides what happens to subtitle files that come with a download or file (`Movie.en.srt`, or files in a `Subs` folder; a flat `Subs` folder is used only when the video is the only one in its folder, a folder named like the video always). The language and the forced / SDH flags are read from the file name (`en`, `eng`, `English`, `forced`, `sdh`, `hi`, `cc`), and only the languages the profile keeps are used.

- **Keep** (the default): the files are copied beside the result and named after it, such as `Show.S01E01.1080p.WEB.H.265-GRP.eng.srt`, so Sonarr, Radarr and players find them. They are listed with the result, so they are imported with it.
- **Embed**: text subtitles (`.srt`, `.ass`, `.ssa`, `.vtt`) in UTF-8 become tracks of the result, with their language. A file in a language the video already has as a plain track is skipped. Picture subtitles (`.sub`/`.idx`, `.sup`) and files that are not UTF-8 are kept as files instead.
- **Ignore**: the files are left where they are.

When originals are replaced, kept subtitle files are moved with the new file so they still match it.

## Dashboard queue and results that are not smaller

- The Queue on the Dashboard lists the downloads still coming in (with the progress Sonarr and Radarr are told) and the jobs waiting for a free slot. A download that has finished is no longer listed: the transcode takes over in Active jobs, and once it is done and imported (the app removes it) it is gone for good. The Completed jobs list is the record.
- Under a running job's progress bar, one line says what it is doing: reading the file, encoding video and audio, checking the result, saving the result.
- A profile's "If the result is not smaller than the original" decides what happens when a transcode saves less than 2% or is larger: **Treat it as a failed job** (the default; the original is imported when failures are let through), **Use the original file instead** (the job is skipped with a note and nothing is published), or **Keep the result**, up to a limit: with a limit above 0, a result more than that many percent larger than the original is dropped and the original is used (0 keeps it however large). Keeping larger results suits a library that should all be one codec.

## Copying, exporting and importing profiles

Each profile card has **Copy** and **Export**, and the Profiles page has an **Import** button next to Add profile.

- **Copy** saves the profile as a new one named "Movies (2)", "Movies (3)" and so on (the first name nobody has). Its categories are left empty: each category belongs to one profile, so you pick the copy's afterwards.
- **Export** saves the profile as `<name>.balun-profile.json`, without its categories (they belong to your setup). Share the file as it is.
- **Import** reads such a file and saves it as a new profile, also without categories. A name that is taken gets a number. Settings missing from the file (an older export) take their defaults, and anything Balun does not know is ignored. Check its output folder.

### Turning profiles on and off

Every profile card has a switch. A profile that is off watches nothing: its downloads are left alone (manual jobs can still use it). A profile can only be turned on when:

- it is complete: a name, a video encoder, audio settings, an output folder, file extensions, languages, and a torrent or usenet category (or both);
- no other profile that is on watches the same torrent category or the same usenet category. The first one to be on wins; the newer one stays off, and its card names the profile it clashes with, until one of them is changed or turned off;
- its categories exist in the download clients, and its output folder exists (it is created if it can be) and can be written to. These are checked when you flip the switch.

A profile that does not pass is saved off. A flashing yellow dot on its card means it is not complete or clashes (the reasons are listed on the card, and the switch is locked until they are sorted out); a flashing red dot means a category it uses is missing in a download client. Copies and imports start off, since they have no categories.
