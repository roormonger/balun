# Holy Transcode: app idea and research summary

Working title. Written 2026-11-28 from a research session; read this first in a new session.
Status: idea and design only. No code exists yet. Anything marked UNVERIFIED was reasoned from general knowledge, not checked against source or docs.

## 1. The idea in one paragraph

A standalone Go app that transcodes downloaded media BEFORE the media manager imports it. It does this by emulating a download client (qBittorrent and SABnzbd APIs) in front of the real clients. The media manager (HolyArrs first, Radarr/Sonarr/Lidarr later) is given only the emulated client. The app proxies to the real client, holds each finished download while it transcodes (GPU via ffmpeg), then reports the transcoded file's path as the finished download so the normal import places the transcoded file. The original keeps seeding in the real client untouched.

## 2. Why this shape (decisions made and why)

- **Hard requirement: GPU transcoding.** It must run outside HolyArrs. HolyArrs' own plugin sandbox cannot do GPU or ffmpeg (see section 8), and its Docker image is `FROM scratch` (one static Go binary, about 16 MB, no ffmpeg or libs). So the GPU lives in this app's own container.
- **HolyArrs has no pre-import hook.** Plugins only get events after the fact. Upstream issue #995 asks for one, and #144 asks for transcoding; neither has a maintainer decision. So we do not wait on or depend on a HolyArrs core change.
- **Emulate a download client instead of writing a HolyArrs plugin.** The trick works for ANY manager that imports from the path the client reports, not just HolyArrs. HolyArrs plugins are also unsigned/dev-mode only for anyone but the maintainer, and a plugin wrapping a real client would still need per-client code.
- **Add only our emulated client to the manager.** Backend adapters for the real clients live inside our app. User runs qBittorrent and SABnzbd, so those two first.
- **Language: Go** (user is fine with it; matches HolyArrs; single static binary; easy HTTP emulation).
- **Extensibility: built-in steps plus declarative YAML profiles first, external plugins later.** Not Go's `plugin` package (fragile, version-locked). Rust would not make plugin loading easier (no stable ABI either). If real plugins are wanted later: external command steps (JSON in/out), then maybe WASM via `wazero` (pure Go).
- **No HolyArrs API access needed for the core flow.** Optional later for title-aware rules (see section 7).

## 3. Architecture

```
Media manager ──► emulated qBittorrent / SABnzbd API ──► [Holy Transcode] ──► backend adapters ──► real qBittorrent / SABnzbd
 (sees only this         front doors                      job queue +            add / list / get /
  as its downloader)                                      pipeline               remove / pause / resume
```

Flow for one download:
1. Manager sends a grab (.torrent / magnet / .nzb, name, category) to the emulated client.
2. App forwards it to the real client via the backend adapter. Hash/ID passes through unchanged.
3. While downloading, app passes progress through.
4. When the real client reports complete, app queues a transcode job and keeps reporting "not done yet" to the manager.
5. Worker probes the file, builds a plan, runs ffmpeg once, verifies, writes output to an output folder.
6. App flips state to complete and reports `save_path` / `content_path` / file list pointing at the transcoded output. Manager imports it as usual (hardlink, move, etc.).
7. When the manager later says remove, app deletes the output folder and forwards the removal to the real client according to the real client's own seeding rules.

Components:
- **Front doors:** qBittorrent API emulation; SABnzbd API emulation. Two doors because managers treat torrents and usenet differently (hardlink vs move, seeding wait).
- **Backend adapters:** same small interface for every client: add, list, get, remove, pause/resume (mirrors HolyArrs `downloads.Engine`). qBittorrent and SABnzbd first; Transmission, Deluge, rTorrent, aria2, NZBGet later.
- **Job queue:** SQLite, one file at a time by default, resumable after a crash, low priority.
- **Pipeline:** probe -> steps edit a shared Plan -> ONE ffmpeg run -> verify -> publish.
- **Deployment:** its own container with ffmpeg and the GPU runtime (NVENC, VAAPI or QSV). Mounts the same download and output paths as the real client and the manager; manager-side path mapping handles differences.

## 4. Pipeline and extensibility ("plan, then execute")

Inspired by Tdarr Flows (builds one ffmpeg command) and not by chained classic plugins (multiple passes).

- **Probe:** ffprobe data (optionally enriched by HolyArrs info, section 7).
- **Steps:** built-in functions that read the probe and edit a Plan (streams to keep/drop, codecs, container, default flags, metadata). v1 candidates:
  - `drop_audio(languages)`, `drop_subs(languages)`, `set_default(...)`
  - `video(codec, crf/quality)`, `container(mkv|mp4)`, `add_stereo_aac`
  - `skip_if(...)` e.g. already HEVC, already efficient (bitrate/size)
- **Executor:** turns the final Plan into a single ffmpeg command; picks encoder backend (NVENC, VAAPI, QSV, software).
- **Verify (do not trust ffmpeg exit code alone):** same duration, expected streams, full decode with no errors, output actually smaller, HDR and Dolby Vision metadata intact (ffmpeg can silently drop the DV record writing MP4 and still exit 0; a HolyArrs forum user hit this).
- **Publish:** write output, flip reported state.

Profiles in YAML, matched by category/library/rules:
```yaml
profile: anime
when: { category: anime }
steps:
  - drop_subs:  { keep: [en] }
  - drop_audio: { keep: [ja, en], keep_original: true }
  - video:      { codec: hevc, crf: 24, skip_if_codec: hevc }
```

Later extension points: external command or HTTP step (receives probe JSON, returns a Plan patch JSON); event hooks (queued, started, finished, failed; notify, trigger a refresh); encoder backend interface (a remote Tdarr/FileFlows node could be one); shareable YAML recipes; maybe WASM steps.

## 5. How Tdarr and Unmanic plugins work (recollection, UNVERIFIED; could be checked on the web)

- **Tdarr classic plugins:** JS file with `details()` (metadata, inputs) and `plugin(file, librarySettings, inputs, otherArguments)` returning a decision: `processFile`, `preset` (ffmpeg/HandBrake args), `container`, `reQueueAfter`, log. Tdarr runs the command. Ordered plugin stack per library; each change triggers a transcode, re-queue, re-evaluate (multiple passes).
- **Tdarr Flows:** node graph; typed JS/TS flow plugins; nodes can build up one ffmpeg command and execute once. Community and local plugins.
- **Unmanic:** Python plugin folder with `info.json` + `plugin.py`, runners per stage: library management file test (queue or not), worker process (`file_in`, `file_out`, set `exec_command`, progress parser, or run custom code), post-processor (file movement, task results). Worker plugins chain, each taking the previous output. Per-plugin settings rendered as UI forms.
- Takeaways: separate "should we process" from "how"; one-pass plan model is better; post-processor hooks are cheap and useful; settings-as-forms make plugins approachable. Both operate on library folders after import; this app intercepts before import.

## 6. Compatibility beyond HolyArrs (Radarr / Sonarr / Lidarr)

Likely works: those apps also import from the path the download client reports, and passthrough keeps hashes/IDs intact. Several managers can share one instance, with per-app rules by category.
UNVERIFIED cautions: they use MORE of the qBittorrent API than HolyArrs (torrent properties, tags, more preferences, ratio handling); SABnzbd emulation needs exact queue/history fields incl. completed storage path; remote path mappings; seeding-based removal semantics; per-app polling/state quirks. Plan: get HolyArrs working first, then record exactly what Radarr/Sonarr call (request log on the passthrough) and add endpoints incrementally. Design the emulation layer as an endpoint table with passthrough as the default.

## 7. HolyArrs API access (optional)

Core flow needs only the downloader entry. Optional API key later enables title-aware rules: original language, wanted languages, which library. Without it, rules use the category and release-name parsing. UNVERIFIED: what category HolyArrs sends per library (check how `AddRequest.Category` is filled) and whether an API key can be read-only/scoped.

## 8. HolyArrs research findings (v1.3.6, repo github.com/HolyArrs/HolyArrs, AGPL-3.0)

Plugin system (relevant background):
- A plugin is one signed Linux binary run in a sandbox; only HolyArrs-signed plugins install; unsigned only via developer mode (`<config>/plugins/_dev/<id>/`).
- Sandbox: Landlock lets a plugin read/write only its data dir and approved folders, read+EXECUTE only its own binary (no ffmpeg), and blocks device ioctls (`IOCTL_DEV`); seccomp blocks io_uring/bpf/ptrace etc. and forces all TCP through a proxy to listed hosts; cgroup caps 512 MB / 1 CPU / 256 procs by default. So GPU and ffmpeg cannot run inside a plugin.
- Provider hooks exist: downloader (`plugin://<id>`, adapter `plugin-torrent`), releases, metadata, tools, sections, pages, events. Plugins pull work over HTTP (never listen). No pre-import hook.
- Docker image is `FROM scratch`, `CGO_ENABLED=0`. App has no transcoding code and parses media natively in Go (no ffprobe).

Import pipeline (where the emulated client plugs in):
- Download poll sees `finished` -> `OnFinished` -> job `import_download` -> `Importer.Import`. Import holds a global file lock for the whole run. Path used: downloader's reported `SavePath` mapped through the Downloader `PathMap`, files from `FilesSeen`. Placement is hardlink by default (keeps seeding), move for usenet/unpacked, optional symlink. Quality is parsed from the FILE NAME (releasename.Parse) plus native inspection; so the transcoded output name must carry the new codec tag (e.g. HEVC/x265) or HolyArrs's upgrade logic may treat it as the same release.
- HolyArrs' qBittorrent client uses about ten endpoints: `auth/login`, `app/version`, `app/webapiVersion`, `app/preferences`, `torrents/add`, `torrents/info`, `torrents/files`, `torrents/delete`, `torrents/categories`, `torrents/createCategory`, `torrents/setCategory`, plus `sync/maindata`, `setLocation`, `setShareLimits`, limits and tracker calls for optional steering. Job fields it reads: hash, name, category, `save_path`, `content_path`, progress, `state`, `completion_on`, ratio, files.
- UNVERIFIED: exactly which qBittorrent `state` string makes HolyArrs wait quietly (without a stall/failure) while a transcode runs. Test this first. Also not yet read: how HolyArrs reads SABnzbd completed-job fields.

Upstream issues worth knowing (all open as of 2026-11-28): #144 "Convert files after download with a plugin, FileFlows or Tdarr" (a contributor proposed a built-in `shrink` module with a separate GPU worker container; maintainer has not decided), #995 "Plugins can check a finished download before it is imported" (pass/review/reject hook), #381 "Send finished downloads to FileFlows". If #995 ships, this app could gain a thin HolyArrs plugin front door; the core stays the same.

Licence note: HolyArrs is AGPL-3.0. Copying its client code would make this app AGPL. Writing adapters from the clients' public API docs avoids that. HolyArrs requires a CLA for PRs and wants an issue agreed first; not relevant unless upstreaming.

## 9. Risks and open questions

- qBittorrent state mapping for the "hold" (above); SAB emulation shape; per-manager API surface growth.
- Output naming/quality so upgrade logic does not loop.
- Cleanup on `remove`: delete output, leave original to the real client's seeding rules; hardlinks into the library survive.
- Disk space: transcoded copy and seeding original coexist until seeding ends.
- Crash recovery: worker owns job state in SQLite; must resume or re-report correctly after restart.
- Idempotence and failure policy: if transcode fails or verify fails, fall back to reporting the ORIGINAL path (fail open) rather than blocking the import; make this configurable.
- Playback-aware throttling (stop when someone plays) is a nice-to-have seen in the HolyArrs forum.
- Path mapping between this app, the real client and the manager.
- API drift in qBittorrent/SABnzbd; keep a compatibility test suite.

## 10. Suggested phases

1. qBittorrent front door + qBittorrent adapter, pure passthrough. Prove HolyArrs accepts it as its downloader.
2. SABnzbd front door + adapter, passthrough.
3. Hold-and-publish with a stub "transcode" that just copies; find the right waiting state; confirm import places the output.
4. Plan-then-execute core with a few built-in steps (drop audio/subs by language, HEVC via NVENC, skip-if-efficient), plus verify and publish.
5. Status page, profiles/rules by category, failure policy.
6. Radarr/Sonarr compatibility via recorded requests; more backend adapters.
7. Extensions: external command steps, event hooks, remote encoder backend, optional HolyArrs API integration.

## 11. Where to start next session

Ask for a spec first: the Plan data structure, step interface, YAML schema, and the exact qBittorrent and SABnzbd endpoint tables to emulate. Then scaffold the Go module and do phases 1 to 3 before any ffmpeg work, because they answer the biggest unknowns (the waiting state and manager acceptance).

User environment notes: Windows 11 dev machine, Go is fine, downloaders in use are qBittorrent and SABnzbd, GPU transcoding is mandatory.

## 12. Decisions from the 2026-11-28 discussion (supersedes earlier sections where they conflict)

Scope: personal use only, for one setup. Radarr/Sonarr/Lidarr compatibility and extra backends are shelved. SABnzbd comes after qBittorrent.

Environment:
- Docker on a Linux host with an NVIDIA GPU. Driver is patched to remove the NVENC concurrent-session limit. Exact GPU model still unknown (decides AV1 and NVENC generation).
- Container needs `--gpus all`, `NVIDIA_DRIVER_CAPABILITIES=compute,video,utility` and an NVENC-enabled ffmpeg (jellyfin-ffmpeg or BtbN build). Go binary stays static.
- Use identical mount paths in every container (`/downloads`, `/transcoded`, `/media`) so no path mapping is needed. Output folder and library must be on the same filesystem so the import can hardlink.
- Startup self-test: a tiny NVENC encode; fail loudly if the GPU is unusable (the driver patch must be reapplied after driver updates).
- Concurrency is a config value. Default 2 parallel jobs; tune from real numbers.

Policy (one global policy, no profiles, no rules by category; the step-interface and YAML profile system from section 4 is dropped for now):
1. Only process `mkv, mp4, m4v, avi, ts`.
2. Strip streams by language: keep English audio and subs, keep `und`, and keep everything if no English track exists.
3. Video: `hevc_nvenc`, preset `p5`, constant QP about 22, mkv output.
   - SDR: 8-bit `main`.
   - HDR10: 10-bit `main10` (`p010le`), colour metadata passed through.
   - Dolby Vision: skip the file and import as-is.
4. Extra stereo audio track (important, so the media server never has to transcode on stereo clients):
   - Downmix from the best English multichannel track; skip if an English stereo track already exists.
   - AAC-LC about 192k, dialogue boosted and level normalised.
   - Set it as the default track, clear the default flag on the others, and place it first in the audio streams.
   - Title it clearly (e.g. "English Stereo (AAC)").
   - Keep the original surround track, copied without re-encoding.
5. Output goes to a separate folder, never alongside the torrent. File name carries a rewritten codec tag (HEVC/x265) so HolyArrs upgrade logic does not treat it as the same release.
6. Verify: duration matches, expected streams present, full decode clean, output smaller than the source. If the output is not smaller, or any check fails, fail open and report the original path.
7. Original keeps seeding untouched. On `remove`, delete the output folder and forward the removal to the real client.

Reference: the previous setup is Unmanic (v0.4.1, http://192.168.1.51:3021/unmanic/swagger, API open). Its Torrents (Radarr) stack was: extension filter, path ignore, remove-streams-by-language (everything except English), video transcoder (hevc_nvenc, p5, constQP about 22, main), audio steps, mover to `/downloads/unmanic/radarr`, notify Radarr. The Mover and Notify steps are replaced by this app's publish step. The "Audio Pass" libraries (stereo-only pass over already-HEVC files) are out of scope.

Open items:
- Confirm with the user that the language edge-case rule above is what they want (proposed, not explicitly confirmed).
- Which media server and client apps are used, to check the stereo default-track behaviour.
- GPU model.
- The "hold" state test (section 9) is still the first thing to prove.

Next: write the spec (config, Plan struct, verify rules, qBittorrent endpoint table), or build the throwaway qBittorrent stub first.

## 13. Progress reporting and web GUI (2026-11-28, later in the same discussion)

Replaces the "hold in a quiet state" idea from sections 3 and 9 with fake-but-honest progress. Still must be proven with the stub test against HolyArrs.

Progress reporting while a download is being processed:
- Real download progress maps to 0-90%. Real ffmpeg progress (from `-progress`) maps to 90-100%, held just below 100% until the output is published. The split is configurable.
- Report state `downloading` with a small non-zero `dlspeed`, `amount_left` consistent with the progress, and the real ETA from ffmpeg. All fields must agree with each other.
- Progress never goes backwards.
- On publish: progress 1.0, an uploading/seeding state, `completion_on` set, `content_path` and file list pointing at the output.
- Cancel/remove mid-encode: kill ffmpeg, delete partial output, forward removal.
- UNVERIFIED: whether HolyArrs has a stall timeout that fires on a long "downloading" item even with moving progress. Test with the stub first.

Web GUI (built together with the core, every phase, not afterwards):
- Embedded in the Go binary with `embed`: server-rendered templates, htmx and Server-Sent Events. No Node build step; single static binary.
- Setup/settings page: enter real qBittorrent and SABnzbd URLs and credentials, test the connection, set the emulated client's own port and credentials (what the manager is given), output folder, concurrency, progress split, language and encode settings. Config stored in SQLite or a config file.
- Queue view: stage per job (downloading, queued, probing, encoding, verifying, published, failed), progress, speed, ETA, before/after size.
- Job detail: probe result, the plan (streams kept/dropped/added), the ffmpeg command, live log.
- Controls: pause queue, skip transcode for a job (publish original), retry, re-run, change concurrency.
- Health: GPU self-test result, free disk space on the output folder.
- History: total space saved.
- Auth: LAN-only; optional single password.

Revised phases (GUI included throughout):
1. qBittorrent front door + adapter, passthrough, with the settings page and a basic request log/queue view. Prove HolyArrs accepts it as its downloader.
2. Stub transcode (copy) with fake progress; find out how HolyArrs reacts and confirm the import places the output.
3. Real pipeline: probe, plan, one ffmpeg run, verify, publish, with live progress in the GUI.
4. SABnzbd front door + adapter.
5. Failure policy, history, polish.

## 14. Terminology and Jobs page (2026-11-28)

- Items this app handles are called **jobs**, not downloads. The GUI page is "Jobs" and the API endpoint is `GET /api/jobs`.
- The Jobs page and endpoint only list items in the category chosen during setup (exact match; qBittorrent's sub-categories such as `holyarrs/sub` are excluded). Everything else in the real client is ignored by the GUI. With no category chosen, the page asks the user to finish setup instead of listing anything.
- The frontend is React + HeroUI v3 (Tailwind v4) in `web/`, built into `internal/web/dist` and embedded in the Go binary. Go serves a JSON API under `/api`. See README.md.

## 15. Folders, mounts and path mapping (2026-11-28)

Supersedes the "identical mounts everywhere, no path mapping" assumption in sections 3 and 12.

Why: qBittorrent, this app and HolyArrs may each mount the same folder at a different path.

Docker mounts for this app:
- `/downloads`: read-only. The originals the client downloaded (we only read them; this also protects the seeding files).
- `/transcoded`: read-write. Finished output. HolyArrs must be able to read it too, and it should be on the same filesystem as the library so HolyArrs can hardlink.
- `/work`: read-write, optional. Scratch space while ffmpeg runs, on a separate fast drive (the user has one). If the working folder is inside the output mount, publishing is an atomic rename. If it is on another filesystem, the finished file is copied into the output folder as `.partial` and renamed (one extra write per job). The app detects which case applies.
- `/data`: read-write. This app's own SQLite database and settings.
- Before starting a job, check the working folder has room for at least the source size; hold the job with a clear message if not.

Path settings (all editable in the GUI):
1. Download client to this app: rows of "qBittorrent sees X, this app sees Y" on the Download clients page. Longest matching prefix wins; with no rows, paths are used as reported.
2. Output as HolyArrs sees it (optional, Transcode page): the folder reported to HolyArrs for finished files; blank means HolyArrs mounts it at the same path as this app.
3. HolyArrs applies one path map per downloader entry to every path we report, originals and outputs alike. So originals (passthrough / fail-open) are reported exactly as the client gave them, and the output is reported as an absolute path that exists in HolyArrs's container and does not match any prefix in its map.

"Check" buttons: the Download clients page takes real jobs in the category, translates their paths and confirms the app can see them; the Transcode page checks the output and working folders (exist, writable, free space) and reports whether publishing will rename or copy. Folders are only created on request.

Still unknown: the paths qBittorrent reports for the user's torrents and whether HolyArrs uses a path map for qBittorrent today. The user's Unmanic libraries suggest `/downloads/complete/torrent/radarr` and `/downloads/complete/radarr`.

## 16. Profiles (replaces the single global policy)

Idea from the user: transcode profiles, each linked to a download category, so movies and shows (or anything else) can use different settings, and the app picks the profile from the category a job arrives with. HolyArrs can use one general category or separate ones per library, so this fits either way.

- The Transcode tab became a Profiles tab: an Add button and a list of profiles. The category is chosen (from the real client's list) inside the profile, and the category step was removed from the Download clients page.
- A profile holds everything per library: files, languages, video, stereo track, verify mode and its output folder (plus the output path as HolyArrs sees it).
- Shared by all profiles: working folder, queue limits, failure policy and the progress split, because there is one GPU and one scratch folder.
- One category per profile and one profile per category. Categories with no profile are passed through untouched.
- An existing single-policy install is migrated to a profile named "Default".

## 17. What the HolyArrs docs say about imports (corrects an earlier assumption)

Read from https://docs.holyarrs.com (Downloaders, Folders, Movie downloads, History, API routes):

- HolyArrs imports by *kind* of downloader: torrent files are hardlinked (same mount and disk) or copied, never moved, and the torrent keeps seeding. Usenet files are moved (or copied across mounts, then HolyArrs clears the finished job and its files from SABnzbd or NZBGet).
- Torrent Releases only go to torrent downloaders and usenet Releases only to usenet ones. So a SABnzbd-style front door cannot take torrent grabs; it is only useful for real usenet later (where "unpacking at 100%" does not count as a stall, so an "Extracting" status during transcoding fits).
- So reporting `stoppedUP` does not make HolyArrs move a torrent file. It is still useful: it means seeding is over, which lets HolyArrs's "Remove after seeding" delete our output after the import. We then delete only our own output and never forward that delete to the real client.
- Keep the output folder on the same mount as the Library so the import is a hardlink (no double space).
- The output folder must be a place HolyArrs may import from: a downloader path pair, or Settings > Library folders > Extra import folders.
- Stall timers: 6 h without progress is stalled, 24 h without progress tries the next Release; paused time and unpacking at 100% do not count.
- HolyArrs has a documented API (`/api/v1`, `X-Api-Key`, scopes). Useful routes: `GET /api/v1/imports`, `GET /api/v1/events`, `GET /api/v1/downloads`, `POST /api/v1/downloads/{id}/remove`. A cleanup job can use `imports`/`events` to see that an item was imported before deleting our output. Not needed to start with.

## 18. Both front doors

Decision: emulate both clients, each in front of its real counterpart, sharing the profiles and (later) the job engine.

- qBittorrent door (port 8081) for torrent grabs, SABnzbd door (port 8082) for usenet grabs. HolyArrs matches Release kind to downloader kind, so each door only ever sees its own kind.
- Both are passthroughs for now. Whatever is outside a profile's category is forwarded untouched, including the real version, preferences and categories; the real client's credentials or session never reach HolyArrs.
- A profile has an optional torrent category and an optional usenet category (at least one). The usenet category must already exist in SABnzbd, like HolyArrs itself requires.
- Usenet is the cleaner fit for transcoding: HolyArrs moves usenet files and clears the job, and unpacking at 100% does not count as a stall, so the transcode can show as a long "Extracting".

## 19. Manual (one-off) jobs

Idea from the user: queue one-off jobs from the Jobs page. Pick a file or folder with an in-app picker (a folder is processed recursively), pick a profile, then either an output folder (results keep the folder structure they came from) or replace the original files. One-off jobs respect the job limit, and when a slot frees up automated jobs go before manual ones. Useful for testing the transcoding, and to keep afterwards.

- Built together with the real pipeline (probe, plan, ffmpeg, verify), so manual jobs are the first way to try the transcoding for real, before HolyArrs is involved.
- The picker lists folders and video files only, read-only, and can see whatever this app's container can see.

## 20. Per-item processing log

Idea from the user: a logging system that records each item's processing flow. Built as a per-job event log stored with the job (what was found, what was planned, the exact ffmpeg command, progress, verification, publishing, errors with ffmpeg's own words), viewable from the Jobs page and copyable for bug reports. Automated jobs will use the same log.

## 21. Settings page, log retention and a fluid layout

The Download clients page became the Settings page: qBittorrent and SABnzbd side by side, each in its own card with its folder mapping inside it, then the HolyArrs settings and the Logs settings next to each other. Log retention: purge by count (default: keep the newest 500 job logs, oldest deleted first) and/or by age in days (default off). The GUI no longer has a maximum width: it scales to the window, because the user works on an ultrawide monitor.

## 22. Do we need to talk to HolyArrs? (read from its docs)

Answer: not for the core flow. What the docs show about what HolyArrs does with a finished download:

- **Naming**: "Rename files when they are imported" is on by default, so HolyArrs renames the file to its own pattern (default `{title} ({year}) {quality}`). Our output file name only matters if the user turns that off. The file name rule in SPEC section 9 (codec token to x265, extension to .mkv) is therefore low risk. HolyArrs does refuse an import whose files do not match the Release name and removes the download, so keep the title, year and season/episode parts of the name untouched (we only change the codec token).
- **Codec and audio are read from the file**, never from the release name. HolyArrs will see our output as HEVC with the tracks we kept.
- **Audio languages decide whether a file meets a Version**: every language a Version lists must be among the file's audio tracks, checked on import. If a Version needs the original language (for example Japanese) and the profile only keeps English, the import waits for a decision. So a profile's "languages to keep" has to include what the matching HolyArrs Versions need. Profiles per category (for example an anime profile that keeps jpn and eng) are the way to do that.
- Import mode, folders and cleanup are covered in section 17 (hardlink for torrents, "Remove after seeding", the output folder must be an allowed import place).

What an API connection could add later (optional; the API is documented, keys have scopes, an OpenAPI file is served at `/api/v1/openapi.json` to a signed-in user):

1. **Setup check** (needs the `settings` scope): read the downloader entry, its path pairs, the extra import folders and "Remove after seeding", and tell the user what is wrong (for example the output folder is not an allowed import place, or imports will be copies).
2. **Import outcomes** (`GET /api/v1/imports`, `/events`, `/downloads`, scope `manage_library`): put "HolyArrs imported it by hardlink" or "import refused: the files do not match" into the job's log, and delete the leftover output safely once the import is confirmed.
3. **What a download is for** (`/api/v1/downloads/{id}/detail`): the title, the Version and the audio languages it needs, so the tracks to keep could come from the title instead of a fixed profile list.

None of these is needed to start. Decision: build the stub phase and a first real run without the API, see what HolyArrs does, and add an optional HolyArrs connection to Settings only if the log shows a need.

## 23. Connecting to the HolyArrs API (step one)

Decision: yes, add the optional connection described in section 22. First step, built: Settings has a "HolyArrs API (optional)" section (inside the HolyArrs card) with the address and an API key. The app only reads, so the key needs just the `read` scope. The address can include HolyArrs's URL base (`http://host:6262/holyarrs`); a pasted `/api/v1` is cut off. The key travels only in the `X-Api-Key` header, is never returned by the app, never shown in a log or error, and is never sent to a different host than the one it was saved for (change the address and the key must be typed again). "Test connection" checks the health route and then tries each read route the planned features need (downloads, imports, history events, downloader settings, import folders) and says which this key may use. Health shows a "HolyArrs API" row once it is configured.

Next steps (not built): the setup check, import outcomes in the job log, and per-download needs (section 22). The response shapes of those routes are not documented in the public docs (HolyArrs serves an OpenAPI file at `/api/v1/openapi.json` to a signed-in user), so they will be built against real responses from the connected instance.

## 24. One port, path prefixes

Idea from the user: point HolyArrs at `http://app:port/qbit` and `http://app:port/sab` instead of separate ports. Built: the GUI's port routes `/qbit/...` and `/api/v2/...` to the emulated qBittorrent and `/sab/...` and `/sabnzbd/...` to the emulated SABnzbd (nothing collides with the GUI's own routes), and the dedicated ports still work (each can be turned off with `QBIT_LISTEN=off` / `SAB_LISTEN=off`). Not confirmed: whether HolyArrs accepts a downloader address with a path (Sonarr-style apps do, as a URL base); the plain address `http://app:port` for qBittorrent and the dedicated ports are the standard shape and are the fallback. The earlier worry about exposure is unchanged: the GUI has no password, so whoever can reach the GUI port can reach the settings.

## 25. GUI password, encrypted credentials, qBittorrent API key

Decisions (from the user's request, with the choices made):

- **GUI password**: stored in the database as a salted PBKDF2-SHA256 hash (a one-way hash, not encryption), changeable in Settings, with `GUI_PASSWORD` in the environment as an override that wins and cannot be changed from the GUI (and as the way to recover a forgotten password). Opt-in: until one is set, the GUI stays open (so existing installs do not suddenly lock their owner out) and shows a warning banner and a Health row. Sessions are random tokens in an HttpOnly cookie, stored hashed in the database so they survive restarts, 14 days sliding, ended by a password change. Rate limit: 5 wrong passwords lock a client for a minute. Only `/api/` is protected; the page is public; the emulated clients keep their own credentials and are not behind the GUI password.
- **Encrypted credentials**: AES-256-GCM in the database for every stored password and key (real qBittorrent password and API key, SABnzbd key, HolyArrs key, and what HolyArrs uses to reach this app). Key from `SECRET_KEY` if set, else a generated key file in the data folder. Honest limit: a key file next to the database only protects a database copy on its own; `SECRET_KEY` outside the data folder is the stronger setup. A lost or changed key leaves the affected fields empty and is reported; the encrypted values are kept until the user types new ones.
- **qBittorrent API key** (5.2 and newer): the real client can be used with a key sent as `Authorization: Bearer <key>` instead of a login; the emulated qBittorrent accepts the same kind of key from HolyArrs. The manager's own Authorization header is never forwarded to the real client.
- A saved credential is never sent to a different host than it was saved for.

## 26. PUID, PGID, UMASK and the encryption key

- **PUID/PGID** (requested, because of permission problems and rootless Docker): when the container starts as root and these are set, the app takes ownership of its data folder only, then drops to that user and group before opening the database (so ffmpeg runs as that user too). Media, download, output and working folders are never chowned. One variable alone sets both. `UMASK` is also honoured. Rootless Docker: leave them unset, because the container's root already maps to the host user; setting PUID to the host id would map to a sub-id and make things worse. Permission errors in the folder checks name the user the app runs as, and Health shows it.
- **Encryption key without SECRET_KEY**: the app already generates a random key and keeps it in a key file in the data folder; it now logs a notice when it does, and Settings > Security shows the exact `SECRET_KEY=...` line to a signed-in user who re-enters the GUI password (never in a log, never when no GUI password is set), so it can be moved to a secret or `.env` file. A hex key from the file is accepted as it is by SECRET_KEY, so nothing needs re-entering.

## 27. Reveal keys

Requested: a Reveal keys button above the settings containers that asks for the GUI password and then shows every normally hidden field until the page is left. Built as a server call (`/api/secrets/reveal-all`) that confirms the GUI password again (even though the browser is signed in), shares the sign-in lockout, refuses when no GUI password is set (an open GUI never shows secrets), returns every stored credential plus the encryption key when it lives in the key file, is never cached, and logs only that it happened. In the GUI the values live in the Settings page's own state, so leaving the page (or pressing Hide keys) forgets them. While writing the tests an old leak turned up and was fixed: SABnzbd takes its key in the address, so a network error could carry it into the GUI, the request log and the response to HolyArrs; errors now have the key taken out.

## 28. Install in HolyArrs

Requested: create or update the downloaders in HolyArrs from our UI. Read from HolyArrs's source: `POST /api/v1/downloaders` and `PUT /api/v1/downloaders/{id}` take name, kind, url, username, secret, category, priority, allow_local_network, writable, clear_finished, own_only and after_seeding; `POST .../{id}/test` checks the connection. `POST /api/holyarrs/downloader` previews (apply false) or applies: it lists HolyArrs's downloaders, matches by name or by kind plus address, and PUTs or POSTs. The secret only goes to HolyArrs, never back to the browser. The test-connection answer's shape is undocumented, so the code trusts a 200 when it finds no ok field. Tested against a fake HolyArrs only.

## 29. Two ports

Requested: drop the third port and the path prefixes. Built: `web.Backend` routes `/api/v2/` to the emulated qBittorrent and everything else to the SABnzbd door (which refuses non-API paths), served on `BACKEND_LISTEN` (default :8081). The GUI port serves only the GUI. A caution: this works because the two APIs never use the same path; and a browser pointed at the backend port gets a 404, not the GUI.
