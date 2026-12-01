import { Button, Chip, ProgressBar, Spinner, Table, toast } from '@heroui/react'
import { useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { api, errMsg, formatBytes, type Job, type JobsResponse, type ManualJob, type ManualJobsResponse, type ManualStatus, type Profile, parseArr } from '../api'
import { ErrorAlert } from '../pages/Dashboard'
import { usePoll } from '../usePoll'
import { JobLogModal } from './JobLogModal'
import { ManualJobModal } from './ManualJobModal'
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

const listBox ='flex flex-col divide-y divide-separator rounded-xl border border-separator bg-surface'

// The active jobs, the queue and the finished jobs, with the buttons to add and manage them.
export function JobBoard({ profiles }: { profiles: Profile[] }) {
  const { data, error, setData, reload } = usePoll<ManualJobsResponse>('/manual/jobs', 2000)
  const { data: dl } = usePoll<JobsResponse>('/jobs', 3000)
  const [modal, setModal] = useState({ open: false, key: 0 })
  const [busy, setBusy] = useState('')
  const [logJob, setLogJob] = useState<ManualJob | null>(null)
  const [page, setPage] = useState(1)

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
  const finished = jobs.filter((j) => j.status !== 'queued' && j.status !== 'running').sort((a, b) => b.finished - a.finished || b.id - a.id)
  const pages = Math.max(1, Math.ceil(finished.length / PAGE_SIZE))
  const current = Math.min(page, pages) // clearing or removing jobs can leave the page past the end
  const shown = finished.slice((current - 1) * PAGE_SIZE, current * PAGE_SIZE)

  return (
    <>
      <div className="grid items-start gap-8 lg:grid-cols-2">
        <Panel
          title="Active jobs"
          note={`${active.length} of ${data.limit} slot${data.limit === 1 ? '' : 's'} in use.`}
          action={
            <Button isDisabled={profiles.length === 0} onPress={() => setModal((m) => ({ open: true, key: m.key + 1 }))}>
              Add manual jobs
            </Button>
          }
        >
          {profiles.length === 0 && <p className="text-sm text-muted">Add a profile first: a manual job needs one to know how to transcode.</p>}
          <div className={listBox}>
            {active.length === 0 && <p className="px-4 py-8 text-center text-sm text-muted">Nothing is being processed.</p>}
            {active.map((j) => (
              <div key={j.id} className="flex flex-col gap-2 px-4 py-3">
                <div className="flex items-start justify-between gap-3">
                  <div className="flex min-w-0 items-start gap-3">
                    <Poster arr={parseArr(j.arr)} />
                    <div className="min-w-0">
                      <div className="font-medium break-all">{baseName(j.srcPath)}</div>
                      <div className="text-xs break-all text-muted">
                        {origin(j)} · {j.profileName} · {j.mode === 'replace' ? 'replaces the original' : `→ ${j.outDir}`}
                      </div>
                    </div>
                  </div>
                  <div className="flex shrink-0 gap-1">
                    <Button size="sm" variant="ghost" onPress={() => setLogJob(j)}>
                      Log
                    </Button>
                    <Button size="sm" variant="secondary" isPending={busy === `c${j.id}`} onPress={() => act(`c${j.id}`, 'POST', `/manual/jobs/${j.id}/cancel`)}>
                      Cancel
                    </Button>
                  </div>
                </div>
                <ProgressBar aria-label={`${baseName(j.srcPath)} progress`} size="sm" value={j.progress * 100}>
                  <ProgressBar.Output />
                  <ProgressBar.Track>
                    <ProgressBar.Fill />
                  </ProgressBar.Track>
                </ProgressBar>
                <span className="text-xs text-muted">{j.stage === 'encoding' && j.headline ? j.headline : (stageText[j.stage] ?? j.stage)}</span>
              </div>
            ))}
          </div>
        </Panel>

        <Panel
          title="Queue"
          note={
            queue.length + downloading.length === 0
              ? 'Nothing is waiting.'
              : `${downloading.length} downloading, ${queue.length} waiting to be transcoded.`
          }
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
          {dl?.error && <ErrorAlert text={`Could not read a download client: ${dl.error}`} />}
          <div className={listBox}>
            {queue.length + downloading.length === 0 && <p className="px-4 py-8 text-center text-sm text-muted">The queue is empty.</p>}
            {queue.map((j, i) => (
              <div key={j.id} className="flex items-center justify-between gap-3 px-4 py-3">
                <div className="flex min-w-0 items-center gap-3">
                  <span className="w-5 shrink-0 text-right text-sm text-muted">{i + 1}</span>
                  <Poster arr={parseArr(j.arr)} />
                  <div className="min-w-0">
                    <div className="font-medium break-all">{baseName(j.srcPath)}</div>
                    <div className="text-xs break-all text-muted">
                      Waiting for a free slot · {origin(j)} · {j.profileName} · {j.mode === 'replace' ? 'replaces the original' : `→ ${j.outDir}`}
                    </div>
                  </div>
                </div>
                <Button size="sm" variant="secondary" isPending={busy === `c${j.id}`} onPress={() => act(`c${j.id}`, 'POST', `/manual/jobs/${j.id}/cancel`)}>
                  Cancel
                </Button>
              </div>
            ))}
            {downloading.map((t) => (
              <div key={t.clientId + t.hash} className="flex flex-col gap-1.5 px-4 py-3">
                <div className="flex min-w-0 items-start gap-3">
                  <Poster arr={t.arr} />
                  <div className="min-w-0">
                    <div className="font-medium break-all">{t.name}</div>
                    <div className="text-xs text-muted">
                      Downloading in {t.clientName || (t.client === 'sab' ? 'SABnzbd' : 'qBittorrent')} · {t.profile} · {formatBytes(t.size)}
                    </div>
                  </div>
                </div>
                <ProgressBar aria-label={`${t.name} progress`} size="sm" value={t.progress * 100}>
                  <ProgressBar.Output />
                  <ProgressBar.Track>
                    <ProgressBar.Fill />
                  </ProgressBar.Track>
                </ProgressBar>
                <span className="text-xs text-muted">
                  {t.reported !== null ? `Sonarr and Radarr are told ${Math.round(t.reported * 100)}%: the download, then the transcode` : 'Sonarr and Radarr see the real progress'}
                </span>
              </div>
            ))}
          </div>
        </Panel>
      </div>

      <Panel
        title="Completed jobs"
        note="Finished, skipped, failed and cancelled jobs, newest first."
        action={
          finished.length > 0 && (
            <Button variant="secondary" isPending={busy === 'clear'} onPress={() => act('clear', 'POST', '/manual/clear')}>
              Clear completed
            </Button>
          )
        }
      >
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
              <Table.Body renderEmptyState={() => <span className="text-muted">No completed jobs yet.</span>}>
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
      <ManualJobModal
        isOpen={modal.open}
        onClose={() => setModal((m) => ({ ...m, open: false }))}
        profiles={profiles}
        formKey={modal.key}
        onQueued={() => void reload()}
      />
    </>
  )
}
