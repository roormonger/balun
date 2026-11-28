import { Button, Chip, ProgressBar, Spinner, Table, toast } from '@heroui/react'
import { useState } from 'react'
import { api, errMsg, formatBytes, type ManualJob, type ManualJobsResponse, type ManualStatus, type Profile } from '../api'
import { usePoll } from '../usePoll'
import { ErrorAlert } from '../pages/Jobs'
import { JobLogModal } from './JobLogModal'
import { ManualJobModal } from './ManualJobModal'

const statusColor: Record<ManualStatus, 'default' | 'accent' | 'success' | 'warning' | 'danger'> = {
  queued: 'default',
  running: 'accent',
  done: 'success',
  skipped: 'default',
  failed: 'danger',
  cancelled: 'warning',
}

const baseName = (p: string) => p.split(/[\\/]/).pop() || p

function savedText(j: ManualJob): string {
  if (j.status !== 'done' || !j.srcSize || !j.outSize) return ''
  const pct = Math.round((1 - j.outSize / j.srcSize) * 100)
  return `${formatBytes(j.srcSize)} → ${formatBytes(j.outSize)} (${pct >= 0 ? `${pct}% smaller` : `${-pct}% larger`})`
}

const stageText: Record<string, string> = { starting: 'Starting', probing: 'Reading the file', encoding: 'Encoding', verifying: 'Checking the result' }

export function ManualJobs({ profiles }: { profiles: Profile[] }) {
  const { data, error, setData, reload } = usePoll<ManualJobsResponse>('/manual/jobs', 2000)
  const [modal, setModal] = useState({ open: false, key: 0 })
  const [busy, setBusy] = useState('')
  const [logJob, setLogJob] = useState<ManualJob | null>(null)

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

  const jobs = data?.jobs ?? []
  const waiting = jobs.filter((j) => j.status === 'queued').length
  const running = jobs.filter((j) => j.status === 'running').length
  const finished = jobs.filter((j) => j.status !== 'queued' && j.status !== 'running').length
  // Newest batch first, and inside a batch the queue order.
  const shown = [...jobs].sort((a, b) => b.batch.localeCompare(a.batch) || a.id - b.id)

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold">Manual jobs</h2>
          <p className="text-sm text-muted">
            One-off jobs for files or folders you pick. They share the limit of {data?.limit ?? '…'} job{data?.limit === 1 ? '' : 's'} at once with the
            automated ones, which go first when a slot frees up.
            {jobs.length > 0 && ` ${running} running, ${waiting} waiting.`}
          </p>
        </div>
        <div className="flex gap-2">
          {finished > 0 && (
            <Button variant="secondary" isPending={busy === 'clear'} onPress={() => act('clear', 'POST', '/manual/clear')}>
              Clear finished
            </Button>
          )}
          <Button isDisabled={profiles.length === 0} onPress={() => setModal((m) => ({ open: true, key: m.key + 1 }))}>
            Add manual jobs
          </Button>
        </div>
      </div>
      {profiles.length === 0 && <p className="text-sm text-muted">Add a profile first: a manual job needs one to know how to transcode.</p>}

      {!data ? (
        error ? <ErrorAlert text={error} /> : <Spinner />
      ) : (
        <Table>
          <Table.ScrollContainer>
            <Table.Content aria-label="Manual jobs" className="min-w-[860px]">
              <Table.Header>
                <Table.Column isRowHeader>File</Table.Column>
                <Table.Column>Profile</Table.Column>
                <Table.Column>Status</Table.Column>
                <Table.Column>Progress</Table.Column>
                <Table.Column>Result</Table.Column>
                <Table.Column> </Table.Column>
              </Table.Header>
              <Table.Body renderEmptyState={() => <span className="text-muted">No manual jobs. Press “Add manual jobs” to pick a file or folder.</span>}>
                {shown.map((j) => (
                  <Table.Row key={j.id} id={String(j.id)}>
                    <Table.Cell>
                      <div className="font-medium break-all">{baseName(j.srcPath)}</div>
                      <div className="text-xs break-all text-muted">{j.mode === 'replace' ? 'replaces the original' : `→ ${j.outDir}`}</div>
                      {j.plan.length > 0 && <div className="text-xs text-muted">{j.plan.join(' · ')}</div>}
                    </Table.Cell>
                    <Table.Cell>{j.profileName}</Table.Cell>
                    <Table.Cell>
                      <Chip size="sm" color={statusColor[j.status]}>
                        {j.status}
                      </Chip>
                    </Table.Cell>
                    <Table.Cell>
                      {(j.status === 'running' || j.status === 'done') && (
                        <div className="flex flex-col gap-1">
                          <ProgressBar aria-label={`${baseName(j.srcPath)} progress`} className="w-32" size="sm" value={j.progress * 100}>
                            <ProgressBar.Output />
                            <ProgressBar.Track>
                              <ProgressBar.Fill />
                            </ProgressBar.Track>
                          </ProgressBar>
                          {j.status === 'running' && <span className="text-xs text-muted">{stageText[j.stage] ?? j.stage}</span>}
                        </div>
                      )}
                    </Table.Cell>
                    <Table.Cell className="text-sm break-all">
                      {j.status === 'done' && (
                        <>
                          <div>{savedText(j)}</div>
                          {j.note && <div className="text-warning">{j.note}</div>}
                          {j.mode === 'output' && <div className="text-xs text-muted">{j.outPath}</div>}
                        </>
                      )}
                      {(j.status === 'failed' || j.status === 'skipped' || j.status === 'cancelled') && (
                        <span className={j.status === 'failed' ? 'text-danger' : 'text-muted'}>{j.note}</span>
                      )}
                    </Table.Cell>
                    <Table.Cell>
                      <div className="flex gap-1">
                        <Button size="sm" variant="ghost" onPress={() => setLogJob(j)}>
                          Log
                        </Button>
                        {(j.status === 'queued' || j.status === 'running') && (
                          <Button size="sm" variant="secondary" isPending={busy === `c${j.id}`} onPress={() => act(`c${j.id}`, 'POST', `/manual/jobs/${j.id}/cancel`)}>
                            Cancel
                          </Button>
                        )}
                        {(j.status === 'failed' || j.status === 'cancelled') && (
                          <Button size="sm" variant="secondary" isPending={busy === `r${j.id}`} onPress={() => act(`r${j.id}`, 'POST', `/manual/jobs/${j.id}/retry`)}>
                            Retry
                          </Button>
                        )}
                        {j.status !== 'running' && (
                          <Button size="sm" variant="ghost" isPending={busy === `d${j.id}`} onPress={() => act(`d${j.id}`, 'DELETE', `/manual/jobs/${j.id}`)}>
                            Remove
                          </Button>
                        )}
                      </div>
                    </Table.Cell>
                  </Table.Row>
                ))}
              </Table.Body>
            </Table.Content>
          </Table.ScrollContainer>
        </Table>
      )}

      <JobLogModal job={logJob} onClose={() => setLogJob(null)} />

      <ManualJobModal
        isOpen={modal.open}
        onClose={() => setModal((m) => ({ ...m, open: false }))}
        profiles={profiles}
        formKey={modal.key}
        onQueued={() => void reload()}
      />
    </div>
  )
}
