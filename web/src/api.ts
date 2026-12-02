import type { EncoderInfo } from './encoders'
// Types and helpers for the Go JSON API (see internal/web/server.go).

export interface Job {
  client: 'qbit' | 'sab'
  clientId: string
  clientName: string
  hash: string
  name: string
  category: string
  state: string
  progress: number
  size: number
  dlspeed: number
  profile: string
  profileId: string
  arr?: ArrOrigin
  // What Sonarr and Radarr are told: a progress (null when they get the real one) and why.
  reported: number | null
  reportedState: 'passthrough' | 'downloading' | 'transcoding' | 'ready' | 'failed' | 'removed'
}

export interface JobsResponse {
  configured: boolean
  profiles: number
  error?: string
  jobs: Job[]
}

export interface PathRule {
  client: string
  app: string
}

// One saved download client (a real qBittorrent or SABnzbd) and whether it answers.
export interface ClientView {
  id: string
  name: string
  kind: 'qbit' | 'sab'
  url: string
  enabled: boolean
  minVersion: string
  versionNote: string
  connected: boolean
  version: string
  connError: string
  pathMap: PathRule[]
  // What the connected apps add to this app's address to reach this client in particular.
  base: string
  // qBittorrent
  method?: 'password' | 'key'
  username?: string
  hasPassword: boolean
  hasApiKey: boolean
  // SABnzbd
  hasKey: boolean
}

// What became of sending new credentials to one connected app this app is installed in.
export interface PushResult {
  app: string
  kind: AppKind
  ok: boolean
  message?: string
}

export interface ClientsView {
  pushed?: PushResult[]
  clients: ClientView[]
  emulated: { username: string; hasPassword: boolean; hasApiKey: boolean }
  emulatedSab: { hasKey: boolean }
  front: { host: string; port: string }
  setupDone: boolean
  // The id of the client the request just saved.
  savedId?: string
}

export interface EndpointSummary {
  method: string
  path: string
  count: number
  lastSeen: string
  minStatus: number
  maxStatus: number
  note: string
}

export interface RequestLog {
  id: number
  ts: string
  source: string
  method: string
  path: string
  query: string
  status: number
  ms: number
  note: string
  detail: string
}

export interface RequestsResponse {
  endpoints: EndpointSummary[]
  requests: RequestLog[]
}

export interface HealthItem {
  ok: boolean
  name: string
  detail: string
}

export class ApiError extends Error {}

// Fired when the server says a sign-in is needed (the session ended), so the app can show the sign-in form.
export const AUTH_REQUIRED_EVENT = 'ht-auth-required'

export interface AuthStatus {
  required: boolean
  authenticated: boolean
  source: 'env' | 'db' | 'none'
  canChange: boolean
}

export async function api<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch('/api' + path, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  let data: unknown = null
  try {
    data = await res.json()
  } catch {
    // non-JSON body
  }
  if (res.status === 401 && !path.startsWith('/auth/')) window.dispatchEvent(new Event(AUTH_REQUIRED_EVENT))
  if (!res.ok) {
    const msg = (data as { error?: string } | null)?.error
    throw new ApiError(msg ?? `Request failed (HTTP ${res.status})`)
  }
  return data as T
}

export function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`
  const units = ['KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  let v = n / 1024
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v.toFixed(1)} ${units[i]}`
}

export function errMsg(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

export interface AudioTrack {
  layout: string
  codec: string
  bitrateK: number
  title: string
  default: boolean
  useExisting: boolean
  downmix: string
  normalize: boolean
}

export interface Profile {
  id: string
  name: string
  category: string
  sabCategory: string
  // auto: watches its categories and transcodes downloads as they finish (needs a category); manual: only jobs started by hand use it.
  mode: 'auto' | 'manual'
  // What happens to a download whose transcode fails: import the original anyway, or hold it.
  onFailure: 'fail_open' | 'fail_closed'
  // Off: the profile watches nothing. It can only be on when it is complete and no other profile that is on watches its category.
  disabled: boolean
  paths: { outputDir: string; reportedOutputDir: string }
  files: { extensions: string[] }
  languages: { keep: string[]; keepAllIfNoMatch: boolean }
  video: {
    encoder: string
    rateControl: string
    quality: number
    bitrateK: number
    preset: string
    tune: string
    aq: boolean
    container: string
    dolbyVision: string
    hevcSource: string
    hevcReencodeAboveMbps: number
    maxHeight: number
    cropBars: boolean
    deinterlace: boolean
    tenBitSdr: boolean
    hdrMode: string
    tonemapper: string
  }
  audio: { tracks: AudioTrack[]; keepOthers: boolean; dropCommentary: boolean }
  subtitles: { mode: string; external: string }
  tidy: { fixTimestamps: boolean; dropChapters: boolean }
  verify: { fullDecode: string; ifLarger: string; largerLimit: number }
}

// The settings shared by every profile. The working folder comes from the WORK_DIR environment variable.
export interface Engine {
  workDir: string
  progress: { downloadShare: number }
  queue: { concurrency: number }
}

export interface ProfilesView {
  profiles: Profile[]
  engine: Engine
  defaultProfile: Profile
  encoders: EncoderInfo[]
  availableEncoders: string[]
  defaultEngine: Engine
  connected: boolean
  categories: string[]
  categoriesError?: string
  sabConnected: boolean
  sabCategories: string[]
  sabCategoriesError?: string
  // What keeps each profile (by id) from being on: what is missing from it, and conflicts.
  problems: Record<string, string[]>
}

export interface DirInfo {
  path: string
  exists: boolean
  isDir: boolean
  writable: boolean
  freeBytes: number
  error?: string
}

export interface SampleCheck {
  source: string
  name: string
  clientPath: string
  appPath: string
  mapped: boolean
  exists: boolean
  error?: string
}

export interface ProfileCheck {
  id: string
  name: string
  category: string
  samples: SampleCheck[]
  samplesNote?: string
  output: DirInfo
  publishMode: 'rename' | 'copy' | 'unknown'
  publishNote: string
  reportedOutput: string
}

export interface PathsReport {
  mappings: { source: string; client: string; app: string; info: DirInfo }[]
  work: DirInfo
  profiles: ProfileCheck[]
}

export interface GpuStep {
  name: string
  ok: boolean
  detail?: string
}

export interface GpuReport {
  ok: boolean
  gpu?: string
  steps: GpuStep[]
}

export interface FsEntry {
  name: string
  path: string
  isDir: boolean
  size: number
}

export interface FsListing {
  path: string
  parent: string
  entries: FsEntry[]
}

export interface ScanResult {
  files: { path: string; size: number; relDir: string }[]
  skipped: { path: string; reason: string }[]
  totalBytes: number
}

export type ManualStatus = 'queued' | 'running' | 'done' | 'skipped' | 'failed' | 'cancelled'

export interface ManualJob {
  id: number
  batch: string
  srcPath: string
  relDir: string
  profileName: string
  mode: 'output' | 'replace'
  outDir: string
  status: ManualStatus
  note: string
  outPath: string
  srcSize: number
  outSize: number
  created: number
  started: number
  finished: number
  progress: number
  stage: string
  plan: string[]
  // What the running job's encode is doing, in one line.
  headline: string
  audioRemoved: number
  subsRemoved: number
  // "manual" (picked by hand) or "auto" (a finished download the app noticed).
  origin: 'manual' | 'auto'
  clientKind: string
  clientId: string
  itemId: string
  itemName: string
  category: string
  // What the app that sent the download says about it, as JSON ("" when unknown).
  arr: string
}

// What the app that sent a download (HolyArrs, Sonarr or Radarr) says about it.
export interface ArrOrigin {
  app: 'holyarrs' | 'sonarr' | 'radarr'
  appId: string
  appName: string
  mediaId: number
  kind?: 'movie' | 'show'
  title: string
  year?: number
  season?: number
  episodes?: string[]
  release?: string
  source?: string
}

export function parseArr(s: string | undefined): ArrOrigin | null {
  if (!s) return null
  try {
    return JSON.parse(s) as ArrOrigin
  } catch {
    return null
  }
}

// What one file holds, as the dashboard shows it (bit rates in bits per second).
export interface MediaSummary {
  container: string
  size: number
  duration?: number
  bitRate?: number
  videoCodec?: string
  width?: number
  height?: number
  bitDepth?: number
  hdr?: string
  videoBitRate?: number
  fps?: number
  audio: { lang?: string; codec: string; channels?: number; layout?: string; bitRate?: number }[]
  subtitles: number
}

// A finished job's original and result; a side is null when its file is no longer there.
export interface Media {
  before: MediaSummary | null
  after: MediaSummary | null
}

// The dashboard totals.
export interface StatsResponse {
  files: number
  bytesSaved: number
  audioRemoved: number
  subsRemoved: number
  movies: number
  shows: number
  torrents: number
  nzbs: number
}

export interface ManualJobsResponse {
  jobs: ManualJob[]
  limit: number
}

export interface EnqueueResult {
  queued: number
  skipped: { path: string; reason: string }[]
}

export interface JobEvent {
  id: number
  ts: number
  level: 'info' | 'warn' | 'error'
  stage: string
  message: string
}

export interface LogSettingsView {
  settings: { maxItems: number; maxAgeDays: number }
  defaults: { maxItems: number; maxAgeDays: number }
  stats: { jobs: number; lines: number }
  purged: number
}

export type AppKind = 'sonarr' | 'radarr' | 'holyarrs'

// A connected app (Sonarr, Radarr or HolyArrs): what is saved and whether it answers.
export interface HolyArrsView {
  id: string
  name: string
  kind: AppKind
  url: string
  hasKey: boolean
  configured: boolean
  connected: boolean
  version: string
  error: string
}

// What adding (or updating) this app's downloader in HolyArrs would send, or did.
export interface InstallResult {
  action: 'create' | 'update'
  existing: { id: number; url: string; category: string; health: string } | null
  sent: { name: string; kind: string; url: string; category: string; signIn: string; priority: number; writable: boolean; allowLocal: boolean; extra: string }
  applied: boolean
  tested: boolean
  testOk: boolean
  testMsg: string
}

export interface HolyArrsReport {
  connected: boolean
  version?: string
  error?: string
  // Only HolyArrs lists what a key may read; Sonarr and Radarr answer with an empty list.
  probes: { name: string; path: string; ok: boolean; status: number; detail?: string }[]
}

export interface SecretKeyStatus {
  source: '' | 'env' | 'file'
  keyFile?: string
  canReveal: boolean
}

// Every stored password and key in plain text, after the GUI password was confirmed.
export interface RevealedSecrets {
  // By the id of each saved entry.
  qbit: Record<string, { password: string; apiKey: string }>
  sab: Record<string, string>
  sonarr: Record<string, string>
  radarr: Record<string, string>
  emulatedPassword: string
  emulatedApiKey: string
  emulatedSabApiKey: string
  holyarrsApiKey: string
  encryptionKey?: string
}
