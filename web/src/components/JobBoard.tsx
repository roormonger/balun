import { Button, Chip, Spinner, Table, toast } from '@heroui/react'
import { useEffect, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { api, errMsg, formatBytes, type ArrOrigin, type Job, type JobsResponse, type ManualJob, type ManualJobsResponse, type ManualStatus, parseArr } from '../api'
import { ErrorAlert } from '../pages/Dashboard'
import { usePoll } from '../usePoll'
import { JobLogModal } from './JobLogModal'
import { Poster } from './Poster'

const statusColor: Record<ManualStatus, 'default' | 'accent' | 'success' | 'warning' | 'danger'> = {
  queued: 'default',
  running: 'accent',
  done: 'success',
  skipped: 'default',
  failed: 'danger',
  cancelled: 'warning',
}

const baseName = (p: string) => p.split(/[\\/]/).pop() || p

const stageText: Record<string, string> = {
  starting: 'Starting',
  probing: 'Reading the file',
  'detecting black bars': 'Looking for black bars',
  encoding: 'Encoding',
  verifying: 'Checking the result',
  publishing: 'Saving the result',
  done: 'Finishing',
}

function savedText(j: ManualJob): string {
  if (j.status !== 'done' || !j.srcSize || !j.outSize) return ''
  const pct = Math.round((1 - j.outSize / j.srcSize) * 100)
  return `${formatBytes(j.srcSize)} → ${formatBytes(j.outSize)} (${pct >= 0 ? `${pct}% smaller` : `${-pct}% larger`})`
}

function took(j: ManualJob): string {
  if (!j.started || !j.finished) return ''
  const s = Math.max(0, Math.round((j.finished - j.started) / 1000))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  return h > 0 ? `${h}h ${m}m` : m > 0 ? `${m}m ${s % 60}s` : `${s}s`
}

function removedText(j: ManualJob): string {
  if (j.status !== 'done') return ''
  const parts = []
  if (j.audioRemoved > 0) parts.push(`${j.audioRemoved} audio`)
  if (j.subsRemoved > 0) parts.push(`${j.subsRemoved} subtitle`)
  return parts.length ? parts.join(' · ') : 'none'
}

// Where a job came from, in a few words.
function origin(j: ManualJob): string {
  return j.origin === 'auto' ? `Automatic · from ${j.itemName || 'a download'}` : 'Manual'
}

// A titled box for one of the lists.
function Panel({ title, note, action, children }: { title: string; note?: ReactNode; action?: ReactNode; children: ReactNode }) {
  return (
    <section className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold">{title}</h2>
          {note && <p className="text-sm text-muted">{note}</p>}
        </div>
        {action}
      </div>
      {children}
    </section>
  )
}

const PAGE_SIZE = 50 // finished jobs per page
const LIVE_PAGE_SIZE = 20 // active and waiting jobs per page

// The filters of the completed jobs. Filters of one group widen the list (torrent or nzb); the groups narrow it.
const filterGroups: { name: string; filters: { id: string; label: string; test: (j: ManualJob) => boolean }[] }[] = [
  {
    name: 'Source',
    filters: [
      { id: 'torrent', label: 'Torrent', test: (j) => j.clientKind === 'qbit' },
      { id: 'nzb', label: 'NZB', test: (j) => j.clientKind === 'sab' },
    ],
  },
  {
    name: 'Kind',
    filters: [
      { id: 'movie', label: 'Movie', test: (j) => titleKind(j) === 'movie' },
      { id: 'show', label: 'Show', test: (j) => titleKind(j) === 'show' },
    ],
  },
  {
    name: 'Size',
    filters: [
      { id: 'smaller', label: 'Smaller', test: (j) => j.status === 'done' && j.outSize > 0 && j.outSize < j.srcSize },
      { id: 'larger', label: 'Larger', test: (j) => j.status === 'done' && j.outSize > j.srcSize },
    ],
  },
  { name: 'Status', filters: [{ id: 'failed', label: 'Failed', test: (j) => j.status === 'failed' }] },
]

function titleKind(j: ManualJob): 'movie' | 'show' | '' {
  const a = parseArr(j.arr)
  if (!a) return ''
  return a.kind === 'movie' || a.app === 'radarr' ? 'movie' : a.kind === 'show' || a.app === 'sonarr' ? 'show' : ''
}

const listBox ='flex flex-col divide-y divide-separator rounded-xl border border-separator bg-surface'

// The active jobs, the queue and the finished jobs, with the buttons to add and manage them.
// queuedAt changes whenever manual jobs were queued from the dashboard, so the lists are read again at once.
export function JobBoard({ queuedAt }: { queuedAt: number }) {
  const { data, error, setData, reload } = usePoll<ManualJobsResponse>('/manual/jobs', 2000)
  const { data: dl } = usePoll<JobsResponse>('/jobs', 3000)
  const [busy, setBusy] = useState('')
  const [logJob, setLogJob] = useState<ManualJob | null>(null)
  const [page, setPage] = useState(1)
  const [picked, setPicked] = useState<string[]>([])

  async function act(key: string, method: string, path: string) {
    setBusy(key)
    try {
      setData(await api<ManualJobsResponse>(method, path))
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  useEffect(() => {
    if (queuedAt) void reload()
  }, [queuedAt, reload])

  if (!data) return error ? <ErrorAlert text={error} /> : <Spinner />

  const jobs = data.jobs
  const active = jobs.filter((j) => j.status === 'running')
  const queue = jobs.filter((j) => j.status === 'queued').sort((a, b) => a.id - b.id)
  // Downloads still coming in. Finished ones are no longer of concern: a transcode takes over (the
  // active jobs and the queue), or nothing is to be done, or the app has imported it and removed it.
  const downloading: Job[] = (dl?.jobs ?? []).filter((t) => t.progress < 1 && (t.reportedState === 'downloading' || t.reportedState === 'passthrough'))
  const setup =
    dl && !dl.configured
      ? { text: 'No download client is connected yet. Connect your qBittorrent or SABnzbd to follow downloads here.', to: '/settings', link: 'Go to Settings' }
      : dl && dl.profiles === 0
        ? { text: 'No profiles yet. Add one to choose which category to watch and transcode.', to: '/profiles', link: 'Go to Profiles' }
        : null
  const allFinished = jobs.filter((j) => j.status !== 'queued' && j.status !== 'running').sort((a, b) => b.finished - a.finished || b.id - a.id)
  const finished = allFinished.filter((j) => filterGroups.every((g) => !g.filters.some((f) => picked.includes(f.id)) || g.filters.some((f) => picked.includes(f.id) && f.test(j))))
  const pages = Math.max(1, Math.ceil(finished.length / PAGE_SIZE))
  const current = Math.min(page, pages) // clearing or removing jobs can leave the page past the end
  const shown = finished.slice((current - 1) * PAGE_SIZE, current * PAGE_SIZE)

  return (
    <>
      <LiveJobs
        running={active}
        queued={queue}
        downloading={downloading}
        downloads={dl?.jobs ?? []}
        limit={data.limit}
        setup={setup}
        dlError={dl?.error}
        busy={busy}
        onCancel={(j) => act(`c${j.id}`, 'POST', `/manual/jobs/${j.id}/cancel`)}
        onLog={setLogJob}
      />

      <Panel
        title="Completed jobs"
        note={picked.length ? `${finished.length} of ${allFinished.length} jobs match, newest first.` : 'Finished, skipped, failed and cancelled jobs, newest first.'}
        action={
          allFinished.length > 0 && (
            <Button variant="secondary" isPending={busy === 'clear'} onPress={() => act('clear', 'POST', '/manual/clear')}>
              Clear completed
            </Button>
          )
        }
      >
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          {filterGroups.map((g) => (
            <div key={g.name} className="flex items-center gap-1" role="group" aria-label={g.name}>
              {g.filters.map((f) => {
                const on = picked.includes(f.id)
                return (
                  <Button
                    key={f.id}
                    size="sm"
                    variant={on ? 'primary' : 'secondary'}
                    aria-pressed={on}
                    onPress={() => {
                      setPicked(on ? picked.filter((x) => x !== f.id) : [...picked, f.id])
                      setPage(1)
                    }}
                  >
                    {f.label}
                  </Button>
                )
              })}
            </div>
          ))}
          {picked.length > 0 && (
            <Button size="sm" variant="ghost" onPress={() => { setPicked([]); setPage(1) }}>
              Reset filters
            </Button>
          )}
        </div>
        <Table>
          <Table.ScrollContainer>
            <Table.Content aria-label="Completed jobs" className="min-w-[960px]">
              <Table.Header>
                <Table.Column isRowHeader>File</Table.Column>
                <Table.Column>Profile</Table.Column>
                <Table.Column>Status</Table.Column>
                <Table.Column>Result</Table.Column>
                <Table.Column>Tracks removed</Table.Column>
                <Table.Column>Took</Table.Column>
                <Table.Column>Finished</Table.Column>
                <Table.Column> </Table.Column>
              </Table.Header>
              <Table.Body renderEmptyState={() => <span className="text-muted">{allFinished.length ? 'No completed jobs match the filters.' : 'No completed jobs yet.'}</span>}>
                {shown.map((j) => (
                  <Table.Row key={j.id} id={String(j.id)}>
                    <Table.Cell>
                      <div className="flex items-start gap-3">
                        <Poster arr={parseArr(j.arr)} />
                        <div className="min-w-0">
                          <div className="font-medium break-all">{baseName(j.srcPath)}</div>
                          {j.status === 'done' && j.mode === 'output' && <div className="text-xs break-all text-muted">{j.outPath}</div>}
                          {j.status === 'done' && j.mode === 'replace' && <div className="text-xs text-muted">replaced the original</div>}
                        </div>
                      </div>
                    </Table.Cell>
                    <Table.Cell>
                      <div>{j.profileName}</div>
                      <div className="text-xs text-muted">{origin(j)}</div>
                    </Table.Cell>
                    <Table.Cell>
                      <Chip size="sm" color={statusColor[j.status]}>
                        {j.status}
                      </Chip>
                    </Table.Cell>
                    <Table.Cell className="text-sm break-all">
                      {j.status === 'done' ? (
                        <>
                          <div>{savedText(j)}</div>
                          {j.note && <div className="text-warning">{j.note}</div>}
                        </>
                      ) : (
                        <span className={j.status === 'failed' ? 'text-danger' : 'text-muted'}>{j.note}</span>
                      )}
                    </Table.Cell>
                    <Table.Cell className="text-sm">{removedText(j)}</Table.Cell>
                    <Table.Cell className="text-sm whitespace-nowrap">{took(j)}</Table.Cell>
                    <Table.Cell className="text-sm whitespace-nowrap">{j.finished ? new Date(j.finished).toLocaleString() : ''}</Table.Cell>
                    <Table.Cell>
                      <div className="flex gap-1">
                        <Button size="sm" variant="ghost" onPress={() => setLogJob(j)}>
                          Log
                        </Button>
                        {(j.status === 'failed' || j.status === 'cancelled') && (
                          <Button size="sm" variant="secondary" isPending={busy === `r${j.id}`} onPress={() => act(`r${j.id}`, 'POST', `/manual/jobs/${j.id}/retry`)}>
                            Retry
                          </Button>
                        )}
                        <Button size="sm" variant="ghost" isPending={busy === `d${j.id}`} onPress={() => act(`d${j.id}`, 'DELETE', `/manual/jobs/${j.id}`)}>
                          Remove
                        </Button>
                      </div>
                    </Table.Cell>
                  </Table.Row>
                ))}
              </Table.Body>
            </Table.Content>
          </Table.ScrollContainer>
        </Table>
        {pages > 1 && (
          <div className="flex items-center justify-between gap-3">
            <span className="text-sm text-muted">
              {(current - 1) * PAGE_SIZE + 1}–{Math.min(current * PAGE_SIZE, finished.length)} of {finished.length}
            </span>
            <div className="flex items-center gap-2">
              <Button size="sm" variant="secondary" isDisabled={current <= 1} onPress={() => setPage(current - 1)}>
                Previous
              </Button>
              <span className="text-sm text-muted">
                Page {current} of {pages}
              </span>
              <Button size="sm" variant="secondary" isDisabled={current >= pages} onPress={() => setPage(current + 1)}>
                Next
              </Button>
            </div>
          </div>
        )}
      </Panel>

      <JobLogModal job={logJob} onClose={() => setLogJob(null)} />
    </>
  )
}

type Setup = { text: string; to: string; link: string } | null

// One row of the list of jobs under way: a download coming in, or a transcode that is running or waits.
interface LiveRow {
  key: string
  active: boolean
  title: string
  sub: string
  arr: ArrOrigin | null
  download: number | null // how much of the download is in (0..1); null for a job that has no download (a manual one)
  transcode: number // how much of the transcode is done (0..1)
  seen: number | null // what Sonarr and Radarr are told (0..1), when this is a download they follow
  seenNote: string
  manual?: ManualJob
}

const pct = (f: number) => `${Math.floor(Math.min(1, Math.max(0, f)) * 100)}%`

function BarLabel({ label, value, note }: { label: string; value: number; note?: string }) {
  return (
    <div className="flex items-baseline justify-between gap-2 text-xs text-muted">
      <span>
        {label}
        {note && ` (${note})`}
      </span>
      <span className="font-medium text-foreground">{pct(value)}</span>
    </div>
  )
}

function Track({ value, color, label }: { value: number; color: string; label: string }) {
  return (
    <div className="h-2 overflow-hidden rounded-full bg-default" role="progressbar" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.floor(Math.min(1, Math.max(0, value)) * 100)}>
      <div className={`h-full rounded-full transition-[width] ${color}`} style={{ width: pct(value) }} />
    </div>
  )
}

// The jobs under way in one list: the ones being downloaded or transcoded first, on a tinted ground, then
// the ones waiting for a free slot. Each shows the job's bar split in two halves (the download, then the
// transcode) and, under it, a bar for what the indexer apps (Sonarr and Radarr) are told.
function LiveJobs({
  running, queued, downloading, downloads, limit, setup, dlError, busy, onCancel, onLog,
}: {
  running: ManualJob[]
  queued: ManualJob[]
  downloading: Job[]
  downloads: Job[]
  limit: number
  setup: Setup
  dlError?: string
  busy: string
  onCancel: (j: ManualJob) => void
  onLog: (j: ManualJob) => void
}) {
  const [page, setPage] = useState(1)

  const followed = (j: ManualJob) =>
    j.origin === 'auto' ? downloads.find((t) => t.client === j.clientKind && t.clientId === j.clientId && t.hash === j.itemId) : undefined
  const fromManual = (j: ManualJob, active: boolean): LiveRow => {
    const t = followed(j)
    return {
      key: `m${j.id}`,
      active,
      title: baseName(j.srcPath),
      sub: active
        ? (j.stage === 'encoding' && j.headline ? j.headline : (stageText[j.stage] ?? j.stage))
        : `Waiting for a free slot · ${origin(j)} · ${j.profileName}`,
      arr: parseArr(j.arr),
      download: t ? 1 : null,
      transcode: j.progress,
      seen: t ? (t.reported ?? t.progress) : null,
      seenNote: t && t.reported === null ? 'real progress' : '',
      manual: j,
    }
  }
  const rows: LiveRow[] = [
    ...running.map((j) => fromManual(j, true)),
    ...downloading.map((t): LiveRow => ({
      key: `d${t.clientId}${t.hash}`,
      active: true,
      title: t.name,
      sub: `Downloading in ${t.clientName || (t.client === 'sab' ? 'SABnzbd' : 'qBittorrent')} · ${t.profile} · ${formatBytes(t.size)}`,
      arr: t.arr ?? null,
      download: t.progress,
      transcode: 0,
      seen: t.reported ?? t.progress,
      seenNote: t.reported === null ? 'real progress' : '',
    })),
    ...queued.map((j) => fromManual(j, false)),
  ]
  const pages = Math.max(1, Math.ceil(rows.length / LIVE_PAGE_SIZE))
  const current = Math.min(page, pages)
  const shown = rows.slice((current - 1) * LIVE_PAGE_SIZE, current * LIVE_PAGE_SIZE)
  const activeCount = rows.filter((r) => r.active).length

  return (
    <Panel
      title="Jobs"
      note={rows.length === 0 ? 'Nothing is under way.' : `${running.length} of ${limit} slot${limit === 1 ? '' : 's'} in use · ${downloading.length} downloading · ${queued.length} waiting.`}
    >
      {setup && (
        <p className="text-sm text-muted">
          {setup.text}{' '}
          <Link className="text-accent underline" to={setup.to}>
            {setup.link}
          </Link>
          .
        </p>
      )}
      {dlError && <ErrorAlert text={`Could not read a download client: ${dlError}`} />}
      <div className={listBox}>
        {rows.length === 0 && <p className="px-4 py-8 text-center text-sm text-muted">Nothing is being downloaded or processed, and the queue is empty.</p>}
        {shown.map((r) => (
          <div key={r.key} className={`flex flex-col gap-2 px-4 py-3 ${r.active ? 'border-l-4 border-l-accent bg-accent/10' : ''}`}>
            <div className="flex items-start justify-between gap-3">
              <div className="flex min-w-0 items-start gap-3">
                <Poster arr={r.arr} />
                <div className="min-w-0">
                  <div className="font-medium break-all">{r.title}</div>
                  <div className="text-xs break-all text-muted">{r.sub}</div>
                </div>
              </div>
              {r.manual && (
                <div className="flex shrink-0 gap-1">
                  {r.active && (
                    <Button size="sm" variant="ghost" onPress={() => onLog(r.manual!)}>
                      Log
                    </Button>
                  )}
                  <Button size="sm" variant="secondary" isPending={busy === `c${r.manual.id}`} onPress={() => onCancel(r.manual!)}>
                    Cancel
                  </Button>
                </div>
              )}
            </div>
            <div className="flex flex-col gap-1" aria-label={`${r.title} progress`}>
              {/* The job's own progress: the download fills the left half, the transcode the right half. */}
              <div className={`grid gap-x-1.5 ${r.download === null ? 'grid-cols-1' : 'grid-cols-2'}`}>
                {r.download !== null && <BarLabel label="Downloading" value={r.download} />}
                <BarLabel label="Transcoding" value={r.transcode} />
                {r.download !== null && <Track value={r.download} color="bg-accent" label="Download progress" />}
                <Track value={r.transcode} color="bg-success" label="Transcode progress" />
              </div>
              {r.seen !== null && (
                <div className="mt-1 flex flex-col gap-1">
                  <Track value={r.seen} color="bg-warning" label="Indexer progress" />
                  <BarLabel label="Indexer progress" value={r.seen} note={r.seenNote} />
                </div>
              )}
            </div>
          </div>
        ))}
      </div>
      {pages > 1 && (
        <div className="flex items-center justify-between gap-3">
          <span className="text-sm text-muted">
            {(current - 1) * LIVE_PAGE_SIZE + 1}–{Math.min(current * LIVE_PAGE_SIZE, rows.length)} of {rows.length} ({activeCount} active)
          </span>
          <div className="flex items-center gap-2">
            <Button size="sm" variant="secondary" isDisabled={current <= 1} onPress={() => setPage(current - 1)}>
              Previous
            </Button>
            <span className="text-sm text-muted">
              Page {current} of {pages}
            </span>
            <Button size="sm" variant="secondary" isDisabled={current >= pages} onPress={() => setPage(current + 1)}>
              Next
            </Button>
          </div>
        </div>
      )}
    </Panel>
  )
}
