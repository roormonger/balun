# Holy Transcode: spec v0.1

Companion to `holy-transcode-idea.md` (read its section 12 and 13 first; they hold the decisions this spec implements). Written 2026-11-28.

Marked **UNVERIFIED** = reasoned from general knowledge of the qBittorrent WebAPI, SABnzbd API and ffmpeg, not checked against source, docs or a running instance. Phase 1 must verify these against the real clients and HolyArrs.

---

## 1. Goals and non-goals

Goals
- Sit between HolyArrs and the real qBittorrent (later SABnzbd). HolyArrs sees only this app as its downloader.
- When a real download finishes, transcode it on the NVIDIA GPU, then report the transcoded file as the finished download.
- Show an honest-looking in-progress download while transcoding (section 6).
- Transcode profiles, each linked to one download category (movies and shows can differ). Web GUI for setup and monitoring, built with the core.
- Fail open: any problem means the original file is reported and imported.

Non-goals (for now)
- Radarr/Sonarr/Lidarr compatibility, other download clients, rules finer than a category, pluggable steps, remote encoders, HolyArrs API integration.

---

## 2. Process layout

One Go binary, one container, one SQLite file.

```
cmd/holytranscode/main.go
internal/
  config/      load, validate, persist settings (SQLite-backed, editable in GUI)
  store/       SQLite access, migrations
  jobs/        job model, state machine, scheduler, crash recovery
  backend/     Backend interface + qbittorrent/ (sabnzbd/ later)
  front/       emulated APIs: qbit/ (sabnzbd/ later)
  media/       ffprobe wrapper, Plan, planner, ffmpeg builder, runner, verify
  publish/     output naming, folder layout, cleanup
  web/         GUI: handlers, templates, static, SSE hub
  gpu/         startup self-test
```

Listeners (all configurable):
- `:8080` web GUI.
- `:8081` emulated qBittorrent API (what HolyArrs is pointed at).
- `:8082` emulated SABnzbd API (phase 4).

---

## 3. Configuration

> **Update (security).** Settings are stored in SQLite as before, but every credential field is encrypted (AES-256-GCM, key from `SECRET_KEY` or a key file in the data folder), the GUI can be protected by a password (stored as a PBKDF2 hash or taken from `GUI_PASSWORD`), and the real qBittorrent can be reached with an API key as well as a login. See holy-transcode-idea.md section 25 and the README's Security section.

> **Update (profiles).** The single global policy was replaced by *profiles*. A profile is a name, one download category and a full set of transcode settings (files, languages, video, stereo track, verify, output folder, reported output folder). A download is processed with the profile whose category it has; categories without a profile are left alone, and no two profiles share a category. The working folder, queue limits, failure policy and progress split are shared by all profiles (one GPU, one scratch folder). The GUI's Profiles page lists, adds, edits (in a dialog) and deletes profiles and holds the shared settings; the category is chosen from the real client's list inside the profile. Settings saved before profiles existed are migrated to a profile called "Default". Where this section shows `categories`, read it as "the categories of the profiles".

Stored in SQLite (`settings` table, one JSON blob per section) and edited in the GUI. A bootstrap file or env vars only set listen ports and the data directory.

```yaml
# bootstrap (env or flags)
data_dir: /data            # SQLite + logs
web_listen: ":8080"

# everything below lives in SQLite and is edited in the GUI
qbit_backend:
  url: http://qbittorrent:8080
  username: ...
  password: ...            # stored in SQLite; GUI shows it masked
  # Local download root the real client reports, as seen from this container
  # (mounts are identical everywhere, so no mapping is needed)
  categories: [holyarrs]   # REQUIRED, exactly one in the GUI (stored as a list so more can be allowed later).
                           # Chosen from a dropdown filled by the real client's own category list
                           # (`/torrents/categories`), never typed. Only downloads in this category are
                           # tracked and transcoded; everything else is passed through untouched (section 11).
                           # Set the same category on the downloader entry in HolyArrs.
  adopt_existing: false    # false = only downloads added through the front door after this app is set up.
                           # true  = also pick up completed downloads in these categories that this app did
                           #         not see added (GUI offers a one-off "process existing" button instead).

emulated_qbit:
  listen: ":8081"
  username: holy
  password: ...            # what HolyArrs is given
  categories_passthrough: true

paths:
  output_dir: /transcoded            # finished files; HolyArrs must read it too
  work_dir: /transcoded/.work        # scratch; may be a separate drive, e.g. /work (publish then copies)
  reported_output_dir: ""            # output as HolyArrs sees it; empty = same path as here

policy:
  extensions: [mkv, mp4, m4v, avi, ts]
  languages:
    keep: [eng, und]
    keep_all_if_no_match: true       # no English track => keep everything
  video:
    codec: hevc_nvenc
    preset: p5
    qp: 22
    container: mkv
    sdr: { profile: main,   pix_fmt: yuv420p }
    hdr10: { profile: main10, pix_fmt: p010le }
    dolby_vision: skip               # skip | strip_to_hdr10 (later)
    hevc_source: copy                # copy | skip. copy = keep the video stream, still apply language strip + stereo (7.3)
    hevc_reencode_above_mbps: 0      # 0 = never re-encode HEVC sources; e.g. 25 would re-encode HEVC remuxes above 25 Mbps
  stereo:
    enabled: true
    codec: aac
    bitrate_k: 192
    title: "English Stereo (AAC)"
    make_default: true
    place_first: true
    skip_if_english_stereo_exists: true
    downmix: dialogue_boost          # see 8.4

progress:
  download_share: 0.90               # real download maps to 0..0.90
  encode_share: 0.10                 # ffmpeg maps to 0.90..1.00 (capped at 0.999 until publish)

queue:
  concurrency: 2
  failure_policy: fail_open          # fail_open | fail_closed

web:
  password: ""                       # empty = no auth (LAN only)
```

Path mapping (decided 2026-11-28, see idea file section 15): `qbit_backend.path_map` is a list of `{client, app}` rows translating the folders qBittorrent reports into folders this app sees (longest prefix wins). Validation: work_dir differs from output_dir; if they are on different filesystems (compare `st_dev`) publishing copies then renames instead of just renaming. The output dir being on the same filesystem as the manager's library cannot be checked from here and is only advised in the GUI.

---

## 4. Data model (SQLite)

```sql
CREATE TABLE jobs (
  hash            TEXT PRIMARY KEY,      -- torrent infohash, passed through unchanged
  kind            TEXT NOT NULL,         -- 'torrent' | 'usenet'
  name            TEXT NOT NULL,
  category        TEXT NOT NULL DEFAULT '',
  state           TEXT NOT NULL,         -- see section 5
  real_state      TEXT NOT NULL DEFAULT '',   -- last state string seen from the real client
  real_progress   REAL NOT NULL DEFAULT 0,    -- 0..1 from real client
  enc_progress    REAL NOT NULL DEFAULT 0,    -- 0..1 from ffmpeg
  src_dir         TEXT NOT NULL DEFAULT '',   -- real client's content path
  out_dir         TEXT NOT NULL DEFAULT '',   -- our output folder for this job
  size_total      INTEGER NOT NULL DEFAULT 0,
  size_src        INTEGER NOT NULL DEFAULT 0,
  size_out        INTEGER NOT NULL DEFAULT 0,
  eta_s           INTEGER NOT NULL DEFAULT -1,
  error           TEXT NOT NULL DEFAULT '',
  skip_requested  INTEGER NOT NULL DEFAULT 0, -- GUI "publish original"
  added_at        INTEGER NOT NULL,
  completed_at    INTEGER NOT NULL DEFAULT 0, -- real download finished
  published_at    INTEGER NOT NULL DEFAULT 0,
  updated_at      INTEGER NOT NULL
);

CREATE TABLE files (                 -- one row per media file inside a job
  id          INTEGER PRIMARY KEY,
  job_hash    TEXT NOT NULL REFERENCES jobs(hash) ON DELETE CASCADE,
  rel_path    TEXT NOT NULL,         -- path relative to src_dir
  state       TEXT NOT NULL,         -- pending|skipped|encoding|done|failed|passthrough
  probe_json  TEXT NOT NULL DEFAULT '',
  plan_json   TEXT NOT NULL DEFAULT '',
  cmd         TEXT NOT NULL DEFAULT '',
  log_path    TEXT NOT NULL DEFAULT '',
  size_src    INTEGER NOT NULL DEFAULT 0,
  size_out    INTEGER NOT NULL DEFAULT 0,
  out_rel     TEXT NOT NULL DEFAULT '',
  reason      TEXT NOT NULL DEFAULT '',   -- why skipped / failed / passthrough
  duration_s  REAL NOT NULL DEFAULT 0,
  enc_progress REAL NOT NULL DEFAULT 0
);

CREATE TABLE settings (section TEXT PRIMARY KEY, json TEXT NOT NULL);

CREATE TABLE history (               -- for the "space saved" view
  id INTEGER PRIMARY KEY, job_hash TEXT, name TEXT,
  size_src INTEGER, size_out INTEGER, finished_at INTEGER, outcome TEXT
);
```

A job may contain several files (season packs). Job progress during encode is the size-weighted (or duration-weighted) mean of its files' progress.

---

## 5. Job state machine

```
            +-----------+
 grab ----> | downloading|  (real client still working; we mirror it)
            +-----+-----+
                  | real client reports complete
                  v
            +-----------+   no media files / all skipped
            |  scanning |------------------------------+
            +-----+-----+                              |
                  | files to process                   |
                  v                                    |
            +-----------+                              |
            |  queued   |                              |
            +-----+-----+                              |
                  | worker free                        |
                  v                                    |
            +-----------+   any file failed + fail_open|
            | processing|------------------------------+
            | (probe,   |                              |
            |  plan,    |                              v
            |  encode,  |                       +-------------+
            |  verify)  |---------------------->| passthrough |
            +-----+-----+  all ok               +------+------+
                  |                                    |
                  v                                    v
            +-----------+                        +-----------+
            | published |                        | published |
            +-----------+                        +-----------+
```

Terminal visible states reported to the manager: `published` (output or original path). `failed` only when `failure_policy=fail_closed`; then the front door reports an error state and the GUI shows a retry button.

Crash recovery on startup:
- Jobs in `processing`: delete partial files in `temp_dir`, set back to `queued`.
- Jobs in `published`: nothing to do; the front door answers from the DB.
- Jobs in `downloading`: resume mirroring on the next poll.

Removal (manager sends delete):
- Kill any running ffmpeg for the job, delete `out_dir` and temp files, remove DB rows (keep one `history` row).
- **Not yet published** (the user cancelled a grab): also forward the delete to the real client, honouring `deleteFiles` as sent.
- **Published** (the manager imported the file and is cleaning up): do NOT forward the delete. The original must keep seeding untouched in the real client, and a forwarded `deleteFiles=true` would destroy it. The real client's own share limits decide when it goes. We remember the hash as handled so it is not picked up again. (A setting to also remove the real torrent can be added later; default off.)

---

## 6. What we report to the manager

The front door answers from our DB plus a fresh poll of the real client (poll interval 2 s while any job is not `published`, 10 s otherwise).

| Our state | Reported `state` | Reported `progress` | Reported paths |
|---|---|---|---|
| downloading | real client's state, passed through | `real * download_share` | real client's |
| scanning / queued / processing | `downloading` | `download_share + enc_progress * encode_share`, capped at 0.999 | real client's (nothing imports yet) |
| published (output) | `stoppedUP` (qBittorrent 5; `pausedUP` on older versions): seeding is over | 1.0 | `save_path` = `output_dir`, `content_path` = our job folder |
| published (passthrough) | real client's state | 1.0 | real client's paths |

Other fields while in the processing band:
- `dlspeed`: a small non-zero number (default 64 KiB/s; configurable), `upspeed`: 0.
- `amount_left`: `size_total * (1 - reported_progress)`.
- `eta`: real ETA from ffmpeg (`(1-p)/rate`); `8640000` (qBittorrent's "infinity") if unknown.
- `completion_on`: -1 until published, then the real completion time (UNVERIFIED which timestamp HolyArrs prefers).
- Reported progress is monotonic: store `max_reported_progress` and never go below it.
- `files` (from `/torrents/files`): while processing, the real client's file list; after publish, our output files with `progress: 1`.

**How HolyArrs imports (from its docs, https://docs.holyarrs.com; this replaces an earlier wrong assumption).** HolyArrs decides by the *kind* of downloader, not by the reported state. A torrent file is hardlinked into the Library (same mount and disk) or copied (different mounts); it is never moved, and the torrent keeps seeding. Only usenet downloads (and files HolyArrs unpacked itself) are moved. Torrent Releases go only to torrent downloaders and usenet Releases only to usenet ones, so a SABnzbd-style front door cannot receive torrent grabs.

Consequences for the qBittorrent front door:
- Put the output folder on the **same mount** as the Library (one shared parent such as `/data`, mounted at the same path in HolyArrs and in this app). Then the import is a hardlink: no extra space, and our name in the output folder is just a second name for the library file. Separate mounts force a full copy and the file sits twice.
- A finished job is reported as `stoppedUP`/`pausedUP` (seeding over). With "Remove after seeding" on for our downloader entry in HolyArrs (and "HolyArrs can change this Downloader" on), HolyArrs imports, then removes the download with its files: we delete our output name and do not forward that delete to the real client (section 5).
- Safety net if that is off: our own cleanup removes the output file once it has another hardlink (link count above 1), or after a configurable time, or after HolyArrs reports the import through its API (`GET /api/v1/imports`, `/api/v1/events`; scope `manage_library`).
- HolyArrs only imports from known places: the output folder must be covered by a path pair on the downloader, or added under Settings > Library folders > Extra import folders (or `HOLYARRS_SAVE_PATH`), or the import is refused as "path is not allowed".
- Stall rules: no progress for 6 h counts as stalled and after 24 h HolyArrs tries the next Release; paused time and repairing/unpacking at 100% do not count. Keep the fake progress advancing during a transcode.
- qBittorrent sign-in in HolyArrs can be an API key (qBittorrent 5.2+) or username and password. The front door only supports username and password for now.

UNVERIFIED and to test first: whether HolyArrs imports on `uploading`/`stalledUP`/`pausedUP`, whether it has a stall timeout for long `downloading` items, and which timestamp it reads for completion.

---

## 7. Media pipeline

> **Update (built: pipeline and manual jobs).** The pipeline below exists as `internal/pipeline` (plan, ffmpeg run, verify) and is exercised by manual jobs (section 7.4). Where it differs from the text: CUDA decoding is used without `-hwaccel_output_format cuda` (frames come back to system memory and the pixel format is converted in software before NVENC), which is slower than a full GPU path but avoids filter-format problems (revisit with `scale_cuda` once measured); the CUDA-decode retry-in-software happens for any failure in the first 90 s; the downmix filter picks side or back channel names from the source layout. `ENCODER=software` switches the video encoder to libx265 (development machines without an NVIDIA GPU; also used by the automated tests with a real ffmpeg), and `HWDECODE=off` disables CUDA decoding.

### 7.4 Manual jobs

One-off jobs queued from the Jobs page: pick files and/or folders with the in-app picker (the server's filesystem as this app sees it), a profile, and either an output folder or "replace the original files". A folder is searched recursively for the profile's video extensions (files named like samples and under 100 MB are skipped); a preview shows what will be queued. One job is queued per file, with a snapshot of the profile's settings.

- **Output folder**: results keep the folder structure they came from, starting with the picked folder's own name (`<out>/<picked folder>/<sub folders>/<file>.mkv`). A result that already exists is skipped, never overwritten.
- **Replace**: needs an explicit confirmation. The new file (named per section 9) is written next to the original and the original is deleted only after the result is finished and verified.
- **Queue**: manual jobs use the shared "jobs at once" limit. When a slot frees up, automated jobs (priority 0) are picked before manual ones (priority 10); within a class, first in first out. Running jobs are never preempted. Jobs are saved in SQLite; one that was running when the app stopped starts over.
- **Processing log**: every job has its own log of the whole flow, kept in SQLite (`job_events`, newest 500 lines per job) and removed with the job: queued (source, profile, destination), started (wait time, working folder), probe summary, the plan, the encoder and decoder in use, the exact ffmpeg command line, progress at 25/50/75% with the speed against real time, a CUDA-decode fallback with its reason, ffmpeg's last lines on failure, the verification result, publishing, and the outcome with the time taken. The Jobs page shows it in a Log dialog that follows a running job and can be copied. The same events are the model for automated jobs later (keyed by job id). **Log retention** (Settings > Logs): each job's log is one item. Logs are purged oldest first (by the time of the log's last line) when there are more than N jobs' logs (default 500), and/or when a log is older than N days (default off); 0 turns a rule off. Jobs still queued or running keep their log. The rules run when a job finishes, at start-up, hourly, when the settings are saved, and on a "Purge now" button. A purged log leaves the job itself in the list. One summary line per finished job also goes to the container log.
- Jobs can be cancelled (queued or running), retried (failed or cancelled), removed, and finished ones cleared. Temporary files live in a per-job folder under the working folder and are removed on every outcome.

### 7.1 Scan

When a job completes, list media files under the real client's content path (single file or directory). Keep files whose extension is in `policy.extensions`; ignore samples (`sample` in the name and size under 100 MB) and extras by default. No media files, or all skipped, means passthrough.

### 7.2 Probe

`ffprobe -v error -print_format json -show_format -show_streams -show_chapters <file>`. Parse into:

```go
type Probe struct {
    Format  struct{ Name string; DurationS float64; Size int64; BitRate int64 }
    Streams []Stream
}
type Stream struct {
    Index       int
    Type        string // video|audio|subtitle|attachment|data
    Codec       string
    Profile     string
    Lang        string // ISO 639-2, "und" if missing
    Title       string
    Channels    int
    ChannelLayout string
    BitRate     int64
    Default     bool
    Forced      bool
    Width, Height int
    PixFmt      string
    ColorTransfer, ColorPrimaries, ColorSpace string
    SideData    []string // e.g. "DOVI configuration record", "Mastering display metadata"
    AttachedPic bool
}
```

### 7.3 Plan

```go
type Plan struct {
    Skip        bool
    SkipReason  string
    Video       VideoPlan
    Audio       []AudioOut   // ordered; first is the default
    Subs        []SubOut
    KeepChapters bool
    OutName     string
}
type VideoPlan struct {
    SrcIndex int
    Encode   bool          // false => -c:v copy
    Profile  string        // main | main10
    PixFmt   string
    QP       int
    Preset   string
    HDR      bool
    ColorArgs []string
}
type AudioOut struct {
    SrcIndex int
    Mode     string        // copy | stereo_aac
    Title    string
    Default  bool
    Lang     string
}
type SubOut struct{ SrcIndex int; Default, Forced bool }
```

Planner rules, in order (first match wins for skip):
1. **Skip** if the file has a Dolby Vision configuration record in side data (`policy.video.dolby_vision == skip`). Reason: `dolby_vision`.
2. **HEVC source** (decided): the video is not re-encoded (`VideoPlan.Encode = false`, `-c:v copy`), but the file is still remuxed to mkv with the language strip and the stereo track applied. Only if `hevc_reencode_above_mbps` is set and the source exceeds it is the video re-encoded. If a remux would change nothing (no streams to drop, stereo track already present or disabled, already mkv), the file is **skipped** with reason `nothing_to_do` and imported as-is. Verify rule 6 (smaller than source) does not apply to video-copy files (section 10).
3. **Video**: pick the first non-attached-pic video stream. HDR10 if `color_transfer == smpte2084` and `color_primaries == bt2020`: use `main10`/`p010le` and pass through colour and mastering metadata. Otherwise SDR: `main`/`yuv420p`. HLG (`arib-std-b67`) treated as HDR10 profile with its own transfer flag passed through.
4. **Audio**:
   - Candidate set = tracks whose language is in `keep` (default `eng`, `und`); if empty and `keep_all_if_no_match`, all tracks.
   - Every kept track becomes `copy`.
   - Stereo track: if `stereo.enabled` and no English stereo track already exists in the kept set, pick the best English multichannel source (most channels, then lossless over lossy, then highest bitrate, prefer `Default` flag), and add an `AudioOut{Mode: stereo_aac}`.
   - Order: stereo AAC first if `place_first`, then the copied tracks in source order. `Default` is set only on the first output audio stream.
5. **Subtitles**: keep tracks whose language is in `keep`; text and bitmap alike. Keep the forced flag. If none match and `keep_all_if_no_match`, keep all. The default flag is cleared everywhere except the first English forced track if one exists.
6. **Attachments** (fonts, cover art): keep fonts (needed for ASS), drop cover images.
7. **Chapters**: keep.
8. **Container**: mkv.
9. **Output name**: see section 9.

The plan is serialised to `files.plan_json` and shown in the GUI.

---

## 8. ffmpeg

### 8.1 Command

One run per file. Example for an SDR source:

```
ffmpeg -hide_banner -nostdin -y -progress pipe:1 -stats_period 1 \
  -hwaccel cuda -hwaccel_output_format cuda \
  -i "<src>" \
  -map 0:v:0 -map 0:a:<kept...> -map 0:s:<kept...> -map 0:t? -map_chapters 0 \
  -c:v hevc_nvenc -preset p5 -rc constqp -qp 22 -profile:v main -pix_fmt yuv420p \
  -c:a copy \
  -c:a:0 aac -b:a:0 192k -ac:a:0 2 -af:a:0 "<downmix filter>" \
  -c:s copy -c:t copy \
  -metadata:s:a:0 title="English Stereo (AAC)" \
  -disposition:a 0 -disposition:a:0 default \
  "<temp_out>.mkv"
```

Notes:
- The stereo audio needs the source stream mapped a second time (`-map 0:a:N` appears twice: once for the copy, once for the AAC re-encode). The Plan stores output order, and the builder emits `-map` entries and per-output-stream options in that order.
- `-hwaccel cuda` decoding is faster but fails on some sources (some AVI/mpeg4, 10-bit AV1, certain interlaced). Strategy: try CUDA decode first; on ffmpeg failure within the first 30 s, retry once with software decode (`-hwaccel` removed, frames uploaded by `hevc_nvenc` automatically). Record which path was used.
- HDR10 adds: `-profile:v main10 -pix_fmt p010le -color_primaries bt2020 -color_trc smpte2084 -colorspace bt2020nc` and, if mastering side data exists, `-master_display`/`-max_cll` via `hevc_metadata` or `-x265-params` equivalents. UNVERIFIED: the right NVENC-compatible way to pass mastering display and MaxCLL; test with a real HDR sample.
- Text subtitles into mkv: `-c:s copy` works for SRT, ASS, PGS, VobSub. MOV_TEXT in an mp4 source must be converted to `srt` (`-c:s:N srt`); the planner sets this per stream.
- HEVC source (video copy): omit `-hwaccel`/`-hwaccel_output_format` and use `-c:v copy` instead of the NVENC options; everything else is identical. This is a fast remux, bound by disk speed, (Update: there is one shared "jobs at once" limit covering encodes and remuxes alike.)
- Always `-map_metadata 0` is default; pass `-map_chapters 0`.
- ffmpeg process priority: `nice 10` and `ionice -c3` so playback and downloads win.
- `-progress pipe:1` gives `out_time_us=`, `speed=`, `progress=`. Parse each block; `enc_progress = out_time / duration`.

### 8.2 Encoder tuning (config, defaults)

`-rc constqp -qp 22 -preset p5`. Optional later: `-multipass fullres`, `-rc-lookahead 32`, `-spatial-aq 1`, `-temporal-aq 1`, `-b_ref_mode middle`. These need real-world tuning and are not part of v1 defaults, except that the settings page shows the extra args field so you can add them.

### 8.3 GPU self-test (startup, and a button in the GUI)

```
ffmpeg -f lavfi -i testsrc2=size=1280x720:rate=30 -t 1 -c:v hevc_nvenc -f null -
```

Fail loudly in the GUI health bar if it errors. Do not refuse to start; passthrough still works.

### 8.4 Downmix filter

Default `dialogue_boost` (UNVERIFIED, tune by ear):

```
pan=stereo|FL=0.5*FC+0.707*FL+0.707*BL+0.5*LFE|FR=0.5*FC+0.707*FR+0.707*BR+0.5*LFE,
dynaudnorm=f=150:g=15
```

For 7.1 sources extend with side channels. Fallback if the layout is unknown: `-ac 2`. Option `plain` uses ffmpeg's default downmix with `-ac 2`.

---

## 9. Output layout, naming, publish

- Per job folder: `<output_dir>/<job-name>/`, mirroring the source's relative structure.
- Output file name: source base name with the codec token replaced.
  - Replace `x264`, `h264`, `h.264`, `AVC`, `XviD`, `DivX`, `MPEG-2` with `x265`.
  - If the name has no recognised video codec token, insert `x265` before the group tag, or append `.x265`.
  - Replace `.avi/.mp4/...` with `.mkv`.
  - Optionally append `.stereo` is **not** done (the manager does not need it).
- Write to `<temp_dir>/<job>/<file>.mkv.partial`, then `rename()` into place (same filesystem).
- Do not copy extras (nfo, jpg, srt sidecars) except subtitle sidecars whose language is kept; HolyArrs/Radarr do not need the rest.
- Passthrough: no output written; paths reported are the real client's.

Publish step (decided: a season pack publishes only when every file is finished, like a real torrent client; no per-episode publishing): all files of the job are `done`, `skipped` or `passthrough` => set job `published`. Mixed jobs (season pack where one file failed under fail_open): the failed file's original is hardlinked into the output folder under its original name, so the job's `content_path` is a complete folder. Hardlink only works on the same filesystem; fall back to a copy and log a warning.

---

## 10. Verify (per file, before publish)

All must pass, else the file is `failed` (and fail-open per section 5):
1. ffprobe on the output succeeds.
2. Duration within max(2 s, 0.5%) of the source.
3. Stream presence: 1 video; audio streams equal the plan; subtitle streams equal the plan.
4. Video codec is `hevc`; pix_fmt and profile match the plan; for HDR10, transfer and primaries are preserved.
5. Full decode: `ffmpeg -v error -hwaccel cuda -i out -f null -` exits 0 with empty stderr. Use NVDEC so it is much faster than real time (a two-hour film should take a minute or two, UNVERIFIED, measure it). Configurable `verify.full_decode: true|false|sample` (sample = decode three 60 s windows), default `true`. Revisit and switch the default to `sample` only if measured verify time becomes a real bottleneck.
6. Output is smaller than the source (`size_out < size_src * 0.98`). Otherwise outcome `larger`, which counts as a failure and falls back to the original (policy says fail-open). Does not apply when the video stream was copied; for those, only require `size_out <= size_src * 1.05` (the added stereo track makes the file slightly bigger).
7. Stereo track present: the first audio stream has 2 channels, codec `aac`, default flag set.

---

## 11. Emulated qBittorrent API (front door)

> **Update (SABnzbd front door).** A second front door emulates SABnzbd on its own port (default 8082, `SAB_LISTEN`), next to the qBittorrent one. HolyArrs sends usenet Releases to usenet downloaders only, so this door serves real SABnzbd grabs, while torrent grabs keep using the qBittorrent door. Both doors are passthroughs for now: HolyArrs authenticates with a key set in the GUI (the emulated key), the door forwards to the real SABnzbd with the real key swapped in (query, form body and multipart field), `mode=version` is open and `mode=auth` is answered locally, everything is logged with keys and NZB links hidden, and the logged path includes the mode. A profile can have a torrent category, a usenet category, or both; each is picked from the real client's own list. Planned for the pipeline phase: a finished usenet download is shown in the history list as "Extracting" while the transcode runs (unpacking at 100% does not count as a stall in HolyArrs), then as Completed with the output folder as its `storage`; HolyArrs then moves the file and clears the job, and we delete only our own output (never the real SABnzbd job unless it is ours to delete).

Base path `/api/v2`. Cookie session (`SID`) after `auth/login`. All endpoints return qBittorrent's usual shapes. **UNVERIFIED**: this table is from general qBittorrent WebAPI knowledge and the endpoint list recorded in `holy-transcode-idea.md` section 8; phase 1 includes a request log so unknown endpoints are discovered and added.

Default behaviour for any endpoint not in the table: forward to the real client untouched (passthrough) and log it.

Category scoping (decided): the category list is an include list. Only downloads with a `jobs` row are patched; every other torrent in `/torrents/info` and `/sync/maindata` is returned exactly as the real client reports it. Matching is done once, at add time, and stored on the job; a later `setCategory` (for example the manager moving a finished item to an "imported" category) updates the reported category but does not create or cancel a job. If a job's category is changed to one outside the list before it is published, it still finishes processing. A torrent that is already complete when adoption is turned on is never processed unless the user clicks "process existing" in the GUI, which prevents a first start from queuing every old seeding torrent.

| Endpoint | Method | Behaviour |
|---|---|---|
| `/auth/login` | POST | Check emulated credentials; set `SID` cookie; body `Ok.` or `Fails.` |
| `/auth/logout` | POST | Clear session |
| `/app/version` | GET | Real client's version string |
| `/app/webapiVersion` | GET | Real client's |
| `/app/preferences` | GET | Real client's, with `save_path` unchanged (HolyArrs reads it) |
| `/app/setPreferences` | POST | Forward |
| `/torrents/add` | POST (multipart) | Forward to real client with the same urls/torrent file/category/savepath/tags. If the category is in `qbit_backend.categories`, create a `jobs` row (hash from magnet or from parsing the .torrent; if unknown, poll the real client for the new hash). Otherwise pure passthrough: no job, never transcoded. Return `Ok.` |
| `/torrents/info` | GET | Real list merged with our job state (section 6). Supports `hashes`, `category`, `filter`, `sort`, `limit`, `offset` |
| `/torrents/properties` | GET | Forward, patch `save_path`/`completion_date` per section 6 |
| `/torrents/files` | GET | Section 6 file list |
| `/torrents/delete` | POST | Section 5 removal |
| `/torrents/categories` | GET | Forward |
| `/torrents/createCategory`, `editCategory`, `removeCategories` | POST | Forward |
| `/torrents/setCategory` | POST | Forward, update `jobs.category` |
| `/torrents/setLocation` | POST | Forward only if the job is `downloading`; ignored otherwise (we own the location after publish) |
| `/torrents/setShareLimits`, `/torrents/pause`, `/resume`, `/recheck`, `/reannounce` | POST | Forward |
| `/torrents/addTags`, `/removeTags`, `/tags`, `/createTags` | GET/POST | Forward |
| `/sync/maindata` | GET | Real client's, with our torrent entries overlaid (same patching as `/torrents/info`) and `rid` handled by diffing against our own snapshots (**UNVERIFIED**: easiest correct approach is to return `full_update: true` every time) |
| `/transfer/info` | GET | Forward |
| anything else | any | Forward and log |

Patched torrent object fields (the ones HolyArrs and the apps read): `hash`, `name`, `category`, `tags`, `state`, `progress`, `size`, `total_size`, `amount_left`, `dlspeed`, `upspeed`, `eta`, `ratio`, `save_path`, `content_path`, `added_on`, `completion_on`, `seeding_time`, `num_seeds`, `num_leechs`, `availability`, `tracker`, `uploaded`, `downloaded`.

---

## 12. Backend adapter interface

```go
type Backend interface {
    Name() string
    Ping(ctx context.Context) (Version, error)
    Add(ctx context.Context, r AddRequest) (id string, err error)
    List(ctx context.Context, f Filter) ([]Item, error)
    Get(ctx context.Context, id string) (Item, error)
    Files(ctx context.Context, id string) ([]File, error)
    Remove(ctx context.Context, id string, deleteFiles bool) error
    Pause(ctx context.Context, id string) error
    Resume(ctx context.Context, id string) error
    // passthrough for unknown front-door calls
    Forward(ctx context.Context, req *http.Request) (*http.Response, error)
}

type Item struct {
    ID, Name, Category string
    State       RealState   // downloading|seeding|paused|error|checking|queued|unknown
    RawState    string      // client's own state string
    Progress    float64
    Size        int64
    SavePath    string
    ContentPath string
    CompletedAt time.Time
    Ratio       float64
    Tags        []string
}
```

The qBittorrent adapter logs in (cookie), re-logs in on 403, and treats `progress >= 1` plus a state in `{uploading, stalledUP, pausedUP, queuedUP, forcedUP, checkingUP}` as "download complete". UNVERIFIED: use `amount_left == 0` and `completion_on > 0` as the more reliable signal.

---

## 13. SABnzbd front door and adapter (phase 4, outline)

Everything is under `/api` with `mode=` and `apikey=`/`output=json`. **UNVERIFIED** list of calls the manager makes: `version`, `get_config`, `queue`, `history`, `addurl`/`addfile`, `queue&name=delete`, `history&name=delete`, `get_cats`, `fullstatus`. History slots need `storage` (the completed path), `name`, `nzo_id`, `category`, `status` (`Completed`), `bytes`, `completed`. While processing: report the item in `queue` with `status: "Downloading"`, `percentage`, `mbleft`, `timeleft`, and move it to `history` with `status: Completed` and `storage` pointing at our output when published. Usenet is moved by the manager, not hardlinked, so the output is consumed.

---

## 14. Web GUI

Server-rendered Go templates, htmx, SSE (`/events`) for live updates, embedded with `embed.FS`. No JS build.

Pages
- `/` Queue: table of jobs with stage badge, progress bar (real and encode parts coloured differently), speed, ETA, sizes, category. Row actions: details, skip transcode, retry, remove.
- `/jobs/{hash}` Detail: tabs for Files, Probe, Plan, ffmpeg command, live log (SSE tail), timeline of state changes.
- `/history` Completed and failed, total GB saved, average ratio.
- `/settings/clients` Connect a download client (decided flow): add qBittorrent, SABnzbd or both; each has URL and credentials plus "Test connection". Once connected, the page pulls that client's categories (qBittorrent `/torrents/categories`, SABnzbd `mode=get_cats`) and shows them in a dropdown; the user picks the one HolyArrs uses. The setup is incomplete, and the front door refuses to start processing, until a category is selected for every connected client. A "Create category" button (qBittorrent `createCategory`, SABnzbd config call) is offered if the wanted category does not exist yet. If the chosen category later disappears from the real client, the health page shows a warning and new grabs in that category are passed through unprocessed until it is fixed.
- `/settings` Other sections: Real qBittorrent (URL, creds, "Test connection"), Emulated qBittorrent (listen, creds, "copy to HolyArrs" hint), Paths, Policy (languages, video, stereo), Queue (concurrency, failure policy), Progress split, Web password, SABnzbd (phase 4).
- `/health` GPU self-test with a "Run again" button, disk free for output and temp, versions (ffmpeg, ffprobe, app).
- `/log` Raw request log of front-door calls (essential in phase 1 to discover endpoints).

API for the GUI (internal, JSON): `GET /api/jobs`, `GET /api/jobs/{hash}`, `POST /api/jobs/{hash}/skip|retry|remove`, `POST /api/queue/pause|resume`, `GET|PUT /api/settings/{section}`, `POST /api/test/qbit`, `POST /api/test/gpu`.

---

## 15. Deployment

```yaml
services:
  holytranscode:
    image: holytranscode:latest
    ports: ["8080:8080", "8081:8081"]
    environment:
      NVIDIA_VISIBLE_DEVICES: all
      NVIDIA_DRIVER_CAPABILITIES: compute,video,utility
    deploy:
      resources:
        reservations:
          devices: [{ driver: nvidia, count: all, capabilities: [gpu] }]
    volumes:
      - /srv/data/holytranscode:/data
      - /srv/downloads:/downloads        # same path as the real client and HolyArrs
      - /srv/transcoded:/transcoded      # same path in HolyArrs's container too
      - /srv/media:/media                # only if HolyArrs and this share it (not required)
```

Image: multi-stage. Stage 1 builds the static Go binary. Stage 2 is a slim Debian or Ubuntu base with `jellyfin-ffmpeg` (or a BtbN build) installed; the NVIDIA runtime injects the driver libraries.

HolyArrs setup (once): add a qBittorrent downloader pointing at `http://holytranscode:8081` with the emulated credentials; remove the direct qBittorrent downloader from HolyArrs. Ensure `/downloads` and `/transcoded` are mounted at identical paths in the HolyArrs container.

---

## 16. Testing

- Unit: planner (table-driven over probe JSON fixtures: SDR, HDR10, DV, HEVC, no-English, 7.1, MP4 with mov_text), naming, progress mapping, state machine.
- Contract: record real qBittorrent responses and replay; fixture-test every patched endpoint's JSON shape against the real client's.
- Integration (needs GPU): short generated clips through the full pipeline; verify checks.
- Manual in phase 1/2: the stub test against HolyArrs (section 6 UNVERIFIED items).

---

## 17. Build order

1. `config` + `store` + GUI shell + settings page + real qBittorrent adapter + `Test connection`.
2. Emulated qBittorrent front door in pure passthrough, with request log page. Point HolyArrs at it, confirm normal downloads and imports.
3. Job tracking and the stub transcode (copy file to output with renamed name), fake progress, publish. Confirm import places the output; find the working state strings and stall behaviour.
4. Real pipeline: probe, planner, ffmpeg builder and runner, verify, live progress in GUI.
5. SABnzbd.
6. Failure policy, history page, polish.

---

## 18. Open items

- **UNVERIFIED** items in sections 6, 8.1, 8.4, 11, 12, 13.
- Decided: HEVC sources are remuxed with video copy (stereo track and language strip still applied).
- Decided: season packs publish when all files are done; job progress is the size-weighted mean.
- Decided: full-decode verify stays on by default using NVDEC; measure the time and fall back to `sample` if needed.
- Language rule edge cases and the GPU model are still to be confirmed with the user.
- Media server and client apps used (to check the stereo default-track behaviour).

> **Update (two ports).** The emulated qBittorrent and SABnzbd now share one backend port (default 8081, `BACKEND_LISTEN`), next to the GUI port. qBittorrent answers under `/api/v2/`, SABnzbd at `/api`, so HolyArrs gets `http://host:8081` for both. The earlier dedicated SAB port (8082) and the `/qbit` and `/sab` prefixes on the GUI port were removed.
